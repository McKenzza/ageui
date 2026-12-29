package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"
)

// Permission names describe operations, not roles. A list grant never
// authorizes opening a job, changing it or exporting another user's report.
type permission string

const (
	jobsReadOwn                 permission = "jobs.read.own"
	jobsReadAll                 permission = "jobs.read.all"
	jobsManageOwn               permission = "jobs.manage.own"
	jobsManageAll               permission = "jobs.manage.all"
	jobsShareOwn                permission = "jobs.share.own"
	jobsResolveShare            permission = "jobs.share.resolve"
	jobsWatchOwn                permission = "jobs.watch.own"
	historyReadOwn              permission = "history.read.own"
	historyReadAll              permission = "history.read.all"
	reportsReadOwn              permission = "reports.read.own"
	reportsReadAll              permission = "reports.read.all"
	nodesRead                   permission = "nodes.read"
	nodesManage                 permission = "nodes.manage"
	queuesRead                  permission = "queues.read"
	queuesManage                permission = "queues.manage"
	queuesConfigure             permission = "queues.configure"
	eventsRead                  permission = "events.read"
	metricsRead                 permission = "metrics.read"
	searchRead                  permission = "search.read"
	profileOwn                  permission = "profile.own"
	sessionsOwn                 permission = "sessions.own"
	notificationsOwn            permission = "notifications.own"
	notificationsData           permission = "notifications.data"
	notificationsInfrastructure permission = "notifications.infrastructure"
	notificationsSystem         permission = "notifications.system"
	notificationsCertificates   permission = "notifications.certificates"
	adminOpen                   permission = "admin.open"
	adminSystemRead             permission = "admin.system.read"
	adminUsersManage            permission = "admin.users.manage"
	adminRolesManage            permission = "admin.roles.manage"
	adminSessionsManage         permission = "admin.sessions.manage"
	adminAnnouncements          permission = "admin.announcements.manage"
	adminAuditRead              permission = "admin.audit.read"
)

type roleMask uint8

const (
	userMask roleMask = 1 << iota
	operatorMask
	managerMask
	administratorMask
)

// All signed-in users inherit userMask. Zero reserves a permission without
// granting it to anyone until the corresponding operation is implemented.
var builtinPermissions = map[permission]roleMask{
	jobsReadOwn:                 userMask,
	jobsReadAll:                 userMask,
	jobsManageOwn:               userMask,
	jobsManageAll:               operatorMask | managerMask,
	jobsShareOwn:                userMask,
	jobsResolveShare:            userMask,
	jobsWatchOwn:                userMask,
	historyReadOwn:              userMask,
	historyReadAll:              userMask,
	reportsReadOwn:              userMask,
	reportsReadAll:              0,
	nodesRead:                   userMask,
	nodesManage:                 managerMask | operatorMask,
	queuesRead:                  userMask,
	queuesManage:                managerMask | operatorMask,
	queuesConfigure:             managerMask,
	eventsRead:                  userMask,
	metricsRead:                 userMask,
	searchRead:                  userMask,
	profileOwn:                  userMask,
	sessionsOwn:                 userMask,
	notificationsOwn:            userMask,
	notificationsData:           operatorMask | managerMask,
	notificationsInfrastructure: operatorMask | managerMask,
	notificationsSystem:         operatorMask | managerMask,
	notificationsCertificates:   managerMask,
	adminOpen:                   operatorMask | managerMask | administratorMask,
	adminSystemRead:             administratorMask,
	adminUsersManage:            administratorMask,
	adminRolesManage:            administratorMask,
	adminSessionsManage:         administratorMask,
	adminAnnouncements:          administratorMask,
	adminAuditRead:              administratorMask,
}

type access struct {
	roles        roleMask
	clusterLists bool
	jobChanges   bool
	gridUnknown  bool
	manageUsers  bool
	rules        permissionMatrix
	customRoles  []string
}

func gridMask(role string) roleMask {
	switch role {
	case "operator":
		return operatorMask
	case "manager":
		return managerMask
	}
	return 0
}

