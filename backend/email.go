package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"time"
)

type emailConfig struct {
	enabled                                                bool
	host, security, user, passwordFile, from, name, caFile string
	port                                                   int
	timeout                                                time.Duration
	source, attribute, claim, template                     string
}

func (c *emailConfig) register(f *flag.FlagSet) {
	f.BoolVar(&c.enabled, "smtp-enabled", false, "Enable SMTP test messages and job notifications")
	f.StringVar(&c.host, "smtp-host", os.Getenv("AGEUI_SMTP_HOST"), "SMTP hostname")
	f.IntVar(&c.port, "smtp-port", 587, "SMTP port")
	f.StringVar(&c.security, "smtp-security", cmp.Or(os.Getenv("AGEUI_SMTP_SECURITY"), "starttls"), "SMTP security: starttls, tls or none")
	f.StringVar(&c.user, "smtp-username", os.Getenv("AGEUI_SMTP_USERNAME"), "SMTP AUTH PLAIN username")
	f.StringVar(&c.passwordFile, "smtp-password-file", os.Getenv("AGEUI_SMTP_PASSWORD_FILE"), "File containing the SMTP password")
	f.StringVar(&c.from, "smtp-from", os.Getenv("AGEUI_SMTP_FROM"), "Sender email address")
	f.StringVar(&c.name, "smtp-from-name", cmp.Or(os.Getenv("AGEUI_SMTP_FROM_NAME"), "AgeUI"), "Sender display name")
	f.StringVar(&c.caFile, "smtp-ca-file", os.Getenv("AGEUI_SMTP_CA_FILE"), "Additional PEM CA for SMTP")
	f.DurationVar(&c.timeout, "smtp-timeout", 15*time.Second, "SMTP delivery timeout (up to 15s)")
	f.StringVar(&c.source, "email-source", cmp.Or(os.Getenv("AGEUI_EMAIL_SOURCE"), "auto"), "Email address source: auto, ldap, oidc or template")
	f.StringVar(&c.attribute, "ldap-email-attribute", cmp.Or(os.Getenv("AGEUI_LDAP_EMAIL_ATTRIBUTE"), "mail"), "LDAP email attribute")
	f.StringVar(&c.claim, "oidc-email-claim", cmp.Or(os.Getenv("AGEUI_OIDC_EMAIL_CLAIM"), "email"), "Verified email claim in ID token")
	f.StringVar(&c.template, "email-template", os.Getenv("AGEUI_EMAIL_TEMPLATE"), "Email template containing {username}")
}

func (c *emailConfig) resolve(explicit map[string]bool) error {
	for _, opt := range []struct {
		name   string
		target any
	}{
		{"smtp-enabled", &c.enabled}, {"smtp-port", &c.port}, {"smtp-timeout", &c.timeout},
	} {
		env := "AGEUI_" + strings.ToUpper(strings.ReplaceAll(opt.name, "-", "_"))
		if v := os.Getenv(env); v != "" && !explicit[opt.name] {
			var err error
			switch p := opt.target.(type) {
			case *bool:
				*p, err = strconv.ParseBool(v)
			case *int:
				*p, err = strconv.Atoi(v)
			case *time.Duration:
				*p, err = time.ParseDuration(v)
			}
			if err != nil {
				return fmt.Errorf("invalid %s", env)
			}
		}
	}
	if !complexNamePattern.MatchString(c.attribute) || strings.TrimSpace(c.claim) == "" {
		return errors.New("invalid LDAP email attribute or OIDC email claim")
	}
	if !c.enabled {
		return nil
	}
	if c.host == "" || strings.ContainsAny(c.host, " \t\r\n/") || c.port < 1 || c.port > 65535 || c.timeout <= 0 || c.timeout > 15*time.Second {
		return errors.New("invalid SMTP host, port or timeout (maximum 15s)")
	}
	if !mailbox(c.from) || strings.ContainsAny(c.name, "\r\n") {
		return errors.New("invalid SMTP sender")
	}
	if (c.user == "") != (c.passwordFile == "") {
		return errors.New("configure both SMTP username and password file")
	}
	switch c.security {
	case "tls", "starttls":
	case "none":
		if c.user != "" || c.caFile != "" {
			return errors.New("plaintext SMTP requires an unauthenticated relay without a CA file")
		}
	default:
		return errors.New("invalid SMTP security mode")
	}
	switch c.source {
	case "auto", "ldap", "oidc":
	case "template":
		if c.template == "" {
			return errors.New("email template is required")
		}
	default:
		return errors.New("invalid email source")
	}
	if c.template != "" && (strings.Count(c.template, "{username}") != 1 || !strings.HasPrefix(c.template, "{username}@") || !mailbox(strings.Replace(c.template, "{username}", "test", 1))) {
		return errors.New("expected email template {username}@domain")
	}
	return nil
}

