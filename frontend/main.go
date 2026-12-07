package main

import (
	"cmp"
	"embed"
	"flag"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"time"

	"ageui/internal/logging"
)

//go:embed static templates/error.html
var assets embed.FS

func main() {
	listen := flag.String("listen", cmp.Or(os.Getenv("AGEUI_FRONTEND_LISTEN"), "127.0.0.1:8000"), "Frontend listen address")
	backendURL := flag.String("backend-url", cmp.Or(os.Getenv("AGEUI_BACKEND_URL"), "http://127.0.0.1:8001"), "Backend HTTP(S) origin")
	logLevel := flag.String("log-level", os.Getenv("AGEUI_LOG_LEVEL"), "Minimum log level: DEBUG, INFO, WARN, ERROR")
	flag.Parse()
	level, err := logging.ConfiguredLevel(*logLevel)
	if err != nil {
		logging.New("frontend", slog.LevelInfo).Error("startup_config_invalid", "error", err)
		os.Exit(1)
	}
	logger := logging.New("frontend", level)
	upstream, err := url.Parse(*backendURL)
	if flag.NArg() != 0 || *listen == "" || err != nil ||
		(upstream.Scheme != "http" && upstream.Scheme != "https") || upstream.Hostname() == "" ||
		upstream.User != nil || (upstream.Path != "" && upstream.Path != "/") ||
		upstream.ForceQuery || upstream.RawQuery != "" || upstream.Fragment != "" {
		logger.Error("startup_config_invalid", "requirement", "Use a nonempty --listen and a valid HTTP(S) --backend-url without a path, credentials or query")
		os.Exit(1)
	}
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
	proxy := &httputil.ReverseProxy{Rewrite: func(request *httputil.ProxyRequest) {
		request.SetURL(upstream)
		request.Out.Host = request.In.Host
		request.SetXForwarded()
		request.Out.Header.Set(logging.RequestIDHeader, request.In.Header.Get(logging.RequestIDHeader))
	}}
	proxy.ErrorLog = slog.NewLogLogger(logger.Handler(), slog.LevelError)
	proxy.ModifyResponse = func(response *http.Response) error {
		// The frontend already sets the same ID on the client response.
		response.Header.Del(logging.RequestIDHeader)
		return nil
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		logging.RequestLogger(r.Context()).ErrorContext(r.Context(), "api_proxy_failed", "error_type", fmt.Sprintf("%T", err))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"code":"api_unavailable","error":"API unavailable"}`))
	}

	mux := http.NewServeMux()
	mux.Handle("/api/", proxy)
	mux.Handle("/", pageHandler(files, errorView))
	server := &http.Server{
		Addr: *listen, Handler: logging.Access(logger, mux, false),
		ErrorLog:    slog.NewLogLogger(logger.Handler(), slog.LevelError),
		ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second,
	}
	logger.Info("server_listening", "address", server.Addr, "log_level", level.String())
	if err := server.ListenAndServe(); err != nil {
		logger.Error("server_stopped", "error", err)
		os.Exit(1)
	}
}
