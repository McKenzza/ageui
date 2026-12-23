package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"
)

// Write the transition and its recipients atomically. A new leader continues
// from this snapshot instead of replaying every currently unhealthy source.
const systemNoticeSchema = `CREATE TABLE IF NOT EXISTS ageui_system_notices (
 cluster_id TEXT PRIMARY KEY, snapshot TEXT NOT NULL)`

type systemState struct {
	Epoch               int64
	Importing, Imported string
	InboxRecovered      int64
	Open                map[string]systemProblem
	Pending             map[string]systemMessage
}

type systemProblem struct {
	Since    int64
	Severity string
}

type systemMessage struct {
	Category, Kind, Severity string
	At, Since, Expiry        int64
}

type systemSample struct {
	snapshot           clusterSnapshot
	now                time.Time
	epoch, inboxOutage int64
	initialImportID    string
	tlsExpiry          time.Time
	dbFailed           bool
}

func (st *systemState) observe(x systemSample) {
	if st.Open == nil {
		st.Open = map[string]systemProblem{}
	}
	if st.Pending == nil {
		st.Pending = map[string]systemMessage{}
	}
	now := x.now.Unix()
	emit := func(category, kind, severity string, since, expiry int64) {
		// While membership is unknown retain the latest transition for each
		// source, including the original start time for recovered incidents.
		st.Pending[kind] = systemMessage{category, kind, severity, now, since, expiry}
	}
	check := func(category, kind, severity string, bad bool, expiry int64) {
		prev, open := st.Open[kind]
		if !bad {
			if open {
				emit(category, kind, "recovery", prev.Since, expiry)
				delete(st.Open, kind)
			}
			return
		}
		if open && prev.Severity == severity {
			return
		}
		if !open {
			prev.Since = now
		}
		prev.Severity = severity
		st.Open[kind] = prev
		emit(category, kind, severity, prev.Since, expiry)
	}
	s := x.snapshot
	for _, feed := range []struct {
		name, command string
		at            *time.Time
		failed        bool
		interval      time.Duration
	}{
		{"jobs", "qstat", &s.JobsAt, s.JobsStale, jobsRefreshInterval},
		{"queues", "qstat_queues", s.SlotsAt, s.SlotsStale, queueUsageInterval},
		{"nodes", "qhost", s.Nodes.UpdatedAt, s.Nodes.Stale, nodeRefreshInterval},
	} {
		if !feed.failed && (feed.at == nil || feed.at.IsZero()) {
			continue
		}
		check("data", feed.name, "warning", feed.failed || x.now.Sub(*feed.at) > 2*feed.interval, 0)
		check("admin", feed.command, "error", feed.failed, 0)
	}
	if ar := s.Archive; ar != nil {
		if x.initialImportID != "" && x.initialImportID != st.Imported {
			st.Importing = x.initialImportID
		}
		if ar.State == "ready" && st.Importing != "" {
			emit("data", "import_complete", "info", 0, 0)
			st.Imported, st.Importing = st.Importing, ""
		}
		if ar.State == "error" || ar.State == "ready" || x.initialImportID != "" {
			check("admin", "accounting", "error", ar.State == "error", 0)
		}
	}
	providers := s.Providers
	for name, state := range map[string]providerState{"ldap": providers.LDAP, "oidc": providers.OIDC, "smtp": providers.SMTP} {
		if !state.CheckedAt.IsZero() {
			check("admin", name, "error", state.Status == "unavailable" || x.now.Sub(state.CheckedAt) > 2*time.Minute, 0)
		}
	}
	cert := func(kind string, expiry int64) {
		if expiry <= 0 {
			return
		}
		severity := "warning"
		if expiry <= now {
			severity = "error"
		}
		check("manager", kind, severity, expiry <= x.now.Add(14*24*time.Hour).Unix(), expiry)
	}
	cert("tls", x.tlsExpiry.Unix())
	cert("smtp_tls", providers.SMTPExpiry)
	check("admin", "database", "error", x.dbFailed, 0)
	if x.inboxOutage > st.InboxRecovered {
		emit("admin", "inbox_database", "recovery", x.inboxOutage, 0)
		st.InboxRecovered = now
	}
	if x.epoch > st.Epoch {
		if st.Epoch > 0 {
			emit("admin", "ha_leader", "info", 0, 0)
		}
		st.Epoch = x.epoch
	}
}

