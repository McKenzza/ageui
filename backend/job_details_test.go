package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"ageui/internal/gridengine"
)

func TestJobDetailsFiltersFieldsAndChecksLiveOwnership(t *testing.T) {
	const output = `==============================================================
job_number: 42
submission_time: Thu Mar 11 19:58:35 2011
owner: alice
uid: 1000
group: engineering
gid: 100
cwd: /work
submit_cmd: qsub -pe threads 4 job.sh
parallel environment: threads range: 4
jid_predecessor_list: 17,18
jid_ad_predecessor_list: 19
job_class: simulation
ar_id: 7
checkpoint_name: saved
hard resource_list: h_vmem=4G
env_list: SECRET=private
          HIDDEN=private
usage 1: cpu=00:00:00, mem=0.00000 GBs,
         maxvmem=8.008M
usage 2: cpu=00:00:02
binding 1: node1=0,1:1,0,
           node2=0,0
exec_binding_list 1: node1=SCCTt
script_file: /work/job.sh
`
	app := &application{
		jobs: &jobCache{byOwner: map[string][]job{"alice": {{ID: 42}}, "bob": {{ID: 43}}}},
		jobDetails: func(_ context.Context, id int) ([]jobDetailField, error) {
			if id != 42 {
				t.Fatalf("queried unauthorized job %d", id)
			}
			return gridengine.ParseJobDetails(output), nil
		},
	}
	app.sessions.start("session", "alice", time.Now().Add(defaultSessionTTL))
	request := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec
	}
	for _, tc := range []struct {
		path, token string
		want        int
	}{
		{"/api/jobs/42", "", http.StatusUnauthorized},
		{"/api/jobs/43", "session", http.StatusNotFound},
		{"/api/jobs/-42", "session", http.StatusNotFound},
	} {
		if rec := request(tc.path, tc.token); rec.Code != tc.want {
			t.Fatalf("%s: got %d, want %d", tc.path, rec.Code, tc.want)
		}
	}

	rec := request("/api/jobs/42", "session")
	var got []jobDetailField
	want := []jobDetailField{
		{Name: "submission_time", Value: "Thu Mar 11 19:58:35 2011", Timestamp: shareSubmissionTime("Thu Mar 11 19:58:35 2011")},
		{Name: "owner", Value: "alice"}, {Name: "uid", Value: "1000"}, {Name: "group", Value: "engineering"}, {Name: "gid", Value: "100"},
		{Name: "cwd", Value: "/work"}, {Name: "submit_cmd", Value: "qsub -pe threads 4 job.sh"},
		{Name: "parallel environment", Value: "threads range: 4"}, {Name: "jid_predecessor_list", Value: "17,18"},
		{Name: "jid_ad_predecessor_list", Value: "19"}, {Name: "job_class", Value: "simulation"}, {Name: "ar_id", Value: "7"},
		{Name: "checkpoint_name", Value: "saved"}, {Name: "hard resource_list", Value: "h_vmem=4G"},
		{Name: "usage 1", Value: "cpu=00:00:00, mem=0.00000 GBs,\nmaxvmem=8.008M"},
		{Name: "usage 2", Value: "cpu=00:00:02"}, {Name: "binding 1", Value: "node1=0,1:1,0,\nnode2=0,0"},
		{Name: "exec_binding_list 1", Value: "node1=SCCTt"}, {Name: "script_file", Value: "/work/job.sh"},
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected details: %d %s (decode: %v)", rec.Code, rec.Body.String(), err)
	}

	for _, invalid := range []string{
		"job_number: 42\nowner: bob\nowner: alice\nsubmit_cmd: secret",
		"job_number: 43\nowner: alice\nsubmit_cmd: secret",
		"job_number: 42\nsubmit_cmd: secret",
	} {
		app.jobDetails = func(_ context.Context, _ int) ([]jobDetailField, error) {
			return gridengine.ParseJobDetails(invalid), nil
		}
		if rec := request("/api/jobs/42", "session"); rec.Code != http.StatusNotFound {
			t.Fatalf("invalid live record was accepted: %d %s", rec.Code, rec.Body.String())
		}
	}
}

func TestJobDetailsNormalizesSchedulingInfo(t *testing.T) {
	for _, name := range []string{"scheduling info", "scheduling_info"} {
		input := name + ": Job is in hold state\n    queue instance \"compute.q@node1\" dropped because it is full"
		want := []jobDetailField{{Name: "scheduling info", Value: "Job is in hold state\nqueue instance \"compute.q@node1\" dropped because it is full"}}
		if got := gridengine.ParseJobDetails(input); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
}
