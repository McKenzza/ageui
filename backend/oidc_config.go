package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"ageui/internal/weborigin"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const oidcCallback = "/api/auth/oidc/callback"

type oidcConfig struct {
	emailClaim                                                      string
	logoutMode                                                      string
	mode, issuer, clientID, secretFile, claim, scopes, caFile, name string
	auto, refresh                                                   bool
}

func (c *oidcConfig) register(f *flag.FlagSet) {
	f.StringVar(&c.mode, "auth-mode", cmp.Or(os.Getenv("AGEUI_AUTH_MODE"), "ldap"), "Authentication: ldap, oidc or both")
	f.StringVar(&c.issuer, "oidc-issuer", os.Getenv("AGEUI_OIDC_ISSUER"), "Exact HTTPS OpenID Connect issuer")
	f.StringVar(&c.clientID, "oidc-client-id", os.Getenv("AGEUI_OIDC_CLIENT_ID"), "OIDC client ID")
	f.StringVar(&c.secretFile, "oidc-client-secret-file", os.Getenv("AGEUI_OIDC_CLIENT_SECRET_FILE"), "File containing the confidential client secret")
	f.StringVar(&c.claim, "oidc-username-claim", cmp.Or(os.Getenv("AGEUI_OIDC_USERNAME_CLAIM"), "preferred_username"), "ID token claim containing the Grid Engine login")
	f.StringVar(&c.scopes, "oidc-scopes", cmp.Or(os.Getenv("AGEUI_OIDC_SCOPES"), "openid profile email"), "Space-separated OIDC scopes")
	f.StringVar(&c.caFile, "oidc-ca-file", os.Getenv("AGEUI_OIDC_CA_FILE"), "Additional PEM CA for OIDC")
	f.StringVar(&c.name, "oidc-provider-name", cmp.Or(os.Getenv("AGEUI_OIDC_PROVIDER_NAME"), "SSO"), "Sign-in provider label")
	f.StringVar(&c.logoutMode, "oidc-logout-mode", cmp.Or(os.Getenv("AGEUI_OIDC_LOGOUT_MODE"), "optional"), "OIDC logout: local, optional or always")
	f.BoolVar(&c.refresh, "oidc-refresh", true, "Renew OIDC tokens during active sessions when a refresh token is issued")
	f.BoolVar(&c.auto, "oidc-auto-redirect", false, "Redirect automatically in oidc mode")
}

func httpsEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.Contains(raw, "#")
}

func (c *oidcConfig) validate(access string, explicit map[string]bool) error {
	switch c.logoutMode {
	case "local", "optional", "always":
	default:
		return errors.New("--oidc-logout-mode must be local, optional or always")
	}
	if c.mode == "ldap" {
		return nil
	}
	if c.mode != "oidc" && c.mode != "both" {
		return errors.New("--auth-mode must be ldap, oidc or both")
	}
	if _, secure, err := weborigin.Parse(access); err != nil || !secure {
		return errors.New("OIDC requires an HTTPS --access-url")
	}
	if !httpsEndpoint(c.issuer) || strings.Contains(c.issuer, "?") {
		return errors.New("invalid HTTPS OIDC issuer")
	}
	if strings.TrimSpace(c.clientID) == "" || c.secretFile == "" || strings.TrimSpace(c.claim) == "" || !slices.Contains(strings.Fields(c.scopes), "openid") {
		return errors.New("OIDC requires a client ID, secret file, username claim and openid scope")
	}
	if v := os.Getenv("AGEUI_OIDC_REFRESH"); v != "" && !explicit["oidc-refresh"] {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return errors.New("AGEUI_OIDC_REFRESH must be a boolean")
		}
		c.refresh = enabled
	}
	if v := os.Getenv("AGEUI_OIDC_AUTO_REDIRECT"); v != "" && !explicit["oidc-auto-redirect"] {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return errors.New("AGEUI_OIDC_AUTO_REDIRECT must be a boolean")
		}
		c.auto = b
	}
	if c.auto && c.mode != "oidc" {
		return errors.New("automatic redirect requires oidc mode")
	}
	return nil
}

func newOIDCLogin(c oidcConfig, origin string) (*oidcLogin, error) {
	if c.mode == "ldap" {
		return nil, nil
	}
	raw, err := os.ReadFile(c.secretFile)
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		return nil, errors.New("cannot read nonempty OIDC client secret")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if c.caFile != "" {
		pem, err := os.ReadFile(c.caFile)
		roots, e := x509.SystemCertPool()
		if err != nil || e != nil || !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid OIDC CA file")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	// Never forward credentials through a redirect from the token endpoint.
	client := &http.Client{
		Transport: transport, Timeout: 6 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &oidcLogin{
		cfg: c, returnURL: origin + "/login?logout=1", client: client, pending: make(map[[32]byte]time.Time),
		oauth: oauth2.Config{
			ClientID: c.clientID, ClientSecret: strings.TrimSpace(string(raw)),
			RedirectURL: origin + oidcCallback, Scopes: strings.Fields(c.scopes),
		},
	}, nil
}

// Discover lazily so an unavailable provider cannot block LDAP or existing sessions.
func (s *oidcLogin) discover(ctx context.Context) (oauth2.Config, *oidc.IDTokenVerifier, error) {
	s.discovery.Lock()
	defer s.discovery.Unlock()
	if time.Now().Before(s.retryAt) {
		return s.oauth, s.verifier, s.discoveryErr
	}
	p, err := s.loadProvider(ctx)
	if err == nil {
		s.oauth.Endpoint = p.Endpoint()
		s.verifier = p.Verifier(&oidc.Config{ClientID: s.cfg.clientID})
	}
	s.discoveryErr = err
	s.retryAt = time.Now().Add(time.Hour)
	if err != nil {
		s.retryAt = time.Now().Add(15 * time.Second)
	}
	return s.oauth, s.verifier, err
}

func (s *oidcLogin) loadProvider(ctx context.Context) (*oidc.Provider, error) {
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, s.client), s.cfg.issuer)
	if err != nil {
		return nil, err
	}
	var metadata struct {
		Keys string `json:"jwks_uri"`
	}
	ep := p.Endpoint()
	if p.Claims(&metadata) != nil || !httpsEndpoint(metadata.Keys) || !httpsEndpoint(ep.TokenURL) || !httpsEndpoint(ep.AuthURL) {
		return nil, errors.New("invalid discovery metadata")
	}
	var logout struct {
		Endpoint string `json:"end_session_endpoint"`
	}
	var target string
	if p.Claims(&logout) == nil && httpsEndpoint(logout.Endpoint) {
		u, _ := url.Parse(logout.Endpoint)
		q := u.Query()
		q.Set("client_id", s.cfg.clientID)
		q.Set("post_logout_redirect_uri", s.returnURL)
		u.RawQuery = q.Encode()
		target = u.String()
	}
	s.logoutTarget.Store(&target)
	return p, nil
}

func (s *oidcLogin) probe(ctx context.Context) error {
	// A cached discovery response cannot establish current connectivity.
	_, err := s.loadProvider(ctx)
	return err
}

// A standby can receive a session created by another replica before its first discovery.
func (s *oidcLogin) logoutURL(ctx context.Context) string {
	if s.cfg.logoutMode == "local" {
		return ""
	}
	if s.logoutTarget.Load() == nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_, _, _ = s.discover(ctx)
	}
	if target := s.logoutTarget.Load(); target != nil {
		return *target
	}
	return ""
}
