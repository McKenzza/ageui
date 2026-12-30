package main

import (
	"cmp"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ageui/internal/gridengine"
	"ageui/internal/logging"
	"ageui/internal/monitoring"
)

type positiveOption struct {
	name, env, help string
	target          *int
}

func registerLimits(flags *flag.FlagSet, options ...positiveOption) func(map[string]bool) error {
	for _, o := range options {
		flags.IntVar(o.target, o.name, *o.target, o.help)
	}
	return func(explicit map[string]bool) error {
		for _, o := range options {
			if value := os.Getenv(o.env); value != "" && !explicit[o.name] {
				n, err := strconv.Atoi(value)
				if err != nil {
					return fmt.Errorf("%s must be a positive integer", o.env)
				}
				*o.target = n
			}
			if *o.target < 1 {
				return fmt.Errorf("--%s must be positive", o.name)
			}
		}
		return nil
	}
}

type backendConfig struct {
	agent                                 agentConfig
	retention                             notificationRetention
	adminUsers                            map[string]bool
	auditDays                             int
	adminActions, adminQueueActions       bool
	adminJobActions, adminGridRoleActions bool
	jobsVisibility                        string
	email                                 emailConfig
	oidc                                  oidcConfig
	prometheus                            monitoring.Config
	login                                 loginConfig
	api                                   apiConfig
	tlsCert, tlsKey                       string
	ldapURI, ldapUserDN, ldapCAFile       string
	accessURL, listen                     string
	sgeRoot, sgeCell                      string
	useTLS, haEnabled                     bool
	accountingBytes                       int64
	historyArchiveDir                     string
	sessionTTL                            time.Duration
	logLevel                              slog.Level
	metrics                               metricsConfig
	nodeExtraComplexes                    []string
}

var complexNamePattern = regexp.MustCompile(gridengine.NamePattern)

func parseNodeExtraComplexes(value string) ([]string, error) {
	var names []string
	for _, field := range strings.Split(value, ",") {
		name := strings.TrimSpace(field)
		if name == "" || slices.Contains(names, name) || slices.Contains(nodeResourceNames, name) {
			continue
		}
		if !complexNamePattern.MatchString(name) {
			return nil, fmt.Errorf("invalid resource name %q in --node-extra-complexes or AGEUI_NODE_EXTRA_COMPLEXES", name)
		}
		names = append(names, name)
	}
	return names, nil
}

