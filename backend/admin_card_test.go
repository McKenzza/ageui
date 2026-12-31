package main

import (
	"bufio"
	"context"
	"database/sql"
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

func cardApp(t testing.TB, db *sql.DB, cluster string) *application {
	t.Helper()
	ctx := t.Context()
	s := &jobShareStore{db: db, cluster: cluster, postgres: true}
	a := &application{shares: s, adminUsers: map[string]bool{"alice": true}, allowClusterJobs: true, auditDays: 90,
		historyArchive: &historyArchive{db: db, cluster: cluster, postgres: true},
		jobs:           &jobCache{updatedAt: time.Now(), byOwner: map[string][]job{"bob": {{Status: "running", Slots: 2}}}}}
	for _, init := range []func(context.Context) error{s.initAppRoles, s.initAudit, a.historyArchive.init} {
		if err := init(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.inboxPreferences(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	a.sessions.start("ldap.card", "alice", time.Now().Add(time.Hour))
	return a
}

func cardHistory(t testing.TB, a *historyArchive, n int) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "accounting")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(file)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	for i := range n {
		owner := "bob"
		if i%2 == 1 {
			owner = "other"
		}
		end := start + 180 + int64(i)*(30*86400-180)/int64(n)
		fields := strings.Split(fmt.Sprintf("q:n:g:%s:job:%d:a:0:%d:%d:%d:0:0:120", owner, i+1, end-150, end-120, end), ":")
		fields = append(fields, make([]string, 43-len(fields))...)
		fields[34], fields[36], fields[42] = "2", "60", "4096"
		fmt.Fprintln(w, strings.Join(fields, ":"))
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := a.importAccounting(t.Context(), path); err != nil {
		t.Fatal(err)
	}
}

func cardRollups(t testing.TB, a *historyArchive) {
	t.Helper()
	for range 35 {
		more, err := a.refreshRollups(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			return
		}
	}
	t.Fatal("pending rollups")
}

func cardGET(t testing.TB, a *application, path string, want int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, "GET", "/api/admin/"+path, nil)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "ldap.card"})
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s: got %d want %d: %s", path, w.Code, want, w.Body)
	}
	return w.Body.Bytes()
}

const cardPeriod = "users/usage?name=bob&from=2026-01-01&until=2026-01-31&timezone=UTC"

func checkCardUsage(t testing.TB, a *application, want int) {
	t.Helper()
	var result struct {
		Name       string
		Executions int
		CPU        float64 `json:"cpu_seconds"`
		Slots      float64 `json:"slot_seconds"`
		Runtime    float64 `json:"runtime_seconds"`
		Peak       float64 `json:"peak_vmem_bytes"`
	}
	if err := json.Unmarshal(cardGET(t, a, cardPeriod, 200), &result); err != nil || result.Name != "bob" || result.Executions != want || result.CPU != float64(60*want) || result.Slots != float64(240*want) || result.Runtime != float64(120*want) || result.Peak != 4096 {
		t.Fatal(result, err)
	}
}

func BenchmarkAdminCard(b *testing.B) {
	db := partitionTestDB(b)
	a := cardApp(b, db, "card")
	const rows = 100000
	cardHistory(b, a.historyArchive, rows)
	measure := func(name string, run func(testing.TB)) {
		b.Run(name, func(b *testing.B) {
			run(b)
			pool := a.historyArchive.reportDB()
			before := pool.Stats()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				run(b)
			}
			b.StopTimer()
			b.ReportMetric(float64(pool.Stats().WaitDuration-before.WaitDuration)/float64(b.N), "pool-wait-ns/op")
		})
	}
	measure("registry", func(t testing.TB) { cardGET(t, a, "users?q=bob", 200) })
	usage := func(t testing.TB) { checkCardUsage(t, a, rows/2) }
	measure("raw", usage)
	cardRollups(b, a.historyArchive)
	measure("rollup", usage)
	archive, err := openHistoryArchive(b.Context(), metricsConfig{driver: "none", clusterID: "card"}, filepath.Join(b.TempDir(), "archive"))
	if err != nil {
		b.Fatal(err)
	}
	defer archive.db.Close()
	cardHistory(b, archive, rows)
	a.historyArchive = archive
	measure("sqlite", usage)
}

