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
