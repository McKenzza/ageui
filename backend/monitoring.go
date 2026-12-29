package main

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"ageui/internal/monitoring"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type historyReadMetrics struct {
	reads, fallbacks prometheus.Counter
}

type backendMetrics struct {
	latest    atomic.Pointer[diagnosticSample]
	historyPG *historyPGMetrics
	email     *emailMetrics
	notices   *noticeMetrics
	clusterMetrics
	*monitoring.Metrics
	dbReady                                        atomic.Bool
	auth, ldapErrors                               *prometheus.CounterVec
	oidcLogin, providerErrors                      *prometheus.CounterVec
	oidcDuration                                   prometheus.Histogram
	logout, changes, elections, syncErrors, fenced prometheus.Counter
	ldapActive, sessions, epoch, revision, size    prometheus.Gauge
	ldapDuration, syncDuration                     prometheus.Histogram
	queries                                        *prometheus.HistogramVec
	failures, timeouts                             *prometheus.CounterVec
	up, sqliteSize, walSize                        *prometheus.GaugeVec
	pools                                          map[string]*sql.DB
	files                                          map[string]string
}

func number(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (a *application) initMonitoring(cfg backendConfig) *backendMetrics {
	m := &backendMetrics{pools: make(map[string]*sql.DB), files: make(map[string]string)}
	m.Metrics = monitoring.New("backend", buildID, func() bool { return a.ha == nil || a.ha.ready() && m.dbReady.Load() })
	f := promauto.With(prometheus.WrapRegistererWith(prometheus.Labels{"cluster": cfg.metrics.clusterID}, m.Registry))
	counter := func(name, help string) prometheus.Counter {
		return f.NewCounter(prometheus.CounterOpts{Name: "ageui_" + name, Help: help})
	}
	gauge := func(name, help string) prometheus.Gauge {
		return f.NewGauge(prometheus.GaugeOpts{Name: "ageui_" + name, Help: help})
	}
	hist := func(name, help string) prometheus.Histogram {
		return f.NewHistogram(prometheus.HistogramOpts{Name: "ageui_" + name, Help: help})
	}
	m.email = a.initEmailMetrics(f)
	if a.shares != nil {
		m.notices = a.initNoticeMetrics(f, cfg.retention)
	}
	m.initCluster(f, a.historyArchive != nil, a.shares != nil)
	m.auth = f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_auth_attempts_total", Help: "Login attempts by outcome."}, []string{"result"})
	m.providerErrors = f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_auth_provider_check_errors_total", Help: "Failed authentication connectivity checks on this instance."}, []string{"provider"})
	for name := range a.providers.probes() {
		m.providerErrors.WithLabelValues(name)
		gauge := func(suffix, help string, value func(providerState) float64) {
			f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_auth_provider_" + suffix, Help: help, ConstLabels: prometheus.Labels{"provider": name}}, func() float64 {
				return value(a.providers.status(time.Now())[name])
			})
		}
		gauge("up", "Whether the last fresh probe succeeded.", func(s providerState) float64 {
			if s.Status == "available" || s.Status == "slow" {
				return 1
			}
			return 0
		})
		gauge("latency_seconds", "Duration of the latest connectivity check.", func(s providerState) float64 { return float64(s.LatencyMS) / 1000 })
		gauge("last_check_timestamp_seconds", "Last completed connectivity check, or zero.", func(s providerState) float64 {
			if s.CheckedAt.IsZero() {
				return 0
			}
			return float64(s.CheckedAt.Unix())
		})
	}
	m.oidcLogin = f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_oidc_login_total", Help: "OIDC login outcomes."}, []string{"result"})
	m.oidcDuration = hist("oidc_callback_duration_seconds", "Time spent processing OIDC responses and failed starts.")
	m.logout = counter("auth_logout_total", "Completed logout requests.")
	m.sessions = gauge("auth_sessions_active", "Unexpired sessions. HA replicas report the same cluster total.")
	m.ldapErrors = f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_ldap_errors_total", Help: "Directory failures by category."}, []string{"reason"})
	m.ldapActive = gauge("ldap_requests_in_flight", "LDAP authentication calls in progress.")
	m.ldapDuration = hist("ldap_request_duration_seconds", "Duration of LDAP authentication calls.")
	authenticate := a.authenticate
	a.authenticate = func(user, password string, groups memberships) (bool, string, error) {
		start := time.Now()
		m.ldapActive.Inc()
		defer m.ldapActive.Dec()
		ok, address, err := authenticate(user, password, groups)
		m.ldapDuration.Observe(time.Since(start).Seconds())
		if err != nil {
			reason := "unknown"
			var failure *ldapFailure
			if errors.As(err, &failure) {
				reason = ldapFailureReason(failure)
			}
			m.ldapErrors.WithLabelValues(reason).Inc()
		}
		return ok, address, err
	}
	gauge("ha_enabled", "Whether shared state and leader election are enabled.").Set(number(a.ha != nil))
	if h := a.ha; h != nil {
		h.monitor = m
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_ha_leader", Help: "Whether this replica runs background workers."}, func() float64 { return number(h.leader.Load()) })
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_ha_last_sync_timestamp_seconds", Help: "Last successful snapshot synchronization check as Unix time."}, func() float64 {
			if t := h.synced.Load(); t != nil {
				return float64(t.Unix())
			}
			return 0
		})
		m.epoch = gauge("ha_epoch", "Latest observed leadership term.")
		m.revision = gauge("ha_snapshot_revision", "Latest observed snapshot revision.")
		m.size = gauge("ha_snapshot_bytes", "Serialized snapshot size in bytes.")
		m.changes = counter("ha_leader_changes_total", "Local transitions into or out of leadership.")
		m.elections = counter("ha_election_errors_total", "Coordination failures during election or leadership checks.")
		m.syncErrors = counter("ha_sync_errors_total", "Failed snapshot transfers.")
		m.fenced = counter("ha_fenced_writes_total", "Transactions rejected due to an obsolete leadership term.")
		m.syncDuration = hist("ha_sync_duration_seconds", "Duration of snapshot publication and standby synchronization attempts.")
		m.pools["ha"] = h.db
		m.pools["actions"] = h.actions
	}
	if a.metrics != nil {
		m.pools["metrics"] = a.metrics.db
		a.metrics.monitor = m
		if cfg.metrics.driver == "sqlite" {
			m.files["main"] = cfg.metrics.sqlitePath
		}
	}
	if a.events.db != nil {
		m.pools["events"] = a.events.db
		a.events.monitor = m
	}
	if a.shares != nil {
		m.pools["shares"] = a.shares.db
		a.shares.monitor = m
	}
	if ar := a.historyArchive; ar != nil {
		m.pools["history"] = ar.db
		for name, db := range map[string]*sql.DB{
			"history_workers": ar.pools.workers, "history_stats": ar.pools.stats,
			"history_reports": ar.pools.reports,
		} {
			if db != nil {
				m.pools[name] = db
			}
		}
		registerReads := func(pool *historyReadPool, name string, kinds ...string) {
			if pool.db == nil {
				return
			}
			m.pools[name] = pool.db
			f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_history_replica_paused", Help: "Whether reads bypass this standby pool while waiting for recovery.", ConstLabels: prometheus.Labels{"pool": name}}, func() float64 { return number(pool.recovery.paused()) })
			pool.metrics = make(map[string]historyReadMetrics, len(kinds))
			for _, kind := range kinds {
				pool.metrics[kind] = historyReadMetrics{
					fallbacks: counter("history_"+kind+"_fallbacks_total", "History "+kind+" reads redirected to the primary after a standby failure or lag."),
					reads:     counter("history_"+kind+"_replica_reads_total", "Successful history "+kind+" reads on the standby."),
				}
			}
		}
		registerReads(&ar.pools.statsReplica, "history_replica_stats", "stats")
		registerReads(&ar.pools.pageReplica, "history_replica_pages", "pages", "search", "details")
		registerReads(&ar.pools.reportReplica, "history_replica", "report")

		ar.monitor = m
		if ar.postgres {
			m.historyPG = newHistoryPGMetrics(f)
		}
		ar.cache.requests = f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_history_cache_requests_total", Help: "History cache lookups by data type and outcome."}, []string{"kind", "result"})
		ar.cache.evictions = counter("history_cache_evictions_total", "Expired or evicted history cache entries.")
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_history_cache_bytes", Help: "Retained history response buffer bytes."}, func() float64 {
			ar.cache.mu.Lock()
			defer ar.cache.mu.Unlock()
			return float64(ar.cache.bytes)
		})
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_history_cache_entries", Help: "Retained history responses excluding in-flight queries."}, func() float64 {
			ar.cache.mu.Lock()
			defer ar.cache.mu.Unlock()
			return float64(ar.cache.lru.Len())
		})
		if cfg.metrics.driver != "postgres" {
			m.files["history"] = filepath.Join(ar.dir, "history.sqlite")
		}
	}
	m.up = f.NewGaugeVec(prometheus.GaugeOpts{Name: "ageui_db_up", Help: "Last background database connection check."}, []string{"pool"})
	m.sqliteSize = f.NewGaugeVec(prometheus.GaugeOpts{Name: "ageui_db_sqlite_size_bytes", Help: "SQLite database file size."}, []string{"database"})
	m.walSize = f.NewGaugeVec(prometheus.GaugeOpts{Name: "ageui_db_sqlite_wal_bytes", Help: "SQLite WAL file size."}, []string{"database"})
	m.queries = f.NewHistogramVec(prometheus.HistogramOpts{Name: "ageui_db_query_duration_seconds", Help: "Elapsed time of instrumented storage operations, including pool wait and decoding.", Buckets: []float64{.0001, .001, .005, .01, .05, .1, .25, .5, 1, 2, 5, 10, 15, 30, 60, 120}}, []string{"operation"})
	m.failures = f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_db_errors_total", Help: "Failed storage operations."}, []string{"operation"})
	m.timeouts = f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_db_timeouts_total", Help: "Storage operations that timed out."}, []string{"operation"})
	for pool, db := range m.pools {
		labels := prometheus.Labels{"pool": pool}
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_db_connections_max", Help: "Configured connection limit per pool (zero is unlimited).", ConstLabels: labels}, func() float64 { return float64(db.Stats().MaxOpenConnections) })
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_db_connections_open", Help: "Open database connections.", ConstLabels: labels}, func() float64 { return float64(db.Stats().OpenConnections) })
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_db_connections_in_use", Help: "Busy database connections.", ConstLabels: labels}, func() float64 { return float64(db.Stats().InUse) })
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_db_connections_idle", Help: "Idle database connections.", ConstLabels: labels}, func() float64 { return float64(db.Stats().Idle) })
		f.NewCounterFunc(prometheus.CounterOpts{Name: "ageui_db_connection_wait_seconds_total", Help: "Total time waiting for a connection.", ConstLabels: labels}, func() float64 { return db.Stats().WaitDuration.Seconds() })
	}
	a.monitor = m
	return m
}

