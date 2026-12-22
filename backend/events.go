package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const eventFeedLimit = 500

type clusterEvent struct {
	Context *eventContext `json:"context,omitempty"`
	At      time.Time     `json:"at"`
	Object  string        `json:"object"`
	Kind    string        `json:"kind"`
	Source  string        `json:"source"`
	Before  string        `json:"before,omitempty"`
	After   string        `json:"after,omitempty"`
}

type observedNode struct {
	status            nodeStatus
	misses            int
	unreachableSince  time.Time
	reachabilityKnown bool
}

type eventFeed struct {
	notify      func(context.Context, time.Time, []nodeStatus, []clusterEvent) error
	jobs        *jobCache
	monitor     *backendMetrics
	mu          sync.Mutex
	nodes       map[string]observedNode
	failures    map[string]time.Time
	recent      []clusterEvent
	db          *sql.DB
	cluster     string
	schemaReady bool
}

func (f *eventFeed) observe(ctx context.Context, at time.Time, source string, nodes []nodeStatus, pollErr error) {
	f.mu.Lock()
	var events []clusterEvent
	add := func(kind, object, before, after string) {
		events = append(events, clusterEvent{At: at, Object: object, Kind: kind, Source: source, Before: before, After: after})
	}
	failureKind, recoveryKind := "poll_failed", "poll_recovered"
	if source == "accounting" {
		failureKind, recoveryKind = "history_import_failed", "history_import_recovered"
	}
	failedAt := f.failures[source]
	if pollErr != nil {
		if failedAt.IsZero() {
			if f.failures == nil {
				f.failures = make(map[string]time.Time)
			}
			f.failures[source] = at
			add(failureKind, source, "", "")
		}
	} else {
		if !failedAt.IsZero() {
			delete(f.failures, source)
			add(recoveryKind, source, "", strconv.FormatInt(int64(at.Sub(failedAt)/time.Second), 10))
		}
		if source == "qhost" {
			previous := f.nodes
			f.compareNodes(at, nodes, add)
			attachQueueTotals(events, previous, f.nodes)
			f.attachContext(events, nodes, at)
		}
	}
	f.appendEvents(ctx, events)
	f.mu.Unlock()
	// Match only the new snapshot, never the retry buffer or historical feed.
	if source == "qhost" && pollErr == nil && f.notify != nil {
		if err := f.notify(ctx, at, nodes, events); err != nil && ctx.Err() == nil {
			if f.monitor != nil {
				f.monitor.notices.fail("favorites")
			}
			slog.WarnContext(ctx, "favorite_notifications_failed", "error_type", fmt.Sprintf("%T", err))
		}
	}
}

// Caller holds f.mu.
func (f *eventFeed) appendEvents(ctx context.Context, events []clusterEvent) {
	f.recent = append(f.recent, events...)
	// Persist the complete snapshot. Only the in-memory fallback is capped.
	if len(f.recent) > eventFeedLimit {
		defer func() {
			if len(f.recent) > eventFeedLimit {
				f.recent = slices.Clone(f.recent[len(f.recent)-eventFeedLimit:])
			}
		}()
	}
	if len(f.recent) == 0 || f.db == nil {
		return
	}
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := f.save(dbCtx, f.recent); err != nil {
		slog.WarnContext(ctx, "cluster_events_storage_failed", "error_type", fmt.Sprintf("%T", err))
		return
	}
	f.recent = nil
}

func (f *eventFeed) compareNodes(at time.Time, nodes []nodeStatus, add func(string, string, string, string)) {
	initial := f.nodes == nil
	next := make(map[string]observedNode, len(nodes))
	for _, node := range nodes {
		previous, found := f.nodes[node.Name]
		current := observedNode{status: node}
		if previous.misses < 2 {
			current.unreachableSince = previous.unreachableSince
			current.reachabilityKnown = previous.reachabilityKnown
		}
		if unreachable, known := nodeReachability(node.Queues); known {
			if unreachable && current.unreachableSince.IsZero() {
				current.unreachableSince = at
				if current.reachabilityKnown {
					add("node_unreachable", node.Name, "", "")
				}
			} else if !unreachable && !current.unreachableSince.IsZero() {
				add("node_reachable", node.Name, "", strconv.FormatInt(int64(at.Sub(current.unreachableSince)/time.Second), 10))
				current.unreachableSince = time.Time{}
			}
			current.reachabilityKnown = true
		}
		next[node.Name] = current
		switch {
		case !found:
			if !initial {
				add("node_added", node.Name, "", "")
			}
		case previous.misses == 2:
			add("node_returned", node.Name, "", "")
		default:
			compareNodeQueues(previous.status, node, add)
		}
	}
	for name, previous := range f.nodes {
		if _, found := next[name]; found {
			continue
		}
		if previous.misses < 2 {
			previous.misses++
			if previous.misses == 2 {
				add("node_missing", name, "", "")
				previous.status = nodeStatus{}
			}
		}
		next[name] = previous
	}
	f.nodes = next
}

