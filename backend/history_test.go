package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryReadsBoundedWindowAndPagesByOwner(t *testing.T) {
	file := filepath.Join(t.TempDir(), "accounting")
	var records strings.Builder
	const incomplete = "q:node:group:alice:incomplete:999:acct:0:1:2:3:0:0:1"
	record := func(owner string, id int) string {
		return fmt.Sprintf("q:node:group:%s:job-%d:%d:acct:0:1:2:3:0:0:1\n", owner, id, id)
	}
	for i := 1; i <= 23; i++ {
		records.WriteString(record("alice", i))
		records.WriteString(record("bob", 100+i))
	}
	records.WriteString(record("alice", 23))
	records.WriteString(incomplete)
	old := record("alice", 777)
	if err := os.WriteFile(file, []byte(old+records.String()), 0600); err != nil {
		t.Fatal(err)
	}
	app := &application{accountingFile: file, accountingBytes: int64(records.Len() + 8)}
	app.sessions.start("token", "alice", time.Now().Add(defaultSessionTTL))
	request := func(query string, authenticated bool, want int) historyPage {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/jobs/history?"+query, nil)
		if authenticated {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body)
		}
		var page historyPage
		if want == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			for _, job := range page.Jobs {
				if job.ID < 1 || job.ID > 23 {
					t.Fatalf("unexpected record: %+v", job)
				}
			}
		}
		return page
	}
	request("limit=10", false, http.StatusUnauthorized)
	request("limit=500", true, http.StatusBadRequest)
	request("cursor=123.1", true, http.StatusConflict)

	first := request("limit=10&owner=bob", true, http.StatusOK)
	if !first.Truncated || len(first.Jobs) != 10 || first.Jobs[0].ID != 23 || first.Jobs[9].ID != 14 || first.NextCursor == "" {
		t.Fatalf("unexpected first page: %+v", first)
	}
	second := request("limit=10&cursor="+first.NextCursor, true, http.StatusOK)
	if len(second.Jobs) != 10 || second.Jobs[0].ID != 13 || second.NextCursor == "" {
		t.Fatalf("unexpected second page: %+v", second)
	}
	third := request("limit=10&cursor="+second.NextCursor, true, http.StatusOK)
	if len(third.Jobs) != 3 || third.Jobs[2].ID != 1 || third.NextCursor != "" {
		t.Fatalf("unexpected final page: %+v", third)
	}
	app.accountingBytes = int64(records.Len())
	aligned := request("limit=50", true, http.StatusOK)
	if len(aligned.Jobs) != 23 || aligned.Jobs[22].ID != 1 {
		t.Fatalf("aligned window lost its first record: %+v", aligned)
	}
}

func TestHistoryNormalizesMillisecondsAcrossReadBlocks(t *testing.T) {
	file := filepath.Join(t.TempDir(), "accounting")
	const recent = "q:node:group:alice:recent:42:acct:0:1796510000000:1796510012:1796510345678:0:0:"
	const older = "q:node:group:alice:older:41:acct:0:1796500000:1796500012:1796500345:0:0:1\n"
	data := older + recent + strings.Repeat("x", historyBlockSize+9) + "\n"
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	var index accountingIndex
	first, err := index.page(context.Background(), file, "alice", "", 1, defaultHistoryBytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Jobs) != 1 || first.Jobs[0].Ended != 1796510345 ||
		first.Jobs[0].Submitted != 1796510000 || first.Jobs[0].Started != 1796510012 {
		t.Fatalf("unexpected normalized first page: %+v", first)
	}
	second, err := index.page(context.Background(), file, "alice", first.NextCursor, 1, defaultHistoryBytes)
	if err != nil || len(second.Jobs) != 1 || second.Jobs[0].ID != 41 || second.Jobs[0].Ended != 1796500345 {
		t.Fatalf("unexpected next page: %+v (%v)", second, err)
	}
}

func TestAccountingWindowConfiguration(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int64
	}{
		{"", 32 << 20},
		{"4194304", 4 << 20},
		{"536870912", 512 << 20},
		{"4194303", 0},
		{"536870913", 0},
	} {
		var args []string
		if tc.value != "" {
			args = []string{"--accounting-tail-bytes", tc.value}
		}
		cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
		if (err != nil) != (tc.want == 0) || tc.want != 0 && cfg.accountingBytes != tc.want {
			t.Errorf("window %q: got %d (%v), want %d", tc.value, cfg.accountingBytes, err, tc.want)
		}
	}
}
