package perf

import (
	"net"
	"strconv"
	"testing"

	"github.com/n-orlov/village-hall/internal/testport"
)

// freeAddr is the loopback address the harness's `vh serve` binds later. The
// port is reserved outside the kernel's ephemeral range: a port taken from
// net.Listen("...:0") is free only until that listener closes, and the kernel
// gives its ephemeral range to the source side of any outgoing connection on
// the shared node, so another process can hold it before the server binds it
// (main build #455). release hands the port back once the server has stopped.
func freeAddr() (addr string, release func(), err error) {
	return testport.Reserve()
}

// TestFreeAddrIsOutsideTheEphemeralRange pins the harness's server address: a
// port of 0, or one inside the kernel's ephemeral range, fails it.
func TestFreeAddrIsOutsideTheEphemeralRange(t *testing.T) {
	lo, hi := testport.EphemeralPorts()
	for range 50 {
		addr, release, err := freeAddr()
		if err != nil {
			t.Fatal(err)
		}
		host, portText, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatal(err)
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			t.Fatal(err)
		}
		release()
		if host != "127.0.0.1" || port < 1024 || (port >= lo && port <= hi) {
			t.Fatalf("freeAddr gave %s: it must be a fixed loopback port outside the ephemeral range %d-%d", addr, lo, hi)
		}
	}
}
