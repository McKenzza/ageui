package gridengine

import (
	"encoding/xml"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

var nodeComplexNames = []string{
	"m_socket", "m_core", "m_thread", "load_short", "load_medium", "load_long", "np_load_avg",
	"mem_free", "swap_total", "swap_used", "swap_free", "virtual_total", "virtual_used", "virtual_free",
}

var nodeResourceNames = append([]string{"m_mem_free", "cpu", "m_topology", "m_topology_inuse", "m_topology_numa", "load_avg"}, nodeComplexNames...)

// Keep optional detail fields separate from the legacy request and from
// explicitly selected tile metrics. NUMA indices depend on the cluster.
var numaMemoryName = regexp.MustCompile(`^m_mem_(free|total|used)_n[0-9]+$`)

func nodeDetailResource(name string) bool {
	switch name {
	case "m_gpu", "m_numa_nodes", "m_cache_l1", "m_cache_l2", "m_cache_l3",
		"m_mem_total", "m_mem_used", "swap_rate", "swap_rsvd",
		"np_load_short", "np_load_medium", "np_load_long",
		"docker", "docker_version", "docker_api_version", "docker_images", "display_win_gui":
		return true
	}
	return numaMemoryName.MatchString(name)
}

func NodeQueryResources(catalog string, extras []string) []string {
	requested := append(slices.Clone(nodeResourceNames), extras...)
	var names []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(catalog, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		name := fields[0]
		if !seen[name] && (slices.Contains(requested, name) || nodeDetailResource(name)) {
			names = append(names, name)
			seen[name] = true
		}
	}
	if len(names) == 0 {
		return requested
	}
	return names
}

func topologyValue(value string) string {
	if value == "-" || strings.EqualFold(value, "-NA-") || strings.EqualFold(value, "NONE") {
		return ""
	}
	return value
}

type NodeTopology struct {
	CPU   string `json:"cpu"`
	InUse string `json:"in_use,omitempty"`
	NUMA  string `json:"numa,omitempty"`
}

type NodeResource struct {
	Value string `json:"value"`
	Scope string `json:"scope,omitempty"`
}

type NodeQueue struct {
	JobCount int     `json:"-"`
	HasJobs  bool    `json:"-"`
	Name     string  `json:"name"`
	State    *string `json:"state"`
	Used     *int    `json:"used_slots,omitempty"`
	Reserved *int    `json:"reserved_slots,omitempty"`
	Total    *int    `json:"total_slots,omitempty"`
}

type NodeStatus struct {
	JobCount       int                     `json:"-"`
	Name           string                  `json:"name"`
	Architecture   string                  `json:"architecture,omitempty"`
	Processors     *int                    `json:"processors,omitempty"`
	Load           string                  `json:"load,omitempty"`
	CPUPercent     *float64                `json:"cpu_percent,omitempty"`
	MemoryUsed     string                  `json:"memory_used,omitempty"`
	MemoryTotal    string                  `json:"memory_total,omitempty"`
	MemoryFree     *NodeResource           `json:"m_mem_free,omitempty"`
	Complexes      map[string]string       `json:"complexes,omitempty"`
	ExtraResources map[string]NodeResource `json:"extra_resources,omitempty"`
	Queues         []NodeQueue             `json:"queues"`
	Topology       NodeTopology            `json:"-"`
}

type qhostValue struct {
	Name  string `xml:"name,attr"`
	Value string `xml:",chardata"`
}

func nonnegativeInt(value string) *int {
	if n, err := strconv.Atoi(value); err == nil && n >= 0 {
		return &n
	}
	return nil
}

func ParseNodeLoad(value string) (float64, bool) {
	load, err := strconv.ParseFloat(value, 64)
	return load, err == nil && load >= 0 && !math.IsInf(load, 1)
}

func (node *NodeStatus) addComplex(name, value string) {
	if value == "" || value == "-" || strings.EqualFold(value, "-NA-") || (!slices.Contains(nodeComplexNames, name) && !nodeDetailResource(name)) {
		return
	}
	if node.Complexes == nil {
		node.Complexes = make(map[string]string)
	}
	if _, found := node.Complexes[name]; !found {
		node.Complexes[name] = value
	}
}

func ParseNodeStatus(output []byte, extraComplexes []string) ([]NodeStatus, error) {
	var report struct {
		XMLName xml.Name `xml:"qhost"`
		Hosts   []struct {
			Jobs      []struct{}   `xml:"job"`
			Name      string       `xml:"name,attr"`
			Values    []qhostValue `xml:"hostvalue"`
			Resources []struct {
				qhostValue
				Scope string `xml:"dominance,attr"`
			} `xml:"resourcevalue"`
			Queues []struct {
				Jobs   []struct{}   `xml:"job"`
				Name   string       `xml:"name,attr"`
				Values []qhostValue `xml:"queuevalue"`
			} `xml:"queue"`
		} `xml:"host"`
	}
	if err := xml.Unmarshal(output, &report); err != nil {
		return nil, fmt.Errorf("decode Grid Engine qhost XML: %w", err)
	}

	nodes := make([]NodeStatus, 0, len(report.Hosts))
	for _, host := range report.Hosts {
		if host.Name == "" || host.Name == "global" {
			continue
		}
		node := NodeStatus{Name: host.Name, Queues: make([]NodeQueue, 0, len(host.Queues))}
		node.JobCount = len(host.Jobs)
		for _, field := range host.Values {
			value := strings.TrimSpace(field.Value)
			if value == "-" || strings.EqualFold(value, "-NA-") {
				continue
			}
			switch field.Name {
			case "arch_string", "arch":
				node.Architecture = value
			case "num_proc":
				node.Processors = nonnegativeInt(value)
			case "load_avg":
				if _, ok := ParseNodeLoad(value); ok {
					node.Load = value
				}
			case "mem_used":
				node.MemoryUsed = value
			case "mem_total":
				node.MemoryTotal = value
			default:
				node.addComplex(field.Name, value)
			}
		}
		for _, resource := range host.Resources {
			value := strings.TrimSpace(resource.Value)
			switch resource.Name {
			case "m_topology":
				node.Topology.CPU = topologyValue(value)
			case "m_topology_inuse":
				node.Topology.InUse = topologyValue(value)
			case "m_topology_numa":
				node.Topology.NUMA = topologyValue(value)
			case "m_mem_free":
				if value != "" && value != "-" && !strings.EqualFold(value, "-NA-") {
					node.MemoryFree = &NodeResource{Value: value, Scope: strings.TrimSpace(resource.Scope)}
				}
			case "cpu":
				if n, err := strconv.ParseFloat(value, 64); err == nil && !math.IsNaN(n) && n >= 0 && n <= 100 {
					node.CPUPercent = &n
				}
			case "load_avg":
				if _, ok := ParseNodeLoad(value); node.Load == "" && ok {
					node.Load = value
				}
			default:
				node.addComplex(resource.Name, value)
			}
			if slices.Contains(extraComplexes, resource.Name) && value != "" && value != "-" && !strings.EqualFold(value, "-NA-") {
				if node.ExtraResources == nil {
					node.ExtraResources = make(map[string]NodeResource)
				}
				if _, exists := node.ExtraResources[resource.Name]; !exists {
					node.ExtraResources[resource.Name] = NodeResource{Value: value, Scope: strings.TrimSpace(resource.Scope)}
				}
			}
		}
		if medium := node.Complexes["load_medium"]; node.Load == "" {
			if _, ok := ParseNodeLoad(medium); ok {
				node.Load = medium
			}
		}
		for _, entry := range host.Queues {
			node.JobCount += len(entry.Jobs)
			if entry.Name == "" {
				continue
			}
			queue := NodeQueue{Name: entry.Name, JobCount: len(entry.Jobs), HasJobs: len(entry.Jobs) > 0 || len(host.Jobs) > 0}
			for _, field := range entry.Values {
				value := strings.TrimSpace(field.Value)
				switch field.Name {
				case "state_string":
					queue.State = &value
				case "slots_used":
					queue.Used = nonnegativeInt(value)
				case "slots_resv":
					queue.Reserved = nonnegativeInt(value)
				case "slots":
					queue.Total = nonnegativeInt(value)
				}
			}
			node.Queues = append(node.Queues, queue)
		}
		sort.Slice(node.Queues, func(i, j int) bool { return node.Queues[i].Name < node.Queues[j].Name })
		nodes = append(nodes, node)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })
	return nodes, nil
}
