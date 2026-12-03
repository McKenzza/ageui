package logging

import (
	"log/slog"
	"net/http"
	"os"
	"time"
)

func New(component string) *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("component", component)
}

type responseStatus struct {
	http.ResponseWriter
	status int
}

// Unwrap lets http.ResponseController reach the original writer, including
// when the frontend reverse proxy needs to flush a streamed response.
func (w *responseStatus) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *responseStatus) WriteHeader(status int) {
	if w.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseStatus) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(body)
}

func Access(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		response := &responseStatus{ResponseWriter: w}
		next.ServeHTTP(response, r)

		status := response.status
		if status == 0 {
			status = http.StatusOK
		}
		logger.InfoContext(r.Context(), "http_request",
			"method", r.Method,
			"path", r.URL.EscapedPath(),
			"status", status,
			"duration_ms", float64(time.Since(started))/float64(time.Millisecond),
		)
	})
}
