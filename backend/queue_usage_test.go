package main

import (
	"errors"
	"reflect"
	"testing"

	"ageui/internal/gridengine"
)

func TestParseQueueUsage(t *testing.T) {
	slots, err := gridengine.ParseQueueUsage(`CLUSTER QUEUE                   CQLOAD   USED    RES  AVAIL  TOTAL aoACDS cdsuE
--------------------------------------------------------------------------------
compute.q                         0.41     12      2     10     24      0     0
idle.q                             -NA-      0      0      0      0      0     0
`)
	if err != nil {
		t.Fatal(err)
	}
	cache := &queueUsageCache{slots: slots}
	got := cache.snapshot().rows([]string{"compute.q", "inactive.q"}, nil, nil, false)
	ten, two, zero := 10, 2, 0
	want := []queueUsageRow{
		{Name: "compute.q", Slots: &queueSlots{Used: 12, Total: 24, Available: &ten, Reserved: &two}},
		{Name: "idle.q", Slots: &queueSlots{Available: &zero, Reserved: &zero}},
		{Name: "inactive.q"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected queue usage: %+v", got)
	}
	cache.record(slots, nil)
	fresh := cache.snapshot().rows(nil, nil, nil, false)[0]
	cache.record(nil, errors.New("qstat unavailable"))
	stale := cache.snapshot().rows(nil, nil, nil, false)[0]
	if fresh.UpdatedAt == nil || fresh.Stale || !stale.Stale || stale.UpdatedAt != fresh.UpdatedAt || stale.Slots.Used != 12 {
		t.Fatal("queue snapshot was not preserved after a failed refresh")
	}
	if _, err := gridengine.ParseQueueUsage("CLUSTER QUEUE CQLOAD USED TOTAL\nq 0 broken 12"); err == nil {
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
	byQueue, count := summarizeQueueJobs(jobs)
	if count != 2 {
		t.Fatal(count)
	}
	other := "other.q"
	jobs["alice"] = append(jobs["alice"], job{ID: 1, Queue: &other, Status: "running", Slots: 1})
	if _, total := summarizeQueueJobs(jobs); total != 2 {
		t.Fatal("duplicate job across queues", total)
	}
	rows := cache.snapshot().rows([]string{queue, "idle.q"}, byQueue, nil, false)
	if len(rows) != 2 || rows[0].Jobs.Count != 2 || *rows[0].Jobs.AverageSlots != 3.5 ||
		rows[1].Jobs.Count != 0 || rows[1].Jobs.AverageSlots != nil {
		t.Fatalf("unexpected queue job stats: %+v", rows)
	}
}
