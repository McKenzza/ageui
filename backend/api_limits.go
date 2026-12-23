package main

import (
	"context"
	"flag"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"time"

	"ageui/internal/logging"
)

type apiConfig struct {
	replicaRetry                                time.Duration
	perIP, perUser, history, reports            int
	historyMax, statsMax, reportMax, gridMax    int
	historyTimeout, statsTimeout, reportTimeout time.Duration
}

func defaultAPIConfig() apiConfig {
	return apiConfig{replicaRetry: 30 * time.Second, perIP: 600, perUser: 300, history: 60, reports: 10, historyMax: 4, statsMax: 3, reportMax: 2, statsTimeout: 15 * time.Second, gridMax: 10, historyTimeout: 15 * time.Second, reportTimeout: 15 * time.Second}
}

func (c *apiConfig) register(flags *flag.FlagSet) func(map[string]bool) error {
	*c = defaultAPIConfig()
	opts := []positiveOption{
		{"api-per-ip", "AGEUI_API_PER_IP", "API requests per IP per minute", &c.perIP},
		{"api-per-user", "AGEUI_API_PER_USER", "API requests per user per minute", &c.perUser},
		{"history-per-user", "AGEUI_HISTORY_PER_USER", "History requests per user per minute", &c.history},
		{"reports-per-user", "AGEUI_REPORTS_PER_USER", "Report requests per user per minute", &c.reports},
		{"history-max-concurrent", "AGEUI_HISTORY_MAX_CONCURRENT", "Concurrent interactive history reads (all history requests on SQLite)", &c.historyMax},
		{"history-stats-max-concurrent", "AGEUI_HISTORY_STATS_MAX_CONCURRENT", "Concurrent PostgreSQL history statistics requests", &c.statsMax},
		{"report-max-concurrent", "AGEUI_REPORT_MAX_CONCURRENT", "Concurrent PostgreSQL reports", &c.reportMax},
		{"grid-max-concurrent", "AGEUI_GRID_MAX_CONCURRENT", "Concurrent Grid Engine commands", &c.gridMax},
	}
	durations := []struct {
		name, env string
		value     *time.Duration
	}{
		{"history-timeout", "AGEUI_HISTORY_TIMEOUT", &c.historyTimeout},
		{"history-stats-timeout", "AGEUI_HISTORY_STATS_TIMEOUT", &c.statsTimeout},
		{"history-replica-retry-interval", "AGEUI_HISTORY_REPLICA_RETRY_INTERVAL", &c.replicaRetry},
		{"report-timeout", "AGEUI_REPORT_TIMEOUT", &c.reportTimeout},
	}
	resolve := registerLimits(flags, opts...)
	for _, o := range durations {
		help := "Query timeout (e.g. 15s)"
		if o.value == &c.replicaRetry {
			help = "Time between PostgreSQL standby recovery probes (e.g. 30s)"
		}
		flags.DurationVar(o.value, o.name, *o.value, help)
	}
	return func(explicit map[string]bool) error {
		if err := resolve(explicit); err != nil {
			return err
		}
		for _, o := range durations {
			if value := os.Getenv(o.env); !explicit[o.name] && value != "" {
				n, err := time.ParseDuration(value)
				if err != nil {
					return fmt.Errorf("%s must be a duration", o.env)
				}
				*o.value = n
			}
			if *o.value <= 0 {
				return fmt.Errorf("--%s must be positive", o.name)
			}
		}
		return nil
	}
}

type requestWindow struct {
	until time.Time
	count int
}

// Fixed one-minute windows, bounded even when the set of clients changes rapidly.
type requestCounter[K comparable] struct {
	mu      sync.Mutex
	entries map[K]requestWindow
	cleanup time.Time
}

func (c *requestCounter[K]) take(key K, limit int, now time.Time) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[K]requestWindow)
	}
	if !now.Before(c.cleanup) {
		maps.DeleteFunc(c.entries, func(_ K, w requestWindow) bool { return !now.Before(w.until) })
		c.cleanup = now.Add(time.Minute)
	}
	w, ok := c.entries[key]
	if !ok && len(c.entries) >= 16384 {
		return c.cleanup.Sub(now)
	}
	if !now.Before(w.until) {
		w = requestWindow{until: now.Add(time.Minute)}
	}
	if w.count >= limit {
		return w.until.Sub(now)
	}
	w.count++
	c.entries[key] = w
	return 0
}

type apiLimits struct {
	ha                                  *haCluster
	cfg                                 apiConfig
	proxies                             []netip.Addr
	ips                                 requestCounter[netip.Addr]
	users, history, reports             requestCounter[string]
	readers, statReaders, reportReaders chan struct{}
}

func newAPILimits(cfg apiConfig, proxies []netip.Addr) *apiLimits {
	return &apiLimits{cfg: cfg, proxies: proxies, readers: make(chan struct{}, cfg.historyMax), statReaders: make(chan struct{}, cfg.statsMax), reportReaders: make(chan struct{}, cfg.reportMax)}
}

func (l *apiLimits) rateLimited(w http.ResponseWriter, r *http.Request, scope string, wait time.Duration) bool {
	if wait <= 0 {
		return false
	}
	seconds := int((wait + time.Second - 1) / time.Second)
	l.securityLog(r).InfoContext(r.Context(), "api_rate_limited", "scope", scope, "retry_after", seconds)
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeError(w, http.StatusTooManyRequests, "api_rate_limited", "Слишком много запросов. Повторите позже.")
	return true
}

func (l *apiLimits) historyRequest(w http.ResponseWriter, r *http.Request, owner string, report, postgres bool) (*http.Request, func()) {
	now := time.Now()
	scope := "history"
	readers, busy := l.readers, "history_concurrency"
	counter, limit, timeout := &l.history, l.cfg.history, l.cfg.historyTimeout
	if report {
		scope = "reports"
		counter, limit, timeout = &l.reports, l.cfg.reports, l.cfg.reportTimeout
		if postgres {
			readers, busy = l.reportReaders, "report_concurrency"
		}
	} else if postgres && r.URL.Path == "/api/jobs/history" {
		q := r.URL.Query()
		if q.Get("options") == "1" || q.Get("options") == "years" || q.Get("pagination") != "cursor" {
			readers, busy, timeout = l.statReaders, "history_stats_concurrency", l.cfg.statsTimeout
		}
	}
	if l.rateLimited(w, r, scope, counter.take(owner, limit, now)) || l.sharedLimited(w, r, scope, owner, limit) {
		return nil, nil
	}
	select {
	case readers <- struct{}{}:
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		return r.WithContext(ctx), func() { cancel(); <-readers }
	default:
		l.rateLimited(w, r, busy, time.Second)
		return nil, nil
	}
}

func historyTimedOut(w http.ResponseWriter, r *http.Request) bool {
	if r.Context().Err() != context.DeadlineExceeded {
		return false
	}
	logging.RequestLogger(r.Context()).WarnContext(r.Context(), "history_timeout")
	writeError(w, http.StatusGatewayTimeout, "history_timeout", "Истекло время ожидания ответа истории.")
	return true
}