// owner must come from the authenticated session. Neither role source may
// confer privileges belonging to the other.
func (a *application) sessionAccess(owner string) access {
	return a.gridAccess(owner, a.roles.Load().role(owner))
}

func (a *application) gridAccess(owner, role string) access {
	if owner == "" {
		return access{}
	}
	return access{
		// A database grant, including a temporary one, cannot delegate administrator access.
		manageUsers: a.adminUsers[owner] && a.shares != nil && a.shares.postgres,
		roles:       userMask | gridMask(role), clusterLists: a.allowClusterJobs,
		jobChanges: a.admin != nil && a.admin.engine != nil && a.admin.engine.adminJobActions, gridUnknown: role == "unknown",
	}
}

func (ac access) can(p permission) bool {
	allowed, _ := ac.decision(p)
	return allowed
}

// Keep explanations on the authorization path so the user card and profile
// agree on prerequisite checks and the precedence of explicit denials.
func (ac access) decision(p permission) (bool, string) {
	switch p {
	case adminUsersManage, adminRolesManage, adminSessionsManage:
		return ac.manageUsers && ac.roles&administratorMask != 0, "configured"
	case notificationsSystem:
		return ac.can(notificationsData) && ac.can(notificationsInfrastructure), "combined"
	case notificationsData, notificationsInfrastructure, notificationsCertificates:
		if ac.gridUnknown {
			return false, "unknown"
		}
		if !ac.can(notificationsOwn) {
			return false, "notifications.own"
		}
	case jobsManageAll:
		if !ac.jobChanges {
			return false, "jobChanges"
		}
		for _, dep := range []permission{jobsReadAll, adminOpen, nodesRead, queuesRead} {
			if !ac.can(dep) {
				return false, string(dep)
			}
		}
	case jobsReadAll, historyReadAll:
		if !ac.clusterLists {
			return false, "clusterLists"
		}
		dep := jobsReadOwn
		if p == historyReadAll {
			dep = historyReadOwn
		}
		if !ac.can(dep) {
			return false, string(dep)
		}
	case searchRead:
		if !ac.can(historyReadOwn) {
			return false, string(historyReadOwn)
		}
	}
	rule := ac.rules[p]
	// A specific denial wins. Missing Grid Engine data must not lift restrictions.
	if ac.gridUnknown && rule.deny&(managerMask|operatorMask) != 0 {
		return false, "unknown"
	}
	if (ac.roles&^userMask)&rule.deny != 0 {
		return false, "denied"
	}
	customAllow := false
	for _, role := range ac.customRoles {
		if allowed, ok := rule.custom[role]; ok {
			if !allowed {
				return false, "denied"
			}
			customAllow = true
		}
	}
	if customAllow || ac.roles&rule.allow != 0 {
		return true, "override"
	}
	mask := ac.roles & (builtinPermissions[p] &^ rule.deny)
	switch {
	case mask&userMask != 0:
		return true, "user"
	case mask&operatorMask != 0:
		return true, "operator"
	case mask&managerMask != 0:
		return true, "manager"
	case mask&administratorMask != 0:
		return true, "administrator"
	case ac.roles&rule.deny != 0:
		return false, "denied"
	case builtinPermissions[p] == 0:
		return false, "planned"
	case ac.gridUnknown && builtinPermissions[p]&(operatorMask|managerMask) != 0:
		return false, "unknown"
	case builtinPermissions[p] == managerMask:
		return false, "manager"
	case builtinPermissions[p] == administratorMask:
		return false, "administrator"
	default:
		return false, "missing"
	}
}

func (a *application) permitted(ctx context.Context, owner string, p permission) (bool, error) {
	return a.checkPermission(ctx, owner, p, false)
}

// A custom rule may affect a prerequisite, e.g. history.read.own for search.
// Never cache individual assignments or their expiry times.
func (rules permissionMatrix) hasCustomRules() bool {
	for _, rule := range rules {
		if len(rule.custom) > 0 {
			return true
		}
	}
	return false
}

