package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"log/slog"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const nodeRefreshInterval = time.Minute

var nodeComplexNames = []string{
	"m_socket", "m_core", "m_thread", "load_short", "load_medium", "load_long", "np_load_avg",
	"mem_free", "swap_total", "swap_used", "swap_free", "virtual_total", "virtual_used", "virtual_free",
}

var nodeResourceNames = append([]string{"m_mem_free", "cpu", "m_topology", "m_topology_inuse", "m_topology_numa", "load_avg"}, nodeComplexNames...)

type nodeTopology struct {
	CPU   string `json:"cpu"`
	InUse string `json:"in_use,omitempty"`
	NUMA  string `json:"numa,omitempty"`
}

type nodeResource struct {
	Value string `json:"value"`
	Scope string `json:"scope,omitempty"`
}

type nodeQueue struct {
	Name     string  `json:"name"`
	State    *string `json:"state"`
	Used     *int    `json:"used_slots,omitempty"`
	Reserved *int    `json:"reserved_slots,omitempty"`
	Total    *int    `json:"total_slots,omitempty"`
}

type nodeStatus struct {
	Name           string                  `json:"name"`
	Architecture   string                  `json:"architecture,omitempty"`
	Processors     *int                    `json:"processors,omitempty"`
	Load           string                  `json:"load,omitempty"`
	CPUPercent     *float64                `json:"cpu_percent,omitempty"`
	MemoryUsed     string                  `json:"memory_used,omitempty"`
	MemoryTotal    string                  `json:"memory_total,omitempty"`
	MemoryFree     *nodeResource           `json:"m_mem_free,omitempty"`
	Complexes      map[string]string       `json:"complexes,omitempty"`
	ExtraResources map[string]nodeResource `json:"extra_resources,omitempty"`
	Queues         []nodeQueue             `json:"queues"`
	topology       nodeTopology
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

func parseNodeLoad(value string) (float64, bool) {
	load, err := strconv.ParseFloat(value, 64)
	return load, err == nil && load >= 0 && !math.IsInf(load, 1)
}

func (node *nodeStatus) addComplex(name, value string) {
	if value == "" || value == "-" || strings.EqualFold(value, "-NA-") || !slices.Contains(nodeComplexNames, name) {
		return
	}
	if node.Complexes == nil {
		node.Complexes = make(map[string]string)
	}
	if _, found := node.Complexes[name]; !found {
		node.Complexes[name] = value
	}
}

func parseNodeStatus(output []byte, extraComplexes []string) ([]nodeStatus, error) {
	var report struct {
		XMLName xml.Name `xml:"qhost"`
		Hosts   []struct {
			Name      string       `xml:"name,attr"`
			Values    []qhostValue `xml:"hostvalue"`
			Resources []struct {
				qhostValue
				Scope string `xml:"dominance,attr"`
			} `xml:"resourcevalue"`
			Queues []struct {
				Name   string       `xml:"name,attr"`
				Values []qhostValue `xml:"queuevalue"`
			} `xml:"queue"`
		} `xml:"host"`
	}
	if err := xml.Unmarshal(output, &report); err != nil {
		return nil, fmt.Errorf("decode Grid Engine qhost XML: %w", err)
	}

	nodes := make([]nodeStatus, 0, len(report.Hosts))
	for _, host := range report.Hosts {
		if host.Name == "" || host.Name == "global" {
			continue
		}
		node := nodeStatus{Name: host.Name, Queues: make([]nodeQueue, 0, len(host.Queues))}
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
				if _, ok := parseNodeLoad(value); ok {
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
				node.topology.CPU = topologyValue(value)
			case "m_topology_inuse":
				node.topology.InUse = topologyValue(value)
			case "m_topology_numa":
				node.topology.NUMA = topologyValue(value)
			case "m_mem_free":
				if value != "" && value != "-" && !strings.EqualFold(value, "-NA-") {
					node.MemoryFree = &nodeResource{Value: value, Scope: strings.TrimSpace(resource.Scope)}
				}
			case "cpu":
				if n, err := strconv.ParseFloat(value, 64); err == nil && !math.IsNaN(n) && n >= 0 && n <= 100 {
					node.CPUPercent = &n
				}
			case "load_avg":
				if _, ok := parseNodeLoad(value); node.Load == "" && ok {
					node.Load = value
				}
			default:
				node.addComplex(resource.Name, value)
			}
			if slices.Contains(extraComplexes, resource.Name) && value != "" && value != "-" && !strings.EqualFold(value, "-NA-") {
				if node.ExtraResources == nil {
					node.ExtraResources = make(map[string]nodeResource)
				}
				if _, exists := node.ExtraResources[resource.Name]; !exists {
					node.ExtraResources[resource.Name] = nodeResource{Value: value, Scope: strings.TrimSpace(resource.Scope)}
				}
			}
		}
		if medium := node.Complexes["load_medium"]; node.Load == "" {
			if _, ok := parseNodeLoad(medium); ok {
				node.Load = medium
			}
		}
		for _, entry := range host.Queues {
			if entry.Name == "" {
				continue
			}
			queue := nodeQueue{Name: entry.Name}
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

func (g *gridEngine) nodeStatus(ctx context.Context, extraComplexes []string) ([]nodeStatus, error) {
	resources := append(slices.Clone(nodeResourceNames), extraComplexes...)
	query := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), "qhost"), "-xml", "-q", "-F", strings.Join(resources, ","))
	query.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	output, err := query.Output()
	if err != nil {
		return nil, fmt.Errorf("run Grid Engine qhost: %w", err)
	}
	return parseNodeStatus(output, extraComplexes)
}

