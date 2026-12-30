package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ageui/internal/gridengine"
)

func TestJobShareRetention(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		testJobShareRetention(t, metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(t.TempDir(), "ageui.sqlite")})
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("AGEUI_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set AGEUI_TEST_POSTGRES_DSN to run against a test database")
		}
		testJobShareRetention(t, metricsConfig{driver: "postgres", postgresDSN: dsn})
	})
}

func testJobShareRetention(t *testing.T, cfg metricsConfig) {
	t.Helper()
	ctx := context.Background()
	cfg.clusterID = fmt.Sprintf("job-share-test-%d", time.Now().UnixNano())
	store, err := openJobShares(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	otherID := cfg.clusterID + "-other"
	defer func() {
		_, _ = store.db.ExecContext(ctx, `DELETE FROM ageui_job_shares WHERE cluster_id IN ($1, $2)`, cfg.clusterID, otherID)
	}()
	now := time.Unix(1_796_510_000, 0)
	key := jobShareKey{owner: "alice", id: 42, submitted: now.Unix()}
	token, expires, err := store.create(ctx, key, &sharedJob{ID: key.id, Name: "simulation"}, now)
	if err != nil || expires != now.Add(24*time.Hour).Unix() || len(token) != 22 {
		t.Fatalf("unexpected link lifetime or token length: %d / %d (%v)", expires, len(token), err)
	}
	var hash, snapshot string
	if err := store.db.QueryRowContext(ctx, `SELECT token_hash, snapshot FROM ageui_job_shares WHERE cluster_id = $1`, cfg.clusterID).Scan(&hash, &snapshot); err != nil {
		t.Fatal(err)
	}
	if hash != jobShareHash(token) || strings.Contains(snapshot, token) {
		t.Fatal("expected only the token hash in storage")
	}
	reopened, err := openJobShares(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.db.Close()
	status, err := reopened.status(ctx, key, now)
	if err != nil || status.LinkID != hash || status.Expires != expires {
		t.Fatalf("unexpected owner link status: %+v (%v)", status, err)
	}
	share, err := reopened.find(ctx, hash, time.Unix(expires-1, 0))
	if err != nil || share.key != key || share.job.Name != "simulation" {
		t.Fatalf("persisted link should resolve a second before expiry: %+v (%v)", share, err)
	}
	if _, err := reopened.find(ctx, hash, time.Unix(expires, 0)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected link to stop working at expiry, got %v", err)
	}
	otherCluster := &jobShareStore{db: store.db, cluster: otherID}
	if _, err := otherCluster.find(ctx, hash, now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("link resolves in a different cluster: %v", err)
	}
	if _, _, err := otherCluster.create(ctx, key, &sharedJob{ID: key.id}, now); err != nil {
		t.Fatal(err)
	}
	if err := store.expire(ctx, time.Unix(expires, 0)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM ageui_job_shares WHERE cluster_id IN ($1, $2)`, cfg.clusterID, otherID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expired row was not deleted or another cluster was affected: count=%d (%v)", count, err)
	}
}

func TestJobShareAuthorizationAndAccountingFallback(t *testing.T) {
	dir := t.TempDir()
	store, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(dir, "ageui.sqlite"), clusterID: "compute"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	file := filepath.Join(dir, "accounting")
	const target = `{"id":42,"submission_time":"1796510000","include_submit_cmd":true}`
	app := &application{
		shares: store, origin: localOrigin, accountingFile: file, accountingBytes: defaultHistoryBytes,
		jobs: &jobCache{byOwner: map[string][]job{"alice": {{ID: 42, Name: "simulation", Status: "pending", Slots: 2}}}},
	}
	m := app.initMonitoring(backendConfig{metrics: metricsConfig{clusterID: "compute"}})
	// Use a server-local qstat wall time that matches the accounting timestamp.
	submitted := time.Unix(1_796_510_000, 0).Local().Format("1/2/2006 15:04:05.000")
	app.jobDetails = func(context.Context, int) ([]jobDetailField, error) {
		return gridengine.ParseJobDetails("job_number: 42\nowner: alice\nsubmission_time: " + submitted + "\nsubmit_cmd: secret-command\ncwd: /secret/path\nscheduling info: queue instance \"compute.q@private-node\" dropped because it is full\n    private diagnostic\n"), nil
	}
	app.sessions.start("owner", "alice", time.Now().Add(time.Hour))
	app.sessions.start("viewer", "bob", time.Now().Add(time.Hour))
	handler, logs := captureSecurityLogs(app)
	request := func(method, path, session, origin, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		if session != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, path, w.Code, status, w.Body)
		}
		return w
	}
	const manage, resolve = "/api/job-shares", "/api/job-shares/resolve"
	request("POST", manage, "viewer", localOrigin, target, 404)
	request("POST", manage, "viewer", localOrigin, `{"id":42,"submission_time":"1796510000","owner":"alice"}`, 400)
	create := func() string {
		t.Helper()
		w := request("POST", manage, "owner", localOrigin, target, 201)
		var link struct{ Token string }
		if err := json.Unmarshal(w.Body.Bytes(), &link); err != nil || len(link.Token) != 22 {
			t.Fatalf("invalid link response: %v", err)
		}
		t.Cleanup(func() {
			if strings.Contains(logs.String(), link.Token) || strings.Contains(logs.String(), jobShareHash(link.Token)) {
				t.Error("shared link credential logged")
			}
		})
		return fmt.Sprintf(`{"token":%q}`, link.Token)
	}
	first := create()
	request("GET", manage+"?id=42&submission_time=1796510000", "viewer", "", "", 204)
	request("GET", manage+"?id=42&submission_time=1796510000", "owner", "", "", 200)
	request("POST", resolve, "", localOrigin, first, 401)
	request("POST", resolve, "viewer", "http://other.example", first, 403)
	second := create()
	app.sampleCluster(context.Background())
	requireMetrics(t, m, `ageui_job_shares_active{cluster="compute"} 1`)
	request("POST", resolve, "viewer", localOrigin, first, 404)
	request("DELETE", manage, "viewer", localOrigin, target, 204)
	w := request("POST", resolve, "viewer", localOrigin, second, 200)
	if !strings.Contains(w.Body.String(), `"status":"pending"`) ||
		!strings.Contains(w.Body.String(), `"owner":"alice"`) ||
		!strings.Contains(w.Body.String(), `"submit_cmd":"secret-command"`) ||
		!strings.Contains(w.Body.String(), `"waiting_reasons":[{"key":"jobWaitingSlots","count":1}]`) ||
		strings.Contains(w.Body.String(), "/secret/path") ||
		strings.Contains(w.Body.String(), "private-node") || strings.Contains(w.Body.String(), "private diagnostic") {
		t.Fatalf("unexpected shared active summary: %s", w.Body)
	}

	// A reused ID must never expose the new job. History is still visible by the original timestamp.
	app.jobDetails = func(context.Context, int) ([]jobDetailField, error) {
		return gridengine.ParseJobDetails("job_number: 42\nowner: alice\nsubmission_time: 1796510100\n"), nil
	}
	app.jobs.byOwner["alice"][0].Name = "reused-id"
	columns := make([]string, 53)
	copy(columns, strings.Split("main.q:node01:group:alice:simulation:42:account:0:1796510000:1796510020:1796510320:0:1:300", ":"))
	columns[50], columns[51] = "/secret/history", "qsub -l h_rt=00\xff10\xff00"
	if err := os.WriteFile(file, []byte(strings.Join(columns, ":")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w = request("POST", resolve, "viewer", localOrigin, second, 200)
	if payload := w.Body.String(); !strings.Contains(payload, `"status":"completed"`) ||
		!strings.Contains(payload, `"exit_status":1`) ||
		!strings.Contains(payload, `"submit_cmd":"qsub -l h_rt=00:10:00"`) ||
		strings.Contains(payload, "reused-id") || strings.Contains(payload, "/secret/history") ||
		strings.Contains(payload, "waiting_reasons") {
		t.Fatalf("unexpected shared completed summary: %s", payload)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	w = request("POST", resolve, "viewer", localOrigin, second, 200)
	if payload := w.Body.String(); !strings.Contains(payload, `"using_saved_data":true`) ||
		!strings.Contains(payload, `"name":"simulation"`) || strings.Contains(payload, "reused-id") {
		t.Fatalf("unexpected summary after rotation: %s", payload)
	}
	request("DELETE", manage, "owner", "http://other.example", target, 403)
	request("DELETE", manage, "owner", localOrigin, target, 204)
	request("POST", resolve, "viewer", localOrigin, second, 404)
	app.sampleCluster(context.Background())
	requireMetrics(t, m, `ageui_job_shares_active{cluster="compute"} 0`, `ageui_job_shares_total{cluster="compute",operation="revoke"} 1`, `ageui_job_shares_total{cluster="compute",operation="unavailable"} 2`, `ageui_job_shares_total{cluster="compute",operation="resolve"} 3`)
	verifyEvent(t, logs, "job_share", map[string]any{"username": "alice", "operation": "create", "job_id": float64(42), "includes_submit_command": true})
	verifyEvent(t, logs, "job_share", map[string]any{"username": "alice", "operation": "revoke", "removed": true})
	verifyEvent(t, logs, "job_share", map[string]any{"username": "bob", "operation": "revoke", "removed": false})
	verifyEvent(t, logs, "job_access", map[string]any{"username": "bob", "operation": "share", "result": "not_visible"})
	if strings.Contains(logs.String(), "secret-command") || strings.Contains(logs.String(), "/secret/path") {
		t.Fatal("sensitive job content logged")
	}
}

func TestExistingJobShareKeepsSubmissionCommandPrivate(t *testing.T) {
	store, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(t.TempDir(), "ageui.sqlite"), clusterID: "compute"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	key := jobShareKey{owner: "alice", id: 42, submitted: 1796510000}
	link, _, err := store.create(context.Background(), key, &sharedJob{ID: key.id}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	app := &application{
		shares: store, origin: localOrigin,
		jobs: &jobCache{byOwner: map[string][]job{"alice": {{ID: 42, Name: "simulation", Status: "pending"}}}},
		jobDetails: func(context.Context, int) ([]jobDetailField, error) {
			return gridengine.ParseJobDetails("job_number: 42\nowner: alice\nsubmission_time: 1796510000\nsubmit_cmd: qsub private"), nil
		},
	}
	app.sessions.start("viewer", "bob", time.Now().Add(time.Hour))
	r := httptest.NewRequest(http.MethodPost, "/api/job-shares/resolve", strings.NewReader(fmt.Sprintf(`{"token":%q}`, link)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", localOrigin)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "viewer"})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if payload := w.Body.String(); w.Code != http.StatusOK || strings.Contains(payload, "submit_cmd") ||
		!strings.Contains(payload, `"owner":"alice"`) {
		t.Fatalf("unexpected scope for existing link: %d %s", w.Code, payload)
	}
}
