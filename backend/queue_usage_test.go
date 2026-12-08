package main

import (
	"reflect"
	"testing"
)

func TestParseQueueUsage(t *testing.T) {
	slots, err := parseQueueUsage(`CLUSTER QUEUE                   CQLOAD   USED    RES  AVAIL  TOTAL aoACDS cdsuE
--------------------------------------------------------------------------------
compute.q                         0.41     12      2     10     24      0     0
idle.q                             -NA-      0      0      0      0      0     0
`)
	if err != nil {
		t.Fatal(err)
	}
	cache := &queueUsageCache{slots: slots}
	got := cache.rows([]string{"compute.q", "inactive.q"}, nil, nil, false)
	ten, zero := 10, 0
	want := []queueUsageRow{
		{Name: "compute.q", Slots: &queueSlots{Used: 12, Total: 24, Available: &ten}},
		{Name: "idle.q", Slots: &queueSlots{Available: &zero}},
		{Name: "inactive.q"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected queue usage: %+v", got)
	}
	if _, err := parseQueueUsage("CLUSTER QUEUE CQLOAD USED TOTAL\nq 0 broken 12"); err == nil {
		t.Fatal("invalid slot counts were accepted")
	}
}

func TestSummarizeQueueJobs(t *testing.T) {
	queue := "compute.q"
	jobs := map[string][]job{
		"alice": {
			{ID: 1, Queue: &queue, Status: "running", Slots: 2},
			{ID: 1, Queue: &queue, Status: "running", Slots: 4},
			{ID: 3, Queue: &queue, Status: "pending", Slots: 32},
		},
		"bob": {{ID: 2, Queue: &queue, Status: "suspended", Slots: 1}},
	}
	cache := &queueUsageCache{}
	rows := cache.rows([]string{queue, "idle.q"}, summarizeQueueJobs(jobs), nil, false)
	if len(rows) != 2 || rows[0].Jobs.Count != 2 || *rows[0].Jobs.AverageSlots != 3.5 ||
		rows[1].Jobs.Count != 0 || rows[1].Jobs.AverageSlots != nil {
		t.Fatalf("unexpected queue job stats: %+v", rows)
	}
}
