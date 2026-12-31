package main

import (
	"bytes"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAgentConfiguration(t *testing.T) {
	c := agentConfig{mode: "remote", ca: "ca", cert: "client", key: "key"}
	for _, origin := range []string{"", "http://host", "https://user@host", "https://host/path", "https://host?key=value", "https://host#fragment"} {
		c.url = origin
		if c.validate() == nil {
			t.Errorf("accepted %q", origin)
		}
	}
	c.url = "https://agent.example.org:9443"
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	c.mode = "local"
	if c.validate() == nil {
		t.Fatal("ignored remote settings in local mode")
	}
}

func TestAgentOperations(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		op   string
	}{
		{"qquota", []string{"-xml", "-u", "alice"}, "quotas"},
		{"qquota", []string{"-xml", "-u", "*"}, ""},
		{"qquota", []string{"-xml", "-u", "alice,bob"}, ""},
		{"qquota", []string{"-xml", "-u", "-help"}, ""},
		{"qstat", []string{"-xml", "-u", "*", "-s", "ho"}, "holds"},
		{"qhost", []string{"-xml", "-q", "-j", "-h", "n1.example.org"}, "allocation"},
		{"qconf", []string{"-mattr", "queue", "slots", "[host=4]", "all.q"}, "queue-setting"},
		{"qconf", []string{"-rattr", "queue", "user_lists", "a,b,[host=c]", "all.q"}, "queue-list"},
		{"qmod", []string{"-d", "a.q@n1,a.q@n2"}, "queue-state"},
		{"qdel", []string{"42", "-t", "2-5:2"}, "cancel-tasks"},
		{"qalter", []string{"-p", "-10", "42"}, "set-priority"},
		{"qconf", []string{"-am", "alice"}, "role"},
		{"qconf", []string{"-mattr", "queue", "shell", "/bin/sh", "all.q"}, ""},
		{"qconf", []string{"-am", "-help"}, ""},
		{"qconf", []string{"-sq", "../all.q"}, ""},
		{"qmod", []string{"-d", "*@*"}, ""},
		{"qdel", []string{"-u", "*"}, ""},
		{"qdel", []string{"42,43"}, ""},
		{"qconf", []string{"-mattr", "queue", "slots", "[host=0]", "all.q"}, ""},
		{"qdel", []string{"99999999999999999999999"}, ""},
		{"qalter", []string{"-p", "9999", "42"}, ""},
		{"qhold", []string{"-h", "u", "42.3-1"}, ""},
		{"sh", []string{"-c", "id"}, ""},
	} {
		op, args, err := agentCommand(tc.name, tc.args)
		if op != tc.op || (err != nil) != (tc.op == "") {
			t.Errorf("%s %v: got %q %v", tc.name, tc.args, op, err)
		}
		if op != "" {
			a := gridAgent{}
			for _, rule := range agentOperations {
				if rule.name == op && rule.grant != "" {
					if _, err := a.dispatch(t.Context(), op, agentRequest{Args: args}); !errors.Is(err, errAgentDenied) {
						t.Errorf("default grants allowed %s", op)
					}
				}
			}
		}
	}
}

func TestAgentAccounting(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "default", "common", "accounting")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Repeat([]byte{0xff}, agentChunk+123)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	a := &gridAgent{root: root, cell: "default", cluster: "test", slots: make(chan struct{}, 1)}
	server := httptest.NewTLSServer(a)
	defer server.Close()
	c := &agentClient{http: server.Client(), origin: server.URL, cluster: "test", cell: "default"}
	f, err := c.open(t.Context(), "ignored")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data := make([]byte, len(raw)+1)
	n, err := f.ReadAt(data, 0)
	if n != len(raw) || err != io.EOF || !bytes.Equal(raw, data[:n]) {
		t.Fatalf("range: %d %v", n, err)
	}
	before, _ := f.Stat()
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ReadAt(data[:1], 0); err == nil {
		t.Fatal("accepted rotated file")
	}
	after, err := c.stat(t.Context(), path)
	if err != nil || sameAccounting(before, after) {
		t.Fatalf("rotation: %v", err)
	}
	for _, request := range []agentRequest{{Offset: -1, Length: 1}, {Length: agentChunk + 1}, {Offset: int64(len(raw)), Length: 1}} {
		request.Generation = after.(agentInfo).Generation
		if _, err = c.call(t.Context(), "accounting-read", request, agentChunk); err == nil {
			t.Fatal("accepted invalid range")
		}
	}
}
