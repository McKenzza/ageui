package main

import (
	"cmp"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"

	"ageui/internal/logging"
	"ageui/internal/monitoring"
	"ageui/internal/weborigin"
)

type frontendConfig struct {
	prometheus              monitoring.Config
	listen, accessURL       string
	tlsCertFile, tlsKeyFile string
	tlsEnabled, hstsEnabled bool
	backendURL              *url.URL
	backendCAFile           string
	logLevel                slog.Level
}

func parseFrontendConfig(flags *flag.FlagSet, args []string) (frontendConfig, error) {
	var cfg frontendConfig
	cfg.prometheus.Register(flags, "127.0.0.1:9092")
	flags.StringVar(&cfg.listen, "listen", cmp.Or(os.Getenv("AGEUI_FRONTEND_LISTEN"), "127.0.0.1:8000"), "HTTP listen address")
	flags.StringVar(&cfg.backendCAFile, "backend-ca-file", os.Getenv("AGEUI_BACKEND_CA_FILE"), "PEM trust anchors for HTTPS connections to the backend")
	backend := flags.String("backend-url", cmp.Or(os.Getenv("AGEUI_BACKEND_URL"), "http://127.0.0.1:8001"), "Backend HTTP(S) origin")
	logLevel := flags.String("log-level", os.Getenv("AGEUI_LOG_LEVEL"), "Minimum log level: DEBUG, INFO, WARN, ERROR")
	flags.BoolVar(&cfg.hstsEnabled, "hsts-enable", false, "Send one-year HSTS over frontend HTTPS")
	flags.BoolVar(&cfg.tlsEnabled, "tls-enable", false, "Serve the web UI over HTTPS")
	tlsAddress := flags.String("tls-address", cmp.Or(os.Getenv("AGEUI_TLS_ADDRESS"), ":443"), "HTTPS listen address")
	flags.StringVar(&cfg.tlsCertFile, "tls-cert-file", os.Getenv("AGEUI_TLS_CERT_FILE"), "PEM file containing the HTTPS certificate chain")
	flags.StringVar(&cfg.tlsKeyFile, "tls-key-file", os.Getenv("AGEUI_TLS_KEY_FILE"), "PEM file containing the HTTPS private key")
	flags.StringVar(&cfg.accessURL, "access-url", os.Getenv("AGEUI_ACCESS_URL"), "Public HTTP(S) origin of the web UI")
	if err := flags.Parse(args); err != nil {
		return cfg, err
	}
	if err := cfg.prometheus.Resolve(flags); err != nil {
		return cfg, err
	}
	if flags.NArg() != 0 {
		return cfg, fmt.Errorf("unexpected positional arguments")
	}

	var err error
	cfg.logLevel, err = logging.ConfiguredLevel(*logLevel)
	if err != nil {
		return cfg, err
	}
	upstream, err := url.Parse(*backend)
	if err != nil || (upstream.Scheme != "http" && upstream.Scheme != "https") || upstream.Hostname() == "" ||
		upstream.User != nil || (upstream.Path != "" && upstream.Path != "/") ||
		upstream.ForceQuery || upstream.RawQuery != "" || upstream.Fragment != "" {
		return cfg, fmt.Errorf("--backend-url must be an HTTP(S) origin without a path, credentials or query")
	}
	if cfg.backendCAFile != "" && upstream.Scheme != "https" {
		return cfg, fmt.Errorf("--backend-ca-file requires an HTTPS backend URL")
	}
	cfg.backendURL = upstream

	explicit := make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	for _, option := range []struct {
		name, env string
		target    *bool
	}{
		{"tls-enable", "AGEUI_TLS_ENABLE", &cfg.tlsEnabled},
		{"hsts-enable", "AGEUI_HSTS_ENABLE", &cfg.hstsEnabled},
	} {
		if value := os.Getenv(option.env); !explicit[option.name] && value != "" {
			*option.target, err = strconv.ParseBool(value)
			if err != nil {
				return cfg, fmt.Errorf("%s must be a boolean", option.env)
			}
		}
	}
	if cfg.hstsEnabled && !cfg.tlsEnabled {
		return cfg, fmt.Errorf("--hsts-enable requires --tls-enable")
	}
	if cfg.tlsEnabled {
		cfg.listen = *tlsAddress
		if cfg.listen == "" || cfg.tlsCertFile == "" || cfg.tlsKeyFile == "" {
			return cfg, fmt.Errorf("HTTPS requires a listen address, certificate file and private key file")
		}
	}
	if cfg.listen == "" {
		return cfg, fmt.Errorf("--listen must not be empty")
	}
	if cfg.accessURL != "" {
		origin, secure, err := weborigin.Parse(cfg.accessURL)
		if err != nil {
			return cfg, fmt.Errorf("invalid access URL: %w", err)
		}
		if cfg.tlsEnabled && !secure {
			return cfg, fmt.Errorf("access URL must use https when frontend TLS is enabled")
		}
		cfg.accessURL = origin
	}
	return cfg, nil
}
