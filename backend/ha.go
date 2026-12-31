package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const haInterval = 2 * time.Second

type haCluster struct {
	monitor  *backendMetrics
	db       *sql.DB
	actions  *sql.DB
	cluster  string
	leader   atomic.Bool
	term     atomic.Int64
	synced   atomic.Pointer[time.Time]
	revision int64 // owned by the coordinator
}

func newHA(cfg metricsConfig) (*haCluster, error) {
	db, err := openDatabase(cfg, true)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(16)
	// Do not exhaust the session pool while holding per-job locks during qstat.
	actions, err := openDatabase(cfg, true)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &haCluster{db: db, actions: actions, cluster: cfg.clusterID}, nil
}

func (a *application) openStores(ctx context.Context, cfg backendConfig) error {
	var err error
	var setup *sql.Tx
	if a.ha != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Minute)
		defer cancel()
		a.limits.ha = a.ha
		setup, err = a.ha.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer setup.Rollback()
		var supported bool
		if err := setup.QueryRowContext(ctx, "SELECT current_setting('server_version_num')::int >= 140000").Scan(&supported); err != nil {
			return err
		}
		if !supported {
			slog.Error("ha_requires_postgres_14")
			return errors.New("unsupported PostgreSQL version")
		}
		// Serialize first-start schema creation across clusters in the same DB.
		if _, err = setup.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1741926042, 0)"); err != nil {
			return err
		}
		for _, stmt := range []string{
			adminConfirmationSchema,
			instanceSchema,
			`CREATE TABLE IF NOT EXISTS ageui_ha_cluster(cluster TEXT PRIMARY KEY,epoch BIGINT NOT NULL DEFAULT 0,archive TEXT NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS ageui_ha_snapshot(cluster TEXT PRIMARY KEY,revision BIGINT NOT NULL,payload BYTEA NOT NULL,updated TIMESTAMPTZ NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS ageui_ha_limit(cluster TEXT NOT NULL,scope TEXT NOT NULL,digest BYTEA NOT NULL,used BIGINT NOT NULL,expires TIMESTAMPTZ NOT NULL,PRIMARY KEY(cluster,scope,digest))`,
			`CREATE TABLE IF NOT EXISTS ageui_ha_oidc(cluster TEXT NOT NULL,digest BYTEA NOT NULL,expires TIMESTAMPTZ NOT NULL,PRIMARY KEY(cluster,digest))`,
			`CREATE INDEX IF NOT EXISTS ageui_ha_oidc_expiry ON ageui_ha_oidc(cluster,expires)`,
			`CREATE TABLE IF NOT EXISTS ageui_ha_session(cluster TEXT NOT NULL,digest BYTEA NOT NULL,username TEXT NOT NULL,expires TIMESTAMPTZ NOT NULL,PRIMARY KEY(cluster,digest))`,
			`ALTER TABLE ageui_ha_session ADD COLUMN IF NOT EXISTS oidc_sub TEXT, ADD COLUMN IF NOT EXISTS oidc_sid TEXT, ADD COLUMN IF NOT EXISTS refresh_at TIMESTAMPTZ, ADD COLUMN IF NOT EXISTS refresh_data TEXT`,
			`ALTER TABLE ageui_ha_session ADD COLUMN IF NOT EXISTS login_method TEXT, ADD COLUMN IF NOT EXISTS login_ip TEXT, ADD COLUMN IF NOT EXISTS device TEXT, ADD COLUMN IF NOT EXISTS last_seen TIMESTAMPTZ, ADD COLUMN IF NOT EXISTS signed_in TIMESTAMPTZ, ADD COLUMN IF NOT EXISTS email_address TEXT, ADD COLUMN IF NOT EXISTS email_source TEXT, ADD COLUMN IF NOT EXISTS profile_email TEXT, ADD COLUMN IF NOT EXISTS mapping_ids TEXT`,
			`CREATE INDEX IF NOT EXISTS ageui_ha_session_owner ON ageui_ha_session(cluster,username,expires)`,
			`CREATE INDEX IF NOT EXISTS ageui_ha_session_sub ON ageui_ha_session(cluster,oidc_sub) WHERE oidc_sub IS NOT NULL`,
			`CREATE INDEX IF NOT EXISTS ageui_ha_session_sid ON ageui_ha_session(cluster,oidc_sid) WHERE oidc_sid IS NOT NULL`,
			`CREATE INDEX IF NOT EXISTS ageui_ha_expiry ON ageui_ha_session(cluster,expires)`,
		} {
			if _, err = setup.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
	}
	a.historyArchive, err = openHistoryArchive(ctx, cfg.metrics, cfg.historyArchiveDir)
	if err != nil {
		slog.Error("history_archive_open_failed", "error", err)
		return err
	}
	if a.historyArchive != nil {
		a.historyArchive.remote = a.accounting.remote
		a.historyArchive.needsClusterIndex = a.allowClusterJobs
		if err = a.historyArchive.openPools(cfg.metrics, cfg.api); err != nil {
			a.historyArchive.db.Close()
			return err
		}
	}
	a.metricsEnabled = cfg.metrics.driver != "none"
	a.metrics, err = openMetrics(cfg.metrics)
	if err != nil {
		logMetricsFailure(ctx, cfg.metrics.driver, "open", err)
		if a.ha != nil {
			return err
		}
	}
	a.shares, err = openJobShares(cfg.metrics)
	if err != nil {
		logJobShareFailure(ctx, "open", err)
		if a.ha != nil || cfg.metrics.driver == "postgres" {
			return err
		}
	}
	a.auditDays = cfg.auditDays
	if a.admin != nil && a.admin.queueChanges && a.shares != nil {
		if err := a.shares.ensureInbox(ctx); err != nil {
			return err
		}
	}
	if a.shares != nil && a.auditDays > 0 {
		if err := a.shares.initAudit(ctx); err != nil {
			return err
		}
	}
	if a.shares != nil && a.shares.postgres {
		if err := a.shares.initAppRoles(ctx); err != nil {
			slog.Error("app_roles_init_failed", "error", err)
			return err
		}
		a.permissions = &permissionCache{store: a.shares}
		if err := a.permissions.refresh(ctx); err != nil {
			return err
		}
	}
	if a.mailer != nil && a.shares != nil {
		if err = a.shares.initNotifications(ctx); err != nil {
			return err
		}
	}
	if a.shares != nil {
		a.events.notify = a.notifyFavorites
	}
	a.events.jobs = a.jobs
	a.events.cluster = cfg.metrics.clusterID
	a.events.db, err = openDatabase(cfg.metrics, true)
	if err != nil {
		slog.Warn("cluster_events_database_open_failed")
		if a.ha != nil {
			return err
		}
	}
	if a.ha == nil {
		return nil
	}
	archive, legacy := "", ""
	if a.historyArchive != nil {
		archive, err = a.historyArchive.archiveID()
		if err != nil {
			return err
		}
		cp, loadErr := a.historyArchive.loadCheckpoint(ctx, a.accountingFile, archive)
		if loadErr != nil && !errors.Is(loadErr, sql.ErrNoRows) {
			return loadErr
		}
		if cp.legacyID != "" {
			legacy = cp.legacyID + ":" + a.accountingFile
		}
		archive += ":" + a.accountingFile
	}
	if _, err = setup.ExecContext(ctx, `UPDATE ageui_ha_cluster SET archive=$1 WHERE cluster=$2 AND (archive='' OR archive=$3)`, archive, a.ha.cluster, legacy); err != nil {
		return err
	}
	var stored string
	if _, err = setup.ExecContext(ctx, `INSERT INTO ageui_ha_cluster(cluster,archive) VALUES($1,$2)
 ON CONFLICT(cluster) DO NOTHING`, a.ha.cluster, archive); err != nil {
		return err
	}
	err = setup.QueryRowContext(ctx, "SELECT archive FROM ageui_ha_cluster WHERE cluster=$1", a.ha.cluster).Scan(&stored)
	if err != nil {
		return err
	}
	if stored != archive {
		slog.Error("ha_archive_mismatch")
		return errors.New("shared archive mismatch")
	}
	for _, init := range []func(context.Context) error{a.metrics.ensureSchema, a.shares.ensureSchema, a.events.ensureSchema} {
		if err := init(ctx); err != nil {
			return err
		}
	}
	return setup.Commit()
}

