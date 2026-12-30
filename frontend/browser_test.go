//go:build browser

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestHistoryInBrowser(t *testing.T) {
	files, err := fs.Sub(assets, "static")
	if err != nil {
		t.Fatal(err)
	}
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	static := http.FileServer(http.FS(files))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, strings.Replace(string(index), "<head>", `<head><script src="/browser-fixture.js"></script>`, 1))
	})
	mux.HandleFunc("GET /browser-fixture.js", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/history-browser.js")
	})
	mux.HandleFunc("/api/traffic-test", func(w http.ResponseWriter, r *http.Request) {
		reportUploadSize(w.Header(), r.ContentLength)
		fmt.Fprint(w, strings.Repeat("x", 1500))
	})
	mux.Handle("/", static)
	server := httptest.NewServer(mux)
	defer server.Close()

	for _, tc := range []struct {
		name, path string
		width      int
	}{
		{"traffic", "/?test=traffic", 1366}, {"mobile traffic", "/?test=traffic", 390},
		{"watch", "/?test=watch", 1366}, {"mobile watch", "/?test=watch", 390},
		{"inbox", "/?test=inbox", 1366}, {"mobile inbox", "/?test=inbox", 390},
		{"operator jobs", "/?test=operator-jobs", 1366}, {"mobile operator jobs", "/?test=operator-jobs", 390},
		{"scope", "/?test=job-scope", 1366}, {"scope mobile", "/?test=job-scope", 390},
		{"notification", "/?test=notification&job=42&submitted=1700000000&completed=1", 1366},
		{"500", "/", 500}, {"1366", "/", 1366}, {"filter reload", "/?test=filter-reload", 1366},
		{"advanced", "/?test=advanced", 1366}, {"mobile advanced", "/?test=advanced", 390},
		{"shortcuts", "/?test=shortcuts", 1366}, {"mobile shortcuts", "/?test=shortcuts", 390},
		{"search", "/?test=search", 1366}, {"mobile search", "/?test=search", 500},
		{"sets", "/?test=sets", 1366}, {"local sets", "/?test=local-sets", 500},
		{"favorites", "/?test=favorites", 1366}, {"local favorites", "/?test=local-favorites", 500},
		{"card events", "/?test=card-events", 1366}, {"mobile card events", "/?test=card-events", 390},
		{"grouping", "/?test=grouping", 1366}, {"mobile grouping", "/?test=grouping", 390},
		{"queue load", "/?test=queue-load", 1366}, {"mobile queue load", "/?test=queue-load", 390},
		{"overview", "/?test=overview", 1366}, {"mobile overview", "/?test=overview", 390},
		{"mobile more", "/?test=mobile-more", 320},
		{"density", "/?test=density", 1366}, {"mobile density", "/?test=local-density", 390},
		{"comparison", "/?test=comparison", 1366}, {"mobile comparison", "/?test=comparison", 390},
		{"sparklines", "/?test=sparklines", 1366}, {"trends", "/?test=trends", 1366},
		{"node selection", "/?test=selection", 1366}, {"mobile node views", "/?test=mobile-views", 390},
		{"profile layout", "/?test=layout", 1366}, {"mobile layout", "/?test=local-layout", 390},
		{"start tab", "/?test=start-tab", 1366}, {"mobile start tab", "/?test=local-start-tab", 390},
		{"admin checks", "/?test=admin-check", 1366}, {"mobile admin checks", "/?test=admin-check", 390},
		{"agents", "/?test=agents", 1366}, {"mobile agents", "/?test=agents", 390},
		{"system", "/?test=system", 1366}, {"mobile system", "/?test=system", 390},
		{"restricted administration", "/?view=administration&test=denied-admin", 390},
		{"direct administration", "/?view=administration&test=audit", 1366},
		{"audit", "/?test=audit", 1366}, {"mobile audit", "/?test=audit", 390},
		{"permissions revocation", "/?test=revocation", 1366},
		{"permissions", "/?test=permissions", 1366}, {"mobile permissions", "/?test=permissions", 390},
		{"profile zone", "/?test=zone", 500}, {"archive report", "/?test=archive", 500}, {"queue link", "/?queue=compute.q&source=events", 1366}, {"node link", "/?node=node1.example.org&source=events", 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output := dumpBrowserPage(t, server.URL+tc.path, tc.width)
			for _, line := range strings.Split(output, "\n") {
				if !strings.Contains(line, "<body") || !strings.Contains(line, "data-browser-result=") {
					continue
				}
				if strings.Contains(line, `data-browser-result="passed"`) {
					return
				}
				t.Fatalf("browser checks failed: %s", strings.TrimSpace(line))
			}
			t.Fatal("browser did not report a result")
		})
	}
}

