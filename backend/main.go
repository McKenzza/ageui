package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ageui/internal/buildinfo"
	"ageui/internal/gridengine"
	"ageui/internal/health"
	"ageui/internal/logging"
	"ageui/internal/weborigin"
)

const (
	localOrigin = "http://127.0.0.1:8000"
	cookieName  = "ageui_session"
)

type application struct {
	workers          sync.Map // worker name -> start time
	roles            atomic.Pointer[gridRoles]
	permissions      *permissionCache
	tlsExpiry        time.Time
	inboxOutage      atomic.Int64
	auditDays        int
	adminUsers       map[string]bool
	admin            *adminActions
	allowClusterJobs bool
	mailer           *mailer
	providers        providerHealth
	sso              *oidcLogin
	clusterID        string
	monitor          *backendMetrics
	ha               *haCluster
	limits           *apiLimits
	logins           loginLimiter
	authenticate     func(username, password string, groups memberships) (bool, string, error)
	origin           string
	secure           bool
	sessions         sessionStore
	sessionTTL       time.Duration
	jobs             *jobCache
	jobDetails       func(context.Context, int) ([]jobDetailField, error)
	liveJobs         func(context.Context, string) (map[string][]job, error)
	jobEngine        *gridEngine
	changeJob        func(context.Context, string, int, string) error
	jobActions       sync.Map
	queues           []string
	queueCatalogOK   bool
	queueUsage       queueUsageCache
	queueHosts       queueHostCache
	nodes            []string
	nodeStatus       nodeStatusCache
	accounting       accountingIndex
	agentView        singleAgentView
	historyArchive   *historyArchive
	accountingFile   string
	accountingBytes  int64
	metricsEnabled   bool
	metrics          *metricsStore
	shares           *jobShareStore
	events           eventFeed

	nodeExtraComplexes []string
}

func (a *application) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode,
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Reason = code
	}
	writeJSON(w, status, map[string]string{"code": code, "error": message})
}

func (a *application) validOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	return len(origins) == 1 && origins[0] != "" && origins[0] == a.origin
}