func mailbox(value string) bool {
	if value == "" || len(value) > 254 || strings.ContainsAny(value, "\r\n<> ,;\t") {
		return false
	}
	for _, r := range value {
		if r < 33 || r > 126 {
			return false
		}
	}
	addr, err := mail.ParseAddress(value)
	return err == nil && addr.Address == value && addr.Name == ""
}

type mailer struct {
	cfg      emailConfig
	password string
	tls      *tls.Config
	attempts requestCounter[string]
	slots    chan struct{}
}

func newMailer(c emailConfig) (*mailer, error) {
	if !c.enabled {
		return nil, nil
	}
	m := &mailer{cfg: c, slots: make(chan struct{}, 4), tls: &tls.Config{ServerName: c.host, MinVersion: tls.VersionTLS12}}
	if c.passwordFile != "" {
		raw, err := os.ReadFile(c.passwordFile)
		if err != nil {
			return nil, errors.New("cannot read SMTP password file")
		}
		m.password = strings.TrimRight(string(raw), "\r\n")
		if m.password == "" || strings.ContainsAny(m.password, "\r\n\x00") {
			return nil, errors.New("invalid SMTP password file")
		}
	}
	if c.caFile != "" {
		raw, err := os.ReadFile(c.caFile)
		roots, e := x509.SystemCertPool()
		if err != nil || e != nil || !roots.AppendCertsFromPEM(raw) {
			return nil, errors.New("invalid SMTP CA file")
		}
		m.tls.RootCAs = roots
	}
	return m, nil
}

func writeMailBody(out io.Writer, plain, rich string) error {
	encode := func(w io.Writer, body string) error {
		enc := quotedprintable.NewWriter(w)
		if _, err := io.WriteString(enc, body+"\r\n"); err != nil {
			return err
		}
		return enc.Close()
	}
	if rich == "" {
		if _, err := io.WriteString(out, "Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n"); err != nil {
			return err
		}
		return encode(out, plain)
	}
	parts := multipart.NewWriter(out)
	if _, err := fmt.Fprintf(out, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", parts.Boundary()); err != nil {
		return err
	}
	for _, part := range []struct{ kind, body string }{{"text/plain", plain}, {"text/html", rich}} {
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", part.kind+"; charset=UTF-8")
		h.Set("Content-Transfer-Encoding", "quoted-printable")
		w, err := parts.CreatePart(h)
		if err != nil {
			return err
		}
		if err = encode(w, part.body); err != nil {
			return err
		}
	}
	return parts.Close()
}

func (m *mailer) withSMTP(ctx context.Context, use func(*smtp.Client) error) error {
	c := m.cfg
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(c.host, strconv.Itoa(c.port)))
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	var wire net.Conn = conn
	if c.security == "tls" {
		secure := tls.Client(conn, m.tls)
		if err := secure.HandshakeContext(ctx); err != nil {
			return &smtpFailure{"tls_error", err}
		}
		wire = secure
	}
	client, err := smtp.NewClient(wire, c.host)
	if err != nil {
		return err
	}
	defer client.Close()
	if c.security == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return &smtpFailure{"tls_error", errors.New("SMTP STARTTLS unavailable")}
		}
		if err = client.StartTLS(m.tls); err != nil {
			return &smtpFailure{"tls_error", err}
		}
	}
	if c.user != "" {
		if err = client.Auth(smtp.PlainAuth("", c.user, m.password, c.host)); err != nil {
			return &smtpFailure{"auth_failed", err}
		}
	}
	if err = use(client); err != nil {
		return err
	}
	_ = client.Quit()
	return nil
}

