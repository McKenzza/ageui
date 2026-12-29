package main

import (
	"crypto/tls"
	"encoding/pem"
	"errors"
	"flag"
	"net"
	"net/http/httptest"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"time"
)

func TestEmailConfig(t *testing.T) {
	t.Setenv("AGEUI_SMTP_ENABLED", "true")
	t.Setenv("AGEUI_SMTP_FROM", "ageui@example.org")
	t.Setenv("AGEUI_SMTP_HOST", "smtp.example.org")
	t.Setenv("AGEUI_SMTP_PORT", "25")
	var c emailConfig
	f := flag.NewFlagSet("", flag.ContinueOnError)
	c.register(f)
	if err := f.Parse([]string{"-smtp-port=587", "-email-template={username}@example.org"}); err != nil {
		t.Fatal(err)
	}
	if err := c.resolve(map[string]bool{"smtp-port": true}); err != nil || c.port != 587 || !c.enabled || c.security != "starttls" {
		t.Fatal(c, err)
	}
	for _, change := range []func(*emailConfig){
		func(c *emailConfig) { c.name = "X\r\nBcc: other" },
		func(c *emailConfig) { c.from = "bad" },
		func(c *emailConfig) { c.template = "admin@example.org" },
		func(c *emailConfig) { c.security = "none"; c.user = "alice"; c.passwordFile = "secret" },
		func(c *emailConfig) { c.source = "other" },
	} {
		bad := c
		change(&bad)
		if bad.resolve(nil) == nil {
			t.Error("accepted invalid config", bad)
		}
	}
	m := &mailer{cfg: c}
	if m.recipient("alice", "ldap", "other@example.org").Source != "ldap" || m.recipient("alice", "oidc", "").Address != "alice@example.org" || m.recipient("alice@evil.org", "ldap", "").Address != "" {
		t.Fatal("automatic address resolution")
	}
	m.cfg.source = "ldap"
	if m.recipient("alice", "oidc", "alice@example.org").Address != "" {
		t.Fatal("source mismatch")
	}
}