func TestSharedJobInBrowser(t *testing.T) {
	files, err := fs.Sub(assets, "static")
	if err != nil {
		t.Fatal(err)
	}
	login, err := fs.ReadFile(files, "login.html")
	if err != nil {
		t.Fatal(err)
	}
	view := template.Must(template.ParseFS(assets, "templates/error.html"))
	mux := http.NewServeMux()
	mux.Handle("/", securityHeaders(pageHandler(files, view), false))
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, strings.Replace(string(login), "</head>", `<script src="/share-login-fixture.js" defer></script></head>`, 1))
	})
	mux.HandleFunc("GET /share-login-fixture.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, `window.addEventListener("load", () => {
			document.querySelector("#username").value = "viewer";
			document.querySelector("#password").value = "test";
			document.querySelector(".login-form").requestSubmit();
		});`)
	})
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("username") != "viewer" || r.FormValue("password") != "test" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "test_session", Value: "viewer", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	token := strings.Repeat("A", 22)
	waitingToken := strings.Repeat("B", 22)
	mux.HandleFunc("POST /api/job-shares/resolve", func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie("test_session"); err != nil || cookie.Value != "viewer" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var payload struct{ Token string }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || (payload.Token != token && payload.Token != waitingToken) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if payload.Token == waitingToken {
			fmt.Fprintf(w, `{"job":{"id":43,"name":"Waiting for a node","status":"pending","waiting_reasons":[{"key":"jobWaitingHostMemory","values":{"host":"node-c04","resource":"m_mem_free","requested":"1500G","available":"515.747G"}}]},"expires_at":%d}`,
				time.Now().Add(time.Hour).Unix())
			return
		}
		fmt.Fprintf(w, `{"job":{"id":42,"name":"Viewer's <b>simulation</b>","status":"completed","owner":"alice","submit_cmd":"qsub simulation.sh","slots":3,"queue":"compute.q","node":"node42.example.org","failed":0,"exit_status":0},"expires_at":%d,"using_saved_data":true}`,
			time.Now().Add(time.Hour).Unix())
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	body := dumpBrowserPage(t, server.URL+"/s#"+token, 500)
	if !strings.Contains(body, `id="shared-job-name">Viewer's &lt;b&gt;simulation&lt;/b&gt;</h2>`) ||
		!strings.Contains(body, "Showing the job data saved when the link was created.") ||
		!strings.Contains(body, ">alice</dd>") || !strings.Contains(body, ">qsub simulation.sh</dd>") ||
		!strings.Contains(body, `href="/?node=node42.example.org"`) || !strings.Contains(body, ">node42</a>") ||
		!strings.Contains(body, `href="/?queue=compute.q"`) ||
		!strings.Contains(body, `id="shared-job-waiting" class="job-waiting" aria-labelledby="shared-job-waiting-heading" hidden`) {
		t.Fatal("shared job did not open after signing in or rendered incorrect fields")
	}

	waiting := dumpBrowserPage(t, server.URL+"/s#"+waitingToken, 500)
	if !strings.Contains(waiting, "Possible reasons for waiting") ||
		!strings.Contains(waiting, "Not enough memory on node-c04") ||
		!strings.Contains(waiting, "requested 1500G, available 515.747G") ||
		strings.Contains(waiting, `id="shared-job-waiting" class="job-waiting" aria-labelledby="shared-job-waiting-heading" hidden`) {
		t.Fatal("shared pending job did not show the waiting summary")
	}
}

