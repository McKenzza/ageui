package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJobActionsCheckSessionAndLiveJob(t *testing.T) {
	held := true
	waiting := job{ID: 42, Name: "simulation", Status: "pending", SubmissionTime: "2026-12-10T12:00:00", UserHold: new(bool)}
	resumable := waiting
	resumable.Status = "held"
	resumable.UserHold = &held
	running := waiting
	running.Status = "running"
	for _, tc := range []struct {
		name, action, cookie, origin string
		live                         map[string][]job
		want                         int
	}{
		{"unsigned", "hold", "", localOrigin, nil, 401},
		{"wrong origin", "hold", "alice", "https://other.example.org", nil, 403},
		{"other owner's job", "cancel", "bob", localOrigin, map[string][]job{"alice": {waiting}}, 404},
		{"stale ownership", "cancel", "alice", localOrigin, map[string][]job{"bob": {waiting}}, 404},
		{"running job cannot be held", "hold", "alice", localOrigin, map[string][]job{"alice": {running}}, 409},
		{"job without user hold cannot be resumed", "resume", "alice", localOrigin, map[string][]job{"alice": {waiting}}, 409},
		{"place hold", "hold", "alice", localOrigin, map[string][]job{"alice": {waiting}}, 204},
		{"release user hold", "resume", "alice", localOrigin, map[string][]job{"alice": {resumable}}, 204},
		{"lost confirmation", "cancel", "alice", localOrigin, map[string][]job{"alice": {running}}, 502},
		{"cancel running job", "cancel", "alice", localOrigin, map[string][]job{"alice": {running}}, 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invoked := false
			lookups := 0
			app := &application{
				origin: localOrigin,
				jobs:   &jobCache{byOwner: map[string][]job{"alice": {waiting}}},
				liveJobs: func(_ context.Context, user string) (map[string][]job, error) {
					if user != "alice" {
						t.Fatalf("unexpected lookup owner %q", user)
					}
					lookups++
					return tc.live, nil
				},
				changeJob: func(_ context.Context, action string, id int, tasks string) error {
					if invoked {
						t.Fatal("replayed mutation")
					}
					invoked = true
					if tc.want == 502 {
						return errAgentUncertain
					}
					if action != tc.action || id != 42 {
						t.Fatalf("unexpected action: %s %d", action, id)
					}
					return nil
				},
			}
			app.sessions.start("alice", "alice", time.Now().Add(time.Hour))
			app.sessions.start("bob", "bob", time.Now().Add(time.Hour))
			body := `{"action":"` + tc.action + `","name":"simulation","submission_time":"2026-12-10T12:00:00"}`
			req := httptest.NewRequest(http.MethodPost, "/api/jobs/42/actions?owner=alice", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("X-AgeUI-Username", "alice")
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: cookieName, Value: tc.cookie})
			}
			response := httptest.NewRecorder()
			app.ServeHTTP(response, req)
			if tc.want == 502 && (lookups != 2 || !strings.Contains(response.Body.String(), "job_action_uncertain")) {
				t.Fatal(lookups, response.Body)
			}
			if response.Code != tc.want || invoked != (tc.want == http.StatusNoContent || tc.want == 502) {
				t.Fatalf("status=%d, invoked=%t, want status %d: %s", response.Code, invoked, tc.want, response.Body)
			}
		})
	}
}

func TestGridEngineActionsTargetOnlyOneJobID(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "args")
	g := &gridEngine{qstat: filepath.Join(dir, "qstat"), env: append(os.Environ(), "AGEUI_TEST_ACTION_ARGS="+record)}
	for _, tc := range []struct{ action, binary, args string }{
		{"hold", "qhold", "-h\nu\n42\n"},
		{"resume", "qrls", "-h\nu\n42\n"},
		{"hold-job", "qhold", "-h\no\n42\n"}, {"release-job", "qrls", "-h\no\n42\n"},
		{"suspend-job", "qmod", "-sj\n42\n"},
		{"resume-job", "qmod", "-usj\n42\n"},
		{"reschedule-job", "qmod", "-rj\n42\n"},
		{"cancel", "qdel", "42\n"},
		{"cancel-job", "qdel", "42\n"},
	} {
		script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$AGEUI_TEST_ACTION_ARGS\"\n"
		if err := os.WriteFile(filepath.Join(dir, tc.binary), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := g.changeJob(context.Background(), tc.action, 42, ""); err != nil {
			t.Fatal(err)
		}
		args, err := os.ReadFile(record)
		if err != nil || string(args) != tc.args {
			t.Fatalf("%s received %q (%v), want %q", tc.binary, args, err, tc.args)
		}
		for _, selector := range []string{"1", "2-8:2", "all"} {
			if err := g.changeJob(t.Context(), tc.action, 42, selector); err != nil {
				t.Fatal(err)
			}
			expected := tc.args
			if selector != "all" {
				suffix := "42." + selector + "\n"
				if tc.binary == "qdel" {
					suffix = "42\n-t\n" + selector + "\n"
				}
				expected = strings.TrimSuffix(tc.args, "42\n") + suffix
			}
			got, err := os.ReadFile(record)
			if err != nil || string(got) != expected {
				t.Fatalf("%s %q want %q", tc.action, got, expected)
			}
		}
	}
	if err := g.changeJob(context.Background(), "cancel", 0, ""); err == nil {
		t.Fatal("accepted an invalid job ID")
	}
}

func TestGridEngineSeparatesUserHoldFromOtherHolds(t *testing.T) {
	qstat := filepath.Join(t.TempDir(), "qstat")
	script := `#!/bin/sh
test "$1" = -xml && test "$2" = -u && test "$3" = alice || exit 1
printf '%s\n' '<job_info><job_info>'
printf '%s\n' '<job_list state="pending"><JB_job_number>1</JB_job_number><JB_owner>alice</JB_owner><state>hqw</state></job_list>'
if test "$#" = 3; then
  printf '%s\n' '<job_list state="pending"><JB_job_number>2</JB_job_number><JB_owner>alice</JB_owner><state>hqw</state></job_list>'
  printf '%s\n' '<job_list state="running"><JB_job_number>3</JB_job_number><JB_owner>alice</JB_owner><state>hr</state></job_list>'
  printf '%s\n' '<job_list state="pending"><JB_job_number>4</JB_job_number><JB_owner>alice</JB_owner><state>qw</state></job_list>'
else
  test "$4" = -s || exit 1
  case "$5" in
    hu) ;;
    ho) echo '<job_list state="pending"><JB_job_number>2</JB_job_number><JB_owner>alice</JB_owner><state>hqw</state></job_list>';;
    *) exit 1;;
  esac
fi
printf '%s\n' '</job_info></job_info>'
`
	if err := os.WriteFile(qstat, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	engine := gridEngine{qstat: qstat, adminJobActions: true}
	jobs, err := engine.jobsFor(context.Background(), "alice")
	got := jobs["alice"]
	if err != nil || len(got) != 4 ||
		got[0].Status != "held" || !got[0].OnHold || got[0].UserHold == nil || !*got[0].UserHold ||
		got[1].OperatorHold == nil || !*got[1].OperatorHold || got[1].Status != "held" || !got[1].OnHold || got[1].UserHold == nil || *got[1].UserHold ||
		got[2].Status != "running" || !got[2].OnHold ||
		got[3].Status != "pending" || got[3].OnHold {
		t.Fatalf("could not distinguish user and other holds: %+v (%v)", got, err)
	}
}
