//go:build integration

package tests

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

const allowedOrigin = "http://192.0.2.10:8000"

func TestAgeUIThroughFrontend(t *testing.T) { throughFrontend(t, false) }
func TestAgeUIThroughAgent(t *testing.T)    { throughFrontend(t, true) }
func throughFrontend(t *testing.T, remote bool) {
	ended := time.Now().Unix()
	root := gridEngineFixture(t, ended)
	ldapURL := startLDAP(t)
	backendAddr := serviceAddress(t)
	frontendAddr := serviceAddress(t)
	backend := build(t, "backend")
	frontend := build(t, "frontend")
	backMetrics, frontMetrics := serviceAddress(t), serviceAddress(t)
	args := []string{"--prometheus-enable", "--prometheus-listen", backMetrics, "--listen", backendAddr, "--access-url", allowedOrigin,
		"--ldap-uri", ldapURL, "--ldap-user-dn", "uid={username},ou=people,dc=example,dc=org",
		"--sge-cell", "default", "--use-tls=false",
		"--smtp-enabled", "--smtp-host=127.0.0.1", "--smtp-from=ageui@example.org",
		"--node-extra-complexes=gpu,license_eda", "--login-attempts-per-ip=2",
		"--db-driver=sqlite", "--db-sqlite-path=" + filepath.Join(t.TempDir(), "metrics.sqlite"),
		"--metrics-write", "--metrics-cluster-id=integration"}
	if remote {
		args = append(args, startGridAgent(t, root)...)
	} else {
		args = append(args, "--sge-root", root)
	}
	stopBackend, backendLog := start(t, backend, args...)
	_, frontendLog := start(t, frontend, "--prometheus-enable", "--prometheus-listen", frontMetrics, "--listen", frontendAddr, "--backend-url", "http://"+backendAddr,
		"--tls-enable=false", "--access-url=")
	base := "http://" + frontendAddr
	waitForHTTP(t, base+"/login", http.StatusOK)
	waitForHTTP(t, base+"/api/jobs", http.StatusUnauthorized)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 15 * time.Second}
	do := func(t *testing.T, method, path, origin string, form url.Values, want int) (http.Header, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, base+path, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			t.Fatalf("%s %s got %d, want %d: %s", method, path, resp.StatusCode, want, body)
		}
		return resp.Header, body
	}

	t.Run("health probes", func(t *testing.T) {
		for _, path := range []string{"/healthz", "/api/healthz"} {
			header, body := do(t, http.MethodGet, path, "", nil, 200)
			if string(body) != `{"status":"ok"}` || header.Get("Cache-Control") != "no-store" || header.Get("Set-Cookie") != "" {
				t.Errorf("unexpected health response for %s", path)
			}
			do(t, http.MethodHead, path, "", nil, 200)
		}
	})
	t.Run("pages and errors", func(t *testing.T) {
		for _, page := range []struct {
			path, marker string
			status       int
		}{
			{"/", `id="history-filters"`, 200},
			{"/login", "loginHeading", 200},
			{"/docs/api", "/api/jobs/history", 200},
			{"/missing", "Not Found", 404},
			{"/errors/401", "Unauthorized", 401},
			{"/errors/403", "Forbidden", 403},
			{"/errors/500", "Internal Server Error", 500},
		} {
			header, body := do(t, http.MethodGet, page.path, "", nil, page.status)
			if !strings.HasPrefix(header.Get("Content-Type"), "text/html") || !strings.Contains(string(body), page.marker) {
				t.Errorf("unexpected browser page %s: %s", page.path, body)
			}
		}
	})
	t.Run("session, jobs and accounting", func(t *testing.T) {
		anonymous, _ := do(t, http.MethodGet, "/api/jobs?user=bob", "", nil, 401)
		if line := waitForLog(t, backendLog, anonymous.Get("X-Request-ID"), "http_request"); strings.Contains(line, `"username":`) {
			t.Fatalf("anonymous request logged a username: %s", line)
		}
		do(t, http.MethodGet, "/api/jobs/history", "", nil, 401)
		do(t, http.MethodGet, "/api/search?q=111", "", nil, 401)
		do(t, http.MethodGet, "/api/nodes", "", nil, 401)
		do(t, http.MethodGet, "/api/nodes/status", "", nil, 401)
		do(t, http.MethodGet, "/api/nodes/topology?name=node1", "", nil, 401)
		do(t, http.MethodGet, "/api/queues/hosts?queue=compute.q", "", nil, 401)
		do(t, http.MethodGet, "/api/queues/usage", "", nil, 401)
		do(t, http.MethodGet, "/api/metrics/history?kind=queue&name=compute.q", "", nil, 401)
		credentials := url.Values{"username": {"alice"}, "password": {"wrong"}}
		do(t, http.MethodPost, "/api/login", "", credentials, 403)
		do(t, http.MethodPost, "/api/login", "http://192.0.2.10:8001", credentials, 403)
		do(t, http.MethodPost, "/api/login", allowedOrigin, credentials, 401)
		credentials.Set("password", "fixture-password")
		header, _ := do(t, http.MethodPost, "/api/login?trace_test=log-query-marker", allowedOrigin, credentials, 204)
		_, profile := do(t, http.MethodGet, "/api/profile", "", nil, 200)
		if !strings.Contains(string(profile), `"profileEmail":"alice@example.org"`) || !strings.Contains(string(profile), `"email":{"address":"alice@example.org","source":"ldap"}`) {
			t.Fatalf("missing LDAP email: %s", profile)
		}
		ids := header.Values("X-Request-ID")
		if len(ids) != 1 || len(ids[0]) != 32 {
			t.Fatalf("expected one request ID, got %v", ids)
		}
		if _, err := hex.DecodeString(ids[0]); err != nil {
			t.Fatalf("invalid request ID: %v", err)
		}
		waitForLog(t, frontendLog, ids[0], "http_request")
		waitForLog(t, backendLog, ids[0], "http_request")
		if line := waitForLog(t, backendLog, ids[0], "ldap_login"); !strings.Contains(line, `"username":"alice"`) {
			t.Fatalf("successful LDAP login lacks verified username: %s", line)
		}
		if !strings.Contains(header.Get("Set-Cookie"), "HttpOnly") {
			t.Fatal("login did not set an HttpOnly session cookie")
		}

		throttled, throttleBody := do(t, http.MethodPost, "/api/login", allowedOrigin, credentials, http.StatusTooManyRequests)
		line := waitForLog(t, backendLog, throttled.Get("X-Request-ID"), "ldap_login")
		if !strings.Contains(line, `"result":"rate_limited"`) || !strings.Contains(line, `"scope":"ip"`) || strings.Contains(line, "fixture-password") {
			t.Fatal("missing or unsafe login limit event")
		}
		if throttled.Get("Retry-After") == "" || throttled.Get("Set-Cookie") != "" ||
			!strings.Contains(string(throttleBody), "login_rate_limited") {
			t.Fatalf("unexpected throttled response: %v %s", throttled, throttleBody)
		}
		do(t, http.MethodGet, "/api/jobs", "", nil, http.StatusOK)

		for _, metric := range []struct{ query, field string }{
			{"kind=queue&name=compute.q", `"used_slots":12`},
			{"kind=queue&name=compute.q&name=unreported.q&view=queue_slots", `"total_slots":24`},
			{"kind=node&name=node1.example.com", `"cpu_percent":31.25`},
		} {
			path := "/api/metrics/history?" + metric.query
			deadline := time.Now().Add(5 * time.Second)
			for {
				resp, err := client.Get(base + path)
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
				if resp.StatusCode == 200 && strings.Contains(string(body), metric.field) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s did not collect metrics: %d %s", path, resp.StatusCode, body)
				}
				time.Sleep(25 * time.Millisecond)
			}
		}
		for _, metric := range []struct{ view, count string }{
			{"node_cpu", `"total":128`},
			{"node_ram", `"total":1099511627776`},
		} {
			form := url.Values{"kind": {"node"}, "view": {metric.view}, "name": {"node1.example.com", "unreported.example.com"}}
			do(t, http.MethodPost, "/api/metrics/history", "", form, 403)
			_, body := do(t, http.MethodPost, "/api/metrics/history", allowedOrigin, form, 200)
			if !strings.Contains(string(body), metric.count) {
				t.Fatalf("unexpected %s history: %s", metric.view, body)
			}
			form.Set("mode", "separate")
			_, body = do(t, http.MethodPost, "/api/metrics/history", allowedOrigin, form, 200)
			if !strings.Contains(string(body), `"series":[{"name":"node1.example.com"`) ||
				strings.Contains(string(body), "unreported.example.com") || !strings.Contains(string(body), metric.count) {
				t.Fatalf("unexpected separate %s history: %s", metric.view, body)
			}
		}

		header, body := do(t, http.MethodGet, "/api/jobs?user=bob", "", nil, 200)
		if line := waitForLog(t, backendLog, header.Get("X-Request-ID"), "http_request"); !strings.Contains(line, `"username":"alice"`) {
			t.Fatalf("authenticated request lacks session username: %s", line)
		}
		var jobs []struct {
			ID   int
			Name string
		}
		decode(t, body, &jobs)
		if len(jobs) != 1 || jobs[0].ID != 42 || jobs[0].Name != "initial" || header.Get("X-AgeUI-Username") != "alice" {
			t.Fatalf("unexpected jobs or owner header: %s", body)
		}

		_, body = do(t, http.MethodGet, "/api/jobs/42", "", nil, 200)
		if !strings.Contains(string(body), "/fixture/job.sh") || strings.Contains(string(body), "PRIVATE") ||
			!strings.Contains(string(body), "node1=0,1:1,0") {
			t.Fatalf("unexpected job details: %s", body)
		}
		do(t, http.MethodGet, "/api/jobs/43", "", nil, 404)
		_, body = do(t, http.MethodGet, "/api/queues", "", nil, 200)
		var queues []string
		decode(t, body, &queues)
		if len(queues) != 1 || queues[0] != "compute.q" {
			t.Fatalf("unexpected queues: %s", body)
		}

		_, body = do(t, http.MethodGet, "/api/queues/hosts?queue=compute.q", "", nil, 200)
		var queueConfig struct {
			Hosts      []string
			Complete   bool
			Parameters map[string]string
		}
		decode(t, body, &queueConfig)
		if strings.Join(queueConfig.Hosts, ",") != "node1.example.com,node2.example.com" ||
			!queueConfig.Complete || queueConfig.Parameters["h_rt"] != "24:00:00,[node2.example.com=48:00:00]" ||
			queueConfig.Parameters["h_vmem"] != "64G" {
			t.Fatalf("unexpected queue configuration: %s", body)
		}

		do(t, http.MethodGet, "/api/queues/hosts?queue=missing.q", "", nil, 404)
		_, body = do(t, http.MethodGet, "/api/nodes/topology?name=node1", "", nil, 200)
		var topology struct {
			CPU   string
			InUse string `json:"in_use"`
			NUMA  string
		}
		decode(t, body, &topology)
		if topology.CPU != "SCTTCTTSCTTCTT" || topology.InUse != "ScttCTTSCTTCTT" || topology.NUMA != "[SCTTCTT][SCTTCTT]" {
			t.Fatalf("unexpected topology: %s", body)
		}
		do(t, http.MethodGet, "/api/nodes/topology?name=node1.other.example", "", nil, 404)

		_, body = do(t, http.MethodGet, "/api/nodes", "", nil, 200)
		var nodes []string
		decode(t, body, &nodes)
		if len(nodes) != 1 || nodes[0] != "node1.example.com" {
			t.Fatalf("unexpected execution nodes: %s", body)
		}

		nodeDeadline := time.Now().Add(5 * time.Second)
		for {
			_, body = do(t, http.MethodGet, "/api/nodes/status", "", nil, 200)
			if strings.Contains(string(body), `"m_mem_free":{"value":"515.747G","scope":"hc"}`) && strings.Contains(string(body), `"used_slots":8`) && strings.Contains(string(body), `"cpu_percent":31.25`) &&
				strings.Contains(string(body), `"complexes":{"m_core":"64","mem_free":"515.7G","swap_free":"52G","swap_used":"12G"}`) &&
				strings.Contains(string(body), `"load":"12.4"`) &&
				strings.Contains(string(body), `"extra_resources":{"gpu":{"value":"2","scope":"hc"},"license_eda":{"value":"3/10","scope":"gc"}}`) {
				break
			}
			if time.Now().After(nodeDeadline) {
				t.Fatalf("unexpected node metrics: %s", body)
			}
			time.Sleep(50 * time.Millisecond)
		}

		deadline := time.Now().Add(5 * time.Second)
		for {
			_, body = do(t, http.MethodGet, "/api/queues/usage", "", nil, 200)
			if strings.Contains(string(body), `"used_slots":12,"total_slots":24,"available_slots":10,"reserved_slots":2`) &&
				strings.Contains(string(body), `"count":2,"average_slots":3`) &&
				strings.Contains(string(body), `"total_bytes":1099511627776,"reported_hosts":1,"total_hosts":1`) &&
				strings.Contains(string(body), `"cpu":{"used_processors":40,"total_processors":128,"reported_hosts":1,"total_hosts":1`) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("unexpected queue slot counts: %s", body)
			}
			time.Sleep(50 * time.Millisecond)
		}

		_, body = do(t, http.MethodGet, "/api/queues/usage?summary=1", "", nil, 200)
		var queueOverview struct {
			Queues           []json.RawMessage `json:"queues"`
			CatalogAvailable bool              `json:"catalog_available"`
			SlotSnapshot     struct {
				UpdatedAt time.Time `json:"updated_at"`
				Stale     bool      `json:"stale"`
			} `json:"slot_snapshot"`
			Memory struct {
				TotalBytes    uint64 `json:"total_bytes"`
				ReportedHosts int    `json:"reported_hosts"`
			} `json:"memory"`
		}
		decode(t, body, &queueOverview)
		if len(queueOverview.Queues) != 1 || queueOverview.Memory.TotalBytes != 1<<40 ||
			queueOverview.Memory.ReportedHosts != 1 || !queueOverview.CatalogAvailable ||
			queueOverview.SlotSnapshot.Stale || queueOverview.SlotSnapshot.UpdatedAt.IsZero() {
			t.Fatalf("unexpected queue overview: %s", body)
		}

		type historyPage struct {
			Jobs []struct {
				ID    int
				Ended int64 `json:"end_time"`
			}
			Next       string `json:"next_cursor"`
			TotalPages int    `json:"total_pages"`
		}
		_, body = do(t, http.MethodGet, "/api/search?scope=history&q=111", "", nil, 200)
		var search historyPage
		decode(t, body, &search)
		if len(search.Jobs) != 1 || search.Jobs[0].ID != 111 {
			t.Fatalf("global history search: %s", body)
		}
		_, body = do(t, http.MethodGet, "/api/jobs/history?limit=10", "", nil, 200)
		var first, second historyPage
		decode(t, body, &first)
		if len(first.Jobs) != 10 || first.Jobs[0].ID != 111 || first.Jobs[0].Ended != ended || first.Next == "" || first.TotalPages != 2 {
			t.Fatalf("unexpected first history page: %s", body)
		}
		_, body = do(t, http.MethodGet, "/api/jobs/history?limit=10&cursor="+url.QueryEscape(first.Next), "", nil, 200)
		decode(t, body, &second)
		if len(second.Jobs) != 2 || second.Jobs[0].ID != 101 || second.Jobs[1].ID != 100 || second.Next != "" || second.TotalPages != 2 {
			t.Fatalf("unexpected second history page: %s", body)
		}
		_, body = do(t, http.MethodGet, "/api/jobs/history/111?submission_time=1796510000", "", nil, 200)
		if !strings.Contains(string(body), "ru_wallclock") {
			t.Fatalf("missing history detail: %s", body)
		}
		do(t, http.MethodGet, "/api/jobs/history/900?submission_time=1796510000", "", nil, 404)

		do(t, http.MethodPost, "/api/jobs/refresh", "", nil, 403)
		updateSnapshot(t, root)
		_, body = do(t, http.MethodPost, "/api/jobs/refresh", allowedOrigin, nil, 200)
		if !strings.Contains(string(body), "updated") {
			t.Fatalf("refresh used an old snapshot: %s", body)
		}
		do(t, http.MethodPost, "/api/logout", allowedOrigin, nil, 204)
		do(t, http.MethodGet, "/api/jobs", "", nil, 401)
	})
	t.Run("backend unavailable", func(t *testing.T) {
		checkMetrics(t, backMetrics, "ageui_tls_enabled 0", `ageui_grid_engine_commands_total{cluster="integration",command="qstat"}`, `ageui_csrf_rejected_total{cluster="integration",reason="missing_origin"}`, `ageui_access_denied_total{cluster="integration",operation="session"}`)
		checkMetrics(t, backMetrics, "ageui_ldap_request_duration_seconds_count", `ageui_auth_attempts_total{cluster="integration",result="success"} 1`, `ageui_db_up{cluster="integration",pool="metrics"} 1`, "ageui_db_sqlite_size_bytes", "ageui_http_rate_limited_total 1")
		stopBackend()
		do(t, http.MethodGet, "/healthz", "", nil, 200)
		do(t, http.MethodGet, "/api/healthz", "", nil, 502)
		checkMetrics(t, frontMetrics, "ageui_proxy_errors_total", "ageui_http_request_duration_seconds_count")
		do(t, http.MethodGet, "/metrics", "", nil, 404)
		header, body := do(t, http.MethodGet, "/api/jobs", "", nil, 502)
		var failure map[string]string
		decode(t, body, &failure)
		if !strings.HasPrefix(header.Get("Content-Type"), "application/json") || failure["code"] != "api_unavailable" {
			t.Fatalf("unexpected proxy error: %s", body)
		}
	})
}