func (m *backendMetrics) login(result string) {
	if m != nil {
		m.auth.WithLabelValues(result).Inc()
	}
}

func (m *backendMetrics) observeDB(op string, start time.Time, err *error) {
	if m == nil {
		return
	}
	m.queries.WithLabelValues(op).Observe(time.Since(start).Seconds())
	if *err == nil || errors.Is(*err, sql.ErrNoRows) || errors.Is(*err, context.Canceled) || errors.Is(*err, errHistoryCursor) || errors.Is(*err, errHistoryPage) {
		return
	}
	m.failures.WithLabelValues(op).Inc()
	var failure net.Error
	if errors.Is(*err, context.DeadlineExceeded) || errors.As(*err, &failure) && failure.Timeout() {
		m.timeouts.WithLabelValues(op).Inc()
	}
}

// Scrapes read cached measurements. Never run cluster commands or scan accounting.
func (a *application) sampleMonitoring(ctx context.Context) {
	if ar := a.historyArchive; ar != nil && ar.postgres {
		go ar.watchPostgres(ctx)
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		a.sampleState(ctx)
		if values := a.monitor.diagnosticSample(ctx); values != nil {
			now := time.Now()
			if last := a.monitor.latest.Load(); last != nil {
				values.rates(last, now)
			}
			a.monitor.latest.Store(&diagnosticSample{now, values})
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *application) sampleState(parent context.Context) {
	m := a.monitor
	a.sampleCluster(parent)
	a.sampleEmailQueue(parent)
	a.sampleNotifications(parent)
	for pool, db := range m.pools {
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		start := time.Now()
		err := db.PingContext(ctx)
		cancel()
		m.observeDB("ping_"+pool, start, &err)
		m.up.WithLabelValues(pool).Set(number(err == nil))
		if pool == "ha" {
			m.dbReady.Store(err == nil)
		}
	}
	for name, path := range m.files {
		for suffix, metric := range map[string]*prometheus.GaugeVec{"": m.sqliteSize, "-wal": m.walSize} {
			info, err := os.Stat(path + suffix)
			if err == nil {
				metric.WithLabelValues(name).Set(float64(info.Size()))
			} else if errors.Is(err, os.ErrNotExist) {
				metric.WithLabelValues(name).Set(0)
			}
		}
	}
	var sessions int
	if h := a.ha; h != nil {
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		defer cancel()
		start := time.Now()
		err := h.db.QueryRowContext(ctx, "SELECT count(*) FROM ageui_ha_session WHERE cluster=$1 AND expires>now()", h.cluster).Scan(&sessions)
		m.observeDB("session_count", start, &err)
		if err != nil {
			return
		}
	} else {
		now := time.Now()
		a.sessions.entries.Range(func(_, v any) bool {
			if now.Before(v.(session).expiresAt) {
				sessions++
			}
			return true
		})
	}
	m.sessions.Set(float64(sessions))
}

func (m *backendMetrics) observeSync(start time.Time, err error) {
	if m == nil {
		return
	}
	m.syncDuration.Observe(time.Since(start).Seconds())
	if err != nil {
		m.syncErrors.Inc()
	}
}

func (m *backendMetrics) snapshot(revision int64, size int) {
	m.revision.Set(float64(revision))
	m.size.Set(float64(size))
}
