package main

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestEventFeedObservesAndStoresChanges(t *testing.T) {
	cfg := metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(t.TempDir(), "events.sqlite")}
	db, err := openDatabase(cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	feed := eventFeed{db: db, cluster: "test"}
	ctx := context.Background()
	at := time.Now().UTC()
	poll := func(nodes []nodeStatus, err error) {
		at = at.Add(time.Second)
		feed.observe(ctx, at, "qhost", nodes, err)
	}
	node := func(slots int, state string) []nodeStatus {
		return []nodeStatus{{Name: "node1", Queues: []nodeQueue{{Name: "batch", Total: &slots, State: &state}}}}
	}
	poll(node(32, ""), nil)
	poll(node(32, ""), nil)
	poll(node(48, "d"), nil)
	poll(nil, nil)
	poll(nil, errors.New("qhost failed"))
	poll(nil, errors.New("qhost still failing"))
	poll(nil, nil)
	poll(node(48, "d"), nil)

	reader := eventFeed{db: db, cluster: "test"}
	events, err := reader.list(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, event := range events {
		kinds = append(kinds, event.Kind)
		if event.Kind == "slots_changed" && (event.Before != "32" || event.After != "48") {
			t.Fatalf("wrong slot change: %+v", event)
		}
	}
	want := []string{"node_returned", "node_missing", "poll_recovered", "poll_failed", "queue_changed", "queue_slots_changed", "slots_changed"}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("events in reverse chronological order = %v, want %v", kinds, want)
	}
}

func TestEventFeedTracksQueueMembershipReachabilityAndImport(t *testing.T) {
	var feed eventFeed
	ctx := context.Background()
	start := time.Now().UTC()
	node := func(queueName string, state *string) []nodeStatus {
		slots := 32
		return []nodeStatus{{Name: "node1", Queues: []nodeQueue{{Name: queueName, Total: &slots, State: state}}}}
	}
	up, down := "", "u"
	feed.observe(ctx, start, "qhost", node("batch", &up), nil)
	feed.observe(ctx, start.Add(time.Minute), "qhost", node("gpu@node1", &down), nil)
	feed.observe(ctx, start.Add(2*time.Minute), "qhost", node("gpu", nil), nil)
	feed.observe(ctx, start.Add(3*time.Minute), "qhost", node("gpu", &up), nil)
	feed.observe(ctx, start, "accounting", nil, errors.New("import failed"))
	feed.observe(ctx, start.Add(time.Minute), "accounting", nil, errors.New("import still failing"))
	feed.observe(ctx, start.Add(4*time.Minute), "accounting", nil, nil)

	events, err := feed.list(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]clusterEvent)
	for _, event := range events {
		if _, exists := got[event.Kind]; exists {
			t.Fatalf("duplicate event type %s", event.Kind)
		}
		got[event.Kind] = event
	}
	if len(got) != 6 ||
		got["queue_added"].Object != "gpu@node1" || got["queue_added"].After != "32" ||
		got["queue_removed"].Object != "batch@node1" || got["queue_removed"].Before != "32" ||
		got["node_unreachable"].Object != "node1" || got["node_reachable"].After != "120" ||
		got["history_import_failed"].Object != "accounting" || got["history_import_recovered"].After != "240" {
		t.Fatalf("unexpected events: %+v", events)
	}
}
