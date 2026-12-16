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
	want := []string{"node_returned", "node_missing", "poll_recovered", "poll_failed", "queue_changed", "slots_changed"}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("events in reverse chronological order = %v, want %v", kinds, want)
	}
}
