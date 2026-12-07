//go:build integration

package tests

import (
	"fmt"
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

// The test LDAP server implements only the simple bind used by the application.
func startLDAP(t *testing.T) string {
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
			handleBind(conn)
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return "ldap://" + listener.Addr().String()
}

func handleBind(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	packet, err := ber.ReadPacket(conn)
	if err != nil || len(packet.Children) != 2 {
		return
	}
	bind := packet.Children[1]
	if bind.Tag != ldap.ApplicationBindRequest || len(bind.Children) != 3 {
		return
	}
	result := ldap.LDAPResultInvalidCredentials
	if bind.Children[1].Data.String() == "uid=alice,ou=people,dc=example,dc=org" &&
		bind.Children[2].Data.String() == "fixture-password" {
		result = ldap.LDAPResultSuccess
	}
	response := ber.NewSequence("LDAP message")
	response.AppendChild(packet.Children[0])
	reply := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationBindResponse, nil, "Bind response")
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
