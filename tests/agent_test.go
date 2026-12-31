//go:build integration

package tests

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func startGridAgent(t *testing.T, root string) []string {
	t.Helper()
	dir, _, roots := testTLS(t)
	addr := serviceAddress(t)
	origin := "https://" + addr
	metrics := serviceAddress(t)
	start(t, build(t, "agent"), "--sge-root", root, "--sge-cell=default", "--listen", addr, "--ca", dir+"/ca.pem", "--cert", dir+"/cert.pem", "--key", dir+"/key.pem", "--client-name=backend.test", "--cluster-id=integration", "--agent-id=fixture-1", "--prometheus-enable", "--prometheus-listen", metrics)
	client := func(name string) *http.Client {
		conf := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}
		if name != "" {
			pair, err := tls.LoadX509KeyPair(dir+"/"+name+".pem", dir+"/"+name+".key")
			if err != nil {
				t.Fatal(err)
			}
			conf.Certificates = []tls.Certificate{pair}
		}
		return &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{TLSClientConfig: conf}}
	}
	trusted := client("backend.test")
	waitForHTTPWithClient(t, trusted, origin+"/v1/root", 404)
	for _, identity := range []string{"", "other.test"} {
		if res, err := client(identity).Post(origin+"/v1/health", "application/json", strings.NewReader(`{"Cluster":"integration","Cell":"default"}`)); err == nil {
			res.Body.Close()
			t.Fatalf("agent accepted %q", identity)
		}
	}
	for op, payload := range map[string]string{
		"snapshot": `{"Cluster":"integration","Cell":"default","Args":["jobs"]}`,
		"refresh":  `{"Cluster":"integration","Cell":"default","Args":["jobs"]}`,
		"health":   `{"Cluster":"other","Cell":"default"}`,
		"live":     `{"Cluster":"integration","Cell":"other"}`,
		"jobs":     `{"Cluster":"other","Cell":"default","Args":["*"]}`,
		"root":     `{"Cluster":"integration","Cell":"other"}`,
		"cancel":   `{"Cluster":"integration","Cell":"default","Args":["42"]}`,
		"exec":     `{"Cluster":"integration","Cell":"default"}`,
		"queue":    `{"Cluster":"integration","Cell":"default","Args":["-help"]}`,
	} {
		res, err := trusted.Post(origin+"/v1/"+op, "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Fatalf("%s: got %d", op, res.StatusCode)
		}
	}
	for _, op := range []string{"live", "health"} {
		res, err := trusted.Post(origin+"/v1/"+op, "application/json", strings.NewReader(`{"Cluster":"integration","Cell":"default"}`))
		if err != nil {
			t.Fatal(err)
		}
		var status struct {
			Alive, Ready, Qmaster            bool
			Mode                             string `json:"collector_mode"`
			ID                               string `json:"agent_id"`
			RunID                            string `json:"run_id"`
			Version, Protocol, Cluster, Cell string
			Operations                       []string
			ClientExpires                    time.Time `json:"client_expires"`
			ServerExpires                    time.Time `json:"server_expires"`
		}
		err = json.NewDecoder(res.Body).Decode(&status)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 || !status.Alive || res.Header.Get("AgeUI-Agent-Protocol") != "1" {
			t.Fatalf("%s: %v %+v", op, err, status)
		}
		// The fixture omits qconf and a live qmaster. Legacy v1 reads still work.
		if op == "health" && (status.Mode != "passive" || status.Ready || status.Qmaster || status.ID != "fixture-1" || status.RunID == "" || status.Version == "" || status.Protocol != "1" || status.Cluster != "integration" || status.Cell != "default" || status.ClientExpires.IsZero() || status.ServerExpires.IsZero() || !slices.Contains(status.Operations, "jobs") || slices.Contains(status.Operations, "cancel")) {
			t.Fatalf("health: %+v", status)
		}
	}
	metricsURL := "http://" + metrics
	waitForHTTPWithClient(t, trusted, origin+"/metrics", 404)
	httpClient := &http.Client{Timeout: 3 * time.Second}
	waitForHTTPWithClient(t, httpClient, metricsURL+"/v1/health", 404)
	res, err := httpClient.Get(metricsURL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil || res.StatusCode != 200 || !strings.Contains(string(data), `ageui_agent_qmaster_up{agent="fixture-1",cell="default",cluster="integration"} 0`) || strings.Contains(string(data), `role="client"} NaN`) {
		t.Fatalf("agent metrics status=%d err=%v", res.StatusCode, err)
	}
	return []string{"--gridengine-mode=remote", "--agent-url", origin, "--agent-ca", dir + "/ca.pem", "--agent-cert", dir + "/backend.test.pem", "--agent-key", dir + "/backend.test.key"}
}

