package main

import (
	"net/http/httptest"
	"testing"
)

func TestHealthIndependentOfReadiness(t *testing.T) {
	// Neither an unready HA cluster nor an exhausted API budget should fail liveness.
	app := &application{ha: &haCluster{}, limits: &apiLimits{}}
	for _, path := range []string{"/healthz", "/api/healthz"} {
		for method, status := range map[string]int{"GET": 200, "HEAD": 200, "POST": 405} {
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
			if rec.Code != status || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s %s: %d", method, path, rec.Code)
			}
			if method == "HEAD" && rec.Body.Len() != 0 {
				t.Error("HEAD included a body")
			}
			if method == "GET" && rec.Body.String() != `{"status":"ok"}` {
				t.Error("unexpected health response")
			}
			if status == 405 && rec.Header().Get("Allow") != "GET, HEAD" {
				t.Error("missing allowed methods")
			}
		}
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "/api/readyz", nil))
	if rec.Code != 503 {
		t.Fatalf("unready HA replica returned %d", rec.Code)
	}
}
