package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ageui/internal/gridengine"
)

func TestAgentIdentity(t *testing.T) {
	host, _ := os.Hostname()
	for id, want := range map[string]string{"": host, "a.1-x": "a.1-x", "../node": "", "a b": "", strings.Repeat("x", 129): ""} {
		if got, err := resolveAgentID(id); got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q, %v", id, got, err)
		}
	}
}

func probeFixture(t *testing.T) (*gridAgent, func(string, string)) {
	t.Helper()
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write("default/common/bootstrap", "qmaster_spool_dir spool/qmaster")
	write("bin/qstat", "#!/bin/sh\n[ \"$*\" = -help ] && echo 'SGE 8.1.9'\n")
	write("bin/qconf", "#!/bin/sh\n[ \"$*\" = -sm ]\n")
	write("bin/qhost", "#!/bin/sh\nexit 0\n")
	return &gridAgent{root: root, cell: "default", cluster: "test", id: "a", runID: "run", clients: &gridengine.Installation{Bin: filepath.Join(root, "bin")}, slots: make(chan struct{}, 1), certificate: &x509.Certificate{NotAfter: time.Now().Add(60 * 24 * time.Hour)}}, write
}

func TestAgentReadiness(t *testing.T) {
	a, write := probeFixture(t)
	peer := &x509.Certificate{NotAfter: time.Now().Add(time.Hour)}
	check := func() agentHealth { return a.probe(t.Context(), peer) }
	h := check()
	if !h.Ready || !h.Qmaster || h.Accounting != "absent" || !h.ExpiringSoon || h.ClientVersion != "SGE 8.1.9" || slices.Contains(h.Operations, "cancel") || h.Limits.Concurrent != 1 {
		t.Fatalf("%+v", h)
	}
	if slices.Contains(h.Operations, "quotas") {
		t.Fatal("advertised absent qquota")
	}
	write("bin/qquota", "#!/bin/sh\nexit 0\n")
	if h = check(); !h.Ready || !slices.Contains(h.Operations, "quotas") {
		t.Fatal(h)
	}
	write("default/common/accounting", "")
	if h = check(); !h.Ready || h.Accounting != "readable" {
		t.Fatal(h)
	}
	write("bin/qconf", "#!/bin/sh\nexit 1\n")
	if h = check(); h.Ready || h.Qmaster || !h.Alive || !h.Clients["qconf"] {
		t.Fatal(h)
	}
	write("bin/qconf", "#!/bin/sh\nexit 0\n")
	a.grants = map[string]bool{"jobs": true}
	if h = check(); h.Ready || !h.Qmaster || !slices.Contains(h.Operations, "cancel") || h.Clients["qdel"] {
		t.Fatal(h)
	}
	a.grants = nil
	peer.NotAfter = time.Now().Add(-time.Hour)
	if h = check(); h.Ready || !h.Qmaster {
		t.Fatal(h)
	}
	peer.NotAfter = a.certificate.NotAfter
	write("default/common/bootstrap", "")
	if h = check(); h.Ready || h.Configuration || h.ExpiringSoon {
		t.Fatal(h)
	}
	write("default/common/bootstrap", "ok")
	path := filepath.Join(a.root, "default/common/accounting")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
	if h = check(); h.Ready || h.Accounting != "unavailable" {
		t.Fatal(h)
	}
}

func TestAgentProbeIsolation(t *testing.T) {
	a, write := probeFixture(t)
	post := func(op, protocol string, verified bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/"+op, strings.NewReader(`{"Cluster":"test","Cell":"default"}`))
		req.Header.Set("Content-Type", "application/json")
		if protocol != "" {
			req.Header.Set(agentProtocolHeader, protocol)
		}
		if verified {
			chain := []*x509.Certificate{a.certificate}
			req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{chain}, PeerCertificates: chain}
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, req)
		return w
	}
	if w := post("health", "", false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := post("root", "2", true); w.Code != 426 {
		t.Fatal(w.Code)
	}
	if w := post("root", "", true); w.Code != 200 || w.Header().Get(agentProtocolHeader) != "1" {
		t.Fatal(w.Code)
	}
	a.slots <- struct{}{}
	if w := post("live", "1", true); w.Code != 200 || w.Body.String() != `{"alive":true}` {
		t.Fatal(w.Code)
	}
	if w := post("health", "1", true); w.Code != 503 {
		t.Fatal(w.Code)
	}
	<-a.slots
	write("bin/qconf", "#!/bin/sh\nexec /bin/sleep 15\n")
	started := time.Now()
	w := post("health", "1", true)
	var h agentHealth
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &h) != nil || h.Qmaster || h.Ready || !h.Alive || time.Since(started) > agentProbeTimeout+time.Second {
		t.Fatalf("timeout status %d after %v", w.Code, time.Since(started))
	}
}

func TestAgentClientProtocol(t *testing.T) {
	for _, version := range []string{"", "1", "2"} {
		t.Run("version"+version, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(agentProtocolHeader) != "1" {
					t.Error("missing protocol")
				}
				if version != "" {
					w.Header().Set(agentProtocolHeader, version)
				}
				json.NewEncoder(w).Encode("/fixture")
			}))
			defer server.Close()
			c := agentClient{http: server.Client(), origin: server.URL}
			var root string
			err := c.get(context.Background(), "root", &root)
			if version == "2" {
				if err == nil || root != "" {
					t.Fatal("accepted incompatible agent")
				}
			} else if err != nil || root != "/fixture" {
				t.Fatal(err, root)
			}
		})
	}
}
