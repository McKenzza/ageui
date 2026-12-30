// Package gridengine decodes Grid Engine client output for AgeUI.
package gridengine

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Job struct {
	Tasks           string  `json:"tasks,omitempty"`
	ID              int     `json:"id"`
	Name            string  `json:"name"`
	Status          string  `json:"status"`
	Queue           *string `json:"queue"`
	Node            *string `json:"node"`
	Slots           int     `json:"slots"`
	StartTime       string  `json:"start_time,omitempty"`
	StartedAt       int64   `json:"started_at,omitempty"`
	SubmittedAt     int64   `json:"submitted_at,omitempty"`
	SubmissionTime  string  `json:"submission_time,omitempty"`
	OnHold          bool    `json:"on_hold,omitempty"`
	ExecutionAction string  `json:"execution_action,omitempty"`
	OperatorHold    *bool   `json:"operator_hold,omitempty"`
	UserHold        *bool   `json:"user_hold,omitempty"`
	Deleting        bool    `json:"deleting,omitempty"`
}

func (j Job) Waiting() bool {
	return j.Status == "pending" || j.Status == "held"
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

// ParseJobs decodes qstat -xml output grouped by owner. The admin flag enables
// execution action hints only. Callers must authorize each action separately.
func ParseJobs(output []byte, adminJobActions bool) (map[string][]Job, error) {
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

	byOwner := make(map[string][]Job)
	for _, entries := range [][]qstatJob{report.Active, report.Queued} {
		for _, entry := range entries {
			if entry.Owner == "" || entry.ID <= 0 {
				return nil, fmt.Errorf("Grid Engine job XML is missing its owner or job number")
			}
			queue, node := splitQueueInstance(entry.Queue)
			if entry.Tasks == "" {
				entry.Tasks = entry.TaskID
			}
			current := Job{Tasks: entry.Tasks,
				ID: entry.ID, Name: entry.Name, Status: jobStatus(entry.State, entry.Category),
				Queue: queue, Node: node, Slots: entry.Slots,
				StartTime: entry.StartTime, StartedAt: StartTime(entry.StartTime), SubmissionTime: entry.SubmissionTime, SubmittedAt: SubmissionTime(entry.SubmissionTime),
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

func StartTime(value string) int64 {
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

func splitQueueInstance(instance *string) (queue, node *string) {
	if instance == nil {
		return nil, nil
	}
	name, host, _ := strings.Cut(*instance, "@")
	name, host = strings.TrimSpace(name), strings.TrimSpace(host)
	if name != "" {
		queue = &name
	}
	if host != "" && !strings.HasPrefix(host, "@") {
		node = &host
	}
	return queue, node
}

func SubmissionTime(value string) int64 {
	value = strings.TrimSpace(value)
	if raw, err := strconv.ParseInt(value, 10, 64); err == nil {
		if stamp := AccountingSeconds(raw); stamp > 0 && stamp < 253_402_300_800 {
			return stamp
		}
		return 0
	}
	if stamp := StartTime(value); stamp > 0 {
		return stamp
	}
	for _, layout := range []string{"1/2/2006 15:04:05", "2006-01-02 15:04:05", time.ANSIC} {
		if stamp, err := time.ParseInLocation(layout, value, time.Local); err == nil && stamp.Unix() > 0 {
			return stamp.Unix()
		}
	}
	return 0
}

func AccountingSeconds(value int64) int64 {
	// UGE installations can write Unix timestamps in milliseconds.
	if value >= 100_000_000_000 {
		return value / 1000
	}
	return value
}
