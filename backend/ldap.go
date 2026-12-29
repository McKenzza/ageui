package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/go-ldap/ldap/v3"
)

const ldapTimeout = 5 * time.Second

type ldapFailure struct {
	stage string
	err   error
}

func (e *ldapFailure) Error() string { return e.stage + ": " + e.err.Error() }
func (e *ldapFailure) Unwrap() error { return e.err }

func ldapFailureAttrs(err error) []any {
	var failure *ldapFailure
	if !errors.As(err, &failure) {
		return []any{"reason", "unknown"}
	}
	attrs := []any{"stage", failure.stage, "reason", ldapFailureReason(failure)}
	var result *ldap.Error
	if errors.As(failure.err, &result) && result.ResultCode < ldap.ErrorNetwork {
		attrs = append(attrs, slog.Int("ldap_result_code", int(result.ResultCode)))
	}
	return attrs
}

func ldapFailureReason(failure *ldapFailure) string {
	err := failure.err
	var dns *net.DNSError
	var timeout net.Error
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var result *ldap.Error

	// go-ldap formats the StartTLS handshake error as text, losing the
	// original error type. Match only known reasons and log no raw text.
	var startTLSMessage string
	if failure.stage == "starttls" && errors.As(err, &result) && result.ResultCode == ldap.ErrorNetwork &&
		strings.HasPrefix(result.Err.Error(), "TLS handshake failed (") {
		startTLSMessage = result.Err.Error()
	}
	switch {
	case errors.As(err, &timeout) && timeout.Timeout(), strings.Contains(startTLSMessage, "i/o timeout"):
		return "timeout"
	case errors.As(err, &dns):
		return "dns_error"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "network_unreachable"
	case errors.As(err, &authority), strings.Contains(startTLSMessage, "certificate signed by unknown authority"):
		return "certificate_untrusted"
	case errors.As(err, &hostname), strings.Contains(startTLSMessage, "certificate is valid for"), strings.Contains(startTLSMessage, "IP SANs"):
		return "certificate_name_mismatch"
	case errors.As(err, &invalid), strings.Contains(startTLSMessage, "certificate has expired or is not yet valid"):
		return "certificate_invalid"
	case startTLSMessage != "", failure.stage == "ldaps_handshake":
		return "tls_handshake_failed"
	case errors.As(err, &result) && result.ResultCode < ldap.ErrorNetwork:
		return "ldap_result"
	default:
		return "operation_failed"
	}
}

type directory struct {
	emailAttribute string
	endpoint       *url.URL
	userDN         string
	tls            *tls.Config
}

func newDirectory(uri, userDN, caFile string, useTLS bool) (*directory, error) {
	endpoint, err := url.Parse(uri)
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "ldap" && endpoint.Scheme != "ldaps") ||
		endpoint.User != nil || (endpoint.Path != "" && endpoint.Path != "/") || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, fmt.Errorf("AGEUI_LDAP_URI or --ldap-uri must be an ldap:// or ldaps:// server address")
	}
	if strings.Count(userDN, "{username}") != 1 {
		return nil, fmt.Errorf("AGEUI_LDAP_USER_DN or --ldap-user-dn must contain one {username} placeholder")
	}
	if _, err := ldap.ParseDN(strings.Replace(userDN, "{username}", "example", 1)); err != nil {
		return nil, fmt.Errorf("AGEUI_LDAP_USER_DN or --ldap-user-dn is not a valid DN template: %w", err)
	}

	if !useTLS {
		if endpoint.Scheme == "ldaps" {
			return nil, fmt.Errorf("ldaps:// requires --use-tls or AGEUI_USETLS=true")
		}
		return &directory{endpoint: endpoint, userDN: userDN}, nil
	}

	config := &tls.Config{ServerName: endpoint.Hostname(), MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read AGEUI_LDAP_CA_FILE: %w", err)
		}
		config.RootCAs = x509.NewCertPool()
		if !config.RootCAs.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("AGEUI_LDAP_CA_FILE does not contain a valid PEM certificate")
		}
	}
	return &directory{endpoint: endpoint, userDN: userDN, tls: config}, nil
}

func (d *directory) authenticate(username, password string, groups memberships) (bool, string, error) {
	if username == "" || password == "" || strings.ContainsRune(username, 0) || strings.ContainsRune(password, 0) {
		return false, "", nil
	}

	dn := strings.Replace(d.userDN, "{username}", ldap.EscapeDN(username), 1)
	var authenticated bool
	var email string
	err := d.withConnection(context.Background(), func(conn *ldap.Conn) error {
		err := conn.Bind(dn, password)
		if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
			return nil
		}
		if err != nil {
			return &ldapFailure{stage: "bind", err: err}
		}
		authenticated = true
		// Read only the bound user's entry. A missing attribute or search denial
		// must not turn a successful password check into an authentication failure.
		var attrs []string
		if groups != nil {
			attrs = append(attrs, "memberOf")
		}
		if d.emailAttribute != "" {
			attrs = append(attrs, d.emailAttribute)
		}
		if len(attrs) > 0 {
			result, err := conn.Search(ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, 2, false, "(objectClass=*)", attrs, nil))
			if err == nil && len(result.Entries) == 1 {
				if d.emailAttribute != "" {
					email = result.Entries[0].GetEqualFoldAttributeValue(d.emailAttribute)
				}
				if groups != nil {
					if names := result.Entries[0].GetEqualFoldAttributeValues("memberOf"); len(names) > 0 {
						groups["ldap.memberOf"] = names
					}
				}
			}
		}
		return nil
	})
	return authenticated, email, err
}

func (d *directory) probe(ctx context.Context) error {
	return d.withConnection(ctx, func(conn *ldap.Conn) error {
		_, err := conn.Search(ldap.NewSearchRequest("", ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, 4, false, "(objectClass=*)", []string{"supportedLDAPVersion"}, nil))
		// A directory may forbid anonymous Root DSE reads but still accept binds.
		if ldap.IsErrorWithCode(err, ldap.LDAPResultInsufficientAccessRights) || ldap.IsErrorWithCode(err, ldap.LDAPResultInappropriateAuthentication) {
			return nil
		}
		return err
	})
}

func (d *directory) withConnection(ctx context.Context, run func(*ldap.Conn) error) error {
	port := d.endpoint.Port()
	if port == "" {
		port = "389"
		if d.endpoint.Scheme == "ldaps" {
			port = "636"
		}
	}
	wire, err := (&net.Dialer{Timeout: ldapTimeout}).DialContext(ctx, "tcp", net.JoinHostPort(d.endpoint.Hostname(), port))
	if err != nil {
		return &ldapFailure{stage: "tcp_connect", err: err}
	}
	defer wire.Close()
	// Bound both the TLS handshake and the LDAP messages on this connection.
	deadline := time.Now().Add(ldapTimeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err := wire.SetDeadline(deadline); err != nil {
		return &ldapFailure{stage: "set_deadline", err: err}
	}
	var transport net.Conn = wire
	implicitTLS := d.endpoint.Scheme == "ldaps"
	if implicitTLS {
		secured := tls.Client(wire, d.tls)
		if err := secured.HandshakeContext(ctx); err != nil {
			return &ldapFailure{stage: "ldaps_handshake", err: err}
		}
		transport = secured
	}
	conn := ldap.NewConn(transport, implicitTLS)
	conn.Start()
	defer conn.Close()
	conn.SetTimeout(ldapTimeout)

	if d.tls != nil && !implicitTLS {
		if err := conn.StartTLS(d.tls); err != nil {
			return &ldapFailure{stage: "starttls", err: err}
		}
	}
	return run(conn)
}
