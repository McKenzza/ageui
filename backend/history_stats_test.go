package main

import (
	"strings"
	"testing"
	"time"
)

func TestReportStats(t *testing.T) {
	var stats reportStats
	runtime, cpu := 3600., 1800.
	stats.observe(historyJob{}, 0, nil, nil)
	stats.finish()
	if stats.Efficiency != nil || stats.Average != nil || stats.SlotHours != nil {
		t.Fatal("missing values counted as zero")
	}
	for i := 1; i <= 20; i++ {
		stats.observe(historyJob{Submitted: 1, Started: int64(i + 1), Ended: 100}, 1, &runtime, &cpu)
	}
	stats.observe(historyJob{Failed: 1}, 10, &runtime, nil)
	stats.observe(historyJob{ExitStatus: 1}, 10, &runtime, &cpu)
	stats.finish()
	if *stats.Average != 10.5 || *stats.Median != 10.5 || *stats.Max != 20 || *stats.P95 != 19 || *stats.SlotHours != 40 || *stats.Efficiency != 35 || stats.Errors != 2 {
		t.Fatalf("invalid statistics: %+v", stats)
	}
}

func TestReportReorderedAttempts(t *testing.T) {
	analysis := &reportAnalysis{first: make(map[attemptKey]firstAttempt)}
	b := usageBuckets{make(map[usageKey]*monthlyUsage), "day", analysis, time.UTC}
	later, earlier := b.bucket(86400, "q"), b.bucket(1, "q")
	j := historyJob{ID: 1, Submitted: 1, Ended: 86400}
	cols := make([]string, 36)
	cols[35] = "2"
	analysis.observe(later, j, 1, cols, nil, nil)
	j.Ended = 100
	analysis.observe(earlier, j, 2, cols, nil, nil)
	cols[35] = "3"
	analysis.observe(earlier, j, 3, cols, nil, nil)
	if later.Stats.Repeats != 1 || earlier.Stats.Repeats != 0 || analysis.Totals.Repeats != 1 {
		t.Fatal("misattributed repeated task")
	}
}

func TestExecutionAccountingFields(t *testing.T) {
	cols := make([]string, 55)
	cols[39] = "-l ram=8G,h_vmem=12G -binding explicit\xff3,31 -q test"
	cols[42], cols[51], cols[54] = "123", "qrsh explicit\xff3,31", "3,31"
	var d historyDetails
	d.appendExecution(strings.Join(cols, ":"), historyJob{})
	got := map[string]string{}
	for _, f := range d.Records[0].Accounting {
		got[f.Name] = f.Value
	}
	if got["requested_ram"] != "8G" || got["requested_h_vmem"] != "12G" || got["requested_binding"] != "explicit:3,31" || got["binding"] != "3,31" || got["submit_cmd"] != "qrsh explicit:3,31" || got["maxvmem"] != "123" {
		t.Fatalf("wrong execution fields: %v", got)
	}
}
