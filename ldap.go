package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

const ldapTimeout = 5 * time.Second

type directory struct {
	endpoint *url.URL
	userDN   string
	tls      *tls.Config
}

func newDirectory(uri, userDN, caFile string) (*directory, error) {
	endpoint, err := url.Parse(uri)
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "ldap" && endpoint.Scheme != "ldaps") ||
		endpoint.User != nil || (endpoint.Path != "" && endpoint.Path != "/") || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, fmt.Errorf("LDAP_URI must be an ldap:// or ldaps:// server address")
	}
	if strings.Count(userDN, "{username}") != 1 {
		return nil, fmt.Errorf("LDAP_USER_DN must contain one {username} placeholder")
	}
	if _, err := ldap.ParseDN(strings.Replace(userDN, "{username}", "example", 1)); err != nil {
		return nil, fmt.Errorf("LDAP_USER_DN is not a valid DN template: %w", err)
	}

	config := &tls.Config{ServerName: endpoint.Hostname(), MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read LDAP_CA_FILE: %w", err)
		}
		config.RootCAs = x509.NewCertPool()
		if !config.RootCAs.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("LDAP_CA_FILE does not contain a valid PEM certificate")
		}
	}
	return &directory{endpoint: endpoint, userDN: userDN, tls: config}, nil
}

func (d *directory) authenticate(username, password string) (bool, error) {
	if username == "" || password == "" || strings.ContainsRune(username, 0) || strings.ContainsRune(password, 0) {
		return false, nil
	}

	port := d.endpoint.Port()
	if port == "" {
		port = "389"
		if d.endpoint.Scheme == "ldaps" {
			port = "636"
		}
	}
	wire, err := net.DialTimeout("tcp", net.JoinHostPort(d.endpoint.Hostname(), port), ldapTimeout)
	if err != nil {
		return false, err
	}
	defer wire.Close()
	// Bound both the TLS handshake and the LDAP messages on this connection.
	if err := wire.SetDeadline(time.Now().Add(ldapTimeout)); err != nil {
		return false, err
	}
	var transport net.Conn = wire
	implicitTLS := d.endpoint.Scheme == "ldaps"
	if implicitTLS {
		secured := tls.Client(wire, d.tls)
		if err := secured.Handshake(); err != nil {
			return false, err
		}
		transport = secured
	}
	conn := ldap.NewConn(transport, implicitTLS)
	conn.Start()
	defer conn.Close()
	conn.SetTimeout(ldapTimeout)

	if !implicitTLS {
		if err := conn.StartTLS(d.tls); err != nil {
			return false, err
		}
	}
	dn := strings.Replace(d.userDN, "{username}", ldap.EscapeDN(username), 1)
	err = conn.Bind(dn, password)
	if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
		return false, nil
	}
	return err == nil, err
}