func TestAdminCardIsolation(t *testing.T) {
	db := partitionTestDB(t)
	ctx := t.Context()
	apps := []*application{cardApp(t, db, "east"), cardApp(t, db, "west")}
	for i, a := range apps {
		cluster := a.shares.cluster
		cardHistory(t, a.historyArchive, 2*(i+1))
		a.jobs.byOwner["bob"][0].Slots = i + 1
		if _, err := db.ExecContext(ctx, "INSERT INTO ageui_custom_roles(cluster_id,role) VALUES($1,$1)", cluster); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO ageui_custom_members(cluster_id,username,role,granted_by) VALUES($1,'bob',$1,$1)", cluster); err != nil {
			t.Fatal(err)
		}
		method := []string{"ldap", "oidc"}[i]
		if err := a.rotateSession(ctx, "", "local-"+cluster, session{username: "bob", expiresAt: time.Now().Add(time.Hour), info: &sessionInfo{method: method, device: cluster}}); err != nil {
			t.Fatal(err)
		}
		a.shares.recordAudit(ctx, &auditWriter{entry: auditEntry{Time: time.Now().Unix(), User: cluster, Object: "bob", Action: "roles.assign", Result: "success"}})
	}
	for i, a := range apps {
		cluster := a.shares.cluster
		var page struct{ Users []adminUser }
		if err := json.Unmarshal(cardGET(t, a, "users?q=bob", 200), &page); err != nil || len(page.Users) != 1 {
			t.Fatal(page, err)
		}
		u := page.Users[0]
		if !u.Registered || len(u.CustomGrants) != 1 || u.CustomGrants[0].GrantedBy != cluster || u.CustomGrants[0].Role != cluster || len(u.SignIns) != 1 || u.SignIns[0].Method != []string{"ldap", "oidc"}[i] {
			t.Fatal(u)
		}
		var sessions struct{ Sessions []activeSession }
		if err := json.Unmarshal(cardGET(t, a, "sessions?name=bob", 200), &sessions); err != nil || len(sessions.Sessions) != 1 || sessions.Sessions[0].Device != cluster {
			t.Fatal(sessions, err)
		}
		var log auditPage
		if err := json.Unmarshal(cardGET(t, a, "audit?objectType=user&object=bob", 200), &log); err != nil || len(log.Entries) != 1 || log.Entries[0].User != cluster {
			t.Fatal(log, err)
		}
		var activity userActivity
		if err := json.Unmarshal(cardGET(t, a, "users/activity?name=bob", 200), &activity); err != nil || activity.Slots != int64(i+1) {
			t.Fatal(activity, err)
		}
		checkCardUsage(t, a, i+1)
		cardRollups(t, a.historyArchive)
		checkCardUsage(t, a, i+1)
	}
}

func TestAdminCardPermissions(t *testing.T) {
	db := partitionTestDB(t)
	a := cardApp(t, db, "card")
	cardHistory(t, a.historyArchive, 2)
	root, err := filepath.Abs("../tests/testdata/grid-engine")
	if err != nil {
		t.Fatal(err)
	}
	a.jobEngine, err = newGridEngine(t.Context(), root, "default", 1)
	if err != nil {
		t.Fatal(err)
	}
	const activity = "users/activity?name=bob"
	const quotas = "users/quotas?name=bob"
	paths := []string{"users?q=bob", "users?permissions=bob", "sessions?name=bob", "audit?user=bob", activity, quotas, cardPeriod}
	for _, path := range paths {
		cardGET(t, a, path, 200)
	}
	// Keep the original session throughout all policy changes.
	a.permissions = &permissionCache{store: a.shares}
	for _, tc := range []struct {
		p      permission
		denied []string
	}{
		{nodesRead, []string{quotas}}, {queuesRead, []string{quotas}},
		{jobsReadOwn, []string{activity, quotas, "users/activity?name=alice", "users/quotas?name=alice"}},
		{jobsReadAll, []string{activity, quotas}},
		{historyReadOwn, []string{cardPeriod, strings.Replace(cardPeriod, "bob", "alice", 1)}},
		{historyReadAll, []string{cardPeriod}},
	} {
		if _, err := db.ExecContext(t.Context(), "INSERT INTO ageui_role_permissions(cluster_id,role,permission,allowed) VALUES('card','user',$1,false)", tc.p); err != nil {
			t.Fatal(err)
		}
		if err := a.permissions.refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, path := range tc.denied {
			cardGET(t, a, path, 403)
		}
		if tc.p == jobsReadAll {
			cardGET(t, a, "users/activity?name=alice", 200)
			cardGET(t, a, "users/quotas?name=alice", 200)
		}
		if tc.p == historyReadAll {
			cardGET(t, a, strings.Replace(cardPeriod, "bob", "alice", 1), 200)
		}
		if _, err := db.ExecContext(t.Context(), "DELETE FROM ageui_role_permissions WHERE cluster_id='card'"); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.permissions.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		cardGET(t, a, path, 200)
	}
	delete(a.adminUsers, "alice")
	for _, path := range paths {
		cardGET(t, a, path, 403)
	}
}
