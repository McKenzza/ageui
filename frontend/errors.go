package main

import (
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
)

type errorPage struct {
	Code    int
	Title   string
	Message string
	SignIn  bool
}

var errorMessages = map[int]string{
	400: "The request could not be understood.",
	401: "Sign in with your LDAP account to continue.",
	403: "Your account does not have permission to access this page.",
	404: "The requested page could not be found.",
	405: "This page does not support that request method.",
	429: "Too many requests. Wait a moment and try again.",
	500: "Something went wrong while loading this page.",
	502: "The application could not reach its backend.",
	503: "The service is temporarily unavailable. Try again shortly.",
	504: "The service took too long to respond. Try again shortly.",
}

func pageHandler(files fs.FS, view *template.Template) http.HandlerFunc {
	static := http.FileServer(http.FS(files))

	writePage := func(w http.ResponseWriter, r *http.Request, code int) {
		title := http.StatusText(code)
		if title == "" {
			title = "Request failed"
		}
		message := errorMessages[code]
		if message == "" {
			message = "The request could not be completed."
		}

		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(code)
		if r.Method != http.MethodHead {
			_ = view.Execute(w, errorPage{Code: code, Title: title, Message: message, SignIn: code == http.StatusUnauthorized})
		}
	}

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writePage(w, r, http.StatusMethodNotAllowed)
			return
		}

		if status, ok := strings.CutPrefix(r.URL.Path, "/errors/"); ok {
			code, err := strconv.Atoi(status)
			if err != nil || len(status) != 3 || code < 400 || code > 599 {
				code = http.StatusNotFound
			}
			writePage(w, r, code)
			return
		}

		name := strings.TrimPrefix(r.URL.Path, "/")
		var page string
		switch r.URL.Path {
		case "/":
			name = "index.html"
		case "/login":
			page = "login.html"
		case "/s":
			w.Header().Set("Cache-Control", "no-store")
			page = "shared-job.html"
		case "/docs/api":
			page = "api-docs.html"
		case "/changelog":
			page = "changelog.html"
		}
		if page != "" {
			name = page
		}
		info, err := fs.Stat(files, name)
		switch {
		case !fs.ValidPath(name) || errors.Is(err, fs.ErrNotExist) || (err == nil && info.IsDir()):
			writePage(w, r, http.StatusNotFound)
		case errors.Is(err, fs.ErrPermission):
			writePage(w, r, http.StatusForbidden)
		case err != nil:
			writePage(w, r, http.StatusInternalServerError)
		case page != "":
			http.ServeFileFS(w, r, files, name)
		default:
			static.ServeHTTP(w, r)
		}
	}
}
