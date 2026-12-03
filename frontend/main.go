package main

import (
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"time"

	"ageui/internal/logging"
)

//go:embed static
var assets embed.FS

func main() {
	logger := logging.New("frontend")
	files, err := fs.Sub(assets, "static")
	if err != nil {
		logger.Error("static_files_unavailable", "error", err)
		os.Exit(1)
	}
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "127.0.0.1:8001"})
	proxy.ErrorLog = slog.NewLogLogger(logger.Handler(), slog.LevelError)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		logger.ErrorContext(r.Context(), "api_proxy_failed", "error_type", fmt.Sprintf("%T", err))
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "API unavailable", http.StatusBadGateway)
	}

	static := http.FileServer(http.FS(files))
	mux := http.NewServeMux()
	mux.Handle("/api/", proxy)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
		if r.URL.Path == "/login" {
			http.ServeFileFS(w, r, files, "login.html")
			return
		}
		static.ServeHTTP(w, r)
	})
	server := &http.Server{
		Addr: "127.0.0.1:8000", Handler: logging.Access(logger, mux),
		ErrorLog:    slog.NewLogLogger(logger.Handler(), slog.LevelError),
		ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second,
	}
	logger.Info("server_listening", "address", server.Addr)
	if err := server.ListenAndServe(); err != nil {
		logger.Error("server_stopped", "error", err)
		os.Exit(1)
	}
}
