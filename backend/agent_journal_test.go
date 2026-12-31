package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func journalFixture(t *testing.T, dir string, a *gridAgent) *accountingJournal {
	t.Helper()
	j, err := openAccountingJournal(dir, a, 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(j.close)
	return j
}

func scanJournal(t *testing.T, j *accountingJournal) {
	t.Helper()
	for range 100 {
		more, err := j.scan(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			return
		}
	}
	t.Fatal("scanner did not catch up")
}

func TestAgentAccountingJournal(t *testing.T) {
	if accountingPoll != 10*time.Second {
		t.Fatal(accountingPoll)
	}
	a, write := probeFixture(t)
	dir := t.TempDir() + "/accounting"
	j := journalFixture(t, dir, a)
	a.journal = j
	ctx := t.Context()
	client := snapshotClient(t, a)
	const path = "default/common/accounting"
	complete := strings.Repeat("q:n:g:alice:task:42:a:0:1:2:120:0:0:12\n", 150000)
	write(path, complete+"unfinished")
	scanJournal(t, j)
	if j.lag.Load() != 10 || j.end.Load() != int64(len(complete)) {
		t.Fatal(j.lag.Load(), j.end.Load())
	}
	file, err := client.open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var count int
	end, err := readAccountingRecords(ctx, file, 0, j.end.Load(), func(line []byte, off int64) {
		if off != int64(count*(len(line)+1)) {
			t.Fatal(off, count)
		}
		count++
	})
	if err != nil || end != j.end.Load() || count != 150000 {
		t.Fatal(count, end, err)
	}
	if err = os.Rename(j.path, j.path+".old"); err != nil {
		t.Fatal(err)
	}
	write(path+".old", complete+"unfinished\n")
	write(path, "new\xff\n")
	scanJournal(t, j)
	base := int64(len(complete) + len("unfinished\n"))
	raw, err := client.call(ctx, "accounting-lines", agentRequest{Generation: j.cursor.Generation, Offset: base, Length: 5}, 1024)
	var lines accountingLines
	if err != nil || json.Unmarshal(raw, &lines) != nil || lines.Physical != 0 || lines.Offset != base || string(lines.Data) != "new\xff\n" {
		t.Fatal(lines, err)
	}
	for _, request := range []agentRequest{{Generation: "wrong", Offset: base, Length: 5}, {Generation: j.cursor.Generation, Offset: base + 1, Length: 4}, {Generation: j.cursor.Generation, Offset: base, Length: 6}} {
		if _, err = client.call(ctx, "accounting-lines", request, 1024); err == nil {
			t.Fatal("accepted invalid range")
		}
	}
	for _, request := range []agentRequest{{Generation: j.cursor.Generation, Offset: base, Args: []string{"archive", "wrong"}}, {Generation: j.cursor.Generation, Offset: base + 1, Args: []string{"archive", ""}}, {Generation: j.cursor.Generation, Args: []string{"unknown", ""}}} {
		if _, err = client.call(ctx, "accounting-ack", request, 1024); err == nil {
			t.Fatal("accepted invalid confirmation")
		}
	}
	write(path, "")
	scanJournal(t, j)
	write(path, "third\n")
	scanJournal(t, j)
	write(path, "other\n")
	scanJournal(t, j)
	if j.rotations.Load() != 3 {
		t.Fatal(j.rotations.Load())
	}
	f, err := client.open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := complete + "unfinished\nnew\xff\nthird\nother\n"
	got, err := io.ReadAll(io.NewSectionReader(f, 0, int64(len(want))))
	if err != nil || !bytes.Equal(got, []byte(want)) {
		t.Fatal(len(got), err)
	}
	m := newAgentMetrics(a, &tls.Certificate{Leaf: a.certificate})
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), `ageui_agent_accounting_rotations_total{agent="a",cell="default",cluster="test"} 3`) {
		t.Fatal("missing journal metrics")
	}
}

