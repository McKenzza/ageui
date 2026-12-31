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
	t.Run("local", func(t *testing.T) { runPostgresHA(t, dsn, false, false) })
	t.Run("agents", func(t *testing.T) { runPostgresHA(t, dsn, true, false) })
	t.Run("coordinated", func(t *testing.T) { runPostgresHA(t, dsn, true, true) })
}
func runPostgresHA(t *testing.T, dsn string, agents, coordinated bool) {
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
	maintenanceFixture(t, root)
	// Record cluster-wide queries, not per-request detail lookups.
	qstat := filepath.Join(root, "bin", "lx-amd64", "qstat")
	if err := os.Rename(qstat, qstat+".orig"); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "bin/lx-amd64/qstat", `#!/bin/sh
if [ "$*" = '-xml -u *' ]; then echo jobs >> "$SGE_ROOT/polls"; fi
exec "$0.orig" "$@"
`, 0755)
	var remote []string
	var stopPrimary func()
	var pendingMetrics func() bool
	if coordinated {
		ddl, err := os.ReadFile("../backend/agent_lease.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("SET search_path TO " + schema + ";" + string(ddl) + "; RESET search_path"); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AGEUI_COLLECTOR_POSTGRES_DSN", dsn)
	}
	if agents {
		remote, stopPrimary, pendingMetrics = startHAAgents(t, root, schema, coordinated)
		t.Setenv("AGEUI_COLLECTOR_POSTGRES_DSN", "")
	}
	client := &http.Client{Timeout: 4 * time.Second}
	defer client.CloseIdleConnections()
	metrics := map[string]string{}
	replica := func() (string, func()) {
		addr := serviceAddress(t)
		monitor := serviceAddress(t)
		metrics["http://"+addr] = monitor
		args := []string{"--prometheus-enable", "--prometheus-listen", monitor, "--listen", addr, "--access-url", allowedOrigin,
			"--ldap-uri", ldap, "--ldap-user-dn", "uid={username},ou=people,dc=example,dc=org", "--use-tls=false",
			"--sge-root", root, "--sge-cell", "default", "--db-driver=postgres", "--ha-enable",
			"--admin-actions", "--admin-queue-actions", "--admin-users=maintainer",
			"--reports-per-user=1", "--metrics-write", "--history-archive-dir", archive, "--metrics-cluster-id", schema}
		stop, _ := start(t, backend, append(args, remote...)...)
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
	if agents {
		wait("buffer before first leader", pendingMetrics)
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
	if agents {
		wait("committed agent metrics", func() bool {
			var n int
			return !pendingMetrics() && db.QueryRow("SELECT count(DISTINCT kind) FROM "+schema+".ageui_metric_samples WHERE cluster_id=$1", schema).Scan(&n) == nil && n == 2
		})
	}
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
	// Keep the due window visible but prevent the outgoing leader from claiming it.
	release := holdDueWindow(t, db, schema, "node1.example.com")
	if agents {
		stopPrimary()
	}
	before := time.Now()
	stopA()
	if coordinated {
		wait("API election during collector failover", func() bool { return leader(b) })
		t.Logf("API election after %v", time.Since(before))
		wait("replacement collector", func() bool {
			polls, _ := os.ReadFile(filepath.Join(root, "polls"))
			return strings.Count(string(polls), "jobs\n") >= 2
		})
		elapsed := time.Since(before)
		if elapsed > 14*time.Second {
			t.Fatal("slow collector recovery", elapsed)
		}
		t.Logf("collector recovery %v", elapsed)
		wait("promoted agent jobs", func() bool { return strings.Contains(call(b, "GET", "/api/jobs", 200), "updated") })
		polls, _ := os.ReadFile(filepath.Join(root, "polls"))
		if string(polls) != "jobs\njobs\n" {
			t.Fatalf("duplicate polls: %q", polls)
		}
	}
	release()
	call(b, "GET", "/api/jobs", 200)
	wait("standby promotion", func() bool { return leader(b) })
	t.Logf("service check after %v; same cookie accepted", time.Since(before))
	checkMetrics(t, metrics[b], `ageui_ha_leader{cluster="`+schema+`"} 1`, `ageui_ha_epoch{cluster="`+schema+`"} 2`)
	logPath := filepath.Join(root, "maintenance.log")
	wait("promoted leader attempted Drain", func() bool {
		data, _ := os.ReadFile(logPath)
		return string(data) == "-d compute.q@node1.example.com\n"
	})
	// The first qmod failed. Its reservation must survive the next election
	// without an automatic retry, even while another window becomes due.
	checkDrain := func(node string, pending bool) bool {
		t.Helper()
		var ready bool
		err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM `+schema+`.ageui_maintenance m
			JOIN `+schema+`.ageui_drain d ON d.cluster_id=m.cluster_id AND d.run_id=m.id
			WHERE m.cluster_id=$1 AND d.node=$2 AND m.state='active'
			AND COALESCE((m.content::jsonb->>'retryPending')::boolean,false)=$3)`, schema, node, pending).Scan(&ready)
		if err != nil {
			t.Fatal(err)
		}
		return ready
	}
	if !checkDrain("node1.example.com", true) {
		t.Fatal("missing uncertain Drain")
	}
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
	release = holdDueWindow(t, db, schema, "node2.example.com")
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
	release()
	wait("new leader completed second Drain", func() bool { return checkDrain("node2.example.com", false) })
	if !checkDrain("node1.example.com", true) {
		t.Fatal("lost uncertain Drain after election")
	}
	if data, err := os.ReadFile(logPath); err != nil || string(data) != "-d compute.q@node1.example.com\n-d compute.q@node2.example.com\n" {
		t.Fatalf("unexpected maintenance commands: %q, %v", data, err)
	}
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
	var method string
	if err := db.QueryRow("SELECT entries->0->>'method' FROM "+schema+".ageui_login_history WHERE cluster_id=$1 AND username='alice' AND jsonb_array_length(entries)=1", schema).Scan(&method); err != nil || method != "ldap" {
		t.Fatal("expected one successful sign-in after failover and logout", method, err)
	}
}

func maintenanceFixture(t *testing.T, root string) {
	t.Helper()
	qhost := filepath.Join(root, "bin/lx-amd64/qhost")
	if err := os.Rename(qhost, qhost+".orig"); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "bin/lx-amd64/qhost", `#!/bin/sh
[ "$*" = "-xml -q -j" ] || exec "$0.orig" "$@"
echo '<qhost>'
for node in node1.example.com node2.example.com; do
  echo "<host name=\"$node\"><queue name=\"compute.q\">"
  echo '<queuevalue name="slots_used">3</queuevalue><queuevalue name="slots">16</queuevalue><queuevalue name="state_string"></queuevalue></queue></host>'
done
echo '</qhost>'
`, 0755)
	writeFixture(t, root, "bin/lx-amd64/qconf", "#!/bin/sh\necho maintainer\n", 0755)
	writeFixture(t, root, "bin/lx-amd64/qmod", `#!/bin/sh
echo "$*" >> "$SGE_ROOT/maintenance.log"
[ "$*" = "-d compute.q@node2.example.com" ]
`, 0755)
}

func holdDueWindow(t *testing.T, db *sql.DB, schema, node string) func() {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() })
	if _, err = tx.Exec("SELECT pg_advisory_xact_lock(1741926044,hashtext($1))", schema); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	// Commit on a separate connection while holding lockAdminAction's lock.
	_, err = db.Exec(`INSERT INTO `+schema+`.ageui_maintenance
		(cluster_id,id,revision,reservation,state,due,content,changed,actor)
		VALUES ($1,$2,'initial',$2,'planned',$3,jsonb_build_object(
		'id',$2::text,'revision','initial','owner','maintainer','node',$2::text,
		'queues',jsonb_build_array('compute.q'),'title','HA','body','service',
		'warn',$3::bigint,'drain',$3::bigint,'start',$3::bigint,'end',$4::bigint)::text,$3,'maintainer')`, schema, node, now, now+600)
	if err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
	}
}
