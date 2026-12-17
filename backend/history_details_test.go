package main

import (
	"context"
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

func TestHistoryDetailFieldsIncludeRecordedSubmissionAttributes(t *testing.T) {
	columns := make([]string, 44)
	columns[39] = "-pe mpi 8-32 -ckpt checkpoint"
	columns[43] = "19"
	got := make(map[string]string)
	for _, field := range historyDetailFields(strings.Join(columns, ":"), "alice", historyJob{}) {
		got[field.Name] = field.Value
	}
	if got["parallel environment"] != "mpi range: 8-32" || got["checkpoint_name"] != "checkpoint" || got["arid"] != "19" {
		t.Fatalf("unexpected accounting fields: %+v", got)
	}
}

func TestHistoryExecutionRecordsKeepArrayFailuresAndRetriesInSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounting")
	record := func(owner, task, failed, exit, duration string) string {
		fields := make([]string, 40)
		copy(fields, []string{"compute.q", "node01", "group", owner, "array", "42", "acct", "0", "100", "110", "120", failed, exit, duration})
		fields[35] = task
		fields[36] = "4.25"
		if task == "2" {
			fields[0], fields[1] = "batch.q", "node02.example.org"
		}
		return strings.Join(fields, ":") + "\n"
	}
	initial := record("alice", "1", "37", "1", "0") + record("alice", "2", "0", "5", "10.5") +
		record("alice", "1", "0", "0", "12") + record("bob", "3", "0", "9", "8")
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	app := &application{accountingFile: path, accountingBytes: defaultHistoryBytes}
	app.sessions.start("token", "alice", time.Now().Add(defaultSessionTTL))
	page, err := app.accounting.page(context.Background(), path, "alice", "", 20, defaultHistoryBytes, historyFilters{}, false, 0, 0)
	if err != nil || len(page.Jobs) != 1 || page.Jobs[0].TaskNumber == nil || *page.Jobs[0].TaskNumber != 1 {
		t.Fatalf("unexpected history page: %+v, %v", page, err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(record("alice", "2", "0", "0", "14"))
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("append: %v, close: %v", err, closeErr)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/jobs/history/42?submission_time=100&records=1&cursor="+page.SnapshotCursor, nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	var details historyDetails
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &details) != nil || len(details.Records) != 3 {
		t.Fatalf("unexpected details: %d %s", rec.Code, rec.Body)
	}
	for i, want := range []struct {
		task    int64
		number  int
		failed  int64
		exit    int64
		runtime float64
	}{{1, 2, 0, 0, 12}, {2, 1, 0, 5, 10.5}, {1, 1, 37, 1, 0}} {
		got := details.Records[i]
		queue, node := "compute.q", "node01"
		if want.task == 2 {
			queue, node = "batch.q", "node02.example.org"
		}
		if got.Queue != queue || got.Node != node || got.CPUSeconds == nil || *got.CPUSeconds != 4.25 {
			t.Errorf("incorrect execution metadata: %+v", got)
		}
		if got.TaskNumber == nil || *got.TaskNumber != want.task || got.RecordNumber != want.number ||
			got.Failed != want.failed || got.ExitStatus != want.exit || got.RuntimeSeconds == nil || *got.RuntimeSeconds != want.runtime {
			t.Errorf("record %d: %+v, want %+v", i, got, want)
		}
	}
}

func TestHistoryDetailsIncludeSubmissionMetadata(t *testing.T) {
	columns := make([]string, 53)
	columns[49], columns[50], columns[51], columns[52] = "submit.example.com", "/work/a\xffb", "qsub -v URI=a\xffb job.sh", "123"
	fields := historyDetailFields(strings.Join(columns, ":"), "alice", historyJob{})
	values := make(map[string]string)
	for _, field := range fields {
		values[field.Name] = field.Value
	}
	for name, want := range map[string]string{
		"submit_host": "submit.example.com", "cwd": "/work/a:b", "submit_cmd": "qsub -v URI=a:b job.sh",
	} {
		if values[name] != want {
			t.Errorf("%s = %q, want %q", name, values[name], want)
		}
	}
}