func parseBackendConfig(flags *flag.FlagSet, args []string) (backendConfig, error) {
	var cfg backendConfig
	cfg.oidc.register(flags)
	cfg.email.register(flags)
	cfg.auditDays = 90
	resolveAudit := registerLimits(flags, positiveOption{"audit-days", "AGEUI_AUDIT_DAYS", "Days to keep audit entries", &cfg.auditDays})
	resolveRetention := cfg.retention.register(flags)
	flags.BoolVar(&cfg.adminJobActions, "admin-job-actions", false, "Allow holds, suspension, resumption, rescheduling, cancellation and priority changes for other users’ jobs with --admin-actions and --jobs-visibility=all")
	flags.BoolVar(&cfg.adminGridRoleActions, "admin-grid-role-actions", false, "Allow Grid Engine manager and operator changes with --admin-actions and PostgreSQL")
	flags.BoolVar(&cfg.adminQueueActions, "admin-queue-actions", false, "Allow queue instance changes with --admin-actions")
	flags.BoolVar(&cfg.adminActions, "admin-actions", false, "Enable administrative preflight checks (read-only)")
	adminUsers := flags.String("admin-users", os.Getenv("AGEUI_ADMIN_USERS"), "Comma-separated AgeUI administrator logins (case-sensitive)")
	flags.StringVar(&cfg.jobsVisibility, "jobs-visibility", cmp.Or(os.Getenv("AGEUI_JOBS_VISIBILITY"), "own"), "Visible active and completed jobs: own or all")
	cfg.prometheus.Register(flags, "127.0.0.1:9091")
	flags.StringVar(&cfg.ldapURI, "ldap-uri", os.Getenv("AGEUI_LDAP_URI"), "LDAP server URL")
	flags.StringVar(&cfg.ldapUserDN, "ldap-user-dn", os.Getenv("AGEUI_LDAP_USER_DN"), "LDAP DN template containing {username}")
	flags.StringVar(&cfg.ldapCAFile, "ldap-ca-file", os.Getenv("AGEUI_LDAP_CA_FILE"), "PEM file for LDAP TLS verification")
	flags.BoolVar(&cfg.haEnabled, "ha-enable", false, "Share API state and elect background workers via PostgreSQL")
	flags.BoolVar(&cfg.useTLS, "use-tls", true, "Enable StartTLS for ldap:// or implicit TLS for ldaps://")
	flags.StringVar(&cfg.accessURL, "access-url", cmp.Or(os.Getenv("AGEUI_ACCESS_URL"), localOrigin), "Public HTTP(S) origin of the web UI")
	flags.StringVar(&cfg.listen, "listen", cmp.Or(os.Getenv("AGEUI_BACKEND_LISTEN"), "127.0.0.1:8001"), "Backend listen address")
	cfg.agent.register(flags)
	flags.StringVar(&cfg.sgeRoot, "sge-root", os.Getenv("SGE_ROOT"), "Absolute path to the Grid Engine installation")
	flags.StringVar(&cfg.sgeCell, "sge-cell", cmp.Or(os.Getenv("SGE_CELL"), "default"), "Grid Engine cell")
	flags.StringVar(&cfg.historyArchiveDir, "history-archive-dir", os.Getenv("AGEUI_HISTORY_ARCHIVE_DIR"), "Local accounting archive directory for none or sqlite (ignored with postgres)")
	flags.Int64Var(&cfg.accountingBytes, "accounting-tail-bytes", defaultHistoryBytes, "Accounting history block size in bytes (4–512 MiB)")
	flags.DurationVar(&cfg.sessionTTL, "session-ttl", defaultSessionTTL, "Session lifetime measured from sign-in (e.g. 8h or 24h)")
	logLevel := flags.String("log-level", os.Getenv("AGEUI_LOG_LEVEL"), "Minimum log level: DEBUG, INFO, WARN, ERROR")
	nodeExtraComplexes := flags.String("node-extra-complexes", os.Getenv("AGEUI_NODE_EXTRA_COMPLEXES"),
		"Comma-separated Grid Engine resource names to show in node details")
	flags.StringVar(&cfg.tlsCert, "tls-cert-file", os.Getenv("AGEUI_BACKEND_TLS_CERT_FILE"), "Backend HTTPS certificate chain (PEM)")
	flags.StringVar(&cfg.tlsKey, "tls-key-file", os.Getenv("AGEUI_BACKEND_TLS_KEY_FILE"), "Backend HTTPS private key (PEM)")
	resolveAPI := cfg.api.register(flags)
	resolveLogin := cfg.login.register(flags)
	cfg.metrics.registerFlags(flags)
	if err := flags.Parse(args); err != nil {
		return cfg, err
	}
	if err := cfg.prometheus.Resolve(flags); err != nil {
		return cfg, err
	}
	if strings.TrimSpace(*adminUsers) != "" {
		cfg.adminUsers = make(map[string]bool)
		for _, raw := range strings.Split(*adminUsers, ",") {
			name := strings.TrimSpace(raw)
			if !oidcUsername.MatchString(name) {
				return cfg, fmt.Errorf("--admin-users requires comma-separated login names")
			}
			cfg.adminUsers[name] = true
		}
	}
	if cfg.jobsVisibility != "own" && cfg.jobsVisibility != "all" {
		return cfg, fmt.Errorf("--jobs-visibility must be own or all")
	}
	if flags.NArg() != 0 {
		return cfg, fmt.Errorf("unexpected positional arguments")
	}
	if (cfg.tlsCert == "") != (cfg.tlsKey == "") {
		return cfg, fmt.Errorf("backend HTTPS requires both --tls-cert-file and --tls-key-file")
	}
	explicit := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	if value := os.Getenv("AGEUI_ADMIN_ACTIONS"); !explicit["admin-actions"] && value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("AGEUI_ADMIN_ACTIONS must be a boolean")
		}
		cfg.adminActions = enabled
	}
	if value := os.Getenv("AGEUI_ADMIN_GRID_ROLE_ACTIONS"); !explicit["admin-grid-role-actions"] && value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("AGEUI_ADMIN_GRID_ROLE_ACTIONS must be a boolean")
		}
		cfg.adminGridRoleActions = enabled
	}
	if value := os.Getenv("AGEUI_ADMIN_QUEUE_ACTIONS"); !explicit["admin-queue-actions"] && value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("AGEUI_ADMIN_QUEUE_ACTIONS must be a boolean")
		}
		cfg.adminQueueActions = enabled
	}
	if value := os.Getenv("AGEUI_ADMIN_JOB_ACTIONS"); !explicit["admin-job-actions"] && value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("AGEUI_ADMIN_JOB_ACTIONS must be a boolean")
		}
		cfg.adminJobActions = enabled
	}
	if cfg.adminJobActions && (!cfg.adminActions || cfg.jobsVisibility != "all") {
		return cfg, fmt.Errorf("--admin-job-actions requires --admin-actions and --jobs-visibility=all")
	}
	if cfg.adminQueueActions && !cfg.adminActions {
		return cfg, fmt.Errorf("--admin-queue-actions requires --admin-actions")
	}
	if err := resolveAudit(explicit); err != nil || cfg.auditDays > 36500 {
		return cfg, fmt.Errorf("--audit-days must be between 1 and 36500")
	}
	if err := resolveRetention(explicit); err != nil {
		return cfg, err
	}
	if err := cfg.email.resolve(explicit); err != nil {
		return cfg, err
	}
	cfg.oidc.emailClaim = cfg.email.claim
	if cfg.email.enabled && (cfg.email.source == "auto" || cfg.email.source == "oidc") && !slices.Contains(strings.Fields(cfg.oidc.scopes), "email") {
		cfg.oidc.scopes += " email"
	}
	if err := cfg.oidc.validate(cfg.accessURL, explicit); err != nil {
		return cfg, err
	}
	if err := resolveAPI(explicit); err != nil {
		return cfg, err
	}
	if err := resolveLogin(explicit); err != nil {
		return cfg, err
	}
	level, err := logging.ConfiguredLevel(*logLevel)
	if err != nil {
		return cfg, err
	}
	cfg.logLevel = level
	cfg.nodeExtraComplexes, err = parseNodeExtraComplexes(*nodeExtraComplexes)
	if err != nil {
		return cfg, err
	}

	if cfg.listen == "" {
		return cfg, fmt.Errorf("--listen must not be empty")
	}

	if cfg.accountingBytes < minHistoryBytes || cfg.accountingBytes > maxHistoryBytes {
		return cfg, fmt.Errorf("--accounting-tail-bytes must be between %d and %d", minHistoryBytes, maxHistoryBytes)
	}

	if value := os.Getenv("AGEUI_USETLS"); !explicit["use-tls"] && value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("AGEUI_USETLS must be a boolean")
		}
		cfg.useTLS = enabled
	}
	if value := os.Getenv("AGEUI_SESSION_TTL"); !explicit["session-ttl"] && value != "" {
		ttl, err := time.ParseDuration(value)
		if err != nil {
			return cfg, fmt.Errorf("AGEUI_SESSION_TTL must be a duration such as 8h: %w", err)
		}
		cfg.sessionTTL = ttl
	}
	if cfg.sessionTTL < time.Second {
		return cfg, fmt.Errorf("session lifetime must be at least one second")
	}
	if err := cfg.agent.validate(); err != nil {
		return cfg, err
	}
	if err := cfg.metrics.resolve(flags, cfg.sgeCell); err != nil {
		return cfg, err
	}
	if cfg.adminGridRoleActions && (!cfg.adminActions || cfg.metrics.driver != "postgres") {
		return cfg, fmt.Errorf("--admin-grid-role-actions requires --admin-actions and --db-driver=postgres")
	}
	if value := os.Getenv("AGEUI_HA_ENABLE"); !explicit["ha-enable"] && value != "" {
		cfg.haEnabled, err = strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("AGEUI_HA_ENABLE must be a boolean")
		}
	}
	if cfg.haEnabled && cfg.metrics.driver != "postgres" {
		return cfg, fmt.Errorf("--ha-enable requires --db-driver=postgres")
	}
	return cfg, nil
}
