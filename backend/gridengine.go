package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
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

type qstatJob struct {
	Tasks          string  `xml:"tasks"`
	TaskID         string  `xml:"JAT_task_number"`
	Category       string  `xml:"state,attr"`
	State          string  `xml:"state"`
	ID             int     `xml:"JB_job_number"`
	Name           string  `xml:"JB_name"`
	Owner          string  `xml:"JB_owner"`
	Queue          *string `xml:"queue_name"`
	Slots          int     `xml:"slots"`
	StartTime      string  `xml:"JAT_start_time"`
	SubmissionTime string  `xml:"JB_submission_time"`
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

	return parseJobSnapshot(output, g.adminJobActions)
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
			if list[i].waiting() {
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

func parseGridEngineJobs(output []byte) (map[string][]job, error) {
	return parseJobSnapshot(output, false)
}

func parseJobSnapshot(output []byte, adminJobActions bool) (map[string][]job, error) {
	var report struct {
		XMLName xml.Name   `xml:"job_info"`
		Queued  []qstatJob `xml:"job_info>job_list"`
		Active  []qstatJob `xml:"queue_info>job_list"`
		Queues  []struct {
			Name string     `xml:"name"`
			Jobs []qstatJob `xml:"job_list"`
		} `xml:"queue_info>Queue-List"`
	}
	if err := xml.Unmarshal(output, &report); err != nil {
		return nil, fmt.Errorf("decode Grid Engine jobs XML: %w", err)
	}

	for _, queue := range report.Queues {
		for _, entry := range queue.Jobs {
			if entry.Queue == nil && queue.Name != "" {
				entry.Queue = &queue.Name
			}
			report.Active = append(report.Active, entry)
		}
	}

	byOwner := make(map[string][]job)
	for _, entries := range [][]qstatJob{report.Active, report.Queued} {
		for _, entry := range entries {
			if entry.Owner == "" || entry.ID <= 0 {
				return nil, fmt.Errorf("Grid Engine job XML is missing its owner or job number")
			}
			queue, node := splitQueueInstance(entry.Queue)
			if entry.Tasks == "" {
				entry.Tasks = entry.TaskID
			}
			current := job{Tasks: entry.Tasks,
				ID: entry.ID, Name: entry.Name, Status: jobStatus(entry.State, entry.Category),
				Queue: queue, Node: node, Slots: entry.Slots,
				StartTime: entry.StartTime, StartedAt: gridEngineStartTime(entry.StartTime), SubmissionTime: entry.SubmissionTime, SubmittedAt: shareSubmissionTime(entry.SubmissionTime),
				OnHold: strings.ContainsAny(entry.State, "hH"), Deleting: strings.ContainsRune(entry.State, 'd'),
			}
			// Do not infer manual suspension from the display status. Queue
			// suspension (S), thresholds (T) and transfers (t) are distinct.
			if adminJobActions && current.StartedAt > 0 && queue != nil && node != nil {
				switch entry.State {
				case "r", "Rr":
					current.ExecutionAction = "suspend-job"
				case "s", "Rs", "rs", "Rrs":
					current.ExecutionAction = "resume-job"
				}
			}
			if current.Status == "pending" {
				userHold := false
				current.UserHold = &userHold
			}
			byOwner[entry.Owner] = append(byOwner[entry.Owner], current)
		}
	}
	return byOwner, nil
}

func gridEngineStartTime(value string) int64 {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05"} {
		if stamp, err := time.ParseInLocation(layout, strings.TrimSpace(value), time.Local); err == nil && stamp.Unix() > 0 {
			return stamp.Unix()
		}
	}
	return 0
}

func jobStatus(state, category string) string {
	switch {
	case strings.ContainsRune(state, 'E'):
		return "error"
	case strings.ContainsAny(state, "sST"):
		return "suspended"
	case strings.ContainsAny(state, "rt"):
		return "running"
	case strings.ContainsAny(state, "hH"):
		return "held"
	case strings.ContainsAny(state, "wq"):
		return "pending"
	case category == "running" || category == "pending":
		return category
	default:
		return "unknown"
	}
}
