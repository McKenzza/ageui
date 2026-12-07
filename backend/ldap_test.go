package main

import (
	"errors"
	"log/slog"
	"net"
	"reflect"
	"syscall"
	"testing"

	"github.com/go-ldap/ldap/v3"
)

func TestLDAPFailureAttributes(t *testing.T) {
	for _, tc := range []struct {
		name, stage, reason string
		err                 error
		code                uint16
	}{
		{"refused", "dial", "connection_refused", &net.OpError{Err: syscall.ECONNREFUSED}, 0},
		{"timeout", "dial", "timeout", &net.DNSError{IsTimeout: true}, 0},
		{"dns", "dial", "dns_error", &net.DNSError{}, 0},
		{"untrusted StartTLS", "starttls", "certificate_untrusted", ldap.NewError(ldap.ErrorNetwork, errors.New("TLS handshake failed (certificate signed by unknown authority)")), 0},
		{"generic StartTLS handshake", "starttls", "tls_handshake_failed", ldap.NewError(ldap.ErrorNetwork, errors.New("TLS handshake failed (details withheld)")), 0},
		{"bind result", "bind", "ldap_result", ldap.NewError(ldap.LDAPResultBusy, errors.New("directory busy")), ldap.LDAPResultBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := &ldapFailure{stage: tc.stage, err: tc.err}
			attrs := ldapFailureAttrs(failure)
			if !reflect.DeepEqual(attrs[:4], []any{"stage", tc.stage, "reason", tc.reason}) {
				t.Fatalf("unexpected attributes: %v", attrs)
			}
			if tc.code == 0 && len(attrs) != 4 {
				t.Fatalf("unexpected LDAP result: %v", attrs)
			}
			if tc.code != 0 && (len(attrs) != 5 || !reflect.DeepEqual(attrs[4], slog.Int("ldap_result_code", int(tc.code)))) {
				t.Fatalf("missing LDAP result: %v", attrs)
			}
		})
	}
}

func TestDirectoryTLSConfiguration(t *testing.T) {
	const dn = "uid={username},ou=People,dc=example,dc=org"
	for _, tc := range []struct {
		name, uri, template, ca string
		tls, wantErr            bool
	}{
		{"plain LDAP", "ldap://ldap.example.org", dn, "", false, false},
		{"StartTLS", "ldap://ldap.example.org", dn, "", true, false},
		{"LDAPS", "ldaps://ldap.example.org", dn, "", true, false},
		{"LDAPS without TLS", "ldaps://ldap.example.org", dn, "", false, true},
		{"credentials in URI", "ldap://user:password@ldap.example.org", dn, "", true, true},
		{"missing placeholder", "ldap://ldap.example.org", "uid=alice", "", true, true},
		{"invalid DN", "ldap://ldap.example.org", "uid{username}", "", true, true},
		{"missing CA file", "ldap://ldap.example.org", dn, t.TempDir() + "/missing.pem", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := newDirectory(tc.uri, tc.template, tc.ca, tc.tls)
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected configuration result: %v", err)
			}
			if !tc.wantErr && ((dir.tls != nil) != tc.tls || (tc.tls && dir.tls.ServerName != "ldap.example.org")) {
				t.Fatalf("unexpected TLS configuration: %+v", dir.tls)
			}
		})
	}
}
