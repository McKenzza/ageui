package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGridEngineTaskSelection(t *testing.T) {
	for _, bad := range []string{"0", "-1", "1-0", "1-4:0", "1:3", "02", "1,2", "1.2", "1-2:3:4", "1-1000001", "*", "-t", "42 -t 1", "2147483648", "2\n"} {
		if validTaskSelection(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	jobs := []job{{ID: 7, Tasks: "1-5:2, 9"}, {ID: 8, Tasks: "2"}, {ID: 7, Tasks: "7"}}
	for spec, want := range map[string]int{"": 0, "all": 5, "1": 1, "1-9:2": 5, "3-7:2": 3, "2": 0, "1-9": 0, "9-11:2": 0} {
		rows, count := selectedJobs(jobs, 7, spec)
		if count != want || (len(rows) > 0) != (want > 0) {
			t.Fatalf("%s: %v %d", spec, rows, count)
		}
	}
	for _, extra := range []string{"", "3-6", "bad"} {
		if rows, _ := selectedJobs(append(jobs, job{ID: 7, Tasks: extra}), 7, "3"); len(rows) > 0 {
			t.Fatal(extra)
		}
	}
}

func TestGridEngineArrayHoldIsolation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "qstat")
	if err := os.WriteFile(file, []byte(`#!/bin/sh
case "$5" in
 hu) tasks="1-3:2";;
 ho) tasks="2,4";;
 *) exit 1;;
esac
echo "<job_info><job_info><job_list><JB_job_number>7</JB_job_number><JB_owner>alice</JB_owner><state>hqw</state><tasks>$tasks</tasks></job_list></job_info></job_info>"`), 0700); err != nil {
		t.Fatal(err)
	}
	g := gridEngine{qstat: file}
	rows := []job{{ID: 7, Status: "held", Tasks: "1"}, {ID: 7, Status: "held", Tasks: "2-4:2"}, {ID: 7, Status: "held", Tasks: "1-4"}}
	jobs := map[string][]job{"alice": rows}
	g.markHolds(t.Context(), "alice", jobs, "hu")
	g.markHolds(t.Context(), "alice", jobs, "ho")
	for i, j := range rows[:2] {
		if j.UserHold == nil || *j.UserHold != (i == 0) || j.OperatorHold == nil || *j.OperatorHold != (i == 1) {
			t.Fatal(i, j)
		}
	}
	if rows[2].UserHold != nil || rows[2].OperatorHold != nil {
		t.Fatal("mixed hold inferred")
	}
}

func TestJobActionsOwnArray(t *testing.T) {
	rows := []job{{ID: 42, Name: "test", Status: "pending", Tasks: "1-9:2", SubmissionTime: "stamp", UserHold: new(bool)}}
	jobs := map[string][]job{"alice": rows}
	var calls []string
	a := application{origin: localOrigin, jobs: &jobCache{byOwner: jobs}, liveJobs: func(context.Context, string) (map[string][]job, error) { return jobs, nil }, changeJob: func(_ context.Context, action string, id int, tasks string) error {
		calls = append(calls, action+" "+jobTarget(id, tasks))
		return nil
	}}
	a.sessions.start("token", "alice", time.Now().Add(time.Hour))
	for _, tc := range []struct {
		spec string
		want int
	}{{"", 409}, {`,"tasks":"2"`, 409}, {`,"tasks":"1,2"`, 400}, {`,"tasks":"3-7:2"`, 204}, {`,"tasks":"all"`, 204}} {
		r := httptest.NewRequest("POST", "/api/jobs/42/actions", strings.NewReader(`{"action":"hold","name":"test","submission_time":"stamp"`+tc.spec+`}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", localOrigin)
		r.Header.Set("Cookie", cookieName+"=token")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatal(tc, w.Code, w.Body.String())
		}
	}
	if strings.Join(calls, ",") != "hold 42.3-7:2,hold 42.all" {
		t.Fatal(calls)
	}
}
