package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGridEngineJobsAreScopedToSessionOwner(t *testing.T) {
	snapshot, err := parseGridEngineJobs([]byte(`
<job_info>
  <queue_info>
    <job_list state="running"><JB_job_number>1</JB_job_number><JB_name>active</JB_name><JB_owner>alice</JB_owner><state>r</state><queue_name>compute.q@node1.example.com</queue_name><slots>4</slots></job_list>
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
		snapshot["bob"][0].Queue == nil || *snapshot["bob"][0].Queue != "other.q" || snapshot["bob"][0].Node == nil || *snapshot["bob"][0].Node != "node2" {
		t.Fatalf("unexpected nested queue data: %+v", snapshot["bob"])
	}
	app := &application{
		origin: localOrigin, sessionTTL: defaultSessionTTL, jobs: &jobCache{byOwner: snapshot, stale: true},
		authenticate: func(user, password string, groups memberships) (bool, string, error) { return user == "alice", "", nil },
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
	req.Header.Set("X-AgeUI-Username", "bob")
	req.Header.Set("X-Forwarded-User", "bob")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("X-AgeUI-Jobs-Stale") != "true" {
		t.Fatalf("unexpected response: %d, headers %v", rec.Code, rec.Header())
	}
	if rec.Header().Get("X-AgeUI-Username") != "alice" || rec.Header().Get("X-AgeUI-Build") != buildID || buildID == "" {
		t.Fatalf("unexpected user or build headers: %v", rec.Header())
	}
	var jobs []job
	if err := json.Unmarshal(rec.Body.Bytes(), &jobs); err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 || jobs[0].ID != 1 || jobs[0].Status != "running" || jobs[0].Slots != 4 || jobs[0].Queue == nil || *jobs[0].Queue != "compute.q" ||
		jobs[0].Node == nil || *jobs[0].Node != "node1.example.com" ||
		jobs[1].ID != 3 || jobs[1].Status != "error" || jobs[1].Queue != nil || jobs[1].Node != nil {
		t.Fatalf("unexpected jobs for alice: %+v", jobs)
	}
}

func TestManualRefreshReturnsNewSnapshotOnFirstRequest(t *testing.T) {
	queries := 0
	app := &application{
		origin: localOrigin,
		jobs: &jobCache{
			byOwner:   map[string][]job{"alice": {{ID: 1}}},
			updatedAt: time.Unix(1, 0),
			query: func(context.Context) (map[string][]job, error) {
				queries++
				queue := "compute.q"
				return map[string][]job{"alice": {{ID: 2, Queue: &queue, Slots: 2, Status: "running"}}, "bob": {{ID: 99, Queue: &queue, Slots: 1, Status: "suspended"}}}, nil
			},
		},
	}
	app.sessions.start("test-session", "alice", time.Now().Add(defaultSessionTTL))

	request := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path+"?user=bob", strings.NewReader("username=bob"))
		req.Header.Set("Origin", localOrigin)
		req.Header.Set("X-AgeUI-Username", "bob")
		req.Header.Set("X-Forwarded-User", "bob")
		req.AddCookie(&http.Cookie{Name: cookieName, Value: "test-session"})
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec
	}
	for _, endpoint := range []struct{ method, path string }{
		{http.MethodGet, "/api/jobs"}, {http.MethodGet, "/api/queues"}, {http.MethodPost, "/api/jobs/refresh"},
	} {
		req := httptest.NewRequest(endpoint.method, endpoint.path+"?user=bob", nil)
		req.Header.Set("Origin", localOrigin)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: "bob"})
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || queries != 0 {
			t.Fatalf("forged token accepted for %s: %d, queries=%d", endpoint.path, rec.Code, queries)
		}
	}
	before := request(http.MethodGet, "/api/jobs")
	if before.Code != http.StatusOK || !strings.Contains(before.Body.String(), `"id":1`) || queries != 0 {
		t.Fatalf("GET should read the cached jobs: %d %s, queries=%d", before.Code, before.Body, queries)
	}
	beforeTime, err := time.Parse(time.RFC3339, before.Header().Get("X-AgeUI-Jobs-Updated-At"))
	if err != nil || !beforeTime.Equal(time.Unix(1, 0)) {
		t.Fatalf("unexpected cached snapshot time: %v (%v)", beforeTime, err)
	}
	firstClick := request(http.MethodPost, "/api/jobs/refresh")
	if firstClick.Code != http.StatusOK || !strings.Contains(firstClick.Body.String(), `"id":2`) || strings.Contains(firstClick.Body.String(), `"id":99`) || queries != 1 {
		t.Fatalf("refresh should return new jobs immediately: %d %s, queries=%d", firstClick.Code, firstClick.Body, queries)
	}
	if before.Header().Get("X-AgeUI-Cluster-Active-Jobs") != "0" || firstClick.Header().Get("X-AgeUI-Cluster-Active-Jobs") != "2" {
		t.Fatal("unexpected active jobs count")
	}
	updatedAt, err := time.Parse(time.RFC3339, firstClick.Header().Get("X-AgeUI-Jobs-Updated-At"))
	if err != nil || !updatedAt.After(beforeTime) {
		t.Fatalf("refresh did not update snapshot time: %v (%v)", updatedAt, err)
	}
}

func TestFailedJobsRefreshKeepsSnapshotTime(t *testing.T) {
	updatedAt := time.Unix(1, 0)
	done := make(chan struct{})
	cache := &jobCache{
		byOwner:     map[string][]job{"alice": {{ID: 1}}},
		updatedAt:   updatedAt,
		refreshDone: done,
		query: func(context.Context) (map[string][]job, error) {
			return nil, errors.New("qstat unavailable")
		},
	}
	cache.refreshWithContext(context.Background(), done)
	jobs, stale, gotTime, _ := cache.forOwner("alice")
	if !stale || len(jobs) != 1 || jobs[0].ID != 1 || !gotTime.Equal(updatedAt) {
		t.Fatalf("failed refresh changed snapshot: jobs=%v, stale=%t, time=%v", jobs, stale, gotTime)
	}
}

func TestClusterJobsVisibility(t *testing.T) {
	hold := true
	a := &application{origin: localOrigin, jobs: &jobCache{byOwner: map[string][]job{"bob": {{ID: 9, Name: "foreign", UserHold: &hold}}, "alice": {{ID: 3, Name: "mine"}}}}}
	a.sessions.start("token", "alice", time.Now().Add(time.Hour))
	call := func(path string, auth bool, want int) string {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if auth {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	call("/api/jobs?scope=all", true, 403)
	call("/api/jobs?scope=invalid", true, 400)
	a.allowClusterJobs = true
	call("/api/jobs?scope=all", false, 401)
	if !strings.Contains(call("/api/profile", true, 200), `"allowClusterJobs":true`) {
		t.Fatal("missing permission")
	}
	var got []clusterJob
	if err := json.Unmarshal([]byte(call("/api/jobs?scope=all", true, 200)), &got); err != nil || len(got) != 2 || got[0].Owner != "alice" || got[1].Owner != "bob" || got[1].UserHold != nil {
		t.Fatal(got, err)
	}
	if strings.Contains(call("/api/jobs", true, 200), "foreign") {
		t.Fatal("leaked into personal view")
	}
	call("/api/jobs/9", true, 404)
}