type nodeStatusSnapshot struct {
	Nodes          []nodeStatus `json:"nodes"`
	UpdatedAt      *time.Time   `json:"updated_at"`
	Stale          bool         `json:"stale"`
	ExtraComplexes []string     `json:"extra_complexes,omitempty"`
}

type nodeStatusCache struct {
	mu               sync.RWMutex
	snapshot         nodeStatusSnapshot
	queueResources   map[string]queueResources
	totalQueueMemory queueMemory
}

func (cache *nodeStatusCache) refresh(ctx context.Context, engine *gridEngine, extraComplexes []string, collect func(context.Context, time.Time, []nodeStatus), events *eventFeed) {
	ticker := time.NewTicker(nodeRefreshInterval)
	defer ticker.Stop()
	for {
		started := time.Now()
		queryCtx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
		nodes, err := engine.nodeStatus(queryCtx, extraComplexes)
		cancel()
		if ctx.Err() != nil {
			return
		}
		cache.record(nodes, err)
		if ctx.Err() == nil {
			events.observe(ctx, time.Now(), "qhost", nodes, err)
		}
		if err != nil {
			slog.WarnContext(ctx, "grid_engine_node_status_failed", "error", err)
		} else if collect != nil {
			collect(ctx, started, nodes)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (cache *nodeStatusCache) record(nodes []nodeStatus, err error) {
	var resources map[string]queueResources
	var total queueMemory
	if err == nil {
		resources, total = summarizeQueueResources(nodes)
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if err != nil {
		cache.snapshot.Stale = true
		return
	}
	now := time.Now().UTC()
	cache.snapshot = nodeStatusSnapshot{Nodes: nodes, UpdatedAt: &now}
	cache.queueResources, cache.totalQueueMemory = resources, total
}

func (cache *nodeStatusCache) resourcesForQueues() (map[string]queueResources, queueMemory) {
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	total := cache.totalQueueMemory
	total.Stale = cache.snapshot.Stale
	return cache.queueResources, total
}

func (cache *nodeStatusCache) current(configured []string) nodeStatusSnapshot {
	cache.mu.RLock()
	snapshot := cache.snapshot
	cache.mu.RUnlock()
	if snapshot.UpdatedAt != nil {
		return snapshot
	}
	// The spool still provides a catalog before the first successful qhost poll.
	snapshot.Nodes = make([]nodeStatus, 0, len(configured))
	for _, name := range configured {
		snapshot.Nodes = append(snapshot.Nodes, nodeStatus{Name: name, Queues: []nodeQueue{}})
	}
	return snapshot
}