func (a *application) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if r.URL.Path == "/healthz" || r.URL.Path == "/api/healthz" {
		health.ServeHTTP(w, r)
		return
	}
	if a.ha != nil && r.URL.Path == "/api/readyz" && r.Method == http.MethodGet {
		a.ha.readiness(w, r)
		return
	}
	logout := r.Method == http.MethodPost && r.URL.Path == "/api/logout"
	if a.ha != nil && !logout && !a.ha.ready() {
		haUnavailable(w)
		return
	}
	if l := a.limits; l != nil && !logout {
		ip := clientIP(r, l.proxies)
		if l.rateLimited(w, r, "ip", l.ips.take(ip, l.cfg.perIP, time.Now())) || l.sharedLimited(w, r, "ip", ip.String(), l.cfg.perIP) {
			return
		}
	}
	if r.URL.Path == backchannelPath && r.Method == http.MethodPost && a.sso != nil {
		a.backchannelLogout(w, r)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/auth/status" {
		writeJSON(w, 200, a.providers.status(time.Now()))
		return
	}
	var token string
	if cookie, err := r.Cookie(cookieName); err == nil {
		token = cookie.Value
	}

	// Login and logout must remain usable when the token endpoint is down.
	skipRefresh := logout || r.URL.Path == "/api/login" || r.URL.Path == oidcCallback || r.URL.Path == "/api/auth/oidc/login"
	m := sessionMappings{}
	owner, signedIn, err := a.readMappedSession(r.Context(), token, !skipRefresh, &m)
	if err != nil {
		sessionUnavailable(w, err)
		return
	}
	if signedIn {
		logging.SetAuthenticatedUser(r.Context(), owner)
		if m.ids != "" {
			m.owner = owner
			r = r.WithContext(context.WithValue(r.Context(), mappingKey{}, &m))
		}
	}

	if r.Method == http.MethodGet && a.authRoute(w, r, token, signedIn) {
		return
	}
	adminAction := r.Method == http.MethodPost && (r.URL.Path == adminPreviewPath || r.URL.Path == adminConfirmPath)
	batchHistory := r.Method == http.MethodGet && r.URL.Path == "/api/admin/batches"
	maintenance := (r.Method == "GET" || r.Method == "POST") && r.URL.Path == maintenancePath
	drainStatus := r.Method == http.MethodGet && r.URL.Path == "/api/admin/drain"
	manualRefresh := r.Method == http.MethodPost && r.URL.Path == "/api/jobs/refresh"
	historyImport := r.Method == http.MethodGet && r.URL.Path == "/api/jobs/history/import"
	userUsage := r.Method == http.MethodGet && r.URL.Path == "/api/admin/users/usage"
	historyReport := r.Method == http.MethodGet && r.URL.Path == "/api/jobs/history/report"
	search := r.Method == http.MethodGet && r.URL.Path == "/api/search"
	jobHistory := r.Method == http.MethodGet && r.URL.Path == "/api/jobs/history"
	jobHistoryID, jobHistoryDetails := strings.CutPrefix(r.URL.Path, "/api/jobs/history/")
	jobHistoryDetails = r.Method == http.MethodGet && jobHistoryDetails && jobHistoryID != "" && !strings.Contains(jobHistoryID, "/")
	jobDetailsID, jobDetailsRoute := strings.CutPrefix(r.URL.Path, "/api/jobs/")
	jobActionID, jobActionRoute := strings.CutSuffix(jobDetailsID, "/actions")
	jobActionRoute = r.Method == http.MethodPost && jobDetailsRoute && jobActionRoute && jobActionID != "" && !strings.Contains(jobActionID, "/")
	jobDetailsRoute = r.Method == http.MethodGet && !jobHistory && jobDetailsRoute && jobDetailsID != "" && !strings.Contains(jobDetailsID, "/")
	events := r.Method == http.MethodGet && r.URL.Path == "/api/events"
	queueList := r.Method == http.MethodGet && r.URL.Path == "/api/queues"
	queueUsage := r.Method == http.MethodGet && r.URL.Path == "/api/queues/usage"
	queueConfig := r.Method == http.MethodGet && r.URL.Path == "/api/queues/config"
	queueHosts := r.Method == http.MethodGet && r.URL.Path == "/api/queues/hosts"
	nodeStatus := r.Method == http.MethodGet && r.URL.Path == "/api/nodes/status"
	nodeTopology := r.Method == http.MethodGet && r.URL.Path == "/api/nodes/topology"
	nodeList := r.Method == http.MethodGet && r.URL.Path == "/api/nodes"
	smtpStatus := r.Method == http.MethodGet && r.URL.Path == "/api/profile/email/status"
	testEmail := r.Method == http.MethodPost && r.URL.Path == "/api/profile/email/test"
	watch := (r.Method == http.MethodGet || r.Method == http.MethodPost) && r.URL.Path == "/api/job-watches"
	inbox := (r.Method == http.MethodGet || r.Method == http.MethodPost) && r.URL.Path == "/api/notifications"
	sessions := (r.Method == http.MethodGet || r.Method == http.MethodPost) && r.URL.Path == "/api/profile/sessions"
	profile := (r.Method == http.MethodGet || r.Method == http.MethodPost) && r.URL.Path == "/api/profile"
	metricsHistory := (r.Method == http.MethodGet || r.Method == http.MethodPost) && r.URL.Path == "/api/metrics/history"
	shareManagement := r.URL.Path == "/api/job-shares" &&
		(r.Method == http.MethodGet || r.Method == http.MethodPost || r.Method == http.MethodDelete)
	shareResolve := r.URL.Path == "/api/job-shares/resolve" && r.Method == http.MethodPost
	// More specific history routes also match the generic detail prefix.
	var required permission
	announcements := (r.Method == "GET" || r.Method == "POST") && (r.URL.Path == "/api/announcements" || r.URL.Path == "/api/admin/announcements")
	switch {
	case (r.Method == "GET" || r.Method == "POST") && r.URL.Path == "/api/admin/sessions":
		required = adminSessionsManage
	case (r.Method == "GET" || r.Method == "POST") && (r.URL.Path == "/api/admin/permissions" || r.URL.Path == "/api/admin/roles" || r.URL.Path == mappingsPath):
		required = adminRolesManage
	case userUsage, r.Method == "GET" && (r.URL.Path == userActivityPath || r.URL.Path == userQuotasPath),
		(r.Method == "GET" || r.Method == "POST") && r.URL.Path == "/api/admin/users", r.Method == "POST" && r.URL.Path == blockPath:
		required = adminUsersManage
	case announcements && r.URL.Path == "/api/admin/announcements":
		required = adminAnnouncements
	case announcements:
		required = notificationsOwn
	case r.Method == http.MethodGet && (r.URL.Path == "/api/admin/system" || r.URL.Path == "/api/admin/agents"):
		required = adminSystemRead
	case r.Method == http.MethodGet && r.URL.Path == "/api/admin/audit":
		required = adminAuditRead
	case maintenance, adminAction, drainStatus, batchHistory:
		required = adminOpen
	case (r.Method == http.MethodGet && r.URL.Path == "/api/jobs") || manualRefresh || jobDetailsRoute:
		required = jobsReadOwn
	case jobActionRoute:
		required = jobsManageOwn
	case historyReport:
		required = reportsReadOwn
	case historyImport || jobHistory || jobHistoryDetails:
		required = historyReadOwn
	case queueList || queueUsage || queueHosts || queueConfig:
		required = queuesRead
	case nodeList || nodeStatus || nodeTopology:
		required = nodesRead
	case search:
		required = searchRead
	case events:
		required = eventsRead
	case metricsHistory:
		required = metricsRead
	case smtpStatus || testEmail || profile:
		required = profileOwn
	case watch:
		required = jobsWatchOwn
	case inbox:
		required = notificationsOwn
	case sessions:
		required = sessionsOwn
	case shareManagement:
		required = jobsShareOwn
	case shareResolve:
		required = jobsResolveShare
	}
	switch {
	case required != "":
		adminWrite := r.Method == "POST" && (maintenance || required == adminAnnouncements || required == adminUsersManage ||
			required == adminRolesManage || required == adminSessionsManage)
		if (adminAction || jobActionRoute || adminWrite) && a.shares != nil && a.auditDays > 0 {
			aw := a.startAudit(w, r, owner, token, jobActionID)
			r = r.WithContext(context.WithValue(r.Context(), auditContextKey{}, aw.entry.RequestID))
			defer a.shares.recordAudit(r.Context(), aw)
			w = aw
		}
		if r.Method != http.MethodGet && !a.validOrigin(r) {
			a.rejectOrigin(w, r)
			return
		}
		if !signedIn {
			a.monitor.deny("session")
			writeError(w, http.StatusUnauthorized, "unauthorized", "Войдите в систему.")
			return
		}
		if !a.requirePermission(w, r, owner, required) {
			return
		}
		if l := a.limits; l != nil {
			if l.rateLimited(w, r, "user", l.users.take(owner, l.cfg.perUser, time.Now())) || l.sharedLimited(w, r, "user", owner, l.cfg.perUser) {
				return
			}
			if !historyImport && (search || jobHistory || jobHistoryDetails || historyReport || userUsage) {
				var release func()
				r, release = l.historyRequest(w, r, owner, historyReport || userUsage, a.historyArchive != nil && a.historyArchive.postgres)
				if release == nil {
					return
				}
				defer release()
			}
		}
		if required == adminRolesManage {
			if r.URL.Path == mappingsPath {
				a.serveMappings(w, r, owner)
			} else if r.URL.Path == "/api/admin/roles" {
				a.serveAdminRoles(w, r, owner)
			} else {
				a.servePermissionMatrix(w, r, owner)
			}
			return
		}
		if required == adminUsersManage {
			if userUsage {
				a.serveUserUsage(w, r, owner)
			} else if r.URL.Path == userQuotasPath {
				a.serveUserQuotas(w, r, owner)
			} else if r.URL.Path == userActivityPath {
				a.serveUserActivity(w, r, owner)
			} else if r.URL.Path == blockPath {
				a.serveBlock(w, r, owner)
			} else {
				a.serveAdminUsers(w, r, owner)
			}
			return
		}
		if maintenance {
			a.serveMaintenance(w, r, owner, token)
			return
		}
		if announcements {
			a.serveAnnouncements(w, r, owner, required == adminAnnouncements)
			return
		}
		if required == adminSystemRead {
			if r.URL.Path == "/api/admin/agents" {
				a.serveAgents(w, r)
			} else {
				a.serveSystem(w, r)
			}
			return
		}
		if required == adminAuditRead {
			a.serveAudit(w, r)
			return
		}
		if batchHistory {
			a.serveBatchHistory(w, r, owner, token)
			return
		}
		if drainStatus {
			a.serveDrain(w, r, owner, token)
			return
		}
		if adminAction {
			a.serveAdminAction(w, r, owner, token)
			return
		}
		if smtpStatus {
			if a.mailer == nil {
				http.NotFound(w, r)
				return
			}
			writeJSON(w, http.StatusOK, a.providers.smtpStatus(time.Now()))
			return
		}
		if testEmail {
			a.testEmail(w, r, owner, token)
			return
		}
		if watch {
			a.serveJobWatch(w, r, owner, token)
			return
		}
		if inbox {
			a.serveInbox(w, r, owner)
			return
		}
		if sessions || required == adminSessionsManage {
			a.serveSessions(w, r, owner, token, required == adminSessionsManage)
			return
		}
		if profile {
			a.serveProfile(w, r, owner, token)
			return
		}
		if events {
			a.serveEvents(w, r)
			return
		}
		if shareManagement || shareResolve {
			a.serveJobShare(w, r, token, owner, shareResolve)
			return
		}
		if metricsHistory {
			a.serveMetricsHistory(w, r)
			return
		}
		if historyImport {
			if status := a.historyArchive.currentStatus(); status != nil {
				writeJSON(w, http.StatusOK, status)
			} else {
				writeError(w, http.StatusNotFound, "history_archive_disabled", "Архив истории отключён.")
			}
			return
		}
		if historyReport {
			a.serveHistoryReport(w, r, owner)
			return
		}
		if search {
			a.serveSearch(w, r, token, owner)
			return
		}
		if jobHistory {
			a.serveJobHistory(w, r, token, owner)
			return
		}
		if jobHistoryDetails {
			a.serveJobHistoryDetails(w, r, token, owner, jobHistoryID)
			return
		}
		if jobDetailsRoute {
			a.serveJobDetails(w, r, token, owner, jobDetailsID)
			return
		}
		if jobActionRoute {
			a.serveJobAction(w, r, token, owner, jobActionID)
			return
		}
		if queueList {
			writeJSON(w, http.StatusOK, a.queues)
			return
		}
		if queueConfig {
			a.serveQueueConfig(w, r, owner, token)
			return
		}
		if queueHosts {
			hosts, found := a.queueHosts.lookup(r.URL.Query().Get("queue"))
			if !found {
				writeError(w, http.StatusNotFound, "queue_hosts_unavailable", "Конфигурация хостов очереди недоступна.")
				return
			}
			writeJSON(w, http.StatusOK, hosts)
			return
		}
		if queueUsage {
			resources, total := a.nodeStatus.resourcesForQueues()
			snapshot := a.queueUsage.snapshot()
			rows := snapshot.rows(a.queues, a.jobs.queueStats(), resources, total.Stale)
			if r.URL.Query().Get("summary") == "1" {
				writeJSON(w, http.StatusOK, struct {
					Queues           []queueUsageRow   `json:"queues"`
					Memory           queueMemory       `json:"memory"`
					SlotSnapshot     queueSlotSnapshot `json:"slot_snapshot"`
					CatalogAvailable bool              `json:"catalog_available"`
				}{Queues: rows, Memory: total, SlotSnapshot: snapshot, CatalogAvailable: a.queueCatalogOK})
				return
			}
			writeJSON(w, http.StatusOK, rows)
			return
		}
		if nodeStatus {
			snapshot := a.nodeStatus.current(a.nodes)
			snapshot.ExtraComplexes = a.nodeExtraComplexes
			writeJSON(w, http.StatusOK, snapshot)
			return
		}
		if nodeTopology {
			a.serveNodeTopology(w, r)
			return
		}
		if nodeList {
			if a.nodes == nil {
				writeError(w, http.StatusServiceUnavailable, "nodes_unavailable", "Список вычислительных узлов недоступен.")
				return
			}
			writeJSON(w, http.StatusOK, a.nodes)
			return
		}
		all, ok := a.clusterJobScope(w, r, owner, jobsReadAll)
		if !ok {
			return
		}
		if manualRefresh {
			if !a.jobs.waitForRefresh(r.Context()) {
				return
			}
			if !a.sessionValid(w, r, token) {
				return
			}
		}
		manageAll := false
		// Best effort only: a slow profile lookup must not fail the job list.
		probe, cancel := context.WithTimeout(r.Context(), 250*time.Millisecond)
		if summary, err := a.permissionSummary(probe, owner); err == nil {
			manageAll = summary.Permissions[jobsManageAll]
			w.Header().Set("X-AgeUI-Permissions-Revision", summary.PermissionsRevision)
		}
		cancel()
		jobs, stale, updatedAt, activeCount := a.jobs.list(owner, all, manageAll)
		w.Header().Set("X-AgeUI-Username", url.PathEscape(owner))
		w.Header().Set("X-AgeUI-Build", buildID)
		w.Header().Set("X-AgeUI-Cluster", url.PathEscape(a.clusterID))
		if !updatedAt.IsZero() {
			w.Header().Set("X-AgeUI-Cluster-Active-Jobs", strconv.Itoa(activeCount))
			w.Header().Set("X-AgeUI-Jobs-Updated-At", updatedAt.UTC().Format(time.RFC3339))
		}
		if stale {
			w.Header().Set("X-AgeUI-Jobs-Stale", "true")
		}
		writeJSON(w, http.StatusOK, jobs)
	case r.Method == http.MethodPost && (r.URL.Path == "/api/login" || r.URL.Path == "/api/logout"):
		if !a.validOrigin(r) {
			a.rejectOrigin(w, r)
			return
		}
		if r.URL.Path == "/api/logout" {
			if err := a.rotateSession(r.Context(), token, "", session{}); err != nil {
				haUnavailable(w)
				return
			}
			if a.monitor != nil {
				a.monitor.logout.Inc()
			}
			a.limits.securityLog(r).InfoContext(r.Context(), "session_logout", "active", signedIn)
			expired := a.cookie("", -1)
			expired.Expires = time.Unix(1, 0).UTC()
			http.SetCookie(w, expired)
			if signedIn && strings.HasPrefix(token, "oidc.") && a.sso != nil {
				mode := a.sso.cfg.logoutMode
				if mode == "always" || (mode == "optional" && r.URL.Query().Get("forget") == "1") {
					if target := a.sso.logoutURL(r.Context()); target != "" {
						writeJSON(w, 200, map[string]string{"redirect": target})
						return
					}
				}
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if a.sso != nil && a.sso.cfg.mode == "oidc" {
			writeError(w, 403, "forbidden", "Вход по паролю отключён.")
			return
		}
		a.signIn(w, r, token)
	default:
		writeError(w, http.StatusNotFound, "not_found", "Маршрут не найден.")
	}
}

func (a *application) signIn(w http.ResponseWriter, r *http.Request, oldToken string) {
	invalidForm := func() {
		a.monitor.login("invalid_form")
		a.limits.securityLog(r).InfoContext(r.Context(), "ldap_login", "result", "invalid_form")
		writeError(w, http.StatusBadRequest, "invalid_form", "Некорректная форма входа.")
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		invalidForm()
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		invalidForm()
		return
	}
	remember := true
	allowedFields := 2
	if values, exists := r.PostForm["remember_me"]; exists {
		if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
			invalidForm()
			return
		}
		allowedFields++
		remember = values[0] == "true"
	}
	user, password := r.PostForm["username"], r.PostForm["password"]
	if len(r.PostForm) != allowedFields || len(user) != 1 || len(password) != 1 || user[0] == "" || password[0] == "" {
		a.monitor.login("missing_credentials")
		a.limits.securityLog(r).InfoContext(r.Context(), "ldap_login", "result", "missing_credentials")
		writeError(w, http.StatusBadRequest, "missing_credentials", "Введите имя пользователя и пароль.")
		return
	}
	var groups memberships
	if a.shares != nil && a.shares.postgres {
		groups = memberships{}
	}
	ok, address, err, retry, scope := a.limitedLogin(r, user[0], password[0], groups)
	if retry > 0 {
		seconds := int((retry + time.Second - 1) / time.Second)
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		a.monitor.login("rate_limited")
		a.limits.securityLog(r).InfoContext(r.Context(), "ldap_login", "result", "rate_limited", "scope", scope, "retry_after", seconds)
		writeError(w, http.StatusTooManyRequests, "login_rate_limited", "Слишком много попыток входа. Повторите позже.")
		return
	}
	if err != nil {
		a.monitor.login("directory_unavailable")
		attrs := append([]any{"result", "directory_unavailable"}, ldapFailureAttrs(err)...)
		a.limits.securityLog(r).WarnContext(r.Context(), "ldap_login", attrs...)
		writeError(w, http.StatusServiceUnavailable, "ldap_unavailable", "Каталог LDAP временно недоступен.")
		return
	}
	if !ok {
		a.monitor.login("invalid_credentials")
		a.limits.securityLog(r).InfoContext(r.Context(), "ldap_login", "result", "invalid_credentials")
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Неверное имя пользователя или пароль.")
		return
	}

	result := a.issueSession(w, r, oldToken, user[0], address, oidcBinding{}, nil, remember, groups)
	a.monitor.login(result)
	a.limits.securityLog(r).InfoContext(r.Context(), "ldap_login", "result", result)
	if result == "account_blocked" {
		writeError(w, 403, "account_blocked", "Вход в AgeUI заблокирован.")
	}
	if result != "success" {
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (a *application) issueSession(w http.ResponseWriter, r *http.Request, oldToken, owner, address string, binding oidcBinding, refresh *refreshGrant, remember bool, groups memberships) string {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Внутренняя ошибка сервера.")
		return "session_error"
	}
	// Both session stores validate the entire token, including its method prefix.
	method := "ldap"
	if binding.subject != "" {
		method = "oidc"
	}
	token := method + "." + base64.RawURLEncoding.EncodeToString(raw[:])

	expiresAt := time.Now().Add(a.sessionTTL)
	entry := session{email: a.mailer.recipient(owner, method, address), username: owner, expiresAt: expiresAt, binding: binding, info: a.newSessionInfo(r, method)}
	if mailbox(address) {
		entry.profileEmail = address
	}
	if refresh != nil && refresh.Due.Before(expiresAt) {
		if err := a.sso.sealGrant(token, &entry, *refresh); err != nil {
			writeError(w, 500, "internal_error", "Внутренняя ошибка сервера.")
			return "session_error"
		}
	}
	if len(groups) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		rules, err := a.shares.mappings(ctx, "")
		if err != nil {
			sessionUnavailable(w, err)
			return "session_error"
		}
		entry.mappingIDs = groups.match(rules)
	}
	if err := a.rotateSession(r.Context(), oldToken, token, entry); err != nil {
		if err == errBlocked {
			return "account_blocked"
		}
		haUnavailable(w)
		return "session_error"
	}
	a.checkNotificationAddress(r.Context(), owner, entry.email)
	cookie := a.cookie(token, 0)
	if remember {
		cookie.MaxAge = int(a.sessionTTL / time.Second)
		cookie.Expires = expiresAt.UTC()
	}
	http.SetCookie(w, cookie)
	logging.SetAuthenticatedUser(r.Context(), owner)
	return "success"
}