// A missing role list defers delivery until the next sample. An empty
// list means the lookup succeeded and there are no recipients in that role.
func (msg systemMessage) recipients(roles *gridRoles) ([]string, bool) {
	if roles == nil {
		return nil, false
	}
	var required permission
	switch msg.Category {
	case "admin", "data":
		required = notificationsSystem
	case "manager":
		required = notificationsCertificates
	default:
		return nil, false
	}
	var names []string
	if builtinPermissions[required]&managerMask != 0 {
		if roles.managers == nil {
			return nil, false
		}
		names = slices.AppendSeq(names, maps.Keys(roles.managers))
	}
	if builtinPermissions[required]&operatorMask != 0 {
		if roles.operators == nil {
			return nil, false
		}
		names = slices.AppendSeq(names, maps.Keys(roles.operators))
	}
	return names, true
}

// Use a single INSERT ... SELECT per transition even on large clusters.
// Neither user names nor service error messages are stored in the checkpoint.
func (s *jobShareStore) sendSystem(ctx context.Context, tx *sql.Tx, msg systemMessage, names []string) (int, error) {
	details, err := json.Marshal(struct {
		Since  int64 `json:"since,omitempty"`
		Expiry int64 `json:"expiry,omitempty"`
	}{msg.Since, msg.Expiry})
	if err != nil {
		return 0, err
	}
	query := `INSERT INTO ageui_inbox(cluster_id,owner,category,severity,kind,job_id,submitted,created,details)
 SELECT cluster_id,owner,$2,$3,$4,0,0,$5,$6 FROM ageui_inbox_preferences WHERE cluster_id=$1`
	args := []any{s.cluster, msg.Category, msg.Severity, msg.Kind, msg.At, string(details)}
	if len(names) == 0 {
		return 0, nil
	}
	encoded, err := json.Marshal(names)
	if err != nil {
		return 0, err
	}
	args = append(args, string(encoded))
	if s.postgres {
		query += " AND owner IN (SELECT jsonb_array_elements_text($7::jsonb))"
	} else {
		query += " AND owner IN (SELECT value FROM json_each($7))"
	}
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	return int(n), err
}

func (s *jobShareStore) publishSystem(ctx context.Context, x systemSample, roles *gridRoles) error {
	if err := s.ensureInbox(ctx); err != nil {
		return err
	}
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state systemState
	var prior string
	err = tx.QueryRowContext(ctx, "SELECT snapshot FROM ageui_system_notices WHERE cluster_id=$1", s.cluster).Scan(&prior)
	if err == nil {
		if err = json.Unmarshal([]byte(prior), &state); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	state.observe(x)
	var stats noticeStats
	for _, key := range slices.Sorted(maps.Keys(state.Pending)) {
		msg := state.Pending[key]
		names, ready := msg.recipients(roles)
		if !ready {
			continue
		}
		n, err := s.sendSystem(ctx, tx, msg, names)
		if err != nil {
			return err
		}
		stats.created += n
		delete(state.Pending, key)
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if string(encoded) != prior {
		_, err = tx.ExecContext(ctx, `INSERT INTO ageui_system_notices(cluster_id,snapshot) VALUES($1,$2)
 ON CONFLICT(cluster_id) DO UPDATE SET snapshot=excluded.snapshot`, s.cluster, string(encoded))
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.notificationMetrics().record(stats)
	return nil
}

// The inbox itself cannot accept writes during an outage. Keep the start
// time in memory even while PostgreSQL leadership is being re-established.
func (a *application) watchInboxDatabase(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		if err := a.shares.db.PingContext(probe); err != nil && ctx.Err() == nil {
			a.inboxOutage.CompareAndSwap(0, time.Now().Unix())
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *application) watchSystemNotices(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		x := systemSample{now: time.Now(), tlsExpiry: a.tlsExpiry, inboxOutage: a.inboxOutage.Load()}
		x.snapshot, _ = a.captureSnapshot()
		if t, ok := ctx.Value(termKey{}).(term); ok {
			x.epoch = t.epoch
		}
		dbs := []*sql.DB{a.events.db}
		if a.metrics != nil {
			dbs = append(dbs, a.metrics.db)
		}
		if ar := a.historyArchive; ar != nil {
			ar.mu.RLock()
			x.initialImportID = ar.initialImportID
			ar.mu.RUnlock()
			dbs = append(dbs, ar.db)
		}
		for _, db := range dbs {
			if db == nil {
				continue
			}
			probe, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := db.PingContext(probe)
			cancel()
			if err != nil {
				x.dbFailed = true
				break
			}
		}
		run, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := a.shares.publishSystem(run, x, a.roles.Load())
		cancel()
		if err == nil {
			a.inboxOutage.CompareAndSwap(x.inboxOutage, 0)
		} else if ctx.Err() == nil {
			a.shares.notificationMetrics().fail("system")
			slog.WarnContext(ctx, "system_notifications_failed", "error_type", fmt.Sprintf("%T", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
