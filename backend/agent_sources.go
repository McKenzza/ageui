package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"ageui/internal/gridengine"
)

type collectedJobs struct {
	ByOwner map[string][]job         `json:"by_owner"`
	Active  int                      `json:"active_jobs"`
	Queues  map[string]queueJobStats `json:"queues"`
}

type collectedNodes struct {
	Nodes      []nodeStatus            `json:"nodes"`
	Topology   map[string]nodeTopology `json:"topology"`
	Memory     queueMemory             `json:"memory"`
	CPU        queueCPU                `json:"cpu"`
	ExtraHosts map[string]int          `json:"extra_hosts"`
}

type collectedUsage struct {
	Queues map[string]queueSlots `json:"queues"`
	Used   int                   `json:"used_slots"`
	Total  int                   `json:"total_slots"`
}

type collectedResources struct {
	Catalog   string   `json:"catalog"`
	Requested []string `json:"requested"`
}

func (c *agentCollector) collect(ctx context.Context, source string) (any, error) {
	a := c.agent
	read := func(op string, args ...string) ([]byte, error) {
		if !c.active() {
			return nil, context.Canceled
		}
		return a.dispatch(ctx, op, agentRequest{Args: args})
	}
	switch source {
	case "jobs":
		data, err := read("jobs", "*")
		if err != nil {
			return nil, err
		}
		jobs, err := gridengine.ParseJobs(data, true)
		if err != nil {
			return nil, err
		}
		held := false
		for _, list := range jobs {
			for _, j := range list {
				if j.Status == "held" {
					held = true
					break
				}
			}
			if held {
				break
			}
		}
		if held {
			for _, filter := range []string{"hu", "ho"} {
				data, err := read("holds", "*", "-s", filter)
				if err != nil {
					return nil, err
				}
				matches, err := gridengine.ParseJobs(data, false)
				if err != nil {
					return nil, err
				}
				applyHolds(jobs, matches, filter)
			}
		}
		queues, active := summarizeQueueJobs(jobs)
		return collectedJobs{ByOwner: jobs, Queues: queues, Active: active}, nil
	case "resources":
		data, err := read("resources")
		if err != nil {
			return nil, err
		}
		raw := string(data)
		for line := range strings.Lines(raw) {
			fields := strings.Fields(line)
			if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
				continue
			}
			if len(fields) < 3 || !complexNamePattern.MatchString(fields[0]) {
				return nil, errors.New("invalid resource catalog")
			}
		}
		return collectedResources{Catalog: raw, Requested: gridengine.NodeQueryResources(raw, c.extras)}, nil
	case "nodes":
		var resources collectedResources
		catalog := c.sources["resources"].read(time.Now())
		if catalog.Sequence != 0 {
			if err := json.Unmarshal(catalog.Data, &resources); err != nil {
				return nil, err
			}
		} else {
			resources.Requested = gridengine.NodeQueryResources("", c.extras)
		}
		data, err := read("nodes", strings.Join(resources.Requested, ","))
		if err != nil {
			return nil, err
		}
		nodes, err := gridengine.ParseNodeStatus(data, c.extras)
		if err != nil {
			return nil, err
		}
		result := collectedNodes{Nodes: nodes, Topology: map[string]nodeTopology{}, ExtraHosts: map[string]int{}}
		for _, node := range nodes {
			if node.Topology.CPU != "" {
				result.Topology[node.Name] = node.Topology
			}
			for name := range node.ExtraResources {
				result.ExtraHosts[name]++
			}
			result.CPU.TotalHosts++
			if node.CPUPercent != nil && node.Processors != nil && *node.Processors > 0 {
				result.CPU.ReportedHosts++
				result.CPU.TotalProcessors += *node.Processors
				result.CPU.UsedProcessors += (*node.CPUPercent / 100) * float64(*node.Processors)
			}
			result.Memory.TotalHosts++
			used, ok := parseQhostMemory(node.MemoryUsed)
			total, valid := parseQhostMemory(node.MemoryTotal)
			if ok && valid && total > 0 {
				result.Memory.ReportedHosts++
				result.Memory.UsedBytes += used
				result.Memory.TotalBytes += total
			}
		}
		return result, nil
	case "usage":
		data, err := read("usage")
		if err != nil {
			return nil, err
		}
		queues, err := gridengine.ParseQueueUsage(string(data))
		if err != nil {
			return nil, err
		}
		result := collectedUsage{Queues: queues}
		for _, q := range queues {
			result.Used += q.Used
			result.Total += q.Total
		}
		return result, nil
	case "roles":
		roles := map[string][]string{}
		for role, option := range map[string]string{"managers": "-sm", "operators": "-so"} {
			names, err := c.list(ctx, role, option)
			if err != nil {
				return nil, err
			}
			roles[role] = names
		}
		return roles, nil
	case "queues":
		names, err := c.list(ctx, "queue-names", "-sql")
		if err != nil {
			return nil, err
		}
		queues := make(map[string][]queueSetting, len(names))
		remaining := agentMaxOutput
		for _, name := range names {
			raw, err := read("queue", name)
			if err != nil {
				return nil, err
			}
			remaining -= len(raw)
			if remaining < 0 {
				return nil, errors.New("queue catalog too large")
			}
			settings, err := gridengine.ParseQueueConfig(name, string(raw))
			if err != nil {
				return nil, err
			}
			queues[name] = settings
		}
		return queues, nil
	case "groups":
		names, err := c.list(ctx, "groups", "-shgrpl")
		if err != nil {
			return nil, err
		}
		groups := make(map[string][]string, len(names))
		remaining := agentMaxOutput
		for _, name := range names {
			raw, err := read("group", name)
			if err != nil {
				return nil, err
			}
			remaining -= len(raw)
			if remaining < 0 {
				return nil, errors.New("group catalog too large")
			}
			hosts, ok := hostEntries(strings.TrimSpace(string(raw)))
			if !ok {
				return nil, errors.New("invalid host group")
			}
			if hosts == nil {
				hosts = []string{}
			}
			groups[name] = hosts
		}
		return groups, nil
	}
	return nil, errAgentDenied
}

func (c *agentCollector) list(ctx context.Context, op, option string) ([]string, error) {
	if !c.active() {
		return nil, context.Canceled
	}
	start := time.Now()
	data, err := c.agent.clients.QconfList(ctx, agentMaxOutput, option)
	c.agent.observeCommand(op, start, err, nil)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(data)), nil
}
