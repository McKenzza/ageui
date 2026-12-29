package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProfileZone(t *testing.T) {
	loc, err := profileLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	start, _ := reportBoundary("2026-03-08", loc)
	end, _ := reportBoundary("2026-03-09", loc)
	if end.Sub(start) != 23*time.Hour {
		t.Fatal("expected DST transition")
	}
	s, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: t.TempDir() + "/profiles.db", clusterID: "one"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	ctx := context.Background()
	if _, err := s.profileZone(ctx, "alice", "Europe/Moscow", true); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ cluster, user, want string }{{"one", "bob", ""}, {"two", "alice", ""}, {"one", "alice", "Europe/Moscow"}} {
		s.cluster = test.cluster
		if got, err := s.profileZone(ctx, test.user, "", false); err != nil || got != test.want {
			t.Fatalf("%v: %q, %v", test, got, err)
		}
	}
}

func TestProfileAPI(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			cfg := metricsConfig{driver: driver, sqlitePath: t.TempDir() + "/profiles.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("profile-%d", time.Now().UnixNano())}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("no PostgreSQL test DSN")
			}
			s, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.db.Close()
			if s.postgres {
				if err := s.initAppRoles(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			defer func() { _, _ = s.db.Exec("DELETE FROM ageui_profiles WHERE cluster_id=$1", cfg.clusterID) }()
			defer func() { _, _ = s.db.Exec("DELETE FROM ageui_favorites WHERE cluster_id=$1", cfg.clusterID) }()
			app := &application{shares: s, origin: localOrigin, nodes: []string{"node1.example.org"}, queues: []string{"compute.q"}}
			app.sessions.start("session", "alice", time.Now().Add(time.Hour))
			request := func(method, token, origin, form string, want int) string {
				t.Helper()
				r := httptest.NewRequest(method, "/api/profile", strings.NewReader(form))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.Header.Set("Origin", origin)
				r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
				w := httptest.NewRecorder()
				app.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("profile status %d, want %d: %s", w.Code, want, w.Body.String())
				}
				return w.Body.String()
			}
			request("GET", "", "", "", 401)
			for _, tc := range []struct {
				roles *gridRoles
				want  string
			}{
				{nil, "unknown"},
				{&gridRoles{map[string]bool{}, map[string]bool{}}, "user"},
				{&gridRoles{map[string]bool{}, map[string]bool{"alice": true}}, "operator"},
				{&gridRoles{map[string]bool{"alice": true}, map[string]bool{"alice": true}}, "manager"},
			} {
				app.roles.Store(tc.roles)
				if !strings.Contains(request("GET", "session", "", "", 200), `"role":"`+tc.want+`"`) {
					t.Errorf("missing role %s", tc.want)
				}
			}
			t.Run("notifications", func(t *testing.T) {
				if _, err := s.db.Exec(notificationSchema); err != nil {
					t.Fatal(err)
				}
				app.mailer = &mailer{cfg: emailConfig{source: "auto"}}
				defer func() { app.mailer = nil }()
				app.sessionTTL = time.Hour
				w := httptest.NewRecorder()
				if app.issueSession(w, httptest.NewRequest("POST", "/api/login", nil), "", "alice", "alice@example.org", oidcBinding{}, nil, false, nil) != "success" {
					t.Fatal("sign in")
				}
				token := w.Result().Cookies()[0].Value
				save := func(token, data string, want int) {
					request("POST", token, localOrigin, "user=alice&notifications="+url.QueryEscape(data), want)
				}
				save("session", `{"failed":true}`, 409)
				save(token, `{"address":"bob@example.org"}`, 400)
				save(token, `{"waitMinutes":-1}`, 400)
				save(token, `{"runMinutes":525601}`, 400)
				save(token, `{"failed":true,"waitMinutes":30}`, 204)
				if !strings.Contains(request("GET", token, "", "", 200), `"failed":true`) {
					t.Fatal("missing saved preference")
				}
				rows, err := s.subscriptions(t.Context(), "")
				if err != nil || rows["alice"].Address != "alice@example.org" || rows["alice"].WaitMinutes != 30 {
					t.Fatal(rows, err)
				}
				save(token, "{}", 204)
				if rows, err = s.subscriptions(t.Context(), ""); err != nil || len(rows) != 0 {
					t.Fatal("unsubscribe", err)
				}
				save(token, `{"failed":true}`, 204)
				app.checkNotificationAddress(t.Context(), "alice", emailAddress{})
				if rows, err = s.subscriptions(t.Context(), ""); err != nil || len(rows) != 0 {
					t.Fatal("stale address", err)
				}
			})
			defer func() { _, _ = s.db.Exec("DELETE FROM ageui_density WHERE cluster_id=$1", cfg.clusterID) }()
			defer func() { _, _ = s.db.Exec("DELETE FROM ageui_start_tabs WHERE cluster_id=$1", cfg.clusterID) }()
			for _, form := range []string{"user=alice&startTab=other", "user=bob&startTab=nodes", "user=alice&startTab=jobs&compact=1", "user=alice&startTab=jobs&startTab=nodes"} {
				request("POST", "session", localOrigin, form, 400)
			}
			app.sessions.start("other", "bob", time.Now().Add(time.Hour))
			defer func() { _, _ = s.db.Exec("DELETE FROM ageui_layouts WHERE cluster_id=$1", cfg.clusterID) }()
			for _, layout := range []string{
				`{"overview":[],"mobile":["jobs"]}`, `{"overview":["load"],"mobile":[]}`,
				`{"overview":["load","load"],"mobile":["nodes"]}`, `{"overview":["other"],"mobile":["jobs"]}`,
				`{"overview":["jobs"],"mobile":["jobs","overview","nodes","queues","events"]}`,
				`{"overview":["recent"],"mobile":["last"]}`, `{"overview":["load"],"mobile":["jobs","jobs"]}`,
			} {
				request("POST", "session", localOrigin, "user=alice&layout="+url.QueryEscape(layout), 400)
			}
			layout := `{"overview":["summary","recent"],"mobile":["events","reports"]}`
			form := "user=alice&layout=" + url.QueryEscape(layout)
			request("POST", "session", localOrigin, form+"&compact=1", 400)
			request("POST", "session", localOrigin, form, 204)
			if !strings.Contains(request("GET", "session", "", "", 200), `"layout":`+layout) || strings.Contains(request("GET", "other", "", "", 200), `"layout":`) {
				t.Fatal("incorrect profile layout")
			}
			for _, tab := range []string{"overview", "jobs", "queues", "nodes", "events", "reports", "last"} {
				request("POST", "session", localOrigin, "user=alice&startTab="+tab, 204)
				if !strings.Contains(request("GET", "session", "", "", 200), `"startTab":"`+tab+`"`) ||
					!strings.Contains(request("GET", "other", "", "", 200), `"startTab":"last"`) {
					t.Fatal("incorrect start tab", tab)
				}
			}
			request("POST", "session", localOrigin, "user=alice&compact=2", 400)
			request("POST", "session", localOrigin, "user=alice&compact=1&timezone=UTC", 400)
			request("POST", "session", localOrigin, "user=bob&compact=1", 400)
			for _, value := range []string{"1", "0"} {
				request("POST", "session", localOrigin, "user=alice&compact="+value, 204)
				if !strings.Contains(request("GET", "session", "", "", 200), fmt.Sprintf(`"compact":%t`, value == "1")) {
					t.Fatal("density not saved")
				}
				if got, err := s.profileDensity(context.Background(), "bob", nil); err != nil || got {
					t.Fatal("density leaked")
				}
			}
			defer func() { _, _ = s.db.Exec("DELETE FROM ageui_filter_sets WHERE cluster_id=$1", cfg.clusterID) }()
			sets := "user=alice&scope=jobs&revision=0&filters=" + url.QueryEscape(`[{"name":"Build","default":true,"values":{"queue":["batch.q","gpu.q"]}}]`)
			request("POST", "session", "", sets, 403)
			request("POST", "session", localOrigin, strings.Replace(sets, "alice", "bob", 1), 400)
			request("POST", "session", localOrigin, strings.Replace(sets, "jobs", "unknown", 1), 400)
			request("POST", "session", localOrigin, sets, 204)
			request("POST", "session", localOrigin, sets, 409)
			if saved := request("GET", "session", "", "", 200); !strings.Contains(saved, `"jobs":{"revision":1`) || !strings.Contains(saved, "batch.q") {
				t.Fatalf("missing filters: %s", saved)
			}
			if other, err := s.filterSets(context.Background(), "bob"); err != nil || len(other) != 0 {
				t.Fatal("filters leaked")
			}
			request("POST", "session", localOrigin, "user=alice&scope=jobs&revision=1&filters=%5B%5D", 204)
			if strings.Contains(request("GET", "session", "", "", 200), "batch.q") {
				t.Fatal("filters not removed")
			}
			const pin = "user=alice&kind=node&name=node1.example.org&favorite=1"
			request("POST", "session", "", pin, 403)
			request("POST", "session", localOrigin, pin, 204)
			request("POST", "session", localOrigin, pin, 204)
			request("POST", "session", localOrigin, "user=alice&kind=queue&name=compute.q&favorite=1", 204)
			request("POST", "session", localOrigin, "user=alice&kind=node&name=missing&favorite=1", 400)
			request("POST", "session", localOrigin, "user=bob&kind=node&name=node1.example.org&favorite=1", 400)
			if other, err := s.favorites(context.Background(), "bob"); err != nil || len(other.Nodes)+len(other.Queues) != 0 {
				t.Fatal("favorites leaked to another user")
			}
			const body = "user=alice&timezone=Europe%2FMoscow"
			request("POST", "session", "", body, 403)
			request("POST", "session", localOrigin, "user=bob&timezone=UTC", 400)
			request("POST", "session", localOrigin, "user=alice&timezone=Invalid", 400)
			request("POST", "session", localOrigin, body, 200)
			if !strings.Contains(request("GET", "session", "", "", 200), "Europe/Moscow") {
				t.Fatal("missing saved time zone")
			}
			saved := request("GET", "session", "", "", 200)
			if !strings.Contains(saved, `"node":["node1.example.org"]`) || !strings.Contains(saved, `"queue":["compute.q"]`) {
				t.Fatalf("missing favorites: %s", saved)
			}
			request("POST", "session", localOrigin, "user=alice&kind=node&name=node1.example.org&favorite=0", 204)
			saved = request("GET", "session", "", "", 200)
			if strings.Contains(saved, "node1.example.org") || !strings.Contains(saved, "compute.q") || !strings.Contains(saved, "Europe/Moscow") {
				t.Fatal("remove affected other settings")
			}
			request("POST", "session", localOrigin, "user=alice&timezone=", 200)
			if strings.Contains(request("GET", "session", "", "", 200), "Europe/Moscow") {
				t.Fatal("failed to restore browser zone")
			}
		})
	}
}