func configuredSlots(queues []nodeQueue) (int, bool) {
	total := 0
	for _, queue := range queues {
		if queue.Total == nil {
			return 0, false
		}
		total += *queue.Total
	}
	return total, len(queues) != 0
}

// A node is unreachable when every reported queue instance has the unknown
// state. Missing states cannot establish unreachability.
func nodeReachability(queues []nodeQueue) (unreachable, known bool) {
	complete := len(queues) > 0
	for _, queue := range queues {
		if queue.State == nil {
			complete = false
		} else if !strings.ContainsRune(*queue.State, 'u') {
			return false, true
		}
	}
	return complete, complete
}

func queueInstanceName(queue, node string) string {
	if strings.Contains(queue, "@") {
		return queue
	}
	return queue + "@" + node
}

func compareNodeQueues(previous, current nodeStatus, add func(string, string, string, string)) {
	before, beforeOK := configuredSlots(previous.Queues)
	after, afterOK := configuredSlots(current.Queues)
	if beforeOK && afterOK && before != after {
		add("slots_changed", current.Name, strconv.Itoa(before), strconv.Itoa(after))
	}
	previousQueues := make(map[string]nodeQueue, len(previous.Queues))
	for _, queue := range previous.Queues {
		previousQueues[queueInstanceName(queue.Name, current.Name)] = queue
	}
	for _, queue := range current.Queues {
		name := queueInstanceName(queue.Name, current.Name)
		prior, found := previousQueues[name]
		if !found {
			value := ""
			if queue.Total != nil {
				value = strconv.Itoa(*queue.Total)
			}
			add("queue_added", name, "", value)
			continue
		}
		delete(previousQueues, name)
		if prior.State != nil && queue.State != nil && *prior.State != *queue.State {
			add("queue_changed", name, *prior.State, *queue.State)
		}
		if prior.Total != nil && queue.Total != nil && *prior.Total != *queue.Total {
			add("queue_slots_changed", name, strconv.Itoa(*prior.Total), strconv.Itoa(*queue.Total))
		}
	}
	for name, queue := range previousQueues {
		value := ""
		if queue.Total != nil {
			value = strconv.Itoa(*queue.Total)
		}
		add("queue_removed", name, value, "")
	}
}