func (a *application) runWorkers(ctx context.Context, cfg backendConfig, engine *gridEngine) {
	var group sync.WaitGroup
	run := func(name string, fn func()) {
		group.Add(1)
		go func() {
			defer group.Done()
			a.workers.Store(name, time.Now())
			defer a.workers.Delete(name)
			fn()
		}()
	}
	if a.mailer != nil {
		run("smtp", func() { a.watchSMTP(ctx) })
	}
	if a.shares != nil && a.auditDays > 0 {
		run("audit", func() { a.shares.cleanupAudit(ctx, a.auditDays) })
	}
	for name, probe := range a.providers.probes() {
		run(name, func() { a.watchProvider(ctx, name, probe) })
	}
	if a.ha != nil {
		run("snapshots", func() { a.publishSnapshots(ctx) })
		run("sessions", func() { a.ha.expireSessions(ctx) })
	} else {
		run("sessions", func() { a.sessions.cleanup(ctx) })
	}
	runPoll := func(name string, work func(context.Context, bool)) {
		run(name, func() { engine.followAgent(ctx, work) })
	}
	runPoll("jobs", func(ctx context.Context, prepared bool) {
		if prepared {
			a.jobs.watchPrepared(ctx, engine)
			return
		}
		if a.ha != nil || engine.remote != nil && engine.remote.pool != nil {
			a.jobs.waitForRefresh(ctx)
		}
		a.jobs.refreshInBackground(ctx)
	})
	if a.shares != nil {
		run("shares", func() { a.shares.maintain(ctx) })
		run("inbox", func() { a.watchInbox(ctx) })
		if a.admin != nil && a.admin.queueChanges {
			run("drains", func() { a.watchDrains(ctx) })
			run("maintenance", func() { a.watchMaintenance(ctx) })
		}
		run("notices", func() { a.watchSystemNotices(ctx) })
		run("retention", func() { a.shares.maintainNotifications(ctx, cfg.retention) })
		if a.mailer != nil {
			run("notifications", func() { a.watchJobNotifications(ctx) })
			run("delivery", func() { a.deliverNotifications(ctx) })
		}
	}
	var queues func(context.Context, time.Time, map[string]queueSlots)
	var nodes func(context.Context, time.Time, []nodeStatus)
	if a.metrics.canWrite() {
		queues, nodes = a.collectQueueMetrics, a.collectNodeMetrics
		if engine.remote != nil {
			runPoll("agent-metrics", func(ctx context.Context, prepared bool) {
				if !prepared {
					<-ctx.Done()
					return
				}
				client := engine.remote
				if client.pool != nil {
					client = &client.pool.current.Load().client
				}
				if !client.buffered {
					<-ctx.Done()
					return
				}
				a.metrics.drainBuffer(ctx, client)
			})
		}
		run("metrics", func() { a.metrics.maintain(ctx) })
	}
	if a.historyArchive != nil {
		runPoll("accounting", func(ctx context.Context, _ bool) {
			a.historyArchive.maintain(ctx, a.accountingFile, &a.accounting, &a.events)
		})
		run("active", func() { a.historyArchive.maintainActive(ctx, a.jobs) })
		if a.historyArchive.postgres {
			run("rollups", func() { a.historyArchive.maintainRollups(ctx) })
			run("postgres", func() { a.historyArchive.maintainPostgres(ctx) })
		}
	}
	runPoll("queues", func(ctx context.Context, prepared bool) {
		if prepared {
			a.watchUsage(ctx, engine.remote, queues)
		} else {
			a.queueUsage.refresh(ctx, engine, queues, &a.events)
		}
	})
	runPoll("nodes", func(ctx context.Context, prepared bool) {
		if prepared {
			a.watchNodes(ctx, engine.remote, cfg.nodeExtraComplexes, nodes)
		} else {
			a.nodeStatus.refresh(ctx, engine, cfg.nodeExtraComplexes, nodes, &a.events)
		}
	})
	runPoll("hosts", func(ctx context.Context, prepared bool) {
		if prepared {
			a.watchHosts(ctx, engine.remote)
		} else {
			a.queueHosts.refresh(ctx, cfg.sgeRoot, cfg.sgeCell)
		}
	})
	group.Wait()
}

