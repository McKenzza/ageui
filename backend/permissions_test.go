package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestBuiltinPermissions(t *testing.T) {
	base := []permission{jobsReadOwn, jobsManageOwn, jobsShareOwn, jobsResolveShare, jobsWatchOwn,
		historyReadOwn, reportsReadOwn, nodesRead, queuesRead, eventsRead, metricsRead, searchRead,
		profileOwn, sessionsOwn, notificationsOwn}
	reserved := []permission{reportsReadAll,
		adminUsersManage, adminRolesManage, adminSessionsManage}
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
		{"", nil}, {"user", nil}, {"admin", []permission{adminOpen, adminAuditRead, adminAnnouncements, adminSystemRead}},
		{"operator", []permission{adminOpen, nodesManage, queuesManage, notificationsSystem, notificationsData, notificationsInfrastructure}},
		{"manager", []permission{adminOpen, nodesManage, queuesManage, queuesConfigure, notificationsSystem, notificationsData, notificationsInfrastructure, notificationsCertificates}},
		{"both", []permission{adminOpen, adminAuditRead, adminAnnouncements, adminSystemRead, nodesManage, queuesManage, queuesConfigure, notificationsSystem, notificationsData, notificationsInfrastructure, notificationsCertificates}},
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

func TestProfilePermissionsRevision(t *testing.T) {
	a := application{jobs: &jobCache{}, allowClusterJobs: true, adminUsers: map[string]bool{"alice": true}}
	a.roles.Store(&gridRoles{managers: map[string]bool{}, operators: map[string]bool{"alice": true}})
	a.sessions.start("token", "alice", time.Now().Add(time.Hour))
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
		a.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %v", path, w.Body.String())
		}
		return w
	}
	read := func() permissionSummary {
		t.Helper()
		var result permissionSummary
		if err := json.Unmarshal(get("/api/profile").Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Permissions) != len(builtinPermissions) || result.PermissionsRevision == "" {
			t.Fatal(result)
		}
		for p := range builtinPermissions {
			granted, present := result.Permissions[p]
			want, err := a.permitted(t.Context(), "alice", p)
			if err != nil || !present || granted != want {
				t.Fatalf("permission %s: got %v, want %v, err %v", p, granted, want, err)
			}
		}
		if got := get("/api/jobs").Header().Get("X-AgeUI-Permissions-Revision"); got != result.PermissionsRevision {
			t.Fatalf("revision differs: %q, %q", got, result.PermissionsRevision)
		}
		return result
	}
	first := read()
	if !first.AgeUIAdmin || first.Role != "operator" || !first.Permissions[notificationsSystem] || first.Permissions[notificationsCertificates] {
		t.Fatal(first)
	}
	if read().PermissionsRevision != first.PermissionsRevision {
		t.Fatal("unstable revision")
	}
	a.permissions = &permissionCache{}
	a.permissions.current.Store(&permissionSnapshot{checked: time.Now(), rules: permissionMatrix{historyReadOwn: {deny: userMask}}})
	next := read()
	if next.PermissionsRevision == first.PermissionsRevision || next.Permissions[searchRead] || next.Permissions[historyReadAll] {
		t.Fatal("history restrictions missing")
	}
	delete(a.adminUsers, "alice")
	if read().PermissionsRevision == next.PermissionsRevision {
		t.Fatal("role revocation missed")
	}
}

func TestPermissionServiceCategories(t *testing.T) {
	a := application{permissions: &permissionCache{}}
	a.roles.Store(&gridRoles{managers: map[string]bool{}, operators: map[string]bool{"alice": true}})
	rules := permissionMatrix{notificationsInfrastructure: {deny: operatorMask}, notificationsCertificates: {allow: operatorMask}}
	a.permissions.current.Store(&permissionSnapshot{checked: time.Now(), rules: rules})
	summary, err := a.permissionSummary(t.Context(), "alice")
	if err != nil || !summary.Permissions[notificationsData] || summary.Permissions[notificationsInfrastructure] || summary.Permissions[notificationsSystem] || !summary.Permissions[notificationsCertificates] {
		t.Fatal(summary, err)
	}
	rules[notificationsOwn] = permissionRule{deny: userMask}
	for _, p := range servicePermissions {
		if ok, err := a.permitted(t.Context(), "alice", p); ok || err != nil {
			t.Fatal(p, ok, err)
		}
	}
	// A user cannot subscribe to a restricted category through a direct POST.
	user := application{}
	yes := true
	w := httptest.NewRecorder()
	if user.allowServicePreferences(w, httptest.NewRequest("POST", "/api/profile", nil), "bob", servicePreferences{Certificates: &yes}) || w.Code != 403 {
		t.Fatal(w.Code)
	}
}

func TestPermissionPreviewOverrides(t *testing.T) {
	a := application{permissions: &permissionCache{}, allowClusterJobs: true}
	u := adminUser{Name: "sam", Grid: "operator", Registered: true}
	if _, err := a.describeUser(u); err == nil {
		t.Fatal("missing permission snapshot")
	}
	a.permissions.current.Store(&permissionSnapshot{checked: time.Now(), rules: permissionMatrix{
		historyReadOwn: {deny: administratorMask}, notificationsCertificates: {allow: administratorMask},
	}})
	info, err := a.describeUser(u)
	if err != nil || !info.Permissions[adminOpen] || info.Reasons[adminOpen] != "operator" || !info.Changes[notificationsCertificates] {
		t.Fatal(info, err)
	}
	if _, ok := info.Changes[adminOpen]; ok {
		t.Fatal("operator keeps administration access")
	}
	for _, p := range []permission{historyReadOwn, historyReadAll, searchRead} {
		if next, ok := info.Changes[p]; !ok || next {
			t.Fatal(p, info)
		}
	}
	u.Active = true
	info, err = a.describeUser(u)
	if err != nil || info.Reasons[historyReadOwn] != "denied" || info.Reasons[searchRead] != string(historyReadOwn) || info.Reasons[notificationsCertificates] != "override" {
		t.Fatal(info, err)
	}
}

func TestPermissionCustomRoles(t *testing.T) {
	ac := (&application{}).gridAccess("alice", "operator")
	ac.rules = permissionMatrix{nodesRead: {deny: userMask, custom: map[string]bool{"reader": true, "restricted": false}}}
	if ac.can(nodesRead) || !ac.withAppRoles([]string{"reader"}).can(nodesRead) {
		t.Fatal("custom grant should restore the baseline")
	}
	for _, roles := range [][]string{{"reader", "restricted"}, {"restricted", "reader"}} {
		if ac.withAppRoles(roles).can(nodesRead) {
			t.Fatal("custom denial lost", roles)
		}
	}
	ac.rules[nodesRead] = permissionRule{deny: operatorMask, custom: map[string]bool{"reader": true}}
	if ac.withAppRoles([]string{"reader"}).can(nodesRead) {
		t.Fatal("operator denial lost")
	}
}
