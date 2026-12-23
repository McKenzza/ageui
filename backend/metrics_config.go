package main

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type metricsConfig struct {
	historyReadDSN, historyReadDSNFile, historyReadMode         string
	reportDSN, reportDSNFile                                    string
	driver, sqlitePath, postgresDSN, postgresDSNFile, clusterID string
	write                                                       bool
	retention                                                   time.Duration
}

func (cfg *metricsConfig) registerFlags(flags *flag.FlagSet) {
	flags.StringVar(&cfg.driver, "db-driver", cmp.Or(os.Getenv("AGEUI_DB_DRIVER"), "none"), "Database driver: none, sqlite, or postgres (postgres automatically imports accounting)")
	flags.StringVar(&cfg.sqlitePath, "db-sqlite-path", os.Getenv("AGEUI_DB_SQLITE_PATH"), "Path to the SQLite metrics database")
	flags.StringVar(&cfg.postgresDSN, "db-postgres-dsn", "", "PostgreSQL connection string for AgeUI")
	flags.StringVar(&cfg.postgresDSNFile, "db-postgres-dsn-file", "", "File containing the PostgreSQL connection string")
	flags.StringVar(&cfg.reportDSN, "db-report-dsn", "", "Optional PostgreSQL physical standby DSN for history reports")
	flags.StringVar(&cfg.reportDSNFile, "db-report-dsn-file", "", "File containing the optional PostgreSQL report standby DSN")
	flags.StringVar(&cfg.historyReadDSN, "db-history-read-dsn", "", "Physical PostgreSQL standby DSN for history pages and statistics")
	flags.StringVar(&cfg.historyReadDSNFile, "db-history-read-dsn-file", "", "File containing the PostgreSQL history page and statistics standby DSN")
	flags.StringVar(&cfg.historyReadMode, "history-read-mode", os.Getenv("AGEUI_HISTORY_READ_MODE"), "History page and statistics routing: primary or prefer-replica (defaults to primary unless a history read DSN is set)")
	flags.StringVar(&cfg.clusterID, "metrics-cluster-id", os.Getenv("AGEUI_METRICS_CLUSTER_ID"), "Stable cluster identifier for metrics (defaults to the Grid Engine cell)")
	flags.BoolVar(&cfg.write, "metrics-write", false, "Store and expire metrics on this backend")
	flags.DurationVar(&cfg.retention, "metrics-retention", 30*24*time.Hour, "How long to keep metrics (e.g. 720h)")
}

func (cfg *metricsConfig) resolve(flags *flag.FlagSet, cell string) error {
	explicit := make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	if value := os.Getenv("AGEUI_METRICS_WRITE"); !explicit["metrics-write"] && value != "" {
		write, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("AGEUI_METRICS_WRITE must be a boolean")
		}
		cfg.write = write
	}
	if value := os.Getenv("AGEUI_METRICS_RETENTION"); !explicit["metrics-retention"] && value != "" {
		retention, err := time.ParseDuration(value)
		if err != nil {
			return fmt.Errorf("AGEUI_METRICS_RETENTION must be a duration such as 720h")
		}
		cfg.retention = retention
	}
	if cfg.retention < time.Minute {
		return fmt.Errorf("metrics retention must be at least one minute")
	}
	for _, standby := range []struct {
		flag, env string
		dsn, file *string
	}{
		{"db-report-dsn", "AGEUI_DB_REPORT_DSN", &cfg.reportDSN, &cfg.reportDSNFile},
		{"db-history-read-dsn", "AGEUI_DB_HISTORY_READ_DSN", &cfg.historyReadDSN, &cfg.historyReadDSNFile},
	} {
		if !explicit[standby.flag] && !explicit[standby.flag+"-file"] {
			*standby.dsn = os.Getenv(standby.env)
			*standby.file = os.Getenv(standby.env + "_FILE")
		}
		*standby.dsn = strings.TrimSpace(*standby.dsn)
		if *standby.dsn == "" && *standby.file == "" {
			continue
		}
		if cfg.driver != "postgres" {
			return fmt.Errorf("--%s requires --db-driver=postgres", standby.flag)
		}
		if *standby.file != "" {
			if *standby.dsn != "" {
				return fmt.Errorf("choose either --%s or --%s-file", standby.flag, standby.flag)
			}
			data, err := os.ReadFile(*standby.file)
			if err != nil {
				return fmt.Errorf("cannot read --%s-file: %w", standby.flag, err)
			}
			*standby.dsn = strings.TrimSpace(string(data))
			if *standby.dsn == "" {
				return fmt.Errorf("--%s-file is empty", standby.flag)
			}
		}
	}
	switch cfg.historyReadMode {
	case "primary":
		cfg.historyReadDSN = ""
	case "prefer-replica":
		cfg.historyReadDSN = cmp.Or(cfg.historyReadDSN, cfg.reportDSN)
		if cfg.historyReadDSN == "" {
			return fmt.Errorf("prefer-replica requires a history or report standby DSN")
		}
	case "":
		// A dedicated read DSN opts in. Existing report-only setups stay unchanged.
	default:
		return fmt.Errorf("--history-read-mode must be primary or prefer-replica")
	}
	cfg.clusterID = cmp.Or(strings.TrimSpace(cfg.clusterID), cell)
	switch cfg.driver {
	case "none":
		if cfg.write {
			return fmt.Errorf("metrics writing requires a database driver")
		}
	case "sqlite":
		if strings.TrimSpace(cfg.sqlitePath) == "" {
			return fmt.Errorf("SQLite requires --db-sqlite-path or AGEUI_DB_SQLITE_PATH")
		}
	case "postgres":
		return cfg.resolvePostgres(explicit["db-postgres-dsn"] || explicit["db-postgres-dsn-file"])
	default:
		return fmt.Errorf("database driver must be none, sqlite, or postgres")
	}
	return nil
}

