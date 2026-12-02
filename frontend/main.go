package main

import (
	"embed"
	"io/fs"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

//go:embed static
var assets embed.FS

func main() {
	files, err := fs.Sub(assets, "static")
	if err != nil {
		log.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "127.0.0.1:8001"})
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("API proxy: %v", err)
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
		Addr: "127.0.0.1:8000", Handler: mux,
		ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second,
	}
	log.Print("Frontend listening on http://" + server.Addr)
	log.Fatal(server.ListenAndServe())
}
