package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

var queueParameterNames = []string{
	"qtype", "pe_list", "calendar", "rerun", "tmpdir",
	"s_rt", "h_rt", "s_vmem", "h_vmem", "s_cpu", "h_cpu",
	"s_rss", "h_rss", "s_fsize", "h_fsize",
	"s_core", "h_core", "s_data", "h_data", "s_stack", "h_stack",
	"seq_no", "priority", "load_thresholds", "suspend_thresholds", "nsuspend", "suspend_interval",
	"notify", "min_cpu_interval", "shell", "shell_start_mode", "complex_values",
}

type queueHostMembership struct {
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

func readQueueHostMembership(root, cell string) (map[string]queueHostMembership, error) {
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
	allHosts := sync.OnceValues(func() ([]string, error) { return readGridEngineNodes(root, cell) })
	membership := make(map[string]queueHostMembership, len(queues))
	for name, config := range queues {
		queue := resolveQueueHosts(config.hosts, groups, allHosts)
		if len(config.parameters) > 0 {
			queue.Parameters = config.parameters
		}
		membership[name] = queue
	}
	return membership, nil
}

func resolveQueueHosts(hostlist []string, groups map[string]gridEngineHostlist, allHosts func() ([]string, error)) queueHostMembership {
	hosts := make(map[string]struct{})
	expanded := make(map[string]bool)
	active := make(map[string]bool)
	membership := queueHostMembership{Complete: true}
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

type queueHostCache struct {
	remote     *agentClient
	revision   uint64
	mu         sync.RWMutex
	membership map[string]queueHostMembership
	stale      bool
}

func (cache *queueHostCache) refresh(ctx context.Context, root, cell string) {
	ticker := time.NewTicker(queueUsageInterval)
	defer ticker.Stop()
	for {
		var membership map[string]queueHostMembership
		var err error
		if cache.remote != nil {
			err = cache.remote.get(ctx, "membership", &membership)
		} else {
			membership, err = readQueueHostMembership(root, cell)
		}
		cache.mu.Lock()
		cache.revision++
		cache.stale = err != nil
		if err == nil {
			cache.membership = membership
		}
		cache.mu.Unlock()
		if err != nil {
			slog.WarnContext(ctx, "grid_engine_queue_hosts_unavailable", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (cache *queueHostCache) lookup(queue string) (queueHostMembership, bool) {
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	membership, found := cache.membership[queue]
	membership.Stale = cache.stale
	return membership, found
}
