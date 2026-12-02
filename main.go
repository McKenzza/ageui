package main

import (
	"bytes"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"html/template"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	localOrigin = "http://127.0.0.1:8000"
	cookieName  = "ageui_session"
	cookieAge   = 400 * 24 * 60 * 60
)

//go:embed login.html dist/index.html dist/jobs.js dist/style.css
var assets embed.FS

var loginPage = template.Must(template.ParseFS(assets, "login.html"))

type application struct {
	authenticate func(username, password string) (bool, error)
	origin       string
	secure       bool
	sessions     sync.Map
}

func (a *application) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode,
	}
}

func (a *application) login(w http.ResponseWriter, r *http.Request, status int, message string) {
	var body bytes.Buffer
	if err := loginPage.Execute(&body, message); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	writeBody(w, r, status, "text/html; charset=utf-8", body.Bytes())
}

func writeBody(w http.ResponseWriter, r *http.Request, status int, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (a *application) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")

	var token string
	if cookie, err := r.Cookie(cookieName); err == nil {
		token = cookie.Value
	}
	_, signedIn := a.sessions.Load(token)

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		a.servePage(w, r, token, signedIn)
	case http.MethodPost:
		if r.URL.Path != "/login" && r.URL.Path != "/logout" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Origin") != a.origin {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/logout" {
			a.sessions.Delete(token)
			http.SetCookie(w, a.cookie("", -1))
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		a.signIn(w, r, token)
	default:
		http.NotFound(w, r)
	}
}

func (a *application) servePage(w http.ResponseWriter, r *http.Request, token string, signedIn bool) {
	var name, contentType string
	switch r.URL.Path {
	case "/login":
		if signedIn {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		a.login(w, r, http.StatusOK, "")
		return
	case "/":
		name, contentType = "dist/index.html", "text/html; charset=utf-8"
	case "/jobs.js":
		name, contentType = "dist/jobs.js", "text/javascript; charset=utf-8"
	case "/style.css":
		name, contentType = "dist/style.css", "text/css; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	if r.URL.Path != "/style.css" && !signedIn {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	body, err := assets.ReadFile(name)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if r.URL.Path == "/" {
		http.SetCookie(w, a.cookie(token, cookieAge))
	}
	writeBody(w, r, http.StatusOK, contentType, body)
}

func (a *application) signIn(w http.ResponseWriter, r *http.Request, oldToken string) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		a.login(w, r, http.StatusBadRequest, "Некорректная форма входа.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		a.login(w, r, http.StatusBadRequest, "Некорректная форма входа.")
		return
	}
	user, password := r.PostForm["username"], r.PostForm["password"]
	if len(r.PostForm) != 2 || len(user) != 1 || len(password) != 1 || user[0] == "" || password[0] == "" {
		a.login(w, r, http.StatusBadRequest, "Введите имя пользователя и пароль.")
		return
	}
	ok, err := a.authenticate(user[0], password[0])
	if err != nil {
		a.login(w, r, http.StatusServiceUnavailable, "Каталог LDAP временно недоступен.")
		return
	}
	if !ok {
		a.login(w, r, http.StatusUnauthorized, "Неверное имя пользователя или пароль.")
		return
	}

	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	a.sessions.Delete(oldToken)
	a.sessions.Store(token, struct{}{})
	http.SetCookie(w, a.cookie(token, cookieAge))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func main() {
	directory, err := newDirectory(os.Getenv("LDAP_URI"), os.Getenv("LDAP_USER_DN"), os.Getenv("LDAP_CA_FILE"))
	if err != nil {
		log.Fatal(err)
	}
	origin := os.Getenv("AGEUI_ORIGIN")
	if origin == "" {
		origin = localOrigin
	}
	endpoint, err := url.Parse(origin)
	secure := strings.HasPrefix(origin, "https://")
	if origin != localOrigin && (err != nil || !secure || endpoint.Hostname() == "" ||
		endpoint.User != nil || origin != "https://"+endpoint.Host) {
		log.Fatal("AGEUI_ORIGIN must be an HTTPS origin without a trailing slash or " + localOrigin)
	}
	app := &application{authenticate: directory.authenticate, origin: origin, secure: secure}
	server := &http.Server{
		Addr: "127.0.0.1:8000", Handler: app,
		ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second,
	}
	log.Print("Listening on " + localOrigin)
	log.Fatal(server.ListenAndServe())
}
