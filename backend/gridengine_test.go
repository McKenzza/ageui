package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"ageui/internal/gridengine"
)

func TestGridEngineRunsQstatAsBackendUser(t *testing.T) {
	id, err := exec.LookPath("id")
	if err != nil {
		t.Skip("id is unavailable")
	}
	qstat := filepath.Join(t.TempDir(), "qstat")
	script := fmt.Sprintf(`#!/bin/sh
test "$#" = 3 && test "$1" = -xml && test "$2" = -u && test "$3" = '*' || exit 1
test "$("%s" -u)" = "%d" || exit 1
printf '%%s\n' '<job_info><queue_info>
<job_list><JB_job_number>1</JB_job_number><JB_owner>alice</JB_owner></job_list>
<job_list><JB_job_number>2</JB_job_number><JB_owner>bob</JB_owner></job_list>
</queue_info></job_info>'
`, id, os.Geteuid())
	if err := os.WriteFile(qstat, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	engine := gridEngine{qstat: qstat}
	jobs, err := engine.jobs(context.Background())
	if err != nil || len(jobs["alice"]) != 1 || len(jobs["bob"]) != 1 {
		t.Fatalf("shared jobs = %+v, error = %v", jobs, err)
	}
}

func TestGridEngineStartTimeInJobs(t *testing.T) {
	jobs, err := parseGridEngineJobs([]byte(`<job_info><queue_info>
<job_list><JB_job_number>1</JB_job_number><JB_owner>alice</JB_owner><JAT_start_time>2026-12-07T10:00:00+03:00</JAT_start_time></job_list>
</queue_info><job_info>
<job_list><JB_job_number>2</JB_job_number><JB_owner>alice</JB_owner></job_list>
</job_info></job_info>`))
	if err != nil {
		t.Fatal(err)
	}
	if got := jobs["alice"]; len(got) != 2 || got[0].StartedAt != 1796626800 || got[1].StartedAt != 0 {
		t.Fatalf("unexpected start times: %+v", got)
	}
}

func parseGridEngineJobs(output []byte) (map[string][]job, error) {
	return gridengine.ParseJobs(output, false)
}
