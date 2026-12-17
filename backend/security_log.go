package main

import (
	"log/slog"
	"net/http"

	"ageui/internal/logging"
)

// Use the same trusted proxy policy as the request limits. Never log raw
// forwarded headers, credentials, link tokens or unverified account names.
func (l *apiLimits) securityLog(r *http.Request) *slog.Logger {
	logger := logging.RequestLogger(r.Context())
	if l != nil {
		if ip := clientIP(r, l.proxies); ip.IsValid() {
			return logger.With("client_ip", ip.String())
		}
	}
	return logger
}

func (a *application) jobNotVisible(r *http.Request, id int64, operation string) {
	a.monitor.deny(operation)
	a.limits.securityLog(r).InfoContext(r.Context(), "job_access", "operation", operation, "job_id", id, "result", "not_visible")
}

func (a *application) rejectOrigin(w http.ResponseWriter, r *http.Request) {
	reason := "origin_mismatch"
	if r.Header.Get("Origin") == "" {
		reason = "missing_origin"
	}
	if a.monitor != nil {
		a.monitor.csrf.WithLabelValues(reason).Inc()
	}
	a.limits.securityLog(r).WarnContext(r.Context(), "csrf_rejected", "reason", reason)
	writeError(w, http.StatusForbidden, "forbidden", "Запрос отклонён.")
}
