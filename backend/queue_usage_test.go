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
	got := cache.rows([]string{"compute.q", "inactive.q"})
	want := []queueUsageRow{
		{Name: "compute.q", Slots: &queueSlots{Used: 12, Total: 24}},
		{Name: "idle.q", Slots: &queueSlots{}},
		{Name: "inactive.q"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected queue usage: %+v", got)
	}
	if _, err := parseQueueUsage("CLUSTER QUEUE CQLOAD USED TOTAL\nq 0 broken 12"); err == nil {
		t.Fatal("invalid slot counts were accepted")
	}
}
