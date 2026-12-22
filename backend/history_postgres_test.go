package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryPostgresMigration(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HISTORY_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set AGEUI_TEST_HISTORY_POSTGRES_DSN to run PostgreSQL migration test")
	}
	ctx := context.Background()
	cfg := metricsConfig{driver: "postgres", postgresDSN: dsn, clusterID: fmt.Sprintf("migration-%d", time.Now().UnixNano())}
	source := filepath.Join(t.TempDir(), "accounting")
	cols := make([]string, 55)
	copy(cols, strings.Split("all.q:node:g:alice:bash:912:sge:0:100:101:120:0:0:19", ":"))
	cols[39] = "-binding explicit\xff3,31"
	line := strings.Join(cols, ":") + "\n"
	original := line + strings.Replace(line, "alice", "carol", 1)
	if err := os.WriteFile(source, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	open := func() *historyArchive {
		a, err := openHistoryArchive(ctx, cfg, "")
		if err != nil || a == nil {
			t.Fatalf("open without directory: %v", err)
		}
		t.Cleanup(func() { a.db.Close() })
		return a
	}
	a := open()
	if err := a.importAccounting(ctx, source); err != nil {
		t.Fatal(err)
	}
	cp, err := a.loadCheckpoint(ctx, source, postgresArchiveID)
	if err != nil {
		t.Fatal(err)
	}
	// A duplicate source offset must roll back both COPY and the checkpoint.
	duplicate := archivedExecution{position: 0, owner: "alice", raw: []byte(line), length: int64(len(line) - 1)}
	if err := a.saveBatch(ctx, cp, cp.offset+1, "invalid", true, []archivedExecution{duplicate}); err == nil {
		t.Fatal("duplicate execution accepted")
	}
	if current, err := a.loadCheckpoint(ctx, source, postgresArchiveID); err != nil || current != cp {
		t.Fatalf("checkpoint advanced after failed COPY: %+v %v", current, err)
	}
	originalLines, err := collectArchiveRecords(ctx, a, "alice", historyJobKey{912, 100}, "", false)
	if err != nil || len(originalLines) != 1 || originalLines[0]+"\n" != line {
		t.Fatalf("unexpected COPY records: %q, %v", originalLines, err)
	}
	exec := func(query string) {
		if _, err := a.db.ExecContext(ctx, query, a.cluster); err != nil {
			t.Fatal(err)
		}
	}
	// Simulate a partially converted legacy index with one missing raw row.
	exec(`UPDATE ageui_history_checkpoint SET archive_id='0123456789abcdef0123456789abcdef' WHERE cluster=$1`)
	exec(`UPDATE ageui_history_execution SET block_path='old.gz',raw_record=NULL,record_offset=98,owner_name='wrong' WHERE cluster=$1 AND position=0`)
	if err := a.importAccounting(ctx, source); err == nil {
		t.Fatal("mismatched source accepted")
	}
	exec(`UPDATE ageui_history_execution SET owner_name='alice' WHERE cluster=$1 AND position=0`)
	a.db.Close()
	a = open()
	if err := a.importAccounting(ctx, source); err != nil {
		t.Fatal(err)
	}
	if err := a.importAccounting(ctx, source); err != nil {
		t.Fatal(err)
	}
	var count, total int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ageui_history_execution WHERE cluster=$1 AND raw_record IS NOT NULL AND block_path='' AND record_offset=0`, a.cluster).Scan(&count); err != nil || count != 2 {
		t.Fatalf("raw records: %d %v", count, err)
	}
	if err := a.db.QueryRowContext(ctx, `SELECT SUM(executions) FROM ageui_history_daily WHERE cluster=$1`, a.cluster).Scan(&total); err != nil || total != 2 {
		t.Fatalf("daily totals: %d %v", total, err)
	}
	if data, err := os.ReadFile(source); err != nil || string(data) != original {
		t.Fatal("accounting modified")
	}
	if err := os.Rename(source, source+".offline"); err != nil {
		t.Fatal(err)
	}
	lines, err := collectArchiveRecords(ctx, a, "alice", historyJobKey{912, 100}, "", true)
	if err != nil || len(lines) != 1 || lines[0]+"\n" != line {
		t.Fatalf("unexpected migrated records: %q, %v", lines, err)
	}
}