func runBackend() {
	if buildinfo.PrintVersion(os.Args[1:], buildRevision) {
		return
	}
	cfg, err := parseBackendConfig(flag.NewFlagSet("ageui-backend", flag.ContinueOnError), os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		logging.New("backend", slog.LevelInfo).Error("startup_config_invalid", "error", err)
		os.Exit(1)
	}
	logger := logging.New("backend", cfg.logLevel)
	slog.SetDefault(logger)
	mailer, err := newMailer(cfg.email)
	if err != nil {
		logger.Error("smtp_config_invalid", "error", err)
		os.Exit(1)
	}
	var authenticate func(string, string, memberships) (bool, string, error)
	var directoryProbe func(context.Context) error
	if cfg.oidc.mode != "oidc" {
		directory, err := newDirectory(cfg.ldapURI, cfg.ldapUserDN, cfg.ldapCAFile, cfg.useTLS)
		if err != nil {
			logger.Error("ldap_config_invalid", "error", err)
			os.Exit(1)
		}
		directory.emailAttribute = cfg.email.attribute

		authenticate = directory.authenticate
		directoryProbe = directory.probe
	}
	origin, secure, err := weborigin.Parse(cfg.accessURL)
	if err != nil {
		logger.Error("origin_config_invalid", "error", err)
		os.Exit(1)
	}
	sso, err := newOIDCLogin(cfg.oidc, origin)
	if err != nil {
		logger.Error("oidc_config_invalid", "error", err)
		os.Exit(1)
	}
	ctx := context.Background()
	startupCtx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
	engine, err := configuredEngine(startupCtx, &cfg)
	if err == nil {
		engine.adminJobActions = cfg.adminJobActions
	}
	var initialJobs map[string][]job
	var initial snapshotCursor
	if err == nil && !cfg.haEnabled {
		if engine.prepared {
			var data collectedJobs
			data, err = engine.initialJobs(startupCtx, &initial)
			initialJobs = data.ByOwner
		} else {
			initialJobs, err = engine.jobs(startupCtx)
		}
	}
	timedOut := startupCtx.Err() == context.DeadlineExceeded
	cancel()
	if err != nil {
		logger.Error("grid_engine_check_failed", "sge_root", cfg.sgeRoot, "error", err, "timeout", timedOut)
		os.Exit(1)
	}
	logger.Info("grid_engine_checked", "sge_root", cfg.sgeRoot)

	queues, err := engine.catalog(ctx, cfg.sgeRoot, cfg.sgeCell, "catalog-queues", gridengine.ReadQueues)
	queueCatalogOK := err == nil
	if err != nil {
		logger.Warn("grid_engine_queue_files_unavailable", "error", err)
		queues = []string{}
	}
	nodes, err := engine.catalog(ctx, cfg.sgeRoot, cfg.sgeCell, "catalog-nodes", gridengine.ReadNodes)
	if err != nil {
		logger.Warn("grid_engine_node_files_unavailable", "error", err)
	}
	updatedAt := time.Now()
	byQueue, activeCount := summarizeQueueJobs(initialJobs)
	cache := &jobCache{byOwner: initialJobs, byQueue: byQueue, activeCount: activeCount, query: engine.jobs, lastRefresh: updatedAt, updatedAt: updatedAt}
	if initial.Sequence != 0 {
		cache.updatedAt = initial.Collected
		cache.stale = initial.Stale
		cache.cursor = initial
	}
	if cfg.haEnabled {
		cache.updatedAt = time.Time{}
		cache.lastRefresh = time.Time{}
		cache.stale = true
	}
	app := &application{adminUsers: cfg.adminUsers, allowClusterJobs: cfg.jobsVisibility == "all", mailer: mailer, clusterID: cfg.metrics.clusterID, limits: newAPILimits(cfg.api, cfg.login.proxies),
		logins: loginLimiter{config: cfg.login}, authenticate: authenticate, sso: sso, origin: origin, secure: secure, jobs: cache, jobDetails: engine.jobDetails,
		jobEngine: engine, liveJobs: engine.jobsFor, changeJob: engine.changeJob, queues: queues, queueCatalogOK: queueCatalogOK, nodes: nodes,
		accountingFile: filepath.Join(cfg.sgeRoot, cfg.sgeCell, "common", "accounting"), accountingBytes: cfg.accountingBytes, sessionTTL: cfg.sessionTTL, nodeExtraComplexes: cfg.nodeExtraComplexes}
	app.accounting.remote = engine.remote
	app.queueHosts.remote = engine.remote
	if cfg.adminActions {
		app.admin = &adminActions{engine: engine, queueChanges: cfg.adminQueueActions, gridRoleChanges: cfg.adminGridRoleActions}
	}
	app.providers.ldap = directoryProbe
	if sso != nil {
		app.providers.oidc = sso.probe
	}
	if cfg.haEnabled {
		app.ha, err = newHA(cfg.metrics)
		if err != nil {
			logger.Error("ha_configuration_failed")
			os.Exit(1)
		}
	}
	if err := app.openStores(ctx, cfg); err != nil {
		logger.Error("storage_init_failed", "error_type", fmt.Sprintf("%T", err))
		os.Exit(1)
	}
	if app.metrics != nil {
		app.metrics.agentSamples = engine.prepared || engine.remote != nil && engine.remote.pool != nil
	}
	var certificate *tls.Certificate
	if cfg.tlsCert != "" {
		pair, err := tls.LoadX509KeyPair(cfg.tlsCert, cfg.tlsKey)
		if err != nil {
			logger.Error("tls_config_invalid", "error", err)
			os.Exit(1)
		}
		certificate = &pair
		if leaf, err := x509.ParseCertificate(pair.Certificate[0]); err == nil {
			app.tlsExpiry = leaf.NotAfter
		}
	}
	m := app.initMonitoring(cfg)
	engine.monitor = m
	m.ObserveTLS(certificate)
	if cfg.prometheus.Enabled {
		if err := m.Start(cfg.prometheus.Listen, logger); err != nil {
			logger.Error("prometheus_start_failed", "error", err)
			os.Exit(1)
		}
	}
	go app.sampleMonitoring(ctx)
	if app.ha != nil {
		go app.watchInstances(ctx)
	}
	if app.historyArchive != nil {
		app.historyArchive.startStandbyRecovery(ctx, cfg.api.replicaRetry)
	}
	if app.permissions != nil {
		go app.permissions.watch(ctx, permissionInterval)
	}
	if engine.remote != nil && engine.remote.pool != nil {
		go engine.remote.pool.monitor(ctx)
	}
	go engine.watchRoles(ctx, &app.roles, cfg.adminGridRoleActions)
	if app.shares != nil {
		go app.watchInboxDatabase(ctx)
	}
	if app.ha == nil {
		go app.runWorkers(ctx, cfg, engine)
	} else {
		go app.coordinate(ctx, cfg, engine)
	}
	server := &http.Server{
		Addr: cfg.listen, Handler: logging.AccessObserved(logger, app, true, m.Metrics),
		ErrorLog:    slog.NewLogLogger(logger.Handler(), slog.LevelError),
		ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second,
	}
	serve := server.ListenAndServe
	if certificate != nil {
		server.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{*certificate}}
		serve = func() error { return server.ListenAndServeTLS("", "") }
	}
	logger.Info("server_listening", "address", server.Addr, "tls", cfg.tlsCert != "", "ldap_tls", cfg.useTLS, "log_level", cfg.logLevel.String(),
		"metrics_driver", cfg.metrics.driver, "metrics_write", app.metrics.canWrite())
	if err := serve(); err != nil {
		logger.Error("server_stopped", "error", err)
		os.Exit(1)
	}
}
