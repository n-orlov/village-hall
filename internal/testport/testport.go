// Package testport hands tests a loopback listen address that nothing on the
// node can take between the choice and the server's bind. It is test-only:
// cmd/board never imports it.
package testport

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"net"
	"os"
	"strconv"
	"sync"
)

// EphemeralPorts is the kernel's local port range: the ports it hands to
// net.Listen(":0") and to the source side of every outgoing connection.
func EphemeralPorts() (lo, hi int) {
	return ephemeralPortsFrom(os.DirFS("/proc/sys/net/ipv4"), "ip_local_port_range")
}

// ephemeralPortsFrom reads the range from the sysctl file name in fsys, and gives
// the common Linux default 32768-60999 when it is missing or malformed.
func ephemeralPortsFrom(fsys fs.FS, name string) (lo, hi int) {
	lo, hi = 32768, 60999
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return lo, hi
	}
	var l, h int
	if n, _ := fmt.Sscanf(string(raw), "%d %d", &l, &h); n == 2 && l > 0 && h >= l && h <= 65535 {
		return l, h
	}
	return lo, hi
}

// ReservablePorts are the ports Reserve draws from: the ones below the
// kernel's ephemeral range lo-hi when it leaves room, else the ones above it.
func ReservablePorts(lo, hi int) (first, last int) {
	const floor = 10000
	if lo-floor >= 1000 {
		return floor, lo - 1
	}
	return hi + 1, 65535
}

// held are the loopback ports Reserve has handed out and not yet taken back.
var held = struct {
	sync.Mutex
	ports map[int]bool
}{ports: map[int]bool{}}

// Reserve returns a free loopback address for a server to listen on, one no
// other caller in this test binary still holds; release hands it back once the
// server is stopped. A port the kernel offers through net.Listen("...:0") is
// free only until that listener closes: the kernel gives its ephemeral range
// to the source side of any outgoing connection on a shared node, so a process
// can take the port before the server binds it (main build #455). So the port
// is drawn from outside that range, where only a service bound to a fixed port
// could hold it, and checked free at the moment it is chosen.
func Reserve() (addr string, release func(), err error) {
	held.Lock()
	defer held.Unlock()
	return reserveIn(ReservablePorts(EphemeralPorts()))
}

// reserveIn draws a free port from first-last. The caller holds held's lock.
func reserveIn(first, last int) (addr string, release func(), err error) {
	if last < first {
		return "", nil, errors.New("the kernel's ephemeral port range leaves no port to reserve")
	}
	for range 256 {
		port := first + rand.IntN(last-first+1) //nolint:gosec // a port to try, not a secret
		if held.ports[port] {
			continue
		}
		ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			continue // another process holds it
		}
		_ = ln.Close()
		held.ports[port] = true
		return "127.0.0.1:" + strconv.Itoa(port), func() {
			held.Lock()
			defer held.Unlock()
			delete(held.ports, port)
		}, nil
	}
	return "", nil, errors.New("no free loopback port outside the ephemeral range that no running server holds")
}