func (cfg *metricsConfig) resolvePostgres(explicitDSN bool) error {
	if !explicitDSN {
		cfg.postgresDSN = os.Getenv("AGEUI_DB_POSTGRES_DSN")
		cfg.postgresDSNFile = os.Getenv("AGEUI_DB_POSTGRES_DSN_FILE")
	}
	cfg.postgresDSN = strings.TrimSpace(cfg.postgresDSN)
	switch {
	case cfg.postgresDSN != "" && cfg.postgresDSNFile != "":
		return fmt.Errorf("configure either a PostgreSQL DSN or a DSN file")
	case cfg.postgresDSNFile != "":
		contents, err := os.ReadFile(cfg.postgresDSNFile)
		if err != nil {
			return fmt.Errorf("cannot read the PostgreSQL DSN file")
		}
		cfg.postgresDSN = strings.TrimSpace(string(contents))
		if cfg.postgresDSN == "" {
			return fmt.Errorf("the PostgreSQL DSN file is empty")
		}
	case cfg.postgresDSN != "":
		return nil
	case explicitDSN:
		return fmt.Errorf("the PostgreSQL DSN flag must not be empty")
	default:
		dsn, err := postgresDSNFromEnv()
		if err != nil {
			return err
		}
		cfg.postgresDSN = dsn
	}
	return nil
}

func postgresDSNFromEnv() (string, error) {
	host := strings.TrimSpace(os.Getenv("AGEUI_DB_POSTGRES_HOST"))
	database := os.Getenv("AGEUI_DB_POSTGRES_DBNAME")
	user := os.Getenv("AGEUI_DB_POSTGRES_USER")
	if host == "" || strings.TrimSpace(database) == "" || strings.TrimSpace(user) == "" {
		return "", fmt.Errorf("PostgreSQL requires a DSN or AGEUI_DB_POSTGRES_HOST, AGEUI_DB_POSTGRES_DBNAME and AGEUI_DB_POSTGRES_USER")
	}
	port := cmp.Or(os.Getenv("AGEUI_DB_POSTGRES_PORT"), "5432")
	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
		return "", fmt.Errorf("AGEUI_DB_POSTGRES_PORT must be an integer between 1 and 65535")
	}
	sslMode := cmp.Or(os.Getenv("AGEUI_DB_POSTGRES_SSLMODE"), "require")
	switch sslMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return "", fmt.Errorf("AGEUI_DB_POSTGRES_SSLMODE must be disable, allow, prefer, require, verify-ca or verify-full")
	}
	password := os.Getenv("AGEUI_DB_POSTGRES_PASSWORD")
	escape := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	return fmt.Sprintf("host='%s' port='%s' dbname='%s' user='%s' password='%s' sslmode='%s'",
		escape.Replace(host), port, escape.Replace(database), escape.Replace(user), escape.Replace(password), sslMode), nil
}
