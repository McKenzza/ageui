package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
		if event.Kind == "queue_slots_changed" && (event.Context == nil || *event.Context.QueueBefore != 32 || *event.Context.QueueAfter != 48) {
			t.Fatalf("missing persisted queue totals: %+v", event.Context)
		}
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

func TestEventLoadSnapshot(t *testing.T) {
	ctx := context.Background()
	db, err := openDatabase(metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(t.TempDir(), "events.sqlite")}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	at := time.Now().UTC()
	host, other := "node1.example.org", "node2"
	jobs := &jobCache{updatedAt: at.Add(-10 * time.Second), byOwner: map[string][]job{
		"alice": {{ID: 1, Node: &host, Status: "running"}, {ID: 1, Node: &host, Status: "running"}, {ID: 3, Node: &other, Status: "running"}},
		"bob":   {{ID: 2, Node: &host, Status: "suspended"}, {ID: 4, Node: &host, Status: "pending"}},
	}}
	feed := eventFeed{jobs: jobs, db: db, cluster: "test"}
	poll := func(state string) {
		total, used := 16, 8
		cpu := 95.0
		feed.observe(ctx, at, "qhost", []nodeStatus{{Name: host, Load: "19.2", MemoryUsed: "8G", MemoryTotal: "16G", CPUPercent: &cpu,
			Queues: []nodeQueue{{Name: "batch", State: &state, Total: &total, Used: &used}}}}, nil)
	}
	poll("")
	poll("a")
	jobs.stale = true
	at = at.Add(time.Minute)
	poll("au")
	reader := eventFeed{db: db, cluster: "test"}
	events, err := reader.list(ctx)
	if err != nil || len(events) != 3 {
		t.Fatalf("events=%v err=%v", events, err)
	}
	for _, e := range events {
		if e.Context == nil || *e.Context.RAM != 50 || *e.Context.CPU != 95 || *e.Context.Load != 19.2 || *e.Context.Used != 8 || *e.Context.Total != 16 {
			t.Fatalf("missing load context %+v", e.Context)
		}
		if e.After == "a" {
			if e.Context.Jobs == nil || *e.Context.Jobs != 2 || e.Context.JobsAt != jobs.updatedAt.Unix() {
				t.Fatalf("wrong jobs: %+v", e.Context)
			}
		} else if e.Context.Jobs != nil {
			t.Fatal("stale job count reported")
		}
	}
	if eventHost(clusterEvent{Kind: "queue_changed", Object: "batch@node1", Before: "a", After: "ad"}) != "" {
		t.Fatal("unrelated change triggered alarm")
	}
}

func TestQueueSlotTotals(t *testing.T) {
	var feed eventFeed
	nodes := func(a, b int) []nodeStatus {
		fixed := 32
		return []nodeStatus{
			{Name: "a", Queues: []nodeQueue{{Name: "batch@a", Total: &a}, {Name: "other", Total: &fixed}}},
			{Name: "b", Queues: []nodeQueue{{Name: "batch", Total: &b}}},
			{Name: "c", Queues: []nodeQueue{{Name: "batch", Total: &fixed}}},
		}
	}
	at := time.Now()
	feed.observe(context.Background(), at, "qhost", nodes(8, 16), nil)
	feed.observe(context.Background(), at.Add(time.Minute), "qhost", nodes(12, 24), nil)
	count := 0
	for _, e := range feed.recent {
		if e.Kind != "queue_slots_changed" {
			continue
		}
		count++
		if e.Context == nil || *e.Context.QueueBefore != 56 || *e.Context.QueueAfter != 68 {
			t.Fatalf("unexpected totals: %+v", e.Context)
		}
	}
	if count != 2 {
		t.Fatalf("got %d instance changes", count)
	}
	incomplete := nodes(12, 24)
	incomplete[2].Queues[0].Total = nil
	feed.observe(context.Background(), at.Add(2*time.Minute), "qhost", incomplete, nil)
	if queueSlotTotals(feed.nodes)["batch"] != nil {
		t.Fatal("reported incomplete total")
	}
}

func TestEventSearchWindow(t *testing.T) {
	app := &application{}
	type page struct {
		Events []clusterEvent
		Next   string `json:"next_cursor"`
		Memory bool   `json:"memory_only"`
	}
	read := func(query string, status int) page {
		t.Helper()
		w := httptest.NewRecorder()
		app.serveEvents(w, httptest.NewRequest("GET", "/api/events?view=search&"+query, nil))
		if w.Code != status {
			t.Fatalf("status %d for %s", w.Code, query)
		}
		var result page
		if status == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	const window = "from=100&to=101"
	if !read(window, 200).Memory {
		t.Fatal("missing memory flag")
	}
	read("from=101&to=100", 400)
	read(window+"&cursor=invalid", 400)
	db, err := openDatabase(metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(t.TempDir(), "events.sqlite")}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app.events.db = db
	app.events.cluster = "one"
	rows := []clusterEvent{{At: time.Unix(101, 0), Kind: "node_added", Object: "outside"}}
	for i := range eventFeedLimit + 3 {
		rows = append(rows, clusterEvent{At: time.Unix(100, 77), Kind: "node_added", Object: fmt.Sprintf("node-%04d", i)})
	}
	if err := app.events.save(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	first := read(window, 200)
	if first.Memory || len(first.Events) != eventFeedLimit || first.Next == "" {
		t.Fatal("invalid first page")
	}
	second := read(window+"&cursor="+first.Next, 200)
	if len(second.Events) != 3 || second.Next != "" {
		t.Fatal("invalid last page")
	}
	for i, e := range append(first.Events, second.Events...) {
		if e.Object != fmt.Sprintf("node-%04d", i) {
			t.Fatalf("unexpected object at %d: %s", i, e.Object)
		}
	}
}