func (f *eventFeed) ensureSchema(ctx context.Context) error {
	if f.schemaReady {
		return nil
	}
	_, err := f.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ageui_cluster_events (
		cluster_id TEXT NOT NULL, observed_at BIGINT NOT NULL, object_name TEXT NOT NULL,
		kind TEXT NOT NULL, source TEXT NOT NULL, previous_value TEXT NOT NULL, current_value TEXT NOT NULL
	)`)
	if err != nil {
		return err
	}
	_, err = f.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS ageui_cluster_events_time
		ON ageui_cluster_events (cluster_id, observed_at)`)
	if err != nil {
		return err
	}
	_, err = f.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ageui_event_context (
 cluster_id TEXT NOT NULL, observed_at BIGINT NOT NULL, object_name TEXT NOT NULL,
 kind TEXT NOT NULL, snapshot TEXT NOT NULL,
 PRIMARY KEY (cluster_id, observed_at, object_name, kind))`)
	f.schemaReady = err == nil
	return err
}

func (f *eventFeed) save(ctx context.Context, events []clusterEvent) (opErr error) {
	if f.monitor != nil {
		defer f.monitor.observeDB("events_write", time.Now(), &opErr)
	}
	if err := f.ensureSchema(ctx); err != nil {
		return err
	}
	tx, err := workerTx(ctx, f.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, event := range events {
		_, err := tx.ExecContext(ctx, `INSERT INTO ageui_cluster_events
			(cluster_id, observed_at, object_name, kind, source, previous_value, current_value)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, f.cluster, event.At.UnixNano(), event.Object,
			event.Kind, event.Source, event.Before, event.After)
		if err != nil {
			return err
		}
		if event.Context != nil {
			payload, err := json.Marshal(event.Context)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO ageui_event_context
 (cluster_id, observed_at, object_name, kind, snapshot) VALUES ($1,$2,$3,$4,$5)
 ON CONFLICT DO NOTHING`, f.cluster, event.At.UnixNano(), event.Object, event.Kind, string(payload))
			if err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

type eventWindow struct {
	node, instance string
	from, to       int64 // Unix seconds, half-open
}

type eventCursor struct {
	At           int64
	Object, Kind string
}

func eventOrder(a, b clusterEvent) int {
	return cmp.Or(b.At.Compare(a.At), strings.Compare(a.Object, b.Object), strings.Compare(a.Kind, b.Kind))
}

func (f *eventFeed) list(ctx context.Context) ([]clusterEvent, error) {
	return f.listWindow(ctx, nil)
}

func (f *eventFeed) listWindow(ctx context.Context, window *eventWindow) ([]clusterEvent, error) {
	return f.readEvents(ctx, window, nil, eventFeedLimit)
}

func (f *eventFeed) readEvents(ctx context.Context, window *eventWindow, before *eventCursor, limit int) (entries []clusterEvent, opErr error) {
	if f.monitor != nil {
		defer f.monitor.observeDB("events_read", time.Now(), &opErr)
	}
	f.mu.Lock()
	if f.db != nil {
		if err := f.ensureSchema(ctx); err != nil {
			f.mu.Unlock()
			return nil, err
		}
	}
	events := make([]clusterEvent, 0)
	for _, event := range f.recent {
		if before != nil && eventOrder(event, clusterEvent{At: time.Unix(0, before.At), Object: before.Object, Kind: before.Kind}) <= 0 {
			continue
		}
		if window == nil || ((window.node == "" || event.Object == window.node || event.Object == window.instance) && event.At.Unix() >= window.from && event.At.Unix() < window.to) {
			events = append(events, event)
		}
	}
	// Snapshot pending rows under the lock. Avoid blocking collectors on
	// range queries, except when pending writes must be kept consistent.
	if f.db == nil {
		f.mu.Unlock()
		slices.SortStableFunc(events, eventOrder)
		return events[:min(len(events), limit)], nil
	}
	pending := len(f.recent) > 0
	if pending {
		defer f.mu.Unlock()
	} else {
		f.mu.Unlock()
	}
	query := `SELECT observed_at, object_name, kind, source, previous_value, current_value, snapshot
 FROM ageui_cluster_events LEFT JOIN ageui_event_context USING (cluster_id, observed_at, object_name, kind)
 WHERE cluster_id = $1`
	args := []any{f.cluster}
	if window != nil {
		query += ` AND observed_at >= $2 AND observed_at < $3`
		args = append(args, window.from*1e9, window.to*1e9)
		if window.node != "" {
			query += " AND object_name IN ($4,$5)"
			args = append(args, window.node, window.instance)
		} else if before != nil {
			query += ` AND observed_at <= $4 AND (observed_at < $4 OR (object_name,kind)>($5,$6))`
			args = append(args, before.At, before.Object, before.Kind)
		}
	}
	query += ` ORDER BY observed_at DESC, object_name, kind LIMIT ` + strconv.Itoa(limit)
	rows, err := f.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var event clusterEvent
		var ns int64
		var snapshot sql.NullString
		if err := rows.Scan(&ns, &event.Object, &event.Kind, &event.Source, &event.Before, &event.After, &snapshot); err != nil {
			return nil, err
		}
		if snapshot.Valid {
			if err := json.Unmarshal([]byte(snapshot.String), &event.Context); err != nil {
				return nil, err
			}
		}
		event.At = time.Unix(0, ns).UTC()
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(events) > 0 && pending {
		slices.SortStableFunc(events, eventOrder)
	}
	return events[:min(len(events), limit)], nil
}

func (a *application) serveEvents(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var window *eventWindow
	q := r.URL.Query()
	search := q.Get("view") == "search"
	if search || q.Has("node") || q.Has("queue") || q.Has("from") || q.Has("to") {
		from, e1 := strconv.ParseInt(q.Get("from"), 10, 64)
		to, e2 := strconv.ParseInt(q.Get("to"), 10, 64)
		node, queue := q.Get("node"), q.Get("queue")
		if e1 != nil || e2 != nil || from < 0 || to <= from || to > 9223372036 || (search && (node != "" || queue != "")) || (!search && node == "") || len(node) > 255 || len(queue) > 255 || strings.ContainsAny(node+queue, "@") {
			writeError(w, http.StatusBadRequest, "invalid_event_window", "Укажите узел и корректный период событий.")
			return
		}
		window = &eventWindow{node, queueInstanceName(queue, node), from, to}
	}
	var before *eventCursor
	limit := eventFeedLimit
	if search {
		limit++
		if raw := q.Get("cursor"); raw != "" {
			data, err := base64.RawURLEncoding.DecodeString(raw)
			before = &eventCursor{}
			if err != nil || len(raw) > 4096 || json.Unmarshal(data, before) != nil || before.At < window.from*1e9 || before.At >= window.to*1e9 || before.Object == "" || before.Kind == "" {
				writeError(w, 400, "invalid_event_cursor", "Недопустимый курсор событий.")
				return
			}
		}
	}
	events, err := a.events.readEvents(ctx, window, before, limit)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "events_unavailable", "Лента событий недоступна.")
		return
	}
	if search {
		result := struct {
			Events     []clusterEvent `json:"events"`
			Next       string         `json:"next_cursor,omitempty"`
			MemoryOnly bool           `json:"memory_only"`
		}{Events: events, MemoryOnly: a.events.db == nil}
		if len(events) > eventFeedLimit {
			result.Events = events[:eventFeedLimit]
			last := result.Events[eventFeedLimit-1]
			data, _ := json.Marshal(eventCursor{last.At.UnixNano(), last.Object, last.Kind})
			result.Next = base64.RawURLEncoding.EncodeToString(data)
		}
		writeJSON(w, 200, result)
		return
	}
	writeJSON(w, http.StatusOK, events)
}
