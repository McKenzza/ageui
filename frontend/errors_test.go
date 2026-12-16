package main

import (
	"html/template"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestErrorPages(t *testing.T) {
	files, err := fs.Sub(assets, "static")
	if err != nil {
		t.Fatal(err)
	}
	view := template.Must(template.ParseFS(assets, "templates/error.html"))
	handler := pageHandler(files, view)
	for _, tc := range []struct {
		method, path string
		code         int
		text         string
	}{
		{http.MethodGet, "/", 200, "jobs-screen"},
		{http.MethodGet, "/login", 200, "loginHeading"},
		{http.MethodGet, "/s", 200, "shared-job-card"},
		{http.MethodGet, "/docs/api", 200, "POST /api/login"},
		{http.MethodHead, "/docs/api", 200, ""},
		{http.MethodGet, "/changelog", 200, "Pre-release"},
		{http.MethodHead, "/changelog", 200, ""},
		{http.MethodGet, "/style.css", 200, ".error-page"},
		{http.MethodGet, "/errors/401", 401, `href="/login"`},
		{http.MethodGet, "/errors/403", 403, "Forbidden"},
		{http.MethodGet, "/missing", 404, "Not Found"},
		{http.MethodGet, "/fonts/", 404, "Not Found"},
		{http.MethodGet, "/errors/200", 404, "Not Found"},
		{http.MethodPost, "/", 405, "Method Not Allowed"},
		{http.MethodGet, "/errors/500", 500, "Internal Server Error"},
		{http.MethodGet, "/errors/503", 503, "Service Unavailable"},
		{http.MethodGet, "/errors/599", 599, "Request failed"},
		{http.MethodHead, "/missing", 404, ""},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.text) {
			t.Errorf("%s %s: got status %d, want %d with %q", tc.method, tc.path, rec.Code, tc.code, tc.text)
		}
		if tc.method == http.MethodHead && rec.Body.Len() != 0 {
			t.Errorf("HEAD %s returned a body", tc.path)
		}
		if tc.code >= 400 && (rec.Header().Get("Cache-Control") != "no-store" ||
			rec.Header().Get("Content-Type") != "text/html; charset=utf-8") {
			t.Errorf("%s: unexpected error headers %v", tc.path, rec.Header())
		}
	}
}

func TestSessionPagesNotStored(t *testing.T) {
	files, err := fs.Sub(assets, "static")
	if err != nil {
		t.Fatal(err)
	}
	handler := pageHandler(files, template.Must(template.ParseFS(assets, "templates/error.html")))
	for _, path := range []string{"/", "/login", "/s", "/login.html", "/shared-job.html", "/index.html", "/style.css"} {
		for _, method := range []string{"GET", "HEAD"} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
			if rec.Code >= 400 || (rec.Result().Header.Get("Cache-Control") == "no-store") != (path != "/style.css") {
				t.Errorf("%s %s: status %d, cache policy %q", method, path, rec.Code, rec.Header().Get("Cache-Control"))
			}
		}
	}
}