func decode(t *testing.T, body []byte, target any) {
	t.Helper()
	if err := json.Unmarshal(body, target); err != nil {
		t.Fatalf("invalid JSON: %v: %s", err, body)
	}
}

func TestAgeUIThroughHTTPSFrontend(t *testing.T) {
	backend, frontend := build(t, "backend"), build(t, "frontend")
	for _, mode := range []string{"starttls", "ldaps"} {
		t.Run(mode, func(t *testing.T) { testHTTPS(t, backend, frontend, mode) })
	}
}

func testHTTPS(t *testing.T, backend, frontend, mode string) {
	root := gridEngineFixture(t, time.Now().Unix())
	dir, certificate, roots := testTLS(t)
	ldapURL := startDirectory(t, mode, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}})
	backendAddr := serviceAddress(t)
	frontendAddr := serviceAddress(t)
	origin := "https://" + frontendAddr
	t.Setenv("AGEUI_ACCESS_URL", origin)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	defer client.CloseIdleConnections()
	var err error
	writeFixture(t, root, "bin/lx-amd64/qdel", `#!/bin/sh
test "$#" = 1 && test "$1" = 42
`, 0o700)
	backMetrics, frontMetrics := serviceAddress(t), serviceAddress(t)
	_, backendLog := start(t, backend, "--prometheus-enable", "--prometheus-listen", backMetrics, "--listen", backendAddr,
		"--ldap-uri", ldapURL, "--ldap-user-dn", "uid={username},ou=people,dc=example,dc=org",
		"--sge-root", root, "--sge-cell", "default", "--use-tls=true", "--db-driver=none",
		"--ldap-ca-file", filepath.Join(dir, "ca.pem"), "--tls-cert-file", filepath.Join(dir, "cert.pem"), "--tls-key-file", filepath.Join(dir, "key.pem"))
	t.Setenv("AGEUI_TLS_ENABLE", "true")
	t.Setenv("AGEUI_HSTS_ENABLE", "true")
	t.Setenv("AGEUI_TLS_ADDRESS", frontendAddr)
	t.Setenv("AGEUI_TLS_CERT_FILE", filepath.Join(dir, "cert.pem"))
	t.Setenv("AGEUI_TLS_KEY_FILE", filepath.Join(dir, "key.pem"))
	start(t, frontend, "--prometheus-enable", "--prometheus-listen", frontMetrics, "--backend-url", "https://"+backendAddr, "--backend-ca-file", filepath.Join(dir, "ca.pem"))
	client.Timeout = 2 * time.Second
	client.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	waitForHTTPWithClient(t, client, origin+"/login", http.StatusOK)
	waitForHTTPWithClient(t, client, origin+"/api/jobs", http.StatusUnauthorized)

	form := url.Values{"username": {"alice"}, "password": {"fixture-password"}}
	login := func(requestOrigin string, want int) []*http.Cookie {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, origin+"/api/login", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", requestOrigin)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("login from %s returned %d, want %d: %s", requestOrigin, resp.StatusCode, want, body)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("login response missing no-store")
		}
		return resp.Cookies()
	}
	// The same server must reject a directory whose certificate is not trusted.
	otherDir, _, _ := testTLS(t)
	otherCA := filepath.Join(otherDir, "ca.pem")
	otherAddr := serviceAddress(t)
	stop, _ := start(t, backend, "--listen", otherAddr, "--ldap-uri", ldapURL,
		"--ldap-user-dn", "uid={username},ou=people,dc=example,dc=org", "--sge-root", root, "--sge-cell", "default",
		"--use-tls=true", "--db-driver=none", "--ldap-ca-file", otherCA,
		"--tls-cert-file", filepath.Join(dir, "cert.pem"), "--tls-key-file", filepath.Join(dir, "key.pem"))
	waitForHTTPWithClient(t, client, "https://"+otherAddr+"/api/jobs", http.StatusUnauthorized)
	invalid, err := http.NewRequest(http.MethodPost, "https://"+otherAddr+"/api/login", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	invalid.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	invalid.Header.Set("Origin", origin)
	rejected, err := client.Do(invalid)
	if err != nil {
		t.Fatal(err)
	}
	rejected.Body.Close()
	if rejected.StatusCode != http.StatusServiceUnavailable || len(rejected.Cookies()) != 0 {
		t.Fatal("untrusted LDAP certificate was not rejected")
	}
	stop()
	// A frontend with an unrelated CA must not proxy over plaintext.
	wrongAddr := serviceAddress(t)
	stop, _ = start(t, frontend, "--tls-address", wrongAddr, "--backend-url", "https://"+backendAddr, "--backend-ca-file", otherCA)
	waitForHTTPWithClient(t, client, "https://"+wrongAddr+"/api/jobs", http.StatusBadGateway)
	stop()
	login("http://"+frontendAddr, http.StatusForbidden)
	cookies := login(origin, http.StatusNoContent)
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	expiry := strconv.FormatFloat(float64(leaf.NotAfter.Unix()), 'g', -1, 64)
	for _, addr := range []string{backMetrics, frontMetrics} {
		checkMetrics(t, addr, "ageui_tls_enabled 1", "ageui_tls_certificate_expiry_timestamp_seconds "+expiry+"\n")
	}
	if len(cookies) != 1 || cookies[0].Name != "ageui_session" || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatal("HTTPS sign-in did not set a Secure, HttpOnly session cookie")
	}
	resp, err := client.Get(origin + "/api/jobs")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("jobs response missing no-store")
	}
	if resp.Header.Get("Strict-Transport-Security") != "max-age=31536000" || len(resp.Header.Values("X-Content-Type-Options")) != 1 || resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("unexpected HTTPS API security headers: %v", resp.Header)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-AgeUI-Username") != "alice" {
		t.Fatalf("HTTPS jobs request returned %d for %q", resp.StatusCode, resp.Header.Get("X-AgeUI-Username"))
	}
	request, err := http.NewRequest(http.MethodPost, origin+"/api/jobs/42/actions",
		strings.NewReader(`{"action":"cancel","name":"initial"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", origin)
	action, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer action.Body.Close()
	if action.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(action.Body)
		t.Fatalf("HTTPS job cancellation returned %d: %s", action.StatusCode, body)
	}
	entry := waitForLog(t, backendLog, action.Header.Get("X-Request-ID"), "grid_engine_job_action")
	if !strings.Contains(entry, `"username":"alice"`) || !strings.Contains(entry, `"action":"cancel"`) ||
		!strings.Contains(entry, `"result":"success"`) {
		t.Fatalf("unexpected job action audit: %s", entry)
	}
}

func build(t *testing.T, component string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ageui-"+component)
	args := []string{"build", "-mod=readonly", "-o", path}
	if component == "agent" {
		args = append(args, "-tags=ageui_agent")
		component = "backend"
	}
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), append(args, "./"+component)...)
	cmd.Dir = ".."
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building %s: %v\n%s", component, err, output)
	}
	return path
}

func start(t *testing.T, binary string, args ...string) (func(), string) {
	t.Helper()
	log, err := os.CreateTemp(t.TempDir(), "service-*.log")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, args...)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		_ = log.Close()
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = log.Close()
	}
	t.Cleanup(func() {
		stop()
		if t.Failed() {
			output, _ := os.ReadFile(log.Name())
			t.Logf("%s:\n%s", filepath.Base(binary), output)
		}
	})
	return stop, log.Name()
}

func waitForLog(t *testing.T, path, id, message string) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "log-query-marker") {
			t.Fatal("request query string appeared in logs")
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, `"request_id":"`+id+`"`) && strings.Contains(line, `"msg":"`+message+`"`) {
				return line
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing log event %q for request %s", message, id)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForHTTP(t *testing.T, endpoint string, status int) {
	t.Helper()
	waitForHTTPWithClient(t, &http.Client{Timeout: 250 * time.Millisecond}, endpoint, status)
}

func waitForHTTPWithClient(t *testing.T, client *http.Client, endpoint string, status int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		resp, err := client.Get(endpoint)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == status {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("%s did not become ready", endpoint)
}

func checkMetrics(t *testing.T, addr string, expected ...string) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + addr + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("metrics: HTTP %d: %v", resp.StatusCode, err)
	}
	text := string(data)
	for _, want := range expected {
		if !strings.Contains(text, want) {
			t.Errorf("missing metric %q", want)
		}
	}
	for _, secret := range []string{"fixture-password", "log-query-marker", "alice", "/api/jobs/42"} {
		if strings.Contains(text, secret) {
			t.Error("metrics contain private request information")
		}
	}
}
