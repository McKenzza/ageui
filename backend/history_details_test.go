package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryDetailsRequiresOwnerAndSubmissionTime(t *testing.T) {
	file := filepath.Join(t.TempDir(), "accounting")
	record := func(owner, submitted, exit string) string {
		fields := make([]string, 40)
		copy(fields, []string{"compute.q", "node01", "engineering", owner, "job", "42", "acct", "0", submitted, "1796510012", "1796510345678", "0", exit, "333", "2.5", "1.5", "2048"})
		copy(fields[31:], []string{"simulation", "research", "threads", "4", "1", "4.0", "16.0", "2.0", "-l h_rt=00:10:00"})
		return strings.Join(fields, ":") + "\n"
	}
	data := record("alice", "1796510000000", "1") +
		record("alice", "1796510000000", "0") +
		record("alice", "1796510002", "5") +
		record("bob", "1796510001", "3")
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	app := &application{accountingFile: file, accountingBytes: defaultHistoryBytes}
	app.sessions.start("token", "alice", time.Now().Add(defaultSessionTTL))
	for _, tc := range []struct {
		stamp string
		token string
		code  int
		exit  string
	}{
		{"1796510000", "", 401, ""},
		{"", "token", 400, ""},
		{"1796510001", "token", 404, ""},
		{"1796510000", "token", 200, "0"},
		{"1796510002", "token", 200, "5"},
	} {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/jobs/history/42?submission_time=%s&owner=bob", tc.stamp), nil)
		if tc.token != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: tc.token})
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Fatalf("got %d for %q, want %d: %s", rec.Code, tc.stamp, tc.code, rec.Body)
		}
		if tc.code != http.StatusOK {
			continue
		}
		var fields []jobDetailField
		if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
			t.Fatal(err)
		}
		values := make(map[string]string)
		for _, field := range fields {
			values[field.Name] = field.Value
		}
		for name, want := range map[string]string{
			"owner": "alice", "exit_status": tc.exit, "slots": "4", "cpu": "4.0", "granted_pe": "threads",
		} {
			if values[name] != want {
				t.Errorf("%s = %q, want %q", name, values[name], want)
			}
		}
	}
	app.accountingBytes = int64(len(record("bob", "1796510001", "3")))
	req := httptest.NewRequest(http.MethodGet, "/api/jobs/history/42?submission_time=1796510000", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("job outside the window returned %d", rec.Code)
	}
}
