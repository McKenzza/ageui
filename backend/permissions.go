package main

import (
	"context"
	"net/http"
)

// Permission names describe operations, not roles. A list grant never
// authorizes opening a job, changing it or exporting another user's report.
type permission string

const (
	jobsReadOwn               permission = "jobs.read.own"
	jobsReadAll               permission = "jobs.read.all"
	jobsManageOwn             permission = "jobs.manage.own"
	jobsManageAll             permission = "jobs.manage.all"
	jobsShareOwn              permission = "jobs.share.own"
	jobsResolveShare          permission = "jobs.share.resolve"
	jobsWatchOwn              permission = "jobs.watch.own"
	historyReadOwn            permission = "history.read.own"
	historyReadAll            permission = "history.read.all"
	reportsReadOwn            permission = "reports.read.own"
	reportsReadAll            permission = "reports.read.all"
	nodesRead                 permission = "nodes.read"
	nodesManage               permission = "nodes.manage"
	queuesRead                permission = "queues.read"
	queuesManage              permission = "queues.manage"
	queuesConfigure           permission = "queues.configure"
	eventsRead                permission = "events.read"
	metricsRead               permission = "metrics.read"
	searchRead                permission = "search.read"
	profileOwn                permission = "profile.own"
	sessionsOwn               permission = "sessions.own"
	notificationsOwn          permission = "notifications.own"
	notificationsSystem       permission = "notifications.system"
	notificationsCertificates permission = "notifications.certificates"
	adminOpen                 permission = "admin.open"
	adminSystemRead           permission = "admin.system.read"
	adminUsersManage          permission = "admin.users.manage"
	adminRolesManage          permission = "admin.roles.manage"
	adminSessionsManage       permission = "admin.sessions.manage"
	adminAuditRead            permission = "admin.audit.read"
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
	jobsReadOwn:               userMask,
	jobsReadAll:               userMask,
	jobsManageOwn:             userMask,
	jobsManageAll:             0,
	jobsShareOwn:              userMask,
	jobsResolveShare:          userMask,
	jobsWatchOwn:              userMask,
	historyReadOwn:            userMask,
	historyReadAll:            userMask,
	reportsReadOwn:            userMask,
	reportsReadAll:            0,
	nodesRead:                 userMask,
	nodesManage:               0,
	queuesRead:                userMask,
	queuesManage:              0,
	queuesConfigure:           0,
	eventsRead:                userMask,
	metricsRead:               userMask,
	searchRead:                userMask,
	profileOwn:                userMask,
	sessionsOwn:               userMask,
	notificationsOwn:          userMask,
	notificationsSystem:       operatorMask | managerMask,
	notificationsCertificates: managerMask,
	adminOpen:                 operatorMask | managerMask | administratorMask,
	adminSystemRead:           0,
	adminUsersManage:          0,
	adminRolesManage:          0,
	adminSessionsManage:       0,
	adminAuditRead:            0,
}

type access struct {
	roles        roleMask
	clusterLists bool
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
	return access{roles: userMask | gridMask(role), clusterLists: a.allowClusterJobs}
}

func (ac access) can(p permission) bool {
	if (p == jobsReadAll || p == historyReadAll) && !ac.clusterLists {
		return false
	}
	return ac.roles&builtinPermissions[p] != 0
}

// Only permissions assigned to AgeUI administrators need a database lookup.
// Resource ownership and live Grid Engine checks remain in the handlers.
func (a *application) permitted(ctx context.Context, owner string, p permission) (bool, error) {
	ac := a.sessionAccess(owner)
	if ac.can(p) {
		return true, nil
	}
	if ac.roles == 0 || builtinPermissions[p]&administratorMask == 0 {
		return false, nil
	}
	roles, err := a.appRoles(ctx, owner)
	if err != nil {
		return false, err
	}
	return ac.withAppRoles(roles).can(p), nil
}

func (ac access) withAppRoles(roles []string) access {
	for _, role := range roles {
		if role == administratorRole && ac.roles != 0 {
			ac.roles |= administratorMask
		}
	}
	return ac
}

func (a *application) requirePermission(w http.ResponseWriter, r *http.Request, owner string, p permission) bool {
	ok, err := a.permitted(r.Context(), owner, p)
	if err != nil {
		writeError(w, 503, "permissions_unavailable", "Не удалось проверить права доступа.")
		return false
	}
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "Недостаточно прав.")
	}
	return ok
}
