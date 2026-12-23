package main

import (
	"net/http/httptest"
	"slices"
	"testing"
)

func TestBuiltinPermissions(t *testing.T) {
	base := []permission{jobsReadOwn, jobsManageOwn, jobsShareOwn, jobsResolveShare, jobsWatchOwn,
		historyReadOwn, reportsReadOwn, nodesRead, queuesRead, eventsRead, metricsRead, searchRead,
		profileOwn, sessionsOwn, notificationsOwn}
	reserved := []permission{jobsManageAll, reportsReadAll, nodesManage, queuesManage, queuesConfigure,
		adminSystemRead, adminUsersManage, adminRolesManage, adminSessionsManage, adminAuditRead}
	for _, p := range append(slices.Clone(base), reserved...) {
		if _, ok := builtinPermissions[p]; !ok {
			t.Errorf("missing permission %s", p)
		}
	}
	a := application{adminUsers: map[string]bool{"admin": true, "both": true}}
	a.roles.Store(&gridRoles{managers: map[string]bool{"manager": true, "both": true}, operators: map[string]bool{"operator": true}})
	for _, tc := range []struct {
		owner string
		extra []permission
	}{
		{"", nil}, {"user", nil}, {"admin", []permission{adminOpen}},
		{"operator", []permission{adminOpen, notificationsSystem}},
		{"manager", []permission{adminOpen, notificationsSystem, notificationsCertificates}},
		{"both", []permission{adminOpen, notificationsSystem, notificationsCertificates}},
	} {
		for _, all := range []bool{false, true} {
			a.allowClusterJobs = all
			for p := range builtinPermissions {
				want := tc.owner != "" && (slices.Contains(base, p) || slices.Contains(tc.extra, p) || all && (p == jobsReadAll || p == historyReadAll))
				got, err := a.permitted(t.Context(), tc.owner, p)
				if err != nil || got != want {
					t.Errorf("owner=%q all=%v permission=%s: got %v, %v; want %v", tc.owner, all, p, got, err, want)
				}
			}
		}
	}
}

func TestPermissionBoundaries(t *testing.T) {
	a := application{adminUsers: map[string]bool{"admin": true}}
	// Missing qconf data preserves personal access only. App assignments
	// cannot supply Grid Engine roles, even when both lists are unavailable.
	ac := a.sessionAccess("alice").withAppRoles([]string{"operator", "manager", "unknown"})
	if !ac.can(jobsReadOwn) || ac.can(notificationsSystem) || ac.can(adminOpen) {
		t.Fatal("unexpected fallback permissions")
	}
	r := httptest.NewRequest("GET", "/api/jobs?role=manager&ageuiAdmin=true", nil)
	for _, p := range []permission{adminOpen, "unknown", "", jobsManageAll} {
		w := httptest.NewRecorder()
		if a.requirePermission(w, r, "alice", p) || w.Code != 403 {
			t.Errorf("expected 403 for %q", p)
		}
	}
	if ok, err := a.permitted(t.Context(), "admin", adminOpen); !ok || err != nil {
		t.Fatal(ok, err)
	}
	a.roles.Store(&gridRoles{managers: map[string]bool{"alice": true}})
	if ok, err := a.permitted(t.Context(), "alice", notificationsCertificates); !ok || err != nil {
		t.Fatal(ok, err)
	}
	a.roles.Store(nil)
	if ok, err := a.permitted(t.Context(), "alice", notificationsCertificates); ok || err != nil {
		t.Fatal(ok, err)
	}
}
