package main

import (
	"context"
	"fmt"
	"slices"
	"time"
)

const administratorRole = "administrator"

// Application roles belong to the primary database. Grid Engine membership
// is external and must never be granted through these tables.
func (s *jobShareStore) initAppRoles(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Also serialize concurrent starts outside HA.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1741926042, 2)"); err != nil {
		return err
	}
	for _, stmt := range []string{
		permissionSchema,
		`CREATE TABLE IF NOT EXISTS ageui_roles (
			name TEXT PRIMARY KEY CHECK (name IN ('user','administrator'))
		)`,
		`INSERT INTO ageui_roles(name) VALUES ('user'),('administrator')
			ON CONFLICT (name) DO NOTHING`,
		`CREATE TABLE IF NOT EXISTS ageui_user_roles (
			cluster_id TEXT NOT NULL,
			username TEXT NOT NULL CHECK (username <> ''),
			role TEXT NOT NULL REFERENCES ageui_roles(name),
			granted_by TEXT NOT NULL CHECK (granted_by <> ''),
			granted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			expires_at TIMESTAMPTZ CHECK (expires_at > granted_at),
			PRIMARY KEY (cluster_id, username, role)
		)`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("initialize AgeUI roles: %w", err)
		}
	}
	// Upgrade the original inline CHECK once under the startup advisory lock.
	var legacy bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_constraint
 WHERE conrelid='ageui_role_permissions'::regclass AND conname='ageui_role_permissions_permission_check')`).Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE ageui_role_permissions
 DROP CONSTRAINT ageui_role_permissions_permission_check,
 ADD CONSTRAINT ageui_permission_categories `+permissionCheck); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Only explicit assignments are returned. The default permissions of a
// signed-in user and Grid Engine roles are handled separately.
func (a *application) appRoles(ctx context.Context, owner string) ([]string, error) {
	roles := []string{}
	if s := a.shares; s != nil && s.postgres {
		rows, err := s.db.QueryContext(ctx, `SELECT role FROM ageui_user_roles
			WHERE cluster_id=$1 AND username=$2 AND role IN ('user','administrator')
			AND (expires_at IS NULL OR expires_at > now())
			ORDER BY role`, s.cluster, owner)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var role string
			if err := rows.Scan(&role); err != nil {
				return nil, err
			}
			roles = append(roles, role)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	if a.adminUsers[owner] && !slices.Contains(roles, administratorRole) {
		roles = append(roles, administratorRole)
		slices.Sort(roles)
	}
	return roles, nil
}
