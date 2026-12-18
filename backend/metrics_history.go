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
	maxUtilizationRange = 90 * 24 * time.Hour
	queueSlotsView      = "queue_slots"
	queueJobsView       = "queue_jobs"
	nodeCPUView         = "node_cpu"
	nodeRAMView         = "node_ram"
)

func (a *application) serveMetricsHistory(w http.ResponseWriter, r *http.Request) {
	if !a.metricsEnabled {
		writeError(w, http.StatusServiceUnavailable, "metrics_disabled", "История метрик отключена.")
		return
	}
	query, err := metricsHistoryQuery(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_metrics_query", "Некорректные параметры истории метрик.")
		return
	}
	kind, names := query.Get("kind"), query["name"]
	view := query.Get("view")
	mode := query.Get("mode")
	maxRange := maxMetricsRange
	if view != "" {
		maxRange = maxUtilizationRange
	}
	to, validTo := metricTime(query["to"], time.Now().Unix()+1)
	from, validFrom := metricTime(query["from"], max(0, to-int64(defaultMetricsRange/time.Second)))
	validView := (view == "" && r.Method == http.MethodGet && len(names) == 1) ||
		((view == queueSlotsView || view == queueJobsView) && kind == queueMetricKind) ||
		((view == nodeCPUView || view == nodeRAMView) && kind == nodeMetricKind)
	validMode := mode == "" || (mode == "separate" && view != "" && len(names) <= maxUtilizationSeries)
	if (kind != queueMetricKind && kind != nodeMetricKind) || len(names) == 0 ||
		len(query["kind"]) != 1 || len(query["view"]) > 1 || len(query["mode"]) > 1 || !validView || !validMode ||
		!validTo || !validFrom || from >= to || to-from > int64(maxRange/time.Second) {
		writeError(w, http.StatusBadRequest, "invalid_metrics_query", "Некорректные параметры истории метрик.")
		return
	}
	for _, name := range names {
		if strings.TrimSpace(name) == "" || len(name) > 255 {
			writeError(w, http.StatusBadRequest, "invalid_metrics_query", "Некорректное имя очереди или вычислительного узла.")
			return
		}
	}
	if a.metrics == nil {
		writeError(w, http.StatusServiceUnavailable, "metrics_unavailable", "История метрик временно недоступна.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), metricsTimeout)
	defer cancel()
	if view == queueJobsView {
		history, err := a.metrics.queueJobsHistory(ctx, names, from, to, mode == "separate")
		if err != nil {
			a.metricsHistoryError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, history)
		return
	}
	if mode == "separate" {
		history, err := a.metrics.queryUtilization(ctx, view, kind, names, from, to, true)
		if err != nil {
			a.metricsHistoryError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, history)
		return
	}
	if view == queueSlotsView {
		history, err := a.metrics.queueSlotsHistory(ctx, names, from, to)
		if err != nil {
			a.metricsHistoryError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, history)
		return
	}
	if view != "" {
		history, err := a.metrics.utilizationHistory(ctx, view, kind, names, from, to)
		if err != nil {
			a.metricsHistoryError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, history)
		return
	}
	samples, err := a.metrics.history(ctx, kind, names[0], from, to)
	if err != nil {
		a.metricsHistoryError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ClusterID string         `json:"cluster_id"`
		Kind      string         `json:"kind"`
		Name      string         `json:"name"`
		Samples   []metricSample `json:"samples"`
	}{ClusterID: a.metrics.cfg.clusterID, Kind: kind, Name: names[0], Samples: samples})
}

func metricsHistoryQuery(w http.ResponseWriter, r *http.Request) (url.Values, error) {
	if r.Method == http.MethodGet {
		return url.ParseQuery(r.URL.RawQuery)
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	err := r.ParseForm()
	return r.PostForm, err
}

func (a *application) metricsHistoryError(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() == nil {
		logMetricsFailure(r.Context(), a.metrics.cfg.driver, "read", err)
	}
	writeError(w, http.StatusServiceUnavailable, "metrics_unavailable", "История метрик временно недоступна.")
}

func metricTime(values []string, fallback int64) (int64, bool) {
	if len(values) == 0 {
		return fallback, true
	}
	value, err := strconv.ParseInt(values[0], 10, 64)
	return value, len(values) == 1 && err == nil && value >= 0
}
