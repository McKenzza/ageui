package logging

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

const RequestIDHeader = "X-Request-ID"

type requestLoggerKey struct{}

type requestLog struct {
	logger   *slog.Logger
	username string
}

// SetAuthenticatedUser records the identity verified by the request handler.
func SetAuthenticatedUser(ctx context.Context, username string) {
	if entry, ok := ctx.Value(requestLoggerKey{}).(*requestLog); ok {
		entry.username = username
	}
}

func ConfiguredLevel(value string) (slog.Level, error) {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "", "INFO":
		return slog.LevelInfo, nil
	case "DEBUG":
		return slog.LevelDebug, nil
	case "WARN":
		return slog.LevelWarn, nil
	case "ERROR":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("log level must be DEBUG, INFO, WARN, or ERROR")
	}
}

func New(component string, level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})).With("component", component)
}

func RequestLogger(ctx context.Context) *slog.Logger {
	if entry, ok := ctx.Value(requestLoggerKey{}).(*requestLog); ok {
		if entry.username != "" {
			return entry.logger.With("username", entry.username)
		}
		return entry.logger
	}
	return slog.Default()
}

func requestID(r *http.Request, acceptUpstreamID bool) (string, error) {
	if acceptUpstreamID {
		if values := r.Header.Values(RequestIDHeader); len(values) == 1 && len(values[0]) == 32 {
			if _, err := hex.DecodeString(values[0]); err == nil {
				return strings.ToLower(values[0]), nil
			}
		}
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

type responseStatus struct {
	http.ResponseWriter
	status int
	bytes  int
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
	n, err := w.ResponseWriter.Write(body)
	w.bytes += n
	return n, err
}

func Access(logger *slog.Logger, next http.Handler, acceptUpstreamID bool) http.Handler {
	return AccessObserved(logger, next, acceptUpstreamID, nil)
}

type Observer interface {
	Begin(*http.Request) func(status, bytes int, duration time.Duration)
}

func AccessObserved(logger *slog.Logger, next http.Handler, acceptUpstreamID bool, observer Observer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		id, err := requestID(r, acceptUpstreamID)
		if err != nil {
			logger.ErrorContext(r.Context(), "request_id_generation_failed")
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		entry := &requestLog{logger: logger.With("request_id", id)}
		r = r.Clone(context.WithValue(r.Context(), requestLoggerKey{}, entry))
		r.Header.Set(RequestIDHeader, id)
		w.Header().Set(RequestIDHeader, id)
		response := &responseStatus{ResponseWriter: w}
		if observer != nil {
			finish := observer.Begin(r)
			defer func() {
				status := response.status
				if status == 0 {
					status = http.StatusOK
				}
				finish(status, response.bytes, time.Since(started))
			}()
		}
		next.ServeHTTP(response, r)

		status := response.status
		if status == 0 {
			status = http.StatusOK
		}
		level := slog.LevelInfo
		if status >= 500 {
			level = slog.LevelError
		}
		RequestLogger(r.Context()).Log(r.Context(), level, "http_request",
			"method", r.Method,
			"path", r.URL.EscapedPath(),
			"status", status,
			"response_bytes", response.bytes,
			"duration_ms", float64(time.Since(started))/float64(time.Millisecond),
		)
	})
}