func (m *mailer) send(ctx context.Context, to, subject, body, rich, id string) error {
	if !mailbox(to) || strings.ContainsAny(subject, "\r\n") || strings.ContainsAny(id, "\r\n<>@ ") {
		return errors.New("invalid recipient")
	}
	c := m.cfg
	return m.withSMTP(ctx, func(client *smtp.Client) error {
		if err := client.Mail(c.from); err != nil {
			return err
		}
		if err := client.Rcpt(to); err != nil {
			return &smtpFailure{"recipient_rejected", err}
		}
		out, err := client.Data()
		if err != nil {
			return err
		}
		from := (&mail.Address{Name: c.name, Address: c.from}).String()
		_, err = fmt.Fprintf(out, "From: %s\r\nTo: %s\r\nDate: %s\r\nSubject: %s\r\nMessage-ID: <%s@%s>\r\nMIME-Version: 1.0\r\n", from, to, time.Now().Format(time.RFC1123Z), mime.BEncoding.Encode("UTF-8", subject), id, c.from[strings.LastIndexByte(c.from, '@')+1:])
		if err != nil {
			return err
		}
		if err = writeMailBody(out, body, rich); err != nil {
			return err
		}
		if err = out.Close(); err != nil {
			return err
		}
		return nil
	})
}

type emailAddress struct {
	Address string `json:"address,omitempty"`
	Source  string `json:"source,omitempty"`
}

func (m *mailer) recipient(user, method, address string) emailAddress {
	if m == nil {
		return emailAddress{}
	}
	c := m.cfg
	if (c.source == "auto" || c.source == method) && mailbox(address) {
		return emailAddress{address, method}
	}
	if (c.source == "auto" || c.source == "template") && c.template != "" && oidcUsername.MatchString(user) {
		value := strings.Replace(c.template, "{username}", user, 1)
		if mailbox(value) {
			return emailAddress{value, "template"}
		}
	}
	return emailAddress{}
}

func (a *application) sessionEmail(ctx context.Context, token string) (emailAddress, string, error) {
	if a.ha == nil {
		if e, ok := a.sessions.load(token); ok {
			return e.email, e.profileEmail, nil
		}
		return emailAddress{}, "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	digest := sha256.Sum256([]byte(token))
	var e emailAddress
	var profileEmail string
	err := a.ha.db.QueryRowContext(ctx, `SELECT COALESCE(email_address,''),COALESCE(email_source,''),COALESCE(profile_email,'') FROM ageui_ha_session WHERE cluster=$1 AND digest=$2 AND expires>now()`, a.ha.cluster, digest[:]).Scan(&e.Address, &e.Source, &profileEmail)
	return e, profileEmail, err
}

func (a *application) testEmail(w http.ResponseWriter, r *http.Request, owner, token string) {
	m := a.mailer
	if m == nil {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	if r.URL.RawQuery != "" || r.ParseForm() != nil || len(r.PostForm) != 1 || len(r.PostForm["user"]) != 1 || r.PostForm.Get("user") != owner {
		writeError(w, 400, "invalid_profile", "Некорректный профиль.")
		return
	}
	e, _, err := a.sessionEmail(r.Context(), token)
	if err != nil {
		haUnavailable(w)
		return
	}
	if !mailbox(e.Address) {
		writeError(w, 409, "email_missing", "Адрес не найден.")
		return
	}
	if a.limits.rateLimited(w, r, "email_test", m.attempts.take(owner, 1, time.Now())) || a.limits != nil && a.limits.sharedLimited(w, r, "email_test", owner, 1) {
		return
	}
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	default:
		writeError(w, 503, "smtp_busy", "Сервис занят.")
		return
	}
	view := testMailView(r.Header.Get("Accept-Language"), a.clusterID, owner)
	start := time.Now()
	err = m.send(r.Context(), e.Address, "AgeUI — "+view.Cards[0].Title, view.plain(), view.html(), rand.Text())
	a.observeDelivery(start, "test", err)
	if err != nil {
		a.limits.securityLog(r).WarnContext(r.Context(), "smtp_test", "result", "failed", "reason", smtpReason(err))
		writeError(w, 502, "smtp_failed", "Не удалось отправить письмо.")
		return
	}
	a.limits.securityLog(r).InfoContext(r.Context(), "smtp_test", "result", "accepted")
	w.WriteHeader(http.StatusNoContent)
}
