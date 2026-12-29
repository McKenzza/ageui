//go:build integration

package tests

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// Only use a disposable PostgreSQL instance. The test owns a private schema.
func TestPostgresHA(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HA_DSN")
	if dsn == "" {
		t.Skip("set AGEUI_TEST_HA_DSN to a disposable PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	schema := fmt.Sprintf("ageui_test_%d", time.Now().UnixNano())
	if _, err = db.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		q.Set("search_path", schema)
		q.Set("application_name", schema)
		u.RawQuery = q.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + schema + " application_name=" + schema
	}
	t.Setenv("AGEUI_DB_POSTGRES_DSN", dsn)
	backend := build(t, "backend")
	root, ldap, archive := gridEngineFixture(t, time.Now().Unix()), startLDAP(t), t.TempDir()
	// Record cluster-wide queries, not per-request detail lookups.
	qstat := filepath.Join(root, "bin", "lx-amd64", "qstat")
	if err := os.Rename(qstat, qstat+".orig"); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "bin/lx-amd64/qstat", `#!/bin/sh
if [ "$*" = '-xml -u *' ]; then echo jobs >> "$SGE_ROOT/polls"; fi
exec "$0.orig" "$@"
`, 0755)
	client := &http.Client{Timeout: 4 * time.Second}
	defer client.CloseIdleConnections()
	metrics := map[string]string{}
	replica := func() (string, func()) {
		addr := serviceAddress(t)
		monitor := serviceAddress(t)
		metrics["http://"+addr] = monitor
		stop, _ := start(t, backend, "--prometheus-enable", "--prometheus-listen", monitor, "--listen", addr, "--access-url", allowedOrigin,
			"--ldap-uri", ldap, "--ldap-user-dn", "uid={username},ou=people,dc=example,dc=org", "--use-tls=false",
			"--sge-root", root, "--sge-cell", "default", "--db-driver=postgres", "--ha-enable",
			"--reports-per-user=1", "--metrics-write", "--history-archive-dir", archive, "--metrics-cluster-id", schema)
		return "http://" + addr, stop
	}
	var cookie *http.Cookie
	call := func(base, method, path string, want int) string {
		t.Helper()
		var body io.Reader
		if path == "/api/login" {
			body = strings.NewReader("username=alice&password=fixture-password")
		}
		r, err := http.NewRequest(method, base+path, body)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Origin", allowedOrigin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("%s: %d %v", path, resp.StatusCode, err)
		}
		if path == "/api/login" {
			if len(resp.Cookies()) != 1 {
				t.Fatal("missing session")
			}
			cookie = resp.Cookies()[0]
		}
		return string(data)
	}
	leader := func(base string) bool {
		var status struct{ Leader bool }
		if err := json.Unmarshal([]byte(call(base, "GET", "/api/readyz", 200)), &status); err != nil {
			t.Fatal(err)
		}
		return status.Leader
	}
	wait := func(what string, fn func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(150 * time.Millisecond) {
			if fn() {
				return
			}
		}
		t.Fatalf("timeout: %s", what)
	}
	a, stopA := replica()
	b, stopB := replica()
	for _, base := range []string{a, b} {
		wait("ready", func() bool {
			resp, err := client.Get(base + "/api/readyz")
			if err != nil {
				return false
			}
			resp.Body.Close()
			return resp.StatusCode == 200
		})
	}
	if !leader(a) {
		a, b = b, a
		stopA, stopB = stopB, stopA
	}
	if !leader(a) || leader(b) {
		t.Fatal("expected exactly one leader")
	}
	wait("two diagnostic heartbeats and one current leader", func() bool {
		var n, leaders int
		return db.QueryRow("SELECT count(*), count(*) FILTER(WHERE term=epoch AND term>0) FROM "+schema+".ageui_ha_instance JOIN "+schema+".ageui_ha_cluster USING(cluster) WHERE cluster=$1", schema).Scan(&n, &leaders) == nil && n == 2 && leaders == 1
	})
	checkMetrics(t, metrics[a], `ageui_ha_leader{cluster="`+schema+`"} 1`, "ageui_ha_snapshot_bytes", "ageui_ha_sync_duration_seconds_count")
	checkMetrics(t, metrics[b], `ageui_ha_leader{cluster="`+schema+`"} 0`, "ageui_ha_snapshot_revision", "ageui_ha_last_sync_timestamp_seconds")
	if _, err := db.Exec("INSERT INTO "+schema+".ageui_role_mappings(cluster_id,source,external_name,roles,enabled) VALUES($1,'ldap.memberOf','cn=support,ou=groups,dc=example,dc=org','{user}',true)", schema); err != nil {
		t.Fatal(err)
	}
	call(a, "POST", "/api/login", 204)
	var profile struct {
		MappedRoles []struct{ Source, Name string }
	}
	if err := json.Unmarshal([]byte(call(b, "GET", "/api/profile", 200)), &profile); err != nil || len(profile.MappedRoles) != 1 || profile.MappedRoles[0].Source != "ldap.memberOf" || profile.MappedRoles[0].Name != "cn=support,ou=groups,dc=example,dc=org" {
		t.Fatal("LDAP mapping on peer", profile, err)
	}
	for _, base := range []string{a, b} {
		for path, marker := range map[string]string{"/api/jobs": "initial", "/api/nodes/status": "node1", "/api/queues/usage": "compute.q", "/api/jobs/history/111?submission_time=1796510000": "ru_wallclock", "/api/jobs/history/import": "ready"} {
			if !strings.Contains(call(base, "GET", path, 200), marker) {
				t.Errorf("missing %s from %s", marker, path)
			}
		}
	}
	polls, err := os.ReadFile(filepath.Join(root, "polls"))
	if err != nil || string(polls) != "jobs\n" {
		t.Fatalf("expected one initial jobs query, got %q: %v", polls, err)
	}
	// Simultaneous reads use one session without affinity.
	results := make(chan error, 40)
	for i := range cap(results) {
		base := []string{a, b}[i%2]
		go func() {
			r, err := http.NewRequest("GET", base+"/api/jobs", nil)
			if err == nil {
				r.AddCookie(cookie)
				var resp *http.Response
				resp, err = client.Do(r)
				if err == nil {
					data, readErr := io.ReadAll(resp.Body)
					resp.Body.Close()
					if readErr != nil || resp.StatusCode != 200 || !strings.Contains(string(data), "initial") {
						err = fmt.Errorf("jobs HTTP %d: %v", resp.StatusCode, readErr)
					}
				}
			}
			results <- err
		}()
	}
	for range cap(results) {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	// One shared report budget, even with separate HTTP connections.
	report := "/api/jobs/history/report?from=2026-01-01&until=2026-01-02"
	call(a, "GET", report, 200)
	call(b, "GET", report, 429)
	updateSnapshot(t, root)
	file, err := os.OpenFile(filepath.Join(root, "default/common/accounting"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprintf(file, "compute.q:node1:eda:alice:after-failover:112:acct:0:1796510000000:1796510012:%d:0:0:333\n", time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	before := time.Now()
	stopA()
	call(b, "GET", "/api/jobs", 200)
	wait("standby promotion", func() bool { return leader(b) })
	t.Logf("promotion after %v; same cookie accepted", time.Since(before))
	checkMetrics(t, metrics[b], `ageui_ha_leader{cluster="`+schema+`"} 1`, `ageui_ha_epoch{cluster="`+schema+`"} 2`)
	wait("jobs refreshed", func() bool { return strings.Contains(call(b, "GET", "/api/jobs", 200), "updated") })
	wait("history advanced", func() bool {
		return strings.Contains(call(b, "GET", "/api/jobs/history?limit=20", 200), "after-failover")
	})
	var count int
	if err = db.QueryRow("SELECT count(*) FROM " + schema + ".ageui_history_execution").Scan(&count); err != nil || count != 14 {
		t.Fatalf("expected 14 unique records, got %d: %v", count, err)
	}
	c, _ := replica()
	waitForHTTP(t, c+"/api/readyz", 200)
	if leader(c) {
		t.Fatal("joining replica displaced leader")
	}
	wait("snapshot on rejoining replica", func() bool { return strings.Contains(call(c, "GET", "/api/jobs", 200), "updated") })
	// Terminate only this test cluster's dedicated election connection.
	var terminated bool
	err = db.QueryRow(`SELECT pg_terminate_backend(l.pid) FROM pg_locks l
 JOIN pg_stat_activity a ON a.pid=l.pid
 WHERE a.application_name=$1 AND a.datname=current_database() AND a.usename=current_user
 AND l.locktype='advisory' AND l.classid=1741926043 AND l.objid=hashtext($1)::oid AND l.granted`, schema).Scan(&terminated)
	if err != nil || !terminated {
		t.Fatalf("cannot interrupt test leader connection: %v", err)
	}
	wait("new term after lock loss", func() bool {
		var epoch int
		return db.QueryRow("SELECT epoch FROM "+schema+".ageui_ha_cluster").Scan(&epoch) == nil && epoch >= 3 && leader(b) != leader(c)
	})
	call(b, "GET", "/api/jobs", 200)
	// The leader and follower must both refresh permissions for an existing
	// session, including after a leadership change.
	waitPermission := func(want int) {
		t.Helper()
		wait(fmt.Sprintf("queue access HTTP %d on both replicas", want), func() bool {
			for _, base := range []string{b, c} {
				req, err := http.NewRequest("GET", base+"/api/queues/usage", nil)
				if err != nil {
					t.Fatal(err)
				}
				req.AddCookie(cookie)
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != want {
					return false
				}
			}
			return true
		})
	}
	if _, err := db.Exec("INSERT INTO "+schema+".ageui_role_permissions(cluster_id, role, permission, allowed) VALUES ($1,'user','queues.read',false)", schema); err != nil {
		t.Fatal(err)
	}
	waitPermission(http.StatusForbidden)
	if _, err := db.Exec("DELETE FROM "+schema+".ageui_role_permissions WHERE cluster_id=$1", schema); err != nil {
		t.Fatal(err)
	}
	waitPermission(http.StatusOK)
	call(c, "POST", "/api/logout", 204)
	call(b, "GET", "/api/jobs", 401)
}
