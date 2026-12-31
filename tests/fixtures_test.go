//go:build integration

package tests

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
)

func loopback(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func serviceAddress(t *testing.T) string {
	t.Helper()
	listener := loopback(t)
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

// Issue a short-lived loopback certificate from a private test CA.
func testTLS(t *testing.T) (string, tls.Certificate, *x509.CertPool) {
	t.Helper()
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "AgeUI test CA"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageCertSign}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(caPEM)
	writeFixture(t, dir, "ca.pem", string(caPEM), 0600)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafPub, leafKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, ca, leafPub, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, dir, "cert.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})), 0600)
	writeFixture(t, dir, "key.pem", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})), 0600)
	for index, name := range []string{"backend.test", "other.test"} {
		client := &x509.Certificate{SerialNumber: big.NewInt(int64(index + 3)), DNSNames: []string{name}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.CreateCertificate(rand.Reader, client, ca, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := x509.MarshalPKCS8PrivateKey(priv)
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, dir, name+".pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), 0600)
		writeFixture(t, dir, name+".key", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})), 0600)
	}
	return dir, tls.Certificate{Certificate: [][]byte{cert}, PrivateKey: leafKey}, roots
}

func startLDAP(t *testing.T) string {
	return startDirectory(t, "ldap", nil)
}

func startDirectory(t *testing.T, mode string, config *tls.Config) string {
	t.Helper()
	listener := loopback(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			handleBind(conn, mode, config, "alice")
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); <-done })
	scheme := "ldap"
	if mode == "ldaps" {
		scheme = "ldaps"
	}
	return scheme + "://" + listener.Addr().String()
}

func handleBind(conn net.Conn, mode string, config *tls.Config, user string) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if mode == "starttls" {
		packet, err := ber.ReadPacket(conn)
		if err != nil || len(packet.Children) != 2 {
			return
		}
		request := packet.Children[1]
		if request.Tag != ldap.ApplicationExtendedRequest || len(request.Children) != 1 || request.Children[0].Data.String() != "1.3.6.1.4.1.1466.20037" {
			return
		}
		ldapReply(conn, packet, ldap.ApplicationExtendedResponse, ldap.LDAPResultSuccess)
	}
	if config != nil {
		secure := tls.Server(conn, config)
		if err := secure.Handshake(); err != nil {
			return
		}
		defer secure.Close()
		conn = secure
	}
	packet, err := ber.ReadPacket(conn)
	if err != nil || len(packet.Children) != 2 {
		return
	}
	bind := packet.Children[1]
	if bind.Tag == ldap.ApplicationSearchRequest {
		ldapReply(conn, packet, ldap.ApplicationSearchResultDone, ldap.LDAPResultSuccess)
		return
	}
	if bind.Tag != ldap.ApplicationBindRequest || len(bind.Children) != 3 {
		return
	}
	result := ldap.LDAPResultInvalidCredentials
	if bind.Children[1].Data.String() == "uid="+user+",ou=people,dc=example,dc=org" &&
		bind.Children[2].Data.String() == "fixture-password" {
		result = ldap.LDAPResultSuccess
	}
	ldapReply(conn, packet, ldap.ApplicationBindResponse, result)
	if result != ldap.LDAPResultSuccess {
		return
	}
	packet, err = ber.ReadPacket(conn)
	if err != nil || len(packet.Children) < 2 {
		return
	}
	search := packet.Children[1]
	if search.Tag != ldap.ApplicationSearchRequest || len(search.Children) != 8 || search.Children[0].Data.String() != bind.Children[1].Data.String() {
		return
	}
	response := ber.NewSequence("message")
	response.AppendChild(packet.Children[0])
	entry := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationSearchResultEntry, nil, "entry")
	entry.AppendChild(search.Children[0])
	attrs := ber.NewSequence("attributes")
	for _, requested := range search.Children[7].Children {
		name := requested.Data.String()
		value := map[string]string{"mail": "alice@example.org", "memberOf": "cn=support,ou=groups,dc=example,dc=org"}[name]
		if value == "" {
			return
		}
		attr := ber.NewSequence(name)
		attr.AppendChild(requested)
		values := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "values")
		values.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, value, name))
		attr.AppendChild(values)
		attrs.AppendChild(attr)
	}
	entry.AppendChild(attrs)
	response.AppendChild(entry)
	_, _ = conn.Write(response.Bytes())
	ldapReply(conn, packet, ldap.ApplicationSearchResultDone, ldap.LDAPResultSuccess)
}
func ldapReply(conn net.Conn, packet *ber.Packet, tag ber.Tag, result int) {
	response := ber.NewSequence("LDAP message")
	response.AppendChild(packet.Children[0])
	reply := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "Response")
	reply.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, int64(result), "Result"))
	reply.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", "Matched DN"))
	reply.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", "Diagnostic"))
	response.AppendChild(reply)
	_, _ = conn.Write(response.Bytes())
}

func gridEngineFixture(t *testing.T, ended int64) string {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("testdata/grid-engine")); err != nil {
		t.Fatal(err)
	}
	var records strings.Builder
	for id := 100; id <= 111; id++ {
		fmt.Fprintf(&records, "compute.q:node1:eda:alice:job-%d:%d:acct:0:1796510000000:1796510012:%d:0:0:333\n", id, id, ended*1000+678)
	}
	fmt.Fprintf(&records, "compute.q:node1:eda:bob:private:900:acct:0:1796510000:1796510012:%d:0:0:333\n", ended)
	writeFixture(t, root, "default/common/accounting", records.String(), 0o600)
	return root
}

func updateSnapshot(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, "snapshot.xml")
	initial, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(initial), "<JB_name>initial</JB_name>", "<JB_name>updated</JB_name>", 1)
	if err := os.WriteFile(path, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeFixture(t *testing.T, root, name, contents string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
}
