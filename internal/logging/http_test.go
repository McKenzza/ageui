package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccessUsesInternalRequestIDAndLogsServerError(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	handler := Access(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		RequestLogger(r.Context()).Info("handler_event")
		http.Error(w, "unavailable", http.StatusBadGateway)
	}), false)
	const supplied = "abcdef0123456789abcdef0123456789"
	request := httptest.NewRequest(http.MethodGet, "/api/jobs?token=query-marker", nil)
	request.Header.Set(RequestIDHeader, supplied)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	id := response.Header().Get(RequestIDHeader)
	if len(id) != 32 || id == supplied {
		t.Fatalf("expected a generated request ID, got %q", id)
	}
	if strings.Contains(logs.String(), "query-marker") {
		t.Fatal("query string appeared in logs")
	}
	decoder := json.NewDecoder(&logs)
	for _, want := range []struct{ message, level string }{
		{"handler_event", "INFO"}, {"http_request", "ERROR"},
	} {
		var event struct {
			Message       string `json:"msg"`
			Level         string `json:"level"`
			RequestID     string `json:"request_id"`
			ResponseBytes int    `json:"response_bytes"`
		}
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event.Message != want.message || event.Level != want.level || event.RequestID != id {
			t.Fatalf("unexpected event: %+v", event)
		}
		if want.message == "http_request" && event.ResponseBytes != response.Body.Len() {
			t.Fatalf("logged %d response bytes, want %d", event.ResponseBytes, response.Body.Len())
		}
	}
}

func TestAccessAcceptsOnlyOneValidUpstreamID(t *testing.T) {
	const id = "abcdef0123456789abcdef0123456789"
	for _, tc := range []struct {
		name     string
		values   []string
		preserve bool
	}{
		{"valid", []string{strings.ToUpper(id)}, true},
		{"multiple", []string{id, id}, false},
		{"invalid hex", []string{strings.Repeat("x", 32)}, false},
		{"missing", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, nil))
			handler := Access(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/authenticated" {
					SetAuthenticatedUser(r.Context(), "alice")
				}
				w.Write([]byte("ok"))
			}), true)
			for _, path := range []string{"/authenticated", "/anonymous"} {
				request := httptest.NewRequest(http.MethodGet, path, nil)
				for _, value := range tc.values {
					request.Header.Add(RequestIDHeader, value)
				}
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				got := response.Header().Get(RequestIDHeader)
				if len(got) != 32 || (got == id) != tc.preserve {
					t.Fatalf("unexpected request ID %q", got)
				}
			}
			decoder := json.NewDecoder(&output)
			for _, username := range []string{"alice", ""} {
				var event struct {
					Username string `json:"username"`
				}
				if err := decoder.Decode(&event); err != nil {
					t.Fatal(err)
				}
				if event.Username != username {
					t.Fatalf("logged username %q, want %q", event.Username, username)
				}
			}
		})
	}
}
