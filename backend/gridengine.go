package main

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"ageui/internal/gridengine"
)

type gridEngine struct {
	remote          *agentClient
	adminJobActions bool
	monitor         *backendMetrics
	commands        chan struct{}
	qstat           string
	env             []string
}

func newGridEngine(ctx context.Context, root, cell string, maxCommands int) (*gridEngine, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("SGE_ROOT must be an absolute path")
	}

	archCommand := exec.CommandContext(ctx, filepath.Join(root, "util", "arch"))
	archCommand.Env = append(archCommand.Environ(), "SGE_ROOT="+root, "SGE_CELL="+cell)
	output, err := archCommand.Output()
	if err != nil {
		return nil, fmt.Errorf("run SGE_ROOT/util/arch: %w", err)
	}

	arch := strings.TrimSpace(string(output))
	if !filepath.IsLocal(arch) || filepath.Base(arch) != arch || arch == "." {
		return nil, fmt.Errorf("SGE_ROOT/util/arch returned an invalid architecture")
	}

	return &gridEngine{commands: make(chan struct{}, maxCommands), qstat: filepath.Join(root, "bin", arch, "qstat"), env: archCommand.Env}, nil
}

// Bound the processes shared by background polls and interactive requests.
// The caller's deadline covers both waiting for capacity and execution.
func (g *gridEngine) execute(ctx context.Context, run func() error) error {
	if g.commands != nil {
		select {
		case g.commands <- struct{}{}:
			defer func() { <-g.commands }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return run()
}

func (g *gridEngine) output(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	var data []byte
	err := g.runCommand(ctx, cmd.Path, func() error {
		var err error
		if g.remote != nil {
			data, err = g.remote.command(ctx, cmd)
		} else {
			data, err = cmd.Output()
		}
		return err
	})
	return data, err
}

func (g *gridEngine) jobs(ctx context.Context) (map[string][]job, error) {
	return g.jobsFor(ctx, "*")
}

func (g *gridEngine) queryJobs(ctx context.Context, user string, options ...string) (map[string][]job, error) {
	args := append([]string{"-xml", "-u", user}, options...)
	query := exec.CommandContext(ctx, g.qstat, args...)
	query.Env = g.env
	output, err := g.output(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("run Grid Engine qstat: %w", err)
	}

	return gridengine.ParseJobs(output, g.adminJobActions)
}

func (g *gridEngine) jobsFor(ctx context.Context, user string) (map[string][]job, error) {
	jobs, err := g.queryJobs(ctx, user)
	if err != nil {
		return nil, err
	}
	for _, list := range jobs {
		for _, job := range list {
			if job.Status == "held" {
				g.markHolds(ctx, user, jobs, "hu")
				if g.adminJobActions {
					g.markHolds(ctx, user, jobs, "ho")
				}
				return jobs, nil
			}
		}
	}
	return jobs, nil
}

// A plain qstat state only indicates that some kind of hold is present.
func (g *gridEngine) markHolds(ctx context.Context, user string, jobs map[string][]job, filter string) {
	held, err := g.queryJobs(ctx, user, "-s", filter)
	if err != nil {
		return
	}
	for owner, list := range jobs {
		byID := make(map[int]struct{}, len(held[owner]))
		indices := make(map[int]taskSet)
		budget := int64(maxActionTasks)
		unknown := make(map[int]bool)
		for _, job := range held[owner] {
			if job.Tasks == "" {
				byID[job.ID] = struct{}{}
				continue
			}
			set := indices[job.ID]
			if set == nil {
				set = make(taskSet)
				indices[job.ID] = set
			}
			if !walkTasks(job.Tasks, &budget, func(n int64) bool { set.add(n); return true }) {
				unknown[job.ID] = true
			}
		}
		budget = maxActionTasks
		for i := range list {
			if list[i].Waiting() {
				_, held := byID[list[i].ID]
				if list[i].Tasks != "" {
					if list[i].Status == "pending" {
						continue
					}
					first := true
					if unknown[list[i].ID] || held || !walkTasks(list[i].Tasks, &budget, func(n int64) bool {
						value := indices[list[i].ID].has(n)
						if first {
							held = value
							first = false
						}
						return value == held
					}) {
						continue
					}
				}
				if filter == "ho" {
					list[i].OperatorHold = &held
				} else {
					list[i].UserHold = &held
				}
			}
		}
	}
}