// Both agents see one synthetic cluster and the same append-only accounting.
func startHAAgents(t *testing.T, root, cluster string, coordinated bool) ([]string, func(), func() bool) {
	t.Helper()
	dir, _, roots := testTLS(t)
	pair, err := tls.LoadX509KeyPair(dir+"/backend.test.pem", dir+"/backend.test.key")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{pair}}}}
	defer client.CloseIdleConnections()
	writeFixture(t, root, "default/common/bootstrap", "qmaster_spool_dir spool/qmaster\n", 0600)
	writeFixture(t, root, "bin/lx-amd64/qconf", `#!/bin/sh
case "$1" in
 -sm|-so) echo maintainer ;;
 -sc|-shgrpl) exit 0 ;;
 -sql) echo compute.q ;;
 -sq) printf 'qname compute.q\nhostlist node1.example.com node2.example.com\n' ;;
 *) exit 1 ;;
esac
`, 0755)
	binary := build(t, "agent")
	var origins []string
	var stopPrimary func()
	for _, mode := range []string{"active", "standby"} {
		addr := serviceAddress(t)
		buffer := ""
		collector := mode
		if coordinated {
			collector = "coordinated"
		}
		if mode == "active" || coordinated {
			buffer = t.TempDir() + "/buffer"
		}
		stop, _ := start(t, binary, "--metric-buffer-dir", buffer, "--accounting-journal-dir", buffer, "--sge-root", root, "--sge-cell=default", "--listen", addr, "--ca", dir+"/ca.pem", "--cert", dir+"/cert.pem", "--key", dir+"/key.pem", "--client-name=backend.test", "--cluster-id", cluster, "--agent-id", mode, "--collector-mode", collector, "--allow-writes=queues", "--allow-actions=queue-state:-d", "--allow-queues=compute.q", "--node-extra-complexes=gpu,license_eda")
		if mode == "active" {
			stopPrimary = stop
		}
		origin := "https://" + addr
		waitForHTTPWithClient(t, client, origin+"/v1/root", 404)
		if coordinated && mode == "active" {
			body, _ := json.Marshal(map[string]string{"Cluster": cluster, "Cell": "default"})
			for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
				resp, err := client.Post(origin+"/v1/root", "application/json", strings.NewReader(string(body)))
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode == 200 {
					break
				}
				if time.Now().After(end) {
					t.Fatal("initial lease unavailable")
				}
			}
		}
		origins = append(origins, origin)
	}
	return []string{"--node-extra-complexes=gpu,license_eda", "--gridengine-mode=remote", "--agent-urls", strings.Join(origins, ","), "--agent-ca", dir + "/ca.pem", "--agent-cert", dir + "/backend.test.pem", "--agent-key", dir + "/backend.test.key"}, stopPrimary, func() bool {
		body, _ := json.Marshal(map[string]string{"Cluster": cluster, "Cell": "default"})
		resp, err := client.Post(origins[0]+"/v1/metrics", "application/json", strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var batch struct{ Token string }
		if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&batch) != nil {
			t.Fatal("agent metric batch", resp.Status)
		}
		return batch.Token != ""
	}
}
