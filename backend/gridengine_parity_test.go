package main

import (
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"

	"ageui/internal/gridengine"
)

// Exercise the v1 transport with the same client scripts and spool on both sides.
func TestGridEngineSnapshotParity(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.Abs("../tests/testdata/grid-engine")
	if err != nil {
		t.Fatal(err)
	}
	local, err := newGridEngine(ctx, root, "default", 2)
	if err != nil {
		t.Fatal(err)
	}
	clients, err := gridengine.Discover(ctx, root, "default")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(&gridAgent{clients: clients, root: root, cell: "default", cluster: "fixture", slots: make(chan struct{}, 2)})
	defer server.Close()
	remote := &gridEngine{qstat: "/remote/qstat", remote: &agentClient{http: server.Client(), origin: server.URL, cluster: "fixture", cell: "default"}}
	extras := []string{"gpu", "license_eda"}
	for name, query := range map[string]func(*gridEngine) (any, error){
		"quotas":  func(g *gridEngine) (any, error) { return g.userQuotas(ctx, "alice") },
		"jobs":    func(g *gridEngine) (any, error) { return g.jobs(ctx) },
		"details": func(g *gridEngine) (any, error) { return g.jobDetails(ctx, 42) },
		"usage":   func(g *gridEngine) (any, error) { return g.queueUsage(ctx) },
		"nodes": func(g *gridEngine) (any, error) {
			return g.nodeStatus(ctx, gridengine.NodeQueryResources("", extras), extras)
		},
		"catalog-queues": func(g *gridEngine) (any, error) {
			return g.catalog(ctx, root, "default", "catalog-queues", gridengine.ReadQueues)
		},
		"catalog-nodes": func(g *gridEngine) (any, error) {
			return g.catalog(ctx, root, "default", "catalog-nodes", gridengine.ReadNodes)
		},
		"membership": func(g *gridEngine) (any, error) {
			if g.remote == nil {
				return gridengine.ReadQueueHostMembership(root, "default")
			}
			var result map[string]queueHostMembership
			err := g.remote.get(ctx, "membership", &result)
			return result, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			want, err := query(local)
			if err != nil {
				t.Fatal(err)
			}
			got, err := query(remote)
			if err != nil {
				t.Fatal(err)
			}
			if reflect.ValueOf(want).Len() == 0 || !reflect.DeepEqual(got, want) {
				t.Fatalf("local=%+v remote=%+v", want, got)
			}
		})
	}
}
