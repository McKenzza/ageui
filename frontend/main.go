package main

import (
	"crypto/tls"
	"crypto/x509"
	"embed"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"time"

	"ageui/internal/buildinfo"
	"ageui/internal/health"
	"ageui/internal/logging"
	"ageui/internal/monitoring"
)

//go:embed static templates/error.html
var assets embed.FS

// Resource Timing exposes response sizes but has no request body size field.
// Report only the known byte count, without reading or buffering the body.
func reportUploadSize(header http.Header, size int64) {
	if size > 0 {
		header.Add("Server-Timing", fmt.Sprintf(`ageui-body;desc="%d"`, size))
	}
}

func main() {
	if buildinfo.PrintVersion(os.Args[1:], "") {
		return
	}
	cfg, err := parseFrontendConfig(flag.NewFlagSet("ageui-frontend", flag.ContinueOnError), os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		logging.New("frontend", slog.LevelInfo).Error("startup_config_invalid", "error", err)
		os.Exit(1)
	}
	logger := logging.New("frontend", cfg.logLevel)
	files, err := fs.Sub(assets, "static")
	if err != nil {
		logger.Error("static_files_unavailable", "error", err)
		os.Exit(1)
	}
	errorView, err := template.ParseFS(assets, "templates/error.html")
	if err != nil {
		logger.Error("error_template_unavailable", "error", err)
		os.Exit(1)
	}
	var metrics *monitoring.Metrics
	var observer logging.Observer
	if cfg.prometheus.Enabled {
		metrics = monitoring.New("frontend", buildinfo.ID(""), nil)
		observer = metrics
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(request *httputil.ProxyRequest) {
		request.SetURL(cfg.backendURL)
		request.Out.Host = request.In.Host
		request.SetXForwarded()
		request.Out.Header.Set(logging.RequestIDHeader, request.In.Header.Get(logging.RequestIDHeader))
	}}
	if cfg.backendURL.Scheme == "https" {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		if cfg.backendCAFile != "" {
			pem, err := os.ReadFile(cfg.backendCAFile)
			roots := x509.NewCertPool()
			if err != nil || !roots.AppendCertsFromPEM(pem) {
				logger.Error("backend_ca_invalid", "file", cfg.backendCAFile, "error", err)
				os.Exit(1)
			}
			transport.TLSClientConfig.RootCAs = roots
		}
		proxy.Transport = transport
	}
	proxy.ErrorLog = slog.NewLogLogger(logger.Handler(), slog.LevelError)
	proxy.ModifyResponse = func(response *http.Response) error {
		if response.Request.URL.Path == "/api/admin/system" && response.StatusCode == http.StatusOK {
			response.Header.Set("X-AgeUI-Frontend", buildinfo.ID(""))
		}
		// The frontend already sets the same ID on the client response.
		response.Header.Del(logging.RequestIDHeader)
		reportUploadSize(response.Header, response.Request.ContentLength)
		response.Header.Set("Cache-Control", "no-store")
		// The frontend owns browser-facing security policy.
		for name := range browserHeaders {
			response.Header.Del(name)
		}
		response.Header.Del("Strict-Transport-Security")
		return nil
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		metrics.ProxyError()
		logging.RequestLogger(r.Context()).ErrorContext(r.Context(), "api_proxy_failed", "error_type", fmt.Sprintf("%T", err))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"code":"api_unavailable","error":"API unavailable"}`))
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", health.ServeHTTP)
	mux.Handle("/api/", proxy)
	mux.Handle("/", pageHandler(files, errorView))
	server := &http.Server{
		Addr: cfg.listen, Handler: logging.AccessObserved(logger, securityHeaders(mux, cfg.hstsEnabled), false, observer),
		ErrorLog:    slog.NewLogLogger(logger.Handler(), slog.LevelError),
		ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second,
	}
	if cfg.tlsEnabled {
		certificate, err := tls.LoadX509KeyPair(cfg.tlsCertFile, cfg.tlsKeyFile)
		if err != nil {
			logger.Error("tls_config_invalid", "error", err)
			os.Exit(1)
		}
		server.TLSConfig = &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{certificate},
		}
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		logger.Error("server_listen_failed", "address", server.Addr, "error", err)
		os.Exit(1)
	}
	if metrics != nil {
		var cert *tls.Certificate
		if server.TLSConfig != nil {
			cert = &server.TLSConfig.Certificates[0]
		}
		metrics.ObserveTLS(cert)
		if err := metrics.Start(cfg.prometheus.Listen, logger); err != nil {
			logger.Error("prometheus_start_failed", "error", err)
			os.Exit(1)
		}
	}
	logger.Info("server_listening", "address", listener.Addr().String(), "tls", cfg.tlsEnabled, "access_url", cfg.accessURL, "log_level", cfg.logLevel.String())
	if cfg.tlsEnabled {
		err = server.ServeTLS(listener, "", "")
	} else {
		err = server.Serve(listener)
	}
	if err != nil {
		logger.Error("server_stopped", "error", err)
		os.Exit(1)
	}
}
