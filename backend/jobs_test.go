package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGridEngineJobsAreScopedToSessionOwner(t *testing.T) {
	snapshot, err := parseGridEngineJobs([]byte(`
<job_info>
  <queue_info>
    <job_list state="running"><JB_job_number>1</JB_job_number><JB_name>active</JB_name><JB_owner>alice</JB_owner><state>r</state><queue_name>compute.q@node1</queue_name><slots>4</slots></job_list>
    <Queue-List><name>other.q@node2</name><job_list state="running"><JB_job_number>2</JB_job_number><JB_name>private</JB_name><JB_owner>bob</JB_owner><state>S</state><slots>2</slots></job_list></Queue-List>
  </queue_info>
  <job_info>
    <job_list state="pending"><JB_job_number>3</JB_job_number><JB_name>waiting</JB_name><JB_owner>alice</JB_owner><state>Eqw</state><slots>1</slots></job_list>
  </job_info>
</job_info>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot["bob"]) != 1 || snapshot["bob"][0].Status != "suspended" ||
		snapshot["bob"][0].Queue == nil || *snapshot["bob"][0].Queue != "other.q@node2" {
		t.Fatalf("unexpected nested queue data: %+v", snapshot["bob"])
	}
	app := &application{
		origin: localOrigin, jobs: &jobCache{byOwner: snapshot, stale: true},
		authenticate: func(user, password string) (bool, error) { return user == "alice", nil },
	}

	signIn := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader("username=alice&password=test"))
	signIn.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	signIn.Header.Set("Origin", localOrigin)
	login := httptest.NewRecorder()
	app.ServeHTTP(login, signIn)
	if login.Code != http.StatusNoContent || len(login.Result().Cookies()) != 1 {
		t.Fatalf("sign-in failed: %d", login.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/jobs?user=bob", nil)
	req.AddCookie(login.Result().Cookies()[0])
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("X-AgeUI-Jobs-Stale") != "true" {
		t.Fatalf("unexpected response: %d, headers %v", rec.Code, rec.Header())
	}
	var jobs []job
	if err := json.Unmarshal(rec.Body.Bytes(), &jobs); err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 || jobs[0].ID != 1 || jobs[0].Status != "running" || jobs[0].Slots != 4 ||
		jobs[1].ID != 3 || jobs[1].Status != "error" || jobs[1].Queue != nil {
		t.Fatalf("unexpected jobs for alice: %+v", jobs)
	}
}
