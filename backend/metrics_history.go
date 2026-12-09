package main

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMetricsRange = 24 * time.Hour
	maxMetricsRange     = 31 * 24 * time.Hour
)

func (a *application) serveMetricsHistory(w http.ResponseWriter, r *http.Request) {
	if !a.metricsEnabled {
		writeError(w, http.StatusServiceUnavailable, "metrics_disabled", "История метрик отключена.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_metrics_query", "Некорректные параметры истории метрик.")
		return
	}
	kind, name := query.Get("kind"), query.Get("name")
	to, validTo := metricTime(query["to"], time.Now().Unix()+1)
	from, validFrom := metricTime(query["from"], max(0, to-int64(defaultMetricsRange/time.Second)))
	if (kind != queueMetricKind && kind != nodeMetricKind) || strings.TrimSpace(name) == "" ||
		len(name) > 255 || len(query["kind"]) != 1 || len(query["name"]) != 1 ||
		!validTo || !validFrom || from >= to || to-from > int64(maxMetricsRange/time.Second) {
		writeError(w, http.StatusBadRequest, "invalid_metrics_query", "Некорректные параметры истории метрик.")
		return
	}
	if a.metrics == nil {
		writeError(w, http.StatusServiceUnavailable, "metrics_unavailable", "История метрик временно недоступна.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), metricsTimeout)
	defer cancel()
	samples, err := a.metrics.history(ctx, kind, name, from, to)
	if err != nil {
		if r.Context().Err() == nil {
			logMetricsFailure(r.Context(), a.metrics.cfg.driver, "read", err)
		}
		writeError(w, http.StatusServiceUnavailable, "metrics_unavailable", "История метрик временно недоступна.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ClusterID string         `json:"cluster_id"`
		Kind      string         `json:"kind"`
		Name      string         `json:"name"`
		Samples   []metricSample `json:"samples"`
	}{ClusterID: a.metrics.cfg.clusterID, Kind: kind, Name: name, Samples: samples})
}

func metricTime(values []string, fallback int64) (int64, bool) {
	if len(values) == 0 {
		return fallback, true
	}
	value, err := strconv.ParseInt(values[0], 10, 64)
	return value, len(values) == 1 && err == nil && value >= 0
}
