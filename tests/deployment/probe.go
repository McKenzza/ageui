// A small connectivity and filesystem check for the scratch backend image.
package main

import (
	"fmt"
	"net"
	"os"
	"time"
)

func main() {
	for _, p := range []string{"/var/lib/gridengine", "/var/spool/gridengine", "/usr/bin/qstat", "/usr/bin/qconf", "/usr/bin/qsub", "/usr/bin/qhost"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			panic("unexpected Grid Engine path: " + p)
		}
	}
	for _, target := range os.Args[1:] {
		conn, err := net.DialTimeout("tcp", target[1:], 2*time.Second)
		if conn != nil {
			conn.Close()
		}
		if (err == nil) != (target[0] == '+') {
			panic("unexpected reachability: " + target)
		}
		fmt.Println("verified", target)
	}
}
