package gridengine

import (
	"bufio"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Grid Engine stores classic queue definitions in the qmaster spool.
// bootstrap can point that spool outside the default cell directory.
func gridEngineSpool(root, cell string) (string, error) {
	if !filepath.IsLocal(cell) || filepath.Base(cell) != cell || cell == "." {
		return "", fmt.Errorf("invalid Grid Engine cell name")
	}
	cellDir := filepath.Join(root, cell)
	spool := filepath.Join(cellDir, "spool", "qmaster")
	configured, err := readGridEngineField(filepath.Join(cellDir, "common", "bootstrap"), "qmaster_spool_dir")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if configured != "" {
		spool = configured
		if !filepath.IsAbs(spool) {
			spool = filepath.Join(cellDir, spool)
		}
	}

	return spool, nil
}

func ReadQueues(root, cell string) ([]string, error) {
	return readGridEngineNames(root, cell, "cqueues", "qname", "")
}

func ReadNodes(root, cell string) ([]string, error) {
	return readGridEngineNames(root, cell, "exec_hosts", "hostname", "global")
}

func readGridEngineNames(root, cell, directory, field, exclude string) ([]string, error) {
	spool, err := gridEngineSpool(root, cell)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(spool, directory)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make(map[string]struct{})
	for _, entry := range entries {
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		name, err := readGridEngineField(filepath.Join(dir, entry.Name()), field)
		if errors.Is(err, os.ErrNotExist) {
			continue // A concurrent Grid Engine update may have removed the file.
		}
		if err != nil {
			return nil, err
		}
		if name != "" && name != exclude && !strings.ContainsRune(name, '@') {
			names[name] = struct{}{}
		}
	}

	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	sort.Strings(result)
	return result, nil
}

func readGridEngineField(path, field string) (string, error) {
	fields, err := readGridEngineFields(path, field)
	return fields[field], err
}

func readGridEngineFields(path string, names ...string) (map[string]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	fields := make(map[string]string, len(names))
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var field string
	var value strings.Builder
	for scanner.Scan() {
		line, _, _ := strings.Cut(scanner.Text(), "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if field == "" {
			end := strings.IndexAny(line, " \t")
			if end < 0 {
				continue
			}
			field, line = line[:end], strings.TrimSpace(line[end:])
		}
		part, continued := strings.CutSuffix(line, "\\")
		value.WriteString(part)
		if continued {
			value.WriteByte(' ')
			continue
		}
		for _, name := range names {
			if name == field {
				fields[field] = strings.TrimSpace(value.String())
				break
			}
		}
		if len(fields) == len(names) {
			break
		}
		field = ""
		value.Reset()
	}
	return fields, scanner.Err()
}

var queueParameterNames = []string{
	"qtype", "pe_list", "calendar", "rerun", "tmpdir",
	"s_rt", "h_rt", "s_vmem", "h_vmem", "s_cpu", "h_cpu",
	"s_rss", "h_rss", "s_fsize", "h_fsize",
	"s_core", "h_core", "s_data", "h_data", "s_stack", "h_stack",
	"seq_no", "priority", "load_thresholds", "suspend_thresholds", "nsuspend", "suspend_interval",
	"notify", "min_cpu_interval", "shell", "shell_start_mode", "complex_values",
}

type QueueHostMembership struct {
	Hosts      []string          `json:"hosts"`
	Complete   bool              `json:"complete"`
	Stale      bool              `json:"stale,omitempty"`
	Parameters map[string]string `json:"parameters,omitempty"`
}

type gridEngineHostlist struct {
	hosts      []string
	parameters map[string]string
}

func readGridEngineHostlists(dir, nameField string, parameters ...string) (map[string]gridEngineHostlist, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	lists := make(map[string]gridEngineHostlist)
	fieldsToRead := append([]string{nameField, "hostlist"}, parameters...)
	for _, entry := range entries {
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		fields, err := readGridEngineFields(filepath.Join(dir, entry.Name()), fieldsToRead...)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		name, hostlist := fields[nameField], fields["hostlist"]
		if name == "" || hostlist == "" {
			continue
		}
		delete(fields, nameField)
		delete(fields, "hostlist")
		hosts := strings.FieldsFunc(hostlist, func(r rune) bool { return unicode.IsSpace(r) || r == ',' })
		lists[name] = gridEngineHostlist{hosts: hosts, parameters: fields}
	}
	return lists, nil
}

func ReadQueueHostMembership(root, cell string) (map[string]QueueHostMembership, error) {
	spool, err := gridEngineSpool(root, cell)
	if err != nil {
		return nil, err
	}
	queues, err := readGridEngineHostlists(filepath.Join(spool, "cqueues"), "qname", queueParameterNames...)
	if err != nil {
		return nil, err
	}
	groups, groupErr := readGridEngineHostlists(filepath.Join(spool, "hostgroups"), "group_name")
	if groupErr != nil && !errors.Is(groupErr, os.ErrNotExist) {
		slog.Warn("grid_engine_host_groups_unavailable", "error", groupErr)
	}
	allHosts := sync.OnceValues(func() ([]string, error) { return ReadNodes(root, cell) })
	membership := make(map[string]QueueHostMembership, len(queues))
	for name, config := range queues {
		queue := resolveQueueHosts(config.hosts, groups, allHosts)
		if len(config.parameters) > 0 {
			queue.Parameters = config.parameters
		}
		membership[name] = queue
	}
	return membership, nil
}

func resolveQueueHosts(hostlist []string, groups map[string]gridEngineHostlist, allHosts func() ([]string, error)) QueueHostMembership {
	hosts := make(map[string]struct{})
	expanded := make(map[string]bool)
	active := make(map[string]bool)
	membership := QueueHostMembership{Complete: true}
	var expand func([]string)
	expand = func(entries []string) {
		for _, entry := range entries {
			switch {
			case strings.EqualFold(entry, "none"):
			case entry == "@all":
				names, err := allHosts()
				if err != nil {
					membership.Complete = false
				}
				for _, name := range names {
					hosts[name] = struct{}{}
				}
			case strings.HasPrefix(entry, "@"):
				members, exists := groups[entry]
				if !exists || active[entry] {
					membership.Complete = false
					continue
				}
				if !expanded[entry] {
					active[entry] = true
					expand(members.hosts)
					delete(active, entry)
					expanded[entry] = true
				}
			default:
				hosts[entry] = struct{}{}
			}
		}
	}

	expand(hostlist)
	membership.Hosts = make([]string, 0, len(hosts))
	for host := range hosts {
		membership.Hosts = append(membership.Hosts, host)
	}
	sort.Strings(membership.Hosts)
	return membership
}

// QueueMembership applies the same expansion and parameter allowlist as classic spool files.
func QueueMembership(queues map[string][]QueueSetting, groups map[string][]string, nodes []string) map[string]QueueHostMembership {
	lists := make(map[string]gridEngineHostlist, len(groups))
	for name, hosts := range groups {
		lists[name] = gridEngineHostlist{hosts: hosts}
	}
	all := func() ([]string, error) {
		if nodes == nil {
			return nil, errors.New("node catalog unavailable")
		}
		return nodes, nil
	}
	result := make(map[string]QueueHostMembership, len(queues))
	for name, settings := range queues {
		values := make(map[string]string, len(settings))
		for _, setting := range settings {
			values[setting.Name] = setting.Value
		}
		queue := resolveQueueHosts(strings.Fields(strings.ReplaceAll(values["hostlist"], ",", " ")), lists, all)
		queue.Parameters = map[string]string{}
		for _, key := range queueParameterNames {
			if value, ok := values[key]; ok {
				queue.Parameters[key] = value
			}
		}
		result[name] = queue
	}
	return result
}
