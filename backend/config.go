package main

import (
	"cmp"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ageui/internal/logging"
)

type backendConfig struct {
	ldapURI, ldapUserDN, ldapCAFile string
	origin, listen                  string
	sgeRoot, sgeCell                string
	useTLS                          bool
	accountingBytes                 int64
	sessionTTL                      time.Duration
	logLevel                        slog.Level
	metrics                         metricsConfig
	nodeExtraComplexes              []string
}

var complexNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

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
	flags.StringVar(&cfg.ldapURI, "ldap-uri", os.Getenv("AGEUI_LDAP_URI"), "LDAP server URL")
	flags.StringVar(&cfg.ldapUserDN, "ldap-user-dn", os.Getenv("AGEUI_LDAP_USER_DN"), "LDAP DN template containing {username}")
	flags.StringVar(&cfg.ldapCAFile, "ldap-ca-file", os.Getenv("AGEUI_LDAP_CA_FILE"), "PEM file for LDAP TLS verification")
	flags.BoolVar(&cfg.useTLS, "use-tls", true, "Enable StartTLS for ldap:// or implicit TLS for ldaps://")
	flags.StringVar(&cfg.origin, "origin", cmp.Or(os.Getenv("AGEUI_ORIGIN"), localOrigin), "Browser-facing origin")
	flags.StringVar(&cfg.listen, "listen", cmp.Or(os.Getenv("AGEUI_BACKEND_LISTEN"), "127.0.0.1:8001"), "Backend listen address")
	flags.StringVar(&cfg.sgeRoot, "sge-root", os.Getenv("SGE_ROOT"), "Absolute path to the Grid Engine installation")
	flags.StringVar(&cfg.sgeCell, "sge-cell", cmp.Or(os.Getenv("SGE_CELL"), "default"), "Grid Engine cell")
	flags.Int64Var(&cfg.accountingBytes, "accounting-tail-bytes", defaultHistoryBytes, "Accounting history block size in bytes (4–512 MiB)")
	flags.DurationVar(&cfg.sessionTTL, "session-ttl", defaultSessionTTL, "Session lifetime measured from sign-in (e.g. 8h or 24h)")
	logLevel := flags.String("log-level", os.Getenv("AGEUI_LOG_LEVEL"), "Minimum log level: DEBUG, INFO, WARN, ERROR")
	nodeExtraComplexes := flags.String("node-extra-complexes", os.Getenv("AGEUI_NODE_EXTRA_COMPLEXES"),
		"Comma-separated Grid Engine resource names to show in node details")
	cfg.metrics.registerFlags(flags)
	if err := flags.Parse(args); err != nil {
		return cfg, err
	}
	if flags.NArg() != 0 {
		return cfg, fmt.Errorf("unexpected positional arguments")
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

	explicitTLS, explicitSessionTTL := false, false
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "use-tls":
			explicitTLS = true
		case "session-ttl":
			explicitSessionTTL = true
		}
	})
	if value := os.Getenv("AGEUI_USETLS"); !explicitTLS && value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("AGEUI_USETLS must be a boolean")
		}
		cfg.useTLS = enabled
	}
	if value := os.Getenv("AGEUI_SESSION_TTL"); !explicitSessionTTL && value != "" {
		ttl, err := time.ParseDuration(value)
		if err != nil {
			return cfg, fmt.Errorf("AGEUI_SESSION_TTL must be a duration such as 8h: %w", err)
		}
		cfg.sessionTTL = ttl
	}
	if cfg.sessionTTL < time.Second {
		return cfg, fmt.Errorf("session lifetime must be at least one second")
	}
	if err := cfg.metrics.resolve(flags, cfg.sgeCell); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func validateBrowserOrigin(origin string) (secure bool, err error) {
	endpoint, err := url.Parse(origin)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.Hostname() == "" || endpoint.User != nil || origin != endpoint.Scheme+"://"+endpoint.Host {
		return false, fmt.Errorf("browser origin must be an HTTP(S) URL with only a host and optional port, without a trailing slash")
	}
	return endpoint.Scheme == "https", nil
}
