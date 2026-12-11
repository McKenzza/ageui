package main

import (
	"regexp"
	"slices"
	"strings"
)

type jobWaitingReason struct {
	Key         string            `json:"key"`
	Count       int               `json:"count,omitempty"`
	Environment string            `json:"environment,omitempty"`
	Values      map[string]string `json:"values,omitempty"`
}

type waitingRule struct {
	key     string
	pattern *regexp.Regexp
}

var jobWaitingRules = []waitingRule{
	{"jobWaitingHold", regexp.MustCompile(`(?i)^job is (?:in hold state|on hold)\b`)},
	{"jobWaitingDependency", regexp.MustCompile(`(?i)^(?:job is waiting for (?:its )?(?:dependenc|predecessor)|job dependenc)`)},
}

var queueWaitingRules = []waitingRule{
	{"jobWaitingSlots", regexp.MustCompile(`(?i)^(?:it is full|(?:host |queue )?slots are full|(?:not enough|insufficient) (?:free )?slots)\b`)},
	{"jobWaitingDisabled", regexp.MustCompile(`(?i)^(?:it is )?disabled\b`)},
	{"jobWaitingOverload", regexp.MustCompile(`(?i)^(?:it is )?overloaded\b`)},
	{"jobWaitingUnavailable", regexp.MustCompile(`(?i)^(?:it is )?(?:temporarily )?(?:not available|unavailable)\b`)},
	{"jobWaitingResources", regexp.MustCompile(`(?i)^(?:(?:the )?resource requirements (?:of the job )?cannot be fulfilled|(?:it )?does not (?:match|offer) the requested resources)\b`)},
}

var (
	busyQueues   = regexp.MustCompile(`(?i)^all queues dropped because of overload or full\b`)
	waitingQueue = regexp.MustCompile(`(?i)^queue(?: instance)? ["“]([^"”]+)["”] dropped because (.+)$`)
	waitingPE    = regexp.MustCompile(`(?i)^cannot run in (?:the )?PE ["“]([^"”]+)["”] because (?:the )?resource requirements`)
	waitingHost  = regexp.MustCompile(`(?im)^\s*(?:job \d+\s+)?\(-l\s+([^)]*)\)\s+cannot run at host ["“]([^"”]+)["”]\s+because\s+it offers only\s+(?:[a-z]+:)?([\w.-]+)=([^\s,;\\]+)`)
)

func matchWaitingRule(line string, rules []waitingRule) string {
	for _, rule := range rules {
		if rule.pattern.MatchString(line) {
			return rule.key
		}
	}
	return ""
}

func schedulingInfo(fields []jobDetailField) string {
	var lines []string
	for _, field := range fields {
		if field.Name == "scheduling info" {
			lines = append(lines, field.Value)
		}
	}
	return strings.Join(lines, "\n")
}

func summarizeJobWaiting(output string, held bool) []jobWaitingReason {
	lines := strings.Split(output, "\n")
	var reasons []jobWaitingReason
	for _, line := range lines {
		if key := matchWaitingRule(strings.TrimSpace(line), jobWaitingRules); key != "" {
			if !slices.ContainsFunc(reasons, func(reason jobWaitingReason) bool { return reason.Key == key }) {
				reasons = append(reasons, jobWaitingReason{Key: key})
			}
		}
	}
	if held && !slices.ContainsFunc(reasons, func(reason jobWaitingReason) bool { return reason.Key == "jobWaitingHold" }) {
		reasons = append([]jobWaitingReason{{Key: "jobWaitingHold"}}, reasons...)
	}

	type shortage struct {
		reason jobWaitingReason
		target bool
	}
	var shortages []shortage
	seen := make(map[[4]string]int)
	for _, match := range waitingHost.FindAllStringSubmatch(output, -1) {
		host, resource, available := match[2], match[3], match[4]
		var requested, hostname, hostAlias string
		for _, entry := range strings.Split(match[1], ",") {
			name, value, _ := strings.Cut(strings.TrimSpace(entry), "=")
			name, value = strings.TrimSpace(name), strings.TrimSpace(value)
			if name == resource {
				requested = value
			}
			switch name {
			case "hostname":
				hostname = value
			case "h":
				hostAlias = value
			}
		}
		if requested == "" {
			continue
		}
		if hostname == "" {
			hostname = hostAlias
		}
		target := strings.EqualFold(hostname, host)
		id := [4]string{host, resource, requested, available}
		if index, exists := seen[id]; exists {
			shortages[index].target = shortages[index].target || target
			continue
		}
		seen[id] = len(shortages)
		key := "jobWaitingHostResource"
		if resource == "m_mem_free" || resource == "mem_free" {
			key = "jobWaitingHostMemory"
		}
		shortages = append(shortages, shortage{jobWaitingReason{Key: key, Values: map[string]string{
			"host": host, "resource": resource, "requested": requested, "available": available,
		}}, target})
	}
	targetShortage := slices.ContainsFunc(shortages, func(item shortage) bool { return item.target })
	for _, target := range []bool{true, false} {
		for _, item := range shortages {
			if item.target == target {
				reasons = append(reasons, item.reason)
			}
		}
	}

	type rejection struct {
		key          string
		seen         map[string]bool
		instances    int
		environments []string
	}
	var rejected []rejection
	allBusy := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		allBusy = allBusy || busyQueues.MatchString(line)
		var key, name string
		if pe := waitingPE.FindStringSubmatch(line); pe != nil {
			key, name = "jobWaitingParallel", pe[1]
		} else if queue := waitingQueue.FindStringSubmatch(line); queue != nil {
			key, name = matchWaitingRule(queue[2], queueWaitingRules), queue[1]
		}
		if key == "" || (targetShortage && key == "jobWaitingSlots") {
			continue
		}
		index := slices.IndexFunc(rejected, func(item rejection) bool { return item.key == key })
		if index < 0 {
			index = len(rejected)
			rejected = append(rejected, rejection{key: key, seen: make(map[string]bool)})
		}
		item := &rejected[index]
		if item.seen[name] {
			continue
		}
		item.seen[name] = true
		if key == "jobWaitingParallel" {
			if len(item.environments) < 3 {
				item.environments = append(item.environments, name)
			}
		} else if strings.ContainsRune(name, '@') {
			item.instances++
		}
	}
	if allBusy && !targetShortage {
		reasons = append(reasons, jobWaitingReason{Key: "jobWaitingAllBusy"})
	}
	slices.SortStableFunc(rejected, func(a, b rejection) int { return len(b.seen) - len(a.seen) })
	for _, item := range rejected {
		reasons = append(reasons, jobWaitingReason{
			Key: item.key, Count: item.instances, Environment: strings.Join(item.environments, ", "),
		})
	}
	return reasons[:min(3, len(reasons))]
}
