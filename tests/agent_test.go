//go:build integration

package tests

import (
	"crypto/tls"
	"net/http"
	"strings"
	"testing"
	"time"
)

func startGridAgent(t *testing.T, root string) []string {
	t.Helper()
	dir, _, roots := testTLS(t)
	addr := serviceAddress(t)
	origin := "https://" + addr
	start(t, build(t, "agent"), "--sge-root", root, "--sge-cell=default", "--listen", addr, "--ca", dir+"/ca.pem", "--cert", dir+"/cert.pem", "--key", dir+"/key.pem", "--client-name=backend.test", "--cluster-id=integration")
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
		if res, err := client(identity).Get(origin + "/v1/root"); err == nil {
			res.Body.Close()
			t.Fatalf("agent accepted %q", identity)
		}
	}
	for op, payload := range map[string]string{
		"jobs":   `{"Cluster":"other","Cell":"default","Args":["*"]}`,
		"root":   `{"Cluster":"integration","Cell":"other"}`,
		"cancel": `{"Cluster":"integration","Cell":"default","Args":["42"]}`,
		"exec":   `{"Cluster":"integration","Cell":"default"}`,
		"queue":  `{"Cluster":"integration","Cell":"default","Args":["-help"]}`,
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
	return []string{"--gridengine-mode=remote", "--agent-url", origin, "--agent-ca", dir + "/ca.pem", "--agent-cert", dir + "/backend.test.pem", "--agent-key", dir + "/backend.test.key"}
}
