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
	writeFixture(t, root, "util/arch", "#!/bin/sh\nprintf '%s\\n' lx-amd64\n", 0o700)
	writeFixture(t, root, "bin/lx-amd64/qstat", `#!/bin/sh
set -eu
case "$*" in
  '-xml -u *') cat "$SGE_ROOT/snapshot.xml" ;;
  '-g c') printf '%s\n' 'CLUSTER QUEUE CQLOAD USED RES AVAIL TOTAL aoACDS cdsuE' 'compute.q 0.41 12 2 10 24 0 0' ;;
  '-j 42') cat "$SGE_ROOT/details.txt" ;;
  *) exit 1 ;;
esac
`, 0o700)
	writeFixture(t, root, "snapshot.xml", snapshot("initial"), 0o600)
	writeFixture(t, root, "details.txt", "job_number: 42\nowner: alice\nscript_file: /fixture/job.sh\nenv_list: PRIVATE=hidden\nusage 1: cpu=00:01:00\n", 0o600)
	writeFixture(t, root, "default/spool/qmaster/cqueues/compute.q", "qname compute.q\n", 0o600)
	writeFixture(t, root, "default/spool/qmaster/exec_hosts/node1.example.com", "hostname node1.example.com\n", 0o600)
	writeFixture(t, root, "default/spool/qmaster/exec_hosts/global", "hostname global\n", 0o600)
	var records strings.Builder
	for id := 100; id <= 111; id++ {
		fmt.Fprintf(&records, "compute.q:node1:eda:alice:job-%d:%d:acct:0:1796510000000:1796510012:%d:0:0:333\n", id, id, ended*1000+678)
	}
	fmt.Fprintf(&records, "compute.q:node1:eda:bob:private:900:acct:0:1796510000:1796510012:%d:0:0:333\n", ended)
	writeFixture(t, root, "default/common/accounting", records.String(), 0o600)
	return root
}

func snapshot(name string) string {
	return fmt.Sprintf(`<job_info><queue_info>
<job_list state="running"><JB_job_number>42</JB_job_number><JB_name>%s</JB_name><JB_owner>alice</JB_owner><state>r</state><queue_name>compute.q@node1</queue_name><slots>4</slots></job_list>
<job_list state="running"><JB_job_number>43</JB_job_number><JB_name>private</JB_name><JB_owner>bob</JB_owner><state>r</state><queue_name>compute.q@node2</queue_name><slots>2</slots></job_list>
</queue_info></job_info>`, name)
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
