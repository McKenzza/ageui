package main

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// Never pass a pattern, list of job IDs, option or open-ended range to Grid Engine.
var taskSpec = regexp.MustCompile(`^[1-9][0-9]*(?:-[1-9][0-9]*(?::[1-9][0-9]*)?)?$`)

const maxActionTasks = 1_000_000

func parseTaskSpan(spec string) taskRange {
	if len(spec) > 32 || !taskSpec.MatchString(spec) {
		return taskRange{}
	}
	bounds, stride, stepped := strings.Cut(spec, ":")
	low, high, ranged := strings.Cut(bounds, "-")
	if !ranged {
		high = low
	}
	if !stepped {
		stride = "1"
	}
	first, e1 := strconv.ParseInt(low, 10, 32)
	last, e2 := strconv.ParseInt(high, 10, 32)
	step, e3 := strconv.ParseInt(stride, 10, 32)
	if e1 != nil || e2 != nil || e3 != nil || last < first {
		return taskRange{}
	}
	total := (last-first)/step + 1
	if total > maxActionTasks {
		return taskRange{}
	}
	return taskRange{spec, first, step, total}
}

func validTaskSelection(tasks string) bool {
	return tasks == "" || tasks == "all" || parseTaskSpan(tasks).total > 0
}

// qstat may group waiting tasks into comma-separated ranges. Bound work across
// the whole scan and fail closed on ambiguous or unsupported scheduler output.
func walkTasks(raw string, budget *int64, visit func(int64) bool) bool {
	for spec := range strings.SplitSeq(raw, ",") {
		span := parseTaskSpan(strings.TrimSpace(spec))
		if span.total == 0 || span.total > *budget {
			return false
		}
		*budget -= span.total
		for i := int64(0); i < span.total; i++ {
			if !visit(span.first + i*span.step) {
				return false
			}
		}
	}
	return true
}

// Pack contiguous task IDs into words so a large qstat range does not
// require one map entry per task.
type taskSet map[int64]uint64

func (s taskSet) has(n int64) bool { return s[n/64]&(uint64(1)<<(n%64)) != 0 }
func (s taskSet) add(n int64)      { s[n/64] |= uint64(1) << (n % 64) }

// Return exactly the rows touched by the command. Every requested index must
// exist once. An omitted selector is valid only for a single non-array job.
func selectedJobs(list []job, id int, tasks string) ([]job, int) {
	var rows []job
	var count int
	budget := int64(maxActionTasks)
	span := parseTaskSpan(tasks)
	seen := make(taskSet)
	for _, j := range list {
		if j.ID != id {
			continue
		}
		if tasks == "" {
			if j.Tasks != "" || len(rows) > 0 {
				return nil, 0
			}
			rows = append(rows, j)
			continue
		}
		before := count
		if !walkTasks(j.Tasks, &budget, func(n int64) bool {
			if tasks != "all" && (span.total == 0 || n < span.first || (n-span.first)%span.step != 0 || (n-span.first)/span.step >= span.total) {
				return true
			}
			if seen.has(n) {
				return false
			}
			seen.add(n)
			count++
			return true
		}) {
			return nil, 0
		}
		if count > before {
			rows = append(rows, j)
		}
	}
	if tasks != "all" && int64(count) != span.total {
		return nil, 0
	}
	return rows, count
}

func jobTarget(id int, tasks string) string {
	target := strconv.Itoa(id)
	if tasks != "" {
		target += "." + tasks
	}
	return target
}

func taskNotice(tasks string) json.RawMessage {
	if tasks == "" {
		return nil
	}
	details, _ := json.Marshal(map[string]string{"tasks": tasks})
	return details
}
