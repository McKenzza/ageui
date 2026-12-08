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

func summarizeQueueMemory(nodes []nodeStatus) map[string]queueMemory {
	memory := make(map[string]queueMemory)
	type queueHost struct{ queue, host string }
	seen := make(map[queueHost]struct{})
	for _, node := range nodes {
		used, hasUsed := parseQhostMemory(node.MemoryUsed)
		total, hasTotal := parseQhostMemory(node.MemoryTotal)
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
			stats := memory[name]
			stats.TotalHosts++
			if hasUsed && hasTotal && total > 0 {
				stats.UsedBytes += used
				stats.TotalBytes += total
				stats.ReportedHosts++
			}
			memory[name] = stats
		}
	}
	return memory
}
