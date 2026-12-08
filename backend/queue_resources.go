package main

import (
	"math"
	"strconv"
	"strings"
)

type queueMemory struct {
	UsedBytes     float64 `json:"used_bytes"`
	TotalBytes    float64 `json:"total_bytes"`
	ReportedHosts int     `json:"reported_hosts"`
	TotalHosts    int     `json:"total_hosts"`
	Stale         bool    `json:"stale"`
}

type queueCPU struct {
	UsedProcessors  float64 `json:"used_processors"`
	TotalProcessors int     `json:"total_processors"`
	ReportedHosts   int     `json:"reported_hosts"`
	TotalHosts      int     `json:"total_hosts"`
	Stale           bool    `json:"stale"`
}

type queueResources struct {
	memory queueMemory
	cpu    queueCPU
}

// qhost formats memory in binary units, for example 997.5M or 7.7G.
func parseQhostMemory(value string) (float64, bool) {
	value = strings.ToUpper(strings.TrimSpace(value))
	value, binarySuffix := strings.CutSuffix(value, "IB")
	if !binarySuffix {
		value, _ = strings.CutSuffix(value, "B")
	}
	if value == "" {
		return 0, false
	}
	power := strings.IndexByte("KMGTPE", value[len(value)-1]) + 1
	if power > 0 {
		value = strings.TrimSpace(value[:len(value)-1])
	}
	n, err := strconv.ParseFloat(value, 64)
	bytes := math.Ldexp(n, power*10)
	return bytes, err == nil && bytes >= 0 && bytes < 1<<64
}

func (stats *queueMemory) add(host queueMemory) {
	stats.TotalHosts += host.TotalHosts
	stats.ReportedHosts += host.ReportedHosts
	stats.UsedBytes += host.UsedBytes
	stats.TotalBytes += host.TotalBytes
}

func summarizeQueueResources(nodes []nodeStatus) (map[string]queueResources, queueMemory) {
	resources := make(map[string]queueResources)
	var overall queueMemory
	type queueHost struct{ queue, host string }
	seen := make(map[queueHost]struct{})
	overallHosts := make(map[string]struct{})
	for _, node := range nodes {
		used, hasUsed := parseQhostMemory(node.MemoryUsed)
		total, hasTotal := parseQhostMemory(node.MemoryTotal)
		host := queueMemory{TotalHosts: 1}
		if hasUsed && hasTotal && total > 0 {
			host.ReportedHosts, host.UsedBytes, host.TotalBytes = 1, used, total
		}
		for _, queue := range node.Queues {
			name, _, _ := strings.Cut(queue.Name, "@")
			if name == "" {
				continue
			}
			key := queueHost{name, node.Name}
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			stats := resources[name]
			stats.memory.add(host)
			stats.cpu.TotalHosts++
			if node.CPUPercent != nil && node.Processors != nil && *node.Processors > 0 {
				stats.cpu.ReportedHosts++
				stats.cpu.TotalProcessors += *node.Processors
				stats.cpu.UsedProcessors += (*node.CPUPercent / 100) * float64(*node.Processors)
			}
			resources[name] = stats
			if _, exists := overallHosts[node.Name]; !exists {
				overallHosts[node.Name] = struct{}{}
				overall.add(host)
			}
		}
	}
	return resources, overall
}
