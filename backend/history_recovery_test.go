package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lib/pq"
)

func TestHistoryPoolRecovery(t *testing.T) {
	r := &standbyRecovery{wake: make(chan struct{}, 1)}
	var callers sync.WaitGroup
	for range 64 {
		callers.Go(r.pause)
	}
	callers.Wait()
	if !r.paused() || len(r.wake) != 1 {
		t.Fatal("concurrent failures must schedule one recovery loop")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.watch(ctx, time.Millisecond, func(context.Context) bool { return calls.Add(1) >= 2 })
	}()
	deadline := time.Now().Add(time.Second)
	for r.paused() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("recovery worker did not stop")
	}
	if r.paused() || calls.Load() != 2 {
		t.Fatalf("paused=%v probes=%d", r.paused(), calls.Load())
	}
	for _, err := range []error{driver.ErrBadConn, fmt.Errorf("read failed: %w", io.EOF), &pq.Error{Code: "08006"}, &pq.Error{Code: "57P01"}} {
		if !standbyDisconnected(err) {
			t.Errorf("missed connection loss %v", err)
		}
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, errStandbyLag, errStandbyBusy, &pq.Error{Code: "40001"}, &pq.Error{Code: "57014"}} {
		if standbyDisconnected(err) {
			t.Errorf("unexpected connection loss %v", err)
		}
	}
}

func checkStandbyRecovery(t *testing.T, ctx context.Context, a *historyArchive, m *backendMetrics) {
	t.Helper()
	// No overload, validation error or logical report limit should quarantine a healthy standby.
	held, err := a.pools.statsReplica.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	source := func(ctx context.Context, db historyReader) (bool, error) {
		var replica bool
		err := db.QueryRowContext(ctx, "SELECT pg_is_in_recovery()").Scan(&replica)
		return replica, err
	}
	replica, err := runHistoryStats(ctx, a, source)
	held.Close()
	if err != nil || replica || a.pools.statsReplica.recovery.paused() {
		t.Fatalf("busy pool: %v %v", replica, err)
	}
	attempts := 0
	_, err = runHistoryReport(ctx, a, func(context.Context, *sql.Tx) (int, error) {
		attempts++
		return 0, errAnalysisTooLarge
	})
	if !errors.Is(err, errAnalysisTooLarge) || attempts != 1 || a.pools.reportReplica.recovery.paused() {
		t.Fatal("report limit was retried")
	}
	// Reject a connection after the freshness check. Confirm the next request
	// bypasses the healthy physical server until the background check succeeds.
	attempts = 0
	replica, err = runHistoryStats(ctx, a, func(work context.Context, db historyReader) (bool, error) {
		attempts++
		if conn, ok := db.(*sql.Conn); ok {
			return false, conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		return source(work, db)
	})
	if err != nil || replica || attempts != 2 || !a.pools.statsReplica.recovery.paused() {
		t.Fatalf("lost connection: replica=%v attempts=%d err=%v", replica, attempts, err)
	}
	replica, err = runHistoryStats(ctx, a, source)
	if err != nil || replica || a.pools.pageReplica.recovery.paused() || a.pools.reportReplica.recovery.paused() {
		t.Fatal("unexpected paused pool routing")
	}
	requireMetrics(t, m, fmt.Sprintf("ageui_history_replica_paused{cluster=%q,pool=\"history_replica_stats\"} 1", a.cluster))
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	a.startStandbyRecovery(work, 10*time.Millisecond)
	for a.pools.statsReplica.recovery.paused() {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(time.Millisecond)
	}
	waitForStatsReplica(t, ctx, a)
	requireMetrics(t, m, fmt.Sprintf("ageui_history_replica_paused{cluster=%q,pool=\"history_replica_stats\"} 0", a.cluster))
}