func TestSMTP(t *testing.T) {
	for _, mode := range []string{"tls", "starttls", "none", "downgrade", "untrusted", "notification", "watch", "service", "probe"} {
		t.Run(mode, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if errors.Is(err, os.ErrPermission) {
				t.Skip(err)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			srv := httptest.NewTLSServer(nil)
			cert := srv.TLS.Certificates[0]
			srv.Close()
			cfg := emailConfig{enabled: true, source: "auto", security: mode, host: "127.0.0.1", port: ln.Addr().(*net.TCPAddr).Port, from: "ageui@example.org", timeout: 4 * time.Second}
			queued := mode == "notification" || mode == "watch" || mode == "service"
			if mode == "probe" || queued || mode == "downgrade" || mode == "untrusted" {
				cfg.security = "starttls"
			}
			if mode != "none" {
				cfg.user = "test"
				cfg.passwordFile = t.TempDir() + "/password"
				if err := os.WriteFile(cfg.passwordFile, []byte("pass\n"), 0600); err != nil {
					t.Fatal(err)
				}
				if mode != "untrusted" {
					cfg.caFile = t.TempDir() + "/ca.pem"
					if err := os.WriteFile(cfg.caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			m, err := newMailer(cfg)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				if queued {
					first, err := ln.Accept()
					if err != nil {
						return
					}
					textproto.NewConn(first).PrintfLine("421 temporary outage")
					first.Close()
				}
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				server := &tls.Config{Certificates: []tls.Certificate{cert}}
				if mode == "tls" {
					conn = tls.Server(conn, server)
				}
				p := textproto.NewConn(conn)
				p.PrintfLine("220 localhost")
				expect := func(want string) {
					line, err := p.ReadLine()
					if err != nil || !strings.HasPrefix(line, want) {
						t.Errorf("want %q got %q (%v)", want, line, err)
					}
				}
				expect("EHLO ")
				if mode == "downgrade" {
					p.PrintfLine("250 localhost")
					if line, err := p.ReadLine(); err == nil {
						t.Error("unexpected plaintext", line)
					}
					return
				}
				if cfg.security == "starttls" {
					p.PrintfLine("250-localhost\r\n250 STARTTLS")
					expect("STARTTLS")
					p.PrintfLine("220 ready")
					secure := tls.Server(conn, server)
					if mode == "untrusted" {
						if secure.Handshake() == nil {
							t.Error("untrusted CA accepted")
						}
						return
					}
					p = textproto.NewConn(secure)
					expect("EHLO ")
				}
				p.PrintfLine("250-localhost\r\n250 AUTH PLAIN")
				if mode != "none" {
					expect("AUTH PLAIN AHRlc3QAcGFzcw==")
					p.PrintfLine("235 OK")
				}
				if mode == "probe" {
					expect("NOOP")
					p.PrintfLine("250 OK")
					expect("QUIT")
					p.PrintfLine("221 bye")
					return
				}
				expect("MAIL FROM:<ageui@example.org>")
				p.PrintfLine("250 OK")
				expect("RCPT TO:<alice@example.org>")
				p.PrintfLine("250 OK")
				expect("DATA")
				p.PrintfLine("354 send")
				body, err := p.ReadDotBytes()
				if err != nil || !strings.Contains(string(body), "To: alice@example.org\n") || !strings.Contains(string(body), "multipart/alternative") || !strings.Contains(string(body), "text/html") {
					t.Error("message", err)
				}
				if mode == "service" && !strings.Contains(string(body), "AgeUI HTTPS: Warning") {
					t.Error("wrong service content")
				}
				if mode == "watch" && !strings.Contains(string(body), "Job #7: completed successfully") {
					t.Error("wrong watch content")
				}
				if mode == "notification" && (!strings.Contains(string(body), "Job #7: started") || strings.Contains(string(body), "Job #9")) {
					t.Error("wrong notification content")
				}
				p.PrintfLine("250 OK")
				expect("QUIT")
				p.PrintfLine("221 bye")
			}()
			a := &application{origin: localOrigin, mailer: m, sessionTTL: time.Hour}
			metrics := a.initMonitoring(backendConfig{metrics: metricsConfig{clusterID: "test"}})
			if mode == "probe" {
				a.checkSMTP(t.Context())
				<-done
				if s := a.providers.snapshot(); s.SMTPExpiry <= time.Now().Unix() || s.SMTP.CheckedAt.IsZero() {
					t.Fatal("missing certificate or check timestamp", s)
				}
				requireMetrics(t, metrics, `ageui_smtp_up{cluster="test"} 1`, `ageui_email_sent_total{cluster="test"} 0`)
				return
			}
			if queued {
				s, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: t.TempDir() + "/test.db", clusterID: "test"})
				if err != nil {
					t.Fatal(err)
				}
				defer s.db.Close()
				if err = s.initNotifications(t.Context()); err != nil {
					t.Fatal(err)
				}
				a.shares = s
				a.jobs = &jobCache{updatedAt: time.Now()}
				if mode == "service" {
					roles := &gridRoles{managers: map[string]bool{"alice": true}, operators: map[string]bool{}}
					a.roles.Store(roles)
					if _, err := s.inboxPreferences(t.Context(), "alice"); err != nil {
						t.Fatal(err)
					}
					if _, err := s.db.Exec(`INSERT INTO ageui_notification_preferences VALUES ('test','alice','alice@example.org','ldap','{"serviceCertificates":true}',1)`); err != nil {
						t.Fatal(err)
					}
					now := time.Now()
					if err := a.publishSystem(t.Context(), systemSample{now: now, tlsExpiry: now.Add(time.Hour)}, roles); err != nil {
						t.Fatal(err)
					}
				} else if mode == "watch" {
					a.accountingFile = t.TempDir() + "/accounting"
					if err = s.saveJobWatch(t.Context(), jobShareKey{"alice", 7, 100}, watchChannels{Email: true}, "alice@example.org", "en", 0); err != nil {
						t.Fatal(err)
					}
					if err = os.WriteFile(a.accountingFile, []byte("q:n:g:alice:task:7:a:0:100:101:120:0:0:19\n"), 0600); err != nil {
						t.Fatal(err)
					}
					a.pollNotifications(t.Context(), &notificationWatcher{})
				} else {
					if _, err = s.db.Exec(`INSERT INTO ageui_notification_preferences VALUES ('test','alice','alice@example.org','ldap','{"started":true}',1)`); err != nil {
						t.Fatal(err)
					}

					var watcher notificationWatcher
					a.pollNotifications(t.Context(), &watcher)
					a.jobs.byOwner = map[string][]job{"alice": {{ID: 7, Status: "running"}}, "bob": {{ID: 9, Status: "running"}}}
					a.pollNotifications(t.Context(), &watcher)
				}
				now := time.Now().Add(time.Minute)
				if sent, err := a.deliverNotification(t.Context(), now); err != nil || !sent {
					t.Fatal("attempt", sent, err)
				}
				if sent, err := a.deliverNotification(t.Context(), now.Add(59*time.Second)); err != nil || sent {
					t.Fatal("early retry", sent, err)
				}
				if sent, err := a.deliverNotification(t.Context(), now.Add(time.Minute)); err != nil || !sent {
					t.Fatal("delivery", sent, err)
				}
				select {
				case <-done:
					requireMetrics(t, metrics, `ageui_email_sent_total{cluster="test"} 1`, `ageui_email_failed_total{cluster="test"} 0`, `ageui_email_retries_total{cluster="test"} 1`, `ageui_email_delivery_duration_seconds_count{cluster="test"} 2`, `ageui_email_errors_total{cluster="test",operation="delivery",reason="temporary_failure"} 1`)
					if sent, err := a.deliverNotification(t.Context(), now.Add(24*time.Hour)); err != nil || sent {
						t.Fatal("delivered item remained queued", sent, err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("missing SMTP notification")
				}
				return
			}
			call := func(address, origin, form string, want int) {
				t.Helper()
				r := httptest.NewRequest("POST", "/api/profile/email/test", strings.NewReader(form))
				r.Header.Set("Origin", origin)
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				if address != "anonymous" {
					w := httptest.NewRecorder()
					if a.issueSession(w, r, "", "alice", address, oidcBinding{}, nil, false, nil) != "success" {
						t.Fatal("session")
					}
					r.AddCookie(w.Result().Cookies()[0])
				}
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("status %d want %d %s", w.Code, want, w.Body.String())
				}
			}
			const addr = "alice@example.org"
			call("anonymous", localOrigin, "user=alice", 401)
			call(addr, "https://other.example.org", "user=alice", 403)
			call(addr, localOrigin, "user=alice&to=bob", 400)
			call("", localOrigin, "user=alice", 409)
			want := 204
			if mode == "downgrade" || mode == "untrusted" {
				want = 502
			}
			call(addr, localOrigin, "user=alice", want)
			call(addr, localOrigin, "user=alice", 429)
			<-done
		})
	}
}
