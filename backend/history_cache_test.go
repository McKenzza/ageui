package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryCacheLimits(t *testing.T) {
	var c historyCache
	ctx := t.Context()
	get := func(i int, size int) {
		t.Helper()
		_, err := c.get(ctx, cacheKey("details", i), time.Minute, func(context.Context) (any, error) { return strings.Repeat("x", size), nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := range historyCacheEntries {
		get(i, 8)
	}
	get(0, 8)
	get(historyCacheEntries, 8)
	if len(c.entries) != historyCacheEntries || c.entries[cacheKey("details", 0)] == nil || c.entries[cacheKey("details", 1)] != nil {
		t.Fatal("LRU order lost")
	}
	get(-1, historyCacheItem+1)
	if c.entries[cacheKey("details", -1)] != nil {
		t.Fatal("oversized result retained")
	}
	for i := range 36 {
		get(-2-i, 1<<20)
	}
	if c.bytes > historyCacheBytes || c.bytes < 29<<20 || len(c.entries) > 32 {
		t.Fatalf("retained %d bytes in %d entries", c.bytes, len(c.entries))
	}
	key := cacheKey("options", "alice")
	_, err := c.get(ctx, key, time.Minute, func(context.Context) (any, error) { return nil, errors.New("temporary") })
	if err == nil || c.entries[key] != nil {
		t.Fatal("cached failed load")
	}
}

func TestHistoryCacheReplicas(t *testing.T) {
	ctx := t.Context()
	db := partitionTestDB(t)
	writer := &historyArchive{db: db, cluster: "cache", postgres: true}
	reader := &historyArchive{db: db, cluster: "cache", postgres: true}
	for _, a := range []*historyArchive{writer, reader} {
		if err := a.init(ctx); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "accounting")
	var contents string
	const jan = 1704067200
	const feb = 1706745600
	add := func(id int, owner string, end int) {
		t.Helper()
		contents += fmt.Sprintf("q:n:g:%s:task%d:%d:a:0:%d:%d:%d:0:0:10\n", owner, id, id, jan, jan+30, end)
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if err := writer.importAccounting(ctx, path); err != nil {
			t.Fatal(err)
		}
	}
	refresh := func() {
		t.Helper()
		for i := 0; i < 5; i++ {
			more, err := writer.refreshRollups(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !more {
				return
			}
		}
		t.Fatal("pending rollups")
	}
	f := historyFilters{from: jan, until: feb}
	report := func(owner string, want int64) {
		t.Helper()
		data, err := reader.cachedReport(ctx, owner, "month", f, false, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		var rows []monthlyUsage
		if err = json.Unmarshal(data, &rows); err != nil || len(rows) != 1 || rows[0].Jobs != want {
			t.Fatalf("%s wanted %d: %s %v", owner, want, data, err)
		}
	}
	add(1, "alice", jan+100)
	add(1, "bob", jan+200)
	refresh()
	report("alice", 1)
	initial := reader.cache.lru.Front()
	if initial.Value.(historyCacheKey).kind != "closed_month" {
		t.Fatal("expected closed month")
	}
	add(2, "alice", feb+600)
	refresh()
	report("alice", 1)
	if reader.cache.lru.Front() != initial {
		t.Fatal("later month invalidated January")
	}
	add(3, "alice", jan+300)
	report("alice", 2)
	refresh()
	report("alice", 2)
	report("bob", 1)
	add(1, "alice", feb+700)
	report("alice", 1)
	refresh()
	report("alice", 1)
	// February in Moscow includes the last three hours of January UTC.
	zone := time.FixedZone("MSK", 10800)
	local := historyFilters{from: feb - 10800, until: 1709251200 - 10800}
	february := func(want int64) {
		t.Helper()
		data, err := reader.cachedReport(ctx, "alice", "month", local, false, zone)
		var rows []monthlyUsage
		if err != nil || json.Unmarshal(data, &rows) != nil || len(rows) != 1 || rows[0].Jobs != want {
			t.Fatalf("MSK report: %s %v", data, err)
		}
	}
	february(2)
	add(4, "alice", feb-10)
	refresh()
	february(3)
	// Same job ID and submission time for two owners, and two response shapes.
	k := historyJobKey{1, jan}
	d, err := reader.details(ctx, "alice", k, "", true)
	if err != nil || len(d.Records) != 2 {
		t.Fatalf("alice details: %+v %v", d, err)
	}
	d.Records[0].Node = "mutated"
	d, err = reader.details(ctx, "alice", k, "", true)
	if err != nil || d.Records[0].Node != "n" {
		t.Fatal("shared mutable cached response")
	}
	d, err = reader.details(ctx, "bob", k, "", true)
	if err != nil || len(d.Records) != 1 || d.Records[0].Ended != jan+200 {
		t.Fatalf("bob details: %+v %v", d, err)
	}
	d, err = reader.details(ctx, "alice", k, "", false)
	if err != nil || len(d.Records) != 0 {
		t.Fatal("record mode leaked")
	}
}

// Decode both wire formats for archive assertions.
func (a *historyArchive) details(ctx context.Context, owner string, key historyJobKey, cursor string, records bool) (historyDetails, error) {
	data, err := a.cachedDetails(ctx, owner, key, cursor, records)
	var d historyDetails
	if err != nil {
		return d, err
	}
	if records {
		err = json.Unmarshal(data, &d)
	} else {
		err = json.Unmarshal(data, &d.Fields)
	}
	return d, err
}

func (c *historyCache) clearForBenchmark() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
	c.lru.Init()
	c.bytes = 0
}
