package main

import (
	"context"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// These lists record explicit membership only. The cached copy used for
// profiles never authorizes an administrative action on its own.
type gridRoles struct {
	managers, operators map[string]bool
}

func (roles *gridRoles) role(owner string) string {
	if roles == nil || roles.managers == nil {
		return "unknown"
	}
	if roles.managers[owner] {
		return "manager"
	}
	if roles.operators == nil {
		return "unknown"
	}
	if roles.operators[owner] {
		return "operator"
	}
	return "user"
}

func (g *gridEngine) roleOutput(parent context.Context, flag string) (string, bool) {
	ctx, cancel := context.WithTimeout(parent, gridEngineTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), "qconf"), flag)
	cmd.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	output, err := g.output(ctx, cmd)
	if err != nil {
		if parent.Err() == nil {
			slog.WarnContext(ctx, "grid_engine_role_list_unavailable", "option", flag, "error", err)
		}
		return "", false
	}
	return string(output), true
}

func (g *gridEngine) roleList(parent context.Context, flag string) map[string]bool {
	output, ok := g.roleOutput(parent, flag)
	if !ok {
		return nil
	}
	names := make(map[string]bool)
	for _, name := range strings.Fields(output) {
		names[name] = true
	}
	return names
}

// Each API replica serves profiles locally, including standby instances.
func (g *gridEngine) watchRoles(ctx context.Context, dst *atomic.Pointer[gridRoles], editable bool) {
	g.followAgent(ctx, func(ctx context.Context, prepared bool) {
		if prepared {
			watchPreparedRoles(ctx, g.remote, dst)
			return
		}
		for ctx.Err() == nil {
			previous := dst.Load()
			roles := &gridRoles{managers: g.roleList(ctx, "-sm"), operators: g.roleList(ctx, "-so")}
			// A management request may have published a newer read-back during the poll.
			dst.CompareAndSwap(previous, roles)
			interval := 5 * time.Minute
			if editable {
				interval = 30 * time.Second
			} else if roles.managers == nil || roles.operators == nil {
				interval = time.Minute
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(interval):
			}
		}
	})
}