func TestAgentJournalConsumers(t *testing.T) {
	ctx := t.Context()
	a, write := probeFixture(t)
	dir := t.TempDir()
	const path = "default/common/accounting"
	write(path, "")
	journalDir := filepath.Join(dir, "journal")
	a.journal = journalFixture(t, journalDir, a)
	scanJournal(t, a.journal)
	c := snapshotClient(t, a)
	s, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: dir + "/shares.db", clusterID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	if err = s.initNotifications(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO ageui_notification_preferences VALUES ('test','alice','alice@example.org','ldap','{"failed":true}',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.inboxPreferences(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	app := application{shares: s, jobs: &jobCache{}, accountingFile: path}
	openArchive := func() *historyArchive {
		ar, err := openHistoryArchive(ctx, metricsConfig{driver: "none", clusterID: "test"}, dir+"/archive")
		if err != nil {
			t.Fatal(err)
		}
		ar.remote = c
		t.Cleanup(func() { ar.db.Close() })
		return ar
	}
	ar := openArchive()
	poll := func() {
		t.Helper()
		if err := ar.importAccounting(ctx, path); err != nil {
			t.Fatal(err)
		}
		if err := app.pollInbox(ctx, &notificationWatcher{remote: c}, now); err != nil {
			t.Fatal(err)
		}
		app.pollNotifications(ctx, &notificationWatcher{remote: c})
	}
	poll()
	record := func(id, task int, millis bool) string {
		cols := make([]string, 55)
		factor := int64(1)
		if millis {
			factor = 1000
		}
		copy(cols, strings.Split(fmt.Sprintf("q:n:g:alice:task:%d:a:0:%d:%d:%d:0:9:12", id, (now.Unix()-20)*factor, (now.Unix()-12)*factor, now.Unix()*factor), ":"))
		cols[35], cols[36], cols[39] = fmt.Sprint(task), "60", "-binding explicit\xff3,31"
		return strings.Join(cols, ":") + "\n"
	}
	first := record(42, 0, false)
	second := record(43, 1, true)
	third := record(43, 2, false)
	write(path, first+second[:12])
	scanJournal(t, a.journal)
	poll()
	if a.journal.end.Load() != int64(len(first)) {
		t.Fatal("incomplete record published")
	}
	write(path, first+second)
	scanJournal(t, a.journal)
	if err = os.Rename(a.journal.path, a.journal.path+".1"); err != nil {
		t.Fatal(err)
	}
	write(path, third)
	scanJournal(t, a.journal)
	ar.db.Close()
	a.journal.close()
	a = &gridAgent{root: a.root, cell: a.cell, cluster: a.cluster, id: a.id, slots: make(chan struct{}, 1)}
	a.journal = journalFixture(t, journalDir, a)
	c = snapshotClient(t, a)
	ar = openArchive()
	scanJournal(t, a.journal)
	poll()
	poll()
	for name, ack := range a.journal.acks {
		if ack.Load() != int64(len(first+second+third)) {
			t.Fatal(name, ack.Load(), a.journal.end.Load())
		}
	}
	day := now.Unix() / 86400 * 86400
	report, err := ar.report(ctx, "alice", day, day+86400)
	if err != nil || len(report) != 1 || report[0].Executions != 3 {
		t.Fatal(report, err)
	}
	page, err := ar.page(ctx, "alice", "", 10, historyFilters{}, 0, true)
	if err != nil || len(page.Jobs) != 2 {
		t.Fatal(page, err)
	}
	p, err := s.inbox(ctx, "alice", "jobs", "", "", 0, false)
	var group inboxGroup
	if err != nil || p.Unread != 2 || len(p.Items) != 2 || p.Items[0].Job != 43 || p.Items[1].Job != 42 || json.Unmarshal(p.Items[0].Details, &group) != nil || group.Count != 2 || len(group.Members) != 2 {
		t.Fatal("wrong notification grouping", p.Unread, group.Count, err)
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM ageui_notification_queue WHERE body LIKE '%#42%'").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	// A mismatched standby must not silently reset consumer checkpoints.
	b, other := probeFixture(t)
	other(path, "different\n")
	wrong := snapshotClient(t, b)
	ar.remote = wrong
	if err = ar.importAccounting(ctx, path); err == nil {
		t.Fatal("accepted unrelated archive source")
	}
	w := notificationWatcher{remote: wrong, initialized: true, offset: 5, boundary: "wrong"}
	if err = w.completions(ctx, path, nil, make(jobMail)); err == nil || w.offset != 5 {
		t.Fatal("accepted unrelated notification source")
	}
}

func TestAgentJournalTailRecovery(t *testing.T) {
	a, write := probeFixture(t)
	dir := t.TempDir() + "/accounting"
	const path = "default/common/accounting"
	write(path, "first\npending")
	j := journalFixture(t, dir, a)
	scanJournal(t, j)
	id := j.cursor.Generation
	j.close()
	j = journalFixture(t, dir, a)
	write(path, "first\ncorrected\n")
	scanJournal(t, j)
	if j.cursor.Generation != id || j.end.Load() != 16 {
		t.Fatal(j.cursor)
	}
	var tail []byte
	if err := j.db.QueryRow("SELECT data FROM fragments").Scan(&tail); err != nil || string(tail) != "pending" {
		t.Fatal(string(tail), err)
	}
	// Fail a transaction and resume from the old boundary after storage recovers.
	if _, err := j.db.Exec("PRAGMA max_page_count=1"); err != nil {
		t.Fatal(err)
	}
	content := "first\ncorrected\n" + strings.Repeat("extra\n", 4096)
	write(path, content)
	if _, err := j.scan(t.Context()); err == nil || j.end.Load() != 16 {
		t.Fatal("failed scan advanced cursor", err)
	}
	j.close()
	j = journalFixture(t, dir, a)
	scanJournal(t, j)
	if j.end.Load() != int64(len(content)) {
		t.Fatal(j.end.Load())
	}
}

func TestAgentJournalPolling(t *testing.T) {
	if testing.Short() {
		t.Skip("real-time accounting interval")
	}
	t.Parallel()
	a, write := probeFixture(t)
	const path = "default/common/accounting"
	write(path, "line")
	j := journalFixture(t, t.TempDir()+"/journal", a)
	j.start(t.Context())
	deadline := time.Now().Add(5 * time.Second)
	for j.last.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if j.last.Load() == 0 || j.end.Load() != 0 || j.lag.Load() != 4 {
		t.Fatal("initial scan did not hold the tail")
	}
	start := time.Now()
	f, err := os.OpenFile(j.path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("\n")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	for time.Since(start) < 15*time.Second && j.end.Load() == 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if j.end.Load() != 5 || time.Since(start) < 9*time.Second {
		t.Fatal(j.end.Load(), time.Since(start))
	}
}

func TestAgentJournalRestoredPrefix(t *testing.T) {
	a, write := probeFixture(t)
	dir := t.TempDir() + "/accounting"
	const path = "default/common/accounting"
	j := journalFixture(t, dir, a)
	for _, input := range []string{"a\nb\nc\n", "a\nb\n", "a\nb\nd\n", "a\nb\nd\ne\n", "a\nb\nd\nf\n", "a\nb\nd\nf\nf\n"} {
		write(path, input)
		scanJournal(t, j)
		j.close()
		j = journalFixture(t, dir, a)
	}
	data, err := j.request(t.Context(), "accounting-read", agentRequest{Generation: j.cursor.Generation, Length: int(j.end.Load())})
	if err != nil || string(data) != "a\nb\nc\nd\ne\nf\nf\n" {
		t.Fatal(string(data), err)
	}
	other, _ := probeFixture(t)
	if wrong, err := openAccountingJournal(dir, other, 64); err == nil {
		wrong.close()
		t.Fatal("journal accepted an unrelated source path")
	}
}
