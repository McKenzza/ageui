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

type queueHostMembership struct {
	Hosts    []string `json:"hosts"`
	Complete bool     `json:"complete"`
	Stale    bool     `json:"stale,omitempty"`
}

func readGridEngineHostlists(dir, nameField string) (map[string][]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	lists := make(map[string][]string)
	for _, entry := range entries {
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		fields, err := readGridEngineFields(filepath.Join(dir, entry.Name()), nameField, "hostlist")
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
		lists[name] = strings.FieldsFunc(hostlist, func(r rune) bool { return unicode.IsSpace(r) || r == ',' })
	}
	return lists, nil
}

func readQueueHostMembership(root, cell string) (map[string]queueHostMembership, error) {
	spool, err := gridEngineSpool(root, cell)
	if err != nil {
		return nil, err
	}
	queues, err := readGridEngineHostlists(filepath.Join(spool, "cqueues"), "qname")
	if err != nil {
		return nil, err
	}
	groups, groupErr := readGridEngineHostlists(filepath.Join(spool, "hostgroups"), "group_name")
	if groupErr != nil && !errors.Is(groupErr, os.ErrNotExist) {
		slog.Warn("grid_engine_host_groups_unavailable", "error", groupErr)
	}
	allHosts := sync.OnceValues(func() ([]string, error) { return readGridEngineNodes(root, cell) })
	membership := make(map[string]queueHostMembership, len(queues))
	for name, hosts := range queues {
		membership[name] = resolveQueueHosts(hosts, groups, allHosts)
	}
	return membership, nil
}

func resolveQueueHosts(hostlist []string, groups map[string][]string, allHosts func() ([]string, error)) queueHostMembership {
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
					expand(members)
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
	mu         sync.RWMutex
	membership map[string]queueHostMembership
	stale      bool
}

func (cache *queueHostCache) refresh(ctx context.Context, root, cell string) {
	ticker := time.NewTicker(queueUsageInterval)
	defer ticker.Stop()
	for {
		membership, err := readQueueHostMembership(root, cell)
		cache.mu.Lock()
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
