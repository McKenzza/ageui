package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/lib/pq"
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

var servicePermissions = map[string]permission{
	"data": notificationsData, "admin": notificationsInfrastructure, "manager": notificationsCertificates,
}

func (a *application) noticeAccess(ctx context.Context, owner string, fresh bool) (access, error) {
	ac := a.sessionAccess(owner)
	var err error
	if a.permissions != nil {
		if fresh {
			ac.rules, err = a.permissions.store.readPermissions(ctx)
		} else {
			ac.rules, err = a.permissions.snapshot()
		}
	}
	if err != nil {
		return access{}, err
	}
	// Most inbox polls need no assignment query. Compare the effective
	// outcome with and without the independent AgeUI administrator role.
	admin := ac
	admin.roles |= administratorMask
	for _, p := range []permission{notificationsOwn, notificationsData, notificationsInfrastructure, notificationsCertificates} {
		if len(ac.rules[p].custom) > 0 || ac.can(p) != admin.can(p) {
			roles, err := a.appRoles(ctx, owner)
			return ac.withAppRoles(roles), err
		}
	}
	return ac, nil
}

type serviceAudience struct {
	inbox []string
	email map[string]subscription
}

// Resolve all categories once per transition batch. Use the same primary
// transaction as the checkpoint, without a database round trip per user.
func (a *application) serviceAudiences(ctx context.Context, tx *sql.Tx, roles *gridRoles) (map[string]*serviceAudience, error) {
	s := a.shares
	var rules permissionMatrix
	var err error
	admin := "FALSE"
	custom := "'{}'"
	if s.postgres {
		rules, err = s.permissionRules(ctx, tx)
		if err != nil {
			return nil, err
		}
		custom = `ARRAY(SELECT role FROM ageui_custom_members c WHERE c.cluster_id=i.cluster_id AND c.username=i.owner)`
		admin = `EXISTS (SELECT 1 FROM ageui_user_roles r WHERE r.cluster_id=i.cluster_id
   AND r.username=i.owner AND r.role='administrator' AND (r.expires_at IS NULL OR r.expires_at>now()))`
	}
	fields, join := "'', '', '', 0", ""
	if a.mailer != nil {
		fields = `COALESCE(m.address,''),COALESCE(m.source,''),COALESCE(m.preferences,''),COALESCE(m.updated,0)`
		join = ` LEFT JOIN ageui_notification_preferences m ON m.cluster_id=i.cluster_id AND m.owner=i.owner`
	}
	rows, err := tx.QueryContext(ctx, "SELECT i.owner,i.preferences,"+admin+","+custom+","+fields+" FROM ageui_inbox_preferences i"+join+" WHERE i.cluster_id=$1", s.cluster)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	audiences := make(map[string]*serviceAudience)
	for category := range servicePermissions {
		audiences[category] = &serviceAudience{email: make(map[string]subscription)}
	}
	for rows.Next() {
		var owner, raw, email string
		var assigned bool
		var members pq.StringArray
		var sub subscription
		if err := rows.Scan(&owner, &raw, &assigned, &members, &sub.Address, &sub.Source, &email, &sub.updated); err != nil {
			return nil, err
		}
		ac := a.gridAccess(owner, roles.role(owner))
		ac.rules = rules
		ac.customRoles = members
		if assigned || a.adminUsers[owner] {
			ac.roles |= administratorMask
		}
		var prefs servicePreferences
		inboxOK := json.Unmarshal([]byte(raw), &prefs) == nil
		emailOK := mailbox(sub.Address) && json.Unmarshal([]byte(email), &sub.jobNotifications) == nil && sub.valid()
		for category, p := range servicePermissions {
			if !ac.can(p) {
				continue
			}
			audience := audiences[category]
			if inboxOK && prefs.subscribed(p, true) {
				audience.inbox = append(audience.inbox, owner)
			}
			if emailOK && sub.subscribed(p, false) {
				audience.email[owner] = sub
			}
		}
	}
	return audiences, rows.Err()
}

func (s *jobShareStore) queueSystem(ctx context.Context, tx *sql.Tx, msg systemMessage, subs map[string]subscription, now int64) error {
	for owner, sub := range subs {
		card := mailCard{Title: serviceLabel(sub.Language, msg.Kind), Status: serviceLabel(sub.Language, msg.Severity), Tone: msg.Severity, Note: time.Unix(msg.At, 0).UTC().Format(time.RFC3339)}
		if msg.Expiry > 0 {
			card.Fields = []mailField{{Label: serviceLabel(sub.Language, "expiry"), Value: time.Unix(msg.Expiry, 0).UTC().Format(time.RFC3339)}}
		}
		view := mailView{Language: sub.Language, Cluster: mailLabel(s.cluster), Owner: mailLabel(owner), Zone: "UTC", Cards: []mailCard{card}}
		data, err := json.Marshal(view)
		if err != nil {
			return err
		}
		// Keep different grants in separate digests, including rate-limit deferrals.
		ticket := "service:" + msg.Category + ":" + sub.fingerprint()
		if _, err = tx.ExecContext(ctx, `INSERT INTO ageui_notification_queue(cluster_id,id,owner,subscription,body,created,due,attempts,view_data)
 VALUES($1,$2,$3,$4,$5,$6,$6,0,$7)`, s.cluster, rand.Text(), owner, ticket, view.plain(), now, string(data)); err != nil {
			return err
		}
	}
	return nil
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

func (a *application) publishSystem(ctx context.Context, x systemSample, roles *gridRoles) error {
	s := a.shares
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
	var audiences map[string]*serviceAudience
	// Keep pending transitions until Grid Engine membership can be established.
	if len(state.Pending) > 0 && roles != nil && roles.managers != nil && roles.operators != nil {
		audiences, err = a.serviceAudiences(ctx, tx, roles)
		if err != nil {
			return err
		}
	}
	for _, key := range slices.Sorted(maps.Keys(state.Pending)) {
		msg := state.Pending[key]
		audience := audiences[msg.Category]
		if audience == nil {
			continue
		}
		if err := s.queueSystem(ctx, tx, msg, audience.email, x.now.Unix()); err != nil {
			return err
		}
		n, err := s.sendSystem(ctx, tx, msg, audience.inbox)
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
		if err := a.publishAnnouncements(run, x.snapshot, x.now.Unix()); err != nil && ctx.Err() == nil {
			slog.Error("announcement_publish_failed")
		}
		cancel()
		run, cancel = context.WithTimeout(ctx, 5*time.Second)
		err := a.publishSystem(run, x, a.roles.Load())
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
