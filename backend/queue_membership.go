package main

import (
	"context"
	"errors"
	"slices"
	"strings"
)

func validHostEntry(entry string) bool {
	name := strings.TrimPrefix(entry, "@")
	return len(name) <= 255 && complexNamePattern.MatchString(name) && !strings.EqualFold(name, "NONE") && !strings.EqualFold(name, "global") && !strings.EqualFold(name, "template")
}

// Preserve the order of the configured entries for the diff. qconf accepts
// both whitespace and commas and can wrap lines between entries.
func hostEntries(raw string) ([]string, bool) {
	if raw == "NONE" {
		return nil, true
	}
	if len(raw) > 65536 {
		return nil, false
	}
	var entries []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		names := strings.Fields(part)
		if len(names) == 0 {
			return nil, false
		}
		for _, name := range names {
			if !validHostEntry(name) || seen[name] || len(entries) >= 4096 {
				return nil, false
			}
			entries = append(entries, name)
			seen[name] = true
		}
	}
	return entries, true
}

func (g *gridEngine) hostCatalog(ctx context.Context) ([]string, error) {
	var entries []string
	for _, option := range []string{"-sel", "-shgrpl"} {
		raw, err := g.queueCatalog(ctx, option)
		if err != nil {
			return nil, err
		}
		if option == "-sel" {
			// Some installations also report the special non-execution hosts.
			names := strings.Fields(raw)
			names = slices.DeleteFunc(names, func(name string) bool { return name == "global" || name == "template" })
			raw = strings.Join(names, " ")
		}
		if strings.TrimSpace(raw) == "" {
			continue
		}
		names, ok := hostEntries(strings.TrimSpace(raw))
		if !ok {
			return nil, errors.New("invalid execution host catalog")
		}
		for _, name := range names {
			if strings.HasPrefix(name, "@") != (option == "-shgrpl") {
				return nil, errors.New("unexpected host entry")
			}
			entries = append(entries, name)
		}
	}
	slices.Sort(entries)
	return entries, nil
}

func sameHostEntries(left, right string) bool {
	a, ok := hostEntries(left)
	b, valid := hostEntries(right)
	slices.Sort(a)
	slices.Sort(b)
	return ok && valid && slices.Equal(a, b)
}

var errHostConflict = errors.New("queue membership changed or unsafe")

// Resolve the changed entry and subtract all remaining entries. A host in
// overlapping groups keeps its instance when just one group is removed.
func (g *gridEngine) membershipDelta(ctx context.Context, catalog, retained []string, target string) ([]string, error) {
	var affected []string
	covered := map[string]bool{}
	groups := 0
	for _, entry := range append(retained, target) {
		if _, ok := slices.BinarySearch(catalog, entry); !ok {
			return nil, errHostConflict
		}
		names := []string{entry}
		if strings.HasPrefix(entry, "@") {
			groups++
			if groups > 64 {
				return nil, errHostConflict
			}
			raw, err := g.queueCatalog(ctx, "-shgrp_resolved", entry)
			if err != nil {
				return nil, err
			}
			var ok bool
			names, ok = hostEntries(strings.TrimSpace(raw))
			if !ok || len(names) == 0 {
				return nil, errHostConflict
			}
		}
		for _, host := range names {
			if _, ok := slices.BinarySearch(catalog, host); !ok || strings.HasPrefix(host, "@") {
				return nil, errHostConflict
			}
			if entry == target {
				if !covered[host] {
					affected = append(affected, host)
				}
			} else {
				covered[host] = true
			}
		}
	}
	slices.Sort(affected)
	return affected, nil
}

func (a *application) checkMembership(ctx context.Context, queue string, hosts []string, removing bool) error {
	if len(hosts) == 0 {
		return nil
	}
	wanted := map[string]bool{}
	for _, host := range hosts {
		wanted[host] = true
	}
	if a.shares != nil {
		drains, err := a.shares.drainingQueueHosts(ctx, wanted)
		if err != nil {
			return err
		}
		if len(drains) > 0 {
			return errHostConflict
		}
	}
	nodes, err := a.admin.engine.nodesWithJobs(ctx, "")
	if err != nil {
		return err
	}
	for _, node := range nodes {
		pending, needed := wanted[node.Name]
		if !needed {
			continue
		}
		if !pending {
			return errHostConflict
		}
		wanted[node.Name] = false
		found := false
		for _, q := range node.Queues {
			if q.Name != queue {
				continue
			}
			if !removing || found || q.HasJobs || q.State == nil || strings.ContainsAny(*q.State, "uoc") {
				return errHostConflict
			}
			if q.Used == nil || *q.Used != 0 || q.Reserved == nil || *q.Reserved != 0 {
				return errHostConflict
			}
			found = true
		}
		if found != removing {
			return errHostConflict
		}
	}
	for _, missing := range wanted {
		if missing {
			return errHostConflict
		}
	}
	return nil
}

func (a *application) membershipChange(ctx context.Context, edit *queueEdit, value string) error {
	op, target, _ := strings.Cut(value, "=")
	entries, ok := hostEntries(edit.Before)
	index := slices.Index(entries, target)
	removing := op == "remove"
	if !ok || removing != (index >= 0) {
		return errHostConflict
	}
	retained := entries
	if removing {
		retained = slices.Delete(entries, index, index+1)
	}
	edit.After = strings.Join(retained, " ")
	if !removing {
		edit.After = strings.TrimSpace(edit.After + " " + target)
	}
	if edit.After == "" {
		edit.After = "NONE"
	}
	if _, ok := hostEntries(edit.After); !ok {
		return errHostConflict
	}
	catalog, err := a.admin.engine.hostCatalog(ctx)
	if err != nil {
		return err
	}
	edit.AffectedHosts, err = a.admin.engine.membershipDelta(ctx, catalog, retained, target)
	if err != nil {
		return err
	}
	return a.checkMembership(ctx, edit.Queue, edit.AffectedHosts, removing)
}