func (a *application) checkPermission(ctx context.Context, owner string, p permission, fresh bool) (bool, error) {
	ac := a.sessionAccess(owner)
	if ac.roles == 0 || builtinPermissions[p] == 0 {
		return false, nil
	}
	if a.permissions != nil && (configurable(p) || p == notificationsSystem || p == jobsManageAll) {
		var err error
		if fresh {
			ac.rules, err = a.permissions.store.readPermissions(ctx)
		} else {
			ac.rules, err = a.permissions.snapshot()
		}
		if err != nil {
			return false, err
		}
	}
	ok := ac.can(p)
	admin := ac
	admin.roles |= administratorMask
	if ok == admin.can(p) && !ac.rules.hasCustomRules() {
		return ok, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	roles, err := a.appRoles(ctx, owner)
	if err != nil {
		return false, err
	}
	return ac.withAppRoles(roles).can(p), nil
}

func (ac access) withAppRoles(roles []string) access {
	for _, role := range roles {
		if ac.roles == 0 {
			break
		}
		if role == administratorRole {
			ac.roles |= administratorMask
		} else if role != "user" {
			ac.customRoles = append(ac.customRoles, role)
		}
	}
	return ac
}

func (a *application) requirePermission(w http.ResponseWriter, r *http.Request, owner string, p permission) bool {
	ok, err := a.permitted(r.Context(), owner, p)
	return permissionResult(w, ok, err)
}

// Repeat the check against the primary after potentially slow Grid Engine
// lookups, immediately before executing a job action or creating a link.
func (a *application) confirmPermission(w http.ResponseWriter, r *http.Request, owner string, p permission) bool {
	ok, err := a.checkPermission(r.Context(), owner, p, true)
	return permissionResult(w, ok, err)
}

func permissionResult(w http.ResponseWriter, ok bool, err error) bool {
	if err != nil {
		writeError(w, 503, "permissions_unavailable", "Не удалось проверить права доступа.")
		return false
	}
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "Недостаточно прав.")
	}
	return ok
}

// Both profile and jobs use the same permission decisions. The revision is
// an opaque change hint, never a credential or a substitute for authorization.
type permissionSummary struct {
	DirectRoles         []string            `json:"directRoles,omitempty"`
	MappedRoles         []roleMapping       `json:"mappedRoles,omitempty"`
	Role                string              `json:"role"`
	AgeUIRoles          []string            `json:"ageuiRoles"`
	AgeUIAdmin          bool                `json:"ageuiAdmin"`
	Permissions         map[permission]bool `json:"permissions"`
	PermissionsRevision string              `json:"permissionsRevision,omitempty"`
}

func (a *application) permissionSummary(ctx context.Context, owner string) (permissionSummary, error) {
	direct, err := a.directRoles(ctx, owner)
	if err != nil {
		return permissionSummary{}, err
	}
	mapped, err := a.mappedRoles(ctx, owner)
	roles := combinedRoles(direct, mapped)
	if err != nil {
		return permissionSummary{}, err
	}
	grid := a.roles.Load().role(owner)
	ac := a.gridAccess(owner, grid).withAppRoles(roles)
	if a.permissions != nil {
		ac.rules, err = a.permissions.snapshot()
		if err != nil {
			return permissionSummary{}, err
		}
	}
	summary := permissionSummary{DirectRoles: direct, MappedRoles: mapped, Role: grid, AgeUIRoles: roles, AgeUIAdmin: ac.roles&administratorMask != 0,
		Permissions: make(map[permission]bool, len(builtinPermissions))}
	for p := range builtinPermissions {
		summary.Permissions[p] = ac.can(p)
	}
	// encoding/json sorts map keys, so identical grants on HA peers match.
	data, err := json.Marshal(summary)
	if err != nil {
		return permissionSummary{}, err
	}
	sum := sha256.Sum256(data)
	summary.PermissionsRevision = hex.EncodeToString(sum[:12])
	return summary, nil
}