func dumpBrowserPage(t *testing.T, url string, width int) string {
	t.Helper()
	chrome := os.Getenv("AGEUI_TEST_CHROME")
	if chrome == "" {
		t.Fatal("set AGEUI_TEST_CHROME to the path of a Chromium or Chrome binary")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	budget := 5000
	// The archive scenario encodes several multi-page PDFs before dumping the DOM.
	if strings.HasSuffix(url, "?test=archive") {
		budget = 15000
	}
	args := []string{
		"--headless", "--no-first-run", "--disable-background-networking", "--disable-dev-shm-usage",
		"--user-data-dir=" + t.TempDir(), fmt.Sprintf("--window-size=%d,900", width),
		"--force-prefers-reduced-motion", fmt.Sprintf("--virtual-time-budget=%d", budget), "--dump-dom",
	}
	if os.Getenv("AGEUI_TEST_CHROME_NO_SANDBOX") == "1" {
		args = append(args, "--no-sandbox")
	}
	output, err := exec.CommandContext(ctx, chrome, append(args, url)...).CombinedOutput()
	if err != nil {
		t.Fatalf("browser failed: %v", err)
	}
	return string(output)
}

func TestLoginThrottleInBrowser(t *testing.T) {
	files, err := fs.Sub(assets, "static")
	if err != nil {
		t.Fatal(err)
	}
	login, err := fs.ReadFile(files, "login.html")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(files)))
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, strings.Replace(string(login), "</head>", `<script>
 window.addEventListener("load",()=>{
 const form=document.querySelector(".login-form");
 const button=form.querySelector("button");
 const message=document.querySelector(".login-error");
 const observer=new MutationObserver(()=>{
 if(button.disabled && message.textContent.includes("2 s")) document.body.dataset.throttled="yes";
 if(document.body.dataset.throttled && !button.disabled && !message.textContent) document.body.dataset.ready="yes";
 });
 observer.observe(form,{childList:true,subtree:true,attributes:true});
 form.elements.username.value="viewer";
 form.elements.password.value="test";
 form.requestSubmit();
 });
 </script></head>`, 1))
	})
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	if !strings.Contains(dumpBrowserPage(t, server.URL+"/login", 500), `data-ready="yes"`) {
		t.Fatal("login did not show the countdown and re-enable submission")
	}
}

func TestOIDCInBrowser(t *testing.T) {
	files, err := fs.Sub(assets, "static")
	if err != nil {
		t.Fatal(err)
	}
	login, err := fs.ReadFile(files, "login.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"ldap", "both", "oidc"} {
		t.Run(mode, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.Handle("/", http.FileServer(http.FS(files)))
			mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Write(login)
			})
			mux.HandleFunc("GET /api/auth/status", func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, `{"ldap":{"status":"available"},"oidc":{"status":"slow"}}`)
			})
			mux.HandleFunc("GET /api/auth/config", func(w http.ResponseWriter, r *http.Request) {
				_, err := r.Cookie("test")
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"mode":%q,"provider":"Grid SSO","autoRedirect":%t,"signedIn":%t}`, mode, mode == "oidc", err == nil)
			})
			mux.HandleFunc("GET /api/auth/oidc/login", func(w http.ResponseWriter, r *http.Request) {
				http.SetCookie(w, &http.Cookie{Name: "test", Value: "ok", Path: "/"})
				http.Redirect(w, r, "/login?sso=success", 303)
			})
			mux.HandleFunc("GET /s", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, `<body><script>document.body.textContent=location.hash</script></body>`)
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			page := dumpBrowserPage(t, server.URL+"/login?logout=1", 390)
			if strings.Contains(page, `data-status="available"`) != (mode != "oidc") || strings.Contains(page, `data-status="slow"`) != (mode != "ldap") {
				t.Fatal("missing or unexpected provider indicators")
			}
			if strings.Contains(page, `<form hidden`) != (mode == "oidc") || strings.Contains(page, "Sign in with Grid SSO") != (mode != "ldap") ||
				strings.Contains(page, `id="sso-login" hidden`) != (mode == "ldap") || !strings.Contains(page, "login-form") {
				t.Fatal("unexpected auth options")
			}
			if mode == "oidc" {
				token := strings.Repeat("x", 22)
				if !strings.Contains(dumpBrowserPage(t, server.URL+"/login#"+token, 1366), "<body>#"+token) {
					t.Fatal("lost shared link")
				}
				if !strings.Contains(dumpBrowserPage(t, server.URL+"/login?sso=account_blocked", 500), "Your AgeUI account is blocked") {
					t.Fatal("blocked account redirect")
				}
				if !strings.Contains(dumpBrowserPage(t, server.URL+"/login?sso=denied", 500), "Sign-in cancelled") {
					t.Fatal("error redirect loop")
				}
			}
		})
	}
}
