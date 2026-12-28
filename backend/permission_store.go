package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"
)

// Sparse overrides apply to existing API operations only. Profile/session
// recovery, the admin placeholder and future operations
// keep their built-in policy. Keep the SQL constraint and catalog in sync.
const permissionCheck = `CHECK (permission IN (
        'jobs.read.own','jobs.read.all','jobs.manage.own','jobs.share.own','jobs.share.resolve',
        'jobs.watch.own','history.read.own','history.read.all','reports.read.own',
        'nodes.read','queues.read','events.read','metrics.read','search.read','notifications.own',
        'notifications.data','notifications.infrastructure','notifications.certificates'
 ))`

const permissionSchema = `CREATE TABLE IF NOT EXISTS ageui_role_permissions (
	cluster_id TEXT NOT NULL,
	role TEXT NOT NULL CHECK (role IN ('user','operator','manager','administrator')),
	permission TEXT NOT NULL CONSTRAINT ageui_permission_categories ` + permissionCheck + `,
	allowed BOOLEAN NOT NULL,
	PRIMARY KEY (cluster_id, role, permission)
)`

func configurable(p permission) bool {
	return p == notificationsData || p == notificationsInfrastructure || p == notificationsCertificates || builtinPermissions[p] == userMask && p != profileOwn && p != sessionsOwn
}

type permissionRule struct {
	allow, deny roleMask
	custom      map[string]bool
}

type permissionMatrix map[permission]permissionRule

// Read all overrides in one statement.
// An empty result means that the last override has been removed.
func (s *jobShareStore) readPermissions(parent context.Context) (permissionMatrix, error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	return s.permissionRules(ctx, s.db)
}

func (s *jobShareStore) permissionRules(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) (permissionMatrix, error) {
	rows, err := db.QueryContext(ctx, `SELECT role,permission,allowed
		FROM ageui_role_permissions WHERE cluster_id=$1
 UNION ALL SELECT role,permission,allowed FROM ageui_custom_permissions WHERE cluster_id=$1`, s.cluster)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := make(permissionMatrix)
	for rows.Next() {
		var role string
		var p permission
		var allowed bool
		if err := rows.Scan(&role, &p, &allowed); err != nil {
			return nil, err
		}
		mask := matrixRoles[role]
		if !configurable(p) || mask == 0 && !validCustomRole(role) {
			return nil, errors.New("invalid AgeUI permission override")
		}
		rule := rules[p]
		if mask == 0 {
			if rule.custom == nil {
				rule.custom = map[string]bool{}
			}
			rule.custom[role] = allowed
		} else if allowed {
			rule.allow |= mask
		} else {
			rule.deny |= mask
		}
		rules[p] = rule
	}
	return rules, rows.Err()
}

type permissionSnapshot struct {
	rules   permissionMatrix
	checked time.Time
}

type permissionCache struct {
	store   *jobShareStore
	current atomic.Pointer[permissionSnapshot]
}

const permissionInterval = 2 * time.Second

var errPermissionCache = errors.New("permission snapshot unavailable")

// Only the startup path and then one watcher publish immutable snapshots.
// A failed refresh never substitutes the more permissive default policy.
func (c *permissionCache) refresh(ctx context.Context) error {
	start := time.Now()
	rules, err := c.store.readPermissions(ctx)
	if err != nil {
		c.current.Store(nil)
		return err
	}
	c.current.Store(&permissionSnapshot{rules: rules, checked: start})
	return nil
}

func (c *permissionCache) snapshot() (permissionMatrix, error) {
	s := c.current.Load()
	if s == nil || time.Since(s.checked) > 3*permissionInterval {
		return nil, errPermissionCache
	}
	return s.rules, nil
}

// Runs on every API process, independently of HA leader election.
func (c *permissionCache) watch(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	failed := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := c.refresh(ctx)
			if err != nil && !failed && ctx.Err() == nil {
				slog.WarnContext(ctx, "permissions_refresh_failed")
			} else if err == nil && failed {
				slog.InfoContext(ctx, "permissions_refresh_restored")
			}
			failed = err != nil
		}
	}
}
