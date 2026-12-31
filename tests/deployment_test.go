//go:build integration

package tests

import (
	"net"
	"os"
	"testing"
)

// Started only in the isolated deployment network. The Unix job owner in
// the Grid Engine image is tester, unlike the in-process integration fixtures.
func TestDeploymentDirectory(t *testing.T) {
	if os.Getenv("AGEUI_DEPLOYMENT_TEST") != "1" {
		t.Skip("deployment fixture only")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Fatal("the test directory requires an isolated Docker container")
	}
	listener, err := net.Listen("tcp", ":1389")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for {
		c, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		go handleBind(c, "ldap", nil, "tester")
	}
}
