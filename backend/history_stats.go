package main

import (
	"errors"
	"slices"
	"strconv"
)

// Exact quantiles and repeat detection retain state for each execution.
const maxAnalysedExecutions = 250_000

var errAnalysisTooLarge = errors.New("too many executions for detailed statistics")

type reportStats struct {
	Success       int64    `json:"success"`
	Errors        int64    `json:"errors"`
	Repeats       int64    `json:"repeats"`
	SlotHours     *float64 `json:"slot_hours"`
	Efficiency    *float64 `json:"cpu_efficiency_pct"`
	Average       *float64 `json:"wait_avg_seconds"`
	Median        *float64 `json:"wait_median_seconds"`
	P95           *int64   `json:"wait_p95_seconds"`
	Max           *int64   `json:"wait_max_seconds"`
	waits         []int64
	cpu, capacity float64
}

func (s *reportStats) observe(j historyJob, slots int64, runtime, cpu *float64) {
	if j.Failed != 0 || j.ExitStatus != 0 {
		s.Errors++
	} else {
		s.Success++
	}
	if j.Submitted > 0 && j.Started >= j.Submitted && j.Started <= j.Ended {
		s.waits = append(s.waits, j.Started-j.Submitted)
	}
	if slots > 0 && runtime != nil {
		seconds := float64(slots) * *runtime
		if s.SlotHours == nil {
			s.SlotHours = new(float64)
		}
		*s.SlotHours += seconds / 3600
		if cpu != nil && seconds > 0 {
			s.cpu += *cpu
			s.capacity += seconds
		}
	}
}

func (s *reportStats) finish() {
	if s.capacity > 0 {
		v := 100 * s.cpu / s.capacity
		s.Efficiency = &v
	}
	n := len(s.waits)
	if n == 0 {
		return
	}
	slices.Sort(s.waits)
	var sum float64
	for _, v := range s.waits {
		sum += float64(v)
	}
	avg := sum / float64(n)
	median := (float64(s.waits[(n-1)/2]) + float64(s.waits[n/2])) / 2
	p95, maxWait := s.waits[n-1-n/20], s.waits[n-1]
	s.Average, s.Median, s.P95, s.Max = &avg, &median, &p95, &maxWait
	s.waits = nil
}

type attemptKey struct{ id, submitted, task int64 }
type firstAttempt struct {
	ended, position int64
	stats           *reportStats
}
type reportAnalysis struct {
	Totals reportStats
	first  map[attemptKey]firstAttempt
}

// Blocks can be visited out of chronological order. Count all but the first
// matching execution of each array element in the selected interval.
func (a *reportAnalysis) observe(row *monthlyUsage, j historyJob, position int64, cols []string, runtime, cpu *float64) {
	var slots int64
	if len(cols) > 34 {
		if n, err := strconv.ParseInt(cols[34], 10, 32); err == nil {
			slots = n
		}
	}
	row.Stats.observe(j, slots, runtime, cpu)
	a.Totals.observe(j, slots, runtime, cpu)
	key := attemptKey{j.ID, j.Submitted, executionTaskKey(accountingTask(cols))}
	prev, ok := a.first[key]
	if ok {
		a.Totals.Repeats++
		if prev.ended < j.Ended || prev.ended == j.Ended && prev.position < position {
			row.Stats.Repeats++
			return
		}
		prev.stats.Repeats++
	}
	a.first[key] = firstAttempt{j.Ended, position, row.Stats}
}