// Only one dedicated physical connection can hold the lock. Never return it
// to the application pool, even after a timeout with an ambiguous lock result.
func (a *application) coordinate(ctx context.Context, cfg backendConfig, engine *gridEngine) {
	db, err := openDatabase(cfg.metrics, true)
	if err != nil {
		slog.Error("ha_election_init_failed")
		return
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for ctx.Err() == nil {
		if err := a.elect(ctx, db, cfg, engine); err != nil && ctx.Err() == nil {
			if a.monitor != nil {
				a.monitor.elections.Inc()
			}
			slog.Warn("ha_coordination_failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(haInterval):
		}
	}
}

type termKey struct{}
type term struct {
	monitor *backendMetrics
	cluster string
	epoch   int64
}

// New leadership increments the epoch before any workers start. A write from
// an old term either finishes first or fails its check, even after a pause.
func workerTx(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if t, ok := ctx.Value(termKey{}).(term); ok {
		var current int64
		err = tx.QueryRowContext(ctx, "SELECT epoch FROM ageui_ha_cluster WHERE cluster=$1 FOR SHARE", t.cluster).Scan(&current)
		if err == nil && current != t.epoch {
			if t.monitor != nil {
				t.monitor.fenced.Inc()
			}
			err = errors.New("background leadership changed")
		}
		if err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	return tx, nil
}

func (a *application) elect(parent context.Context, db *sql.DB, cfg backendConfig, engine *gridEngine) error {
	h := a.ha
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	discard := true
	defer func() {
		if discard {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		conn.Close()
	}()
	var won bool
	if err = conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(1741926043,hashtext($1))", h.cluster).Scan(&won); err != nil {
		return err
	}
	if !won {
		discard = false
		if err := a.pullSnapshot(ctx); err != nil {
			slog.Warn("ha_snapshot_read_failed")
		}
		return nil
	}
	t := term{cluster: h.cluster, monitor: h.monitor}
	if err = conn.QueryRowContext(ctx, "UPDATE ageui_ha_cluster SET epoch=epoch+1 WHERE cluster=$1 RETURNING epoch", h.cluster).Scan(&t.epoch); err != nil {
		return err
	}
	// A stopped process must not retain the lock indefinitely.
	if _, err = conn.ExecContext(ctx, "SET idle_session_timeout = '15s'"); err != nil {
		return err
	}
	cancel()
	work, stop := context.WithCancel(context.WithValue(parent, termKey{}, t))
	done := make(chan struct{})
	a.events.mu.Lock()
	a.events.nodes = nil
	a.events.failures = nil
	a.events.recent = nil
	a.nodeStatus.mu.RLock()
	if snapshot := a.nodeStatus.snapshot; snapshot.UpdatedAt != nil {
		a.events.compareNodes(*snapshot.UpdatedAt, snapshot.Nodes, func(string, string, string, string) {})
	}
	a.nodeStatus.mu.RUnlock()
	a.events.mu.Unlock()
	if h.monitor != nil {
		h.monitor.epoch.Set(float64(t.epoch))
		h.monitor.changes.Inc()
	}
	h.term.Store(t.epoch)
	h.leader.Store(true)
	slog.Info("ha_leader_acquired", "cluster", t.cluster, "epoch", t.epoch)
	go func() { defer close(done); a.runWorkers(work, cfg, engine) }()
	defer func() {
		if h.monitor != nil {
			h.monitor.changes.Inc()
		}
		h.leader.Store(false)
		h.term.Store(0)
		stop()
		<-done
		h.revision = 0
		slog.Warn("ha_leader_released", "cluster", t.cluster, "epoch", t.epoch)
	}()
	ticker := time.NewTicker(haInterval)
	defer ticker.Stop()
	for {
		select {
		case <-parent.Done():
			return parent.Err()
		case <-ticker.C:
		}
		ping, finish := context.WithTimeout(parent, haInterval)
		var epoch int64
		err = conn.QueryRowContext(ping, "SELECT epoch FROM ageui_ha_cluster WHERE cluster=$1", h.cluster).Scan(&epoch)
		if err == nil && epoch != t.epoch {
			err = errors.New("lost leadership")
		}
		finish()
		if err != nil {
			return err
		}
	}
}

func haUnavailable(w http.ResponseWriter) {
	writeError(w, 503, "ha_unavailable", "Сервис временно недоступен.")
}

// Retain the monotonic component so a wall-clock adjustment cannot evict
// every healthy replica from the pool.
func (h *haCluster) markSynced() {
	now := time.Now()
	h.synced.Store(&now)
}

func (h *haCluster) ready() bool {
	last := h.synced.Load()
	return last != nil && time.Since(*last) <= 15*time.Second
}

func (h *haCluster) readiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	if !h.ready() || h.db.PingContext(ctx) != nil {
		haUnavailable(w)
		return
	}
	writeJSON(w, 200, map[string]bool{"leader": h.leader.Load()})
}

func workerExec(ctx context.Context, db *sql.DB, query string, args ...any) (sql.Result, error) {
	if ctx.Value(termKey{}) == nil {
		return db.ExecContext(ctx, query, args...)
	}
	tx, err := workerTx(ctx, db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit()
}
