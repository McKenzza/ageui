//go:build integration

package tests

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Direct requests to each frontend model the routing decisions of a load balancer.
// The backends share only the source cluster and directory, never writable files.
func TestReplicaFailover(t *testing.T) {
	backend, frontend := build(t, "backend"), build(t, "frontend")
	root, ldap := gridEngineFixture(t, time.Now().Unix()), startLDAP(t)
	startBackend := func(addr, dir string) func() {
		stop, _ := start(t, backend, "--listen", addr, "--access-url", allowedOrigin,
			"--ldap-uri", ldap, "--ldap-user-dn", "uid={username},ou=people,dc=example,dc=org", "--use-tls=false",
			"--sge-root", root, "--sge-cell", "default", "--db-driver=sqlite", "--db-sqlite-path", filepath.Join(dir, "metrics.sqlite"),
			"--metrics-write", "--history-archive-dir", filepath.Join(dir, "archive"), "--metrics-cluster-id=integration")
		waitForHTTP(t, "http://"+addr+"/api/jobs", 401)
		return stop
	}
	proxy := func(addr string) (string, func()) {
		listen := serviceAddress(t)
		stop, _ := start(t, frontend, "--listen", listen, "--backend-url", "http://"+addr, "--tls-enable=false", "--access-url", allowedOrigin)
		base := "http://" + listen
		waitForHTTP(t, base+"/api/jobs", 401)
		return base, stop
	}
	addrA, dirA := serviceAddress(t), t.TempDir()
	stopA := startBackend(addrA, dirA)
	addrB := serviceAddress(t)
	startBackend(addrB, t.TempDir())
	first, stopFirst := proxy(addrA)
	second, _ := proxy(addrA)
	standby, _ := proxy(addrB)
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	login := func(base string) *http.Cookie {
		t.Helper()
		form := url.Values{"username": {"alice"}, "password": {"fixture-password"}}
		r, err := http.NewRequest("POST", base+"/api/login", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Origin", allowedOrigin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 204 || len(resp.Cookies()) != 1 {
			t.Fatalf("login: HTTP %d", resp.StatusCode)
		}
		return resp.Cookies()[0]
	}
	get := func(base, path string, cookie *http.Cookie, want int) ([]byte, error) {
		r, err := http.NewRequest("GET", base+path, nil)
		if err != nil {
			return nil, err
		}
		r.AddCookie(cookie)
		resp, err := client.Do(r)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			return nil, fmt.Errorf("%s%s returned %d, want %d", base, path, resp.StatusCode, want)
		}
		return io.ReadAll(resp.Body)
	}
	check := func(base, path string, cookie *http.Cookie, want int) []byte {
		t.Helper()
		body, err := get(base, path, cookie, want)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	history := func(base string, cookie *http.Cookie) {
		t.Helper()
		var status struct{ State string }
		deadline := time.Now().Add(10 * time.Second)
		for {
			decode(t, check(base, "/api/jobs/history/import", cookie, 200), &status)
			if status.State == "ready" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("archive state %s", status.State)
			}
			time.Sleep(100 * time.Millisecond)
		}
		var page struct{ Jobs []struct{ ID int } }
		decode(t, check(base, "/api/jobs/history?limit=20", cookie, 200), &page)
		if len(page.Jobs) != 12 {
			t.Fatalf("got %d archived jobs", len(page.Jobs))
		}
		for i, j := range page.Jobs {
			if j.ID != 111-i {
				t.Fatalf("unexpected archived job %d", j.ID)
			}
		}
		check(base, "/api/jobs/history/111?submission_time=1796510000", cookie, 200)
	}
	a, b := login(first), login(standby)
	history(first, a)
	history(standby, b)
	check(standby, "/api/jobs", a, 401)
	check(first, "/api/jobs", b, 401)
	t.Log("both archives ready with 12 jobs each; cross-backend sessions rejected (401)")
	burst := func() {
		t.Helper()
		const count = 40
		results := make(chan error, count)
		for i := 0; i < count; i++ {
			base, cookie := second, a
			if i%2 == 1 {
				base, cookie = standby, b
			}
			go func() {
				body, err := get(base, "/api/jobs", cookie, 200)
				if err == nil {
					var jobs []struct{ ID int }
					if json.Unmarshal(body, &jobs) != nil || len(jobs) != 1 || jobs[0].ID != 42 {
						err = fmt.Errorf("invalid job snapshot from %s", base)
					}
				}
				results <- err
			}()
		}
		for range count {
			if err := <-results; err != nil {
				t.Error(err)
			}
		}
	}
	burst()
	stopFirst()
	check(second, "/api/jobs", a, 200)
	t.Log("frontend A1 stopped; session accepted by frontend A2 (200)")
	stopA()
	check(second, "/api/jobs", a, 502)
	check(standby, "/api/jobs", a, 401)
	check(standby, "/api/jobs", b, 200)
	history(standby, login(standby))
	t.Log("backend A stopped; A2 returned 502; B served its session and accepted a new login")
	startBackend(addrA, dirA)
	check(second, "/api/jobs", a, 401)
	a = login(second)
	history(second, a)
	burst()
	t.Log("backend A restarted; old cookie rejected, archive intact; 40 concurrent reads before and 40 after restart")
}
