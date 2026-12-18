package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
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
	window := eventWindow{"node1", "batch@node1", at.Unix() - 5, at.Unix() - 4}
	for _, source := range []*eventFeed{&reader, {recent: events}} {
		selected, err := source.listWindow(ctx, &window)
		if err != nil || len(selected) != 3 {
			t.Fatalf("filtered events = %v, %v", selected, err)
		}
	}
	window.instance = "other@node1"
	selected, err := reader.listWindow(ctx, &window)
	if err != nil || len(selected) != 1 || selected[0].Kind != "slots_changed" {
		t.Fatalf("queue filter = %v, %v", selected, err)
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

func TestReportEventWindow(t *testing.T) {
	app := &application{}
	app.events.recent = []clusterEvent{
		{At: time.Unix(99, 999999999), Object: "host", Kind: "node_added"},
		{At: time.Unix(100, 0), Object: "host", Kind: "node_missing"},
		{At: time.Unix(100, 1), Object: "q@other", Kind: "queue_removed"},
		{At: time.Unix(100, 999999999), Object: "q@host", Kind: "queue_added"},
		{At: time.Unix(101, 0), Object: "host", Kind: "node_returned"},
	}
	for _, query := range []string{"node=host&queue=q&from=100&to=101", "node=host&from=101&to=100", "node=host&from=100&to=9223372037", "from=100&to=101"} {
		w := httptest.NewRecorder()
		app.serveEvents(w, httptest.NewRequest("GET", "/api/events?"+query, nil))
		if query == "node=host&queue=q&from=100&to=101" {
			var got []clusterEvent
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 2 || got[0].Kind != "queue_added" || got[1].Kind != "node_missing" {
				t.Fatalf("invalid events: %s", w.Body)
			}
		} else if w.Code != 400 {
			t.Fatalf("accepted %s", query)
		}
	}
}
