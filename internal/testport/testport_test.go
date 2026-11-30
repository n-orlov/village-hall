package testport

import (
	"net"
	"strconv"
	"testing"
)

func portOf(t *testing.T, addr string) int {
	t.Helper()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("addr %q: %v", addr, err)
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		t.Fatalf("addr %q: %v", addr, err)
	}
	return n
}

// A reserved address is never in the kernel's ephemeral range, where an
// outgoing connection of any process on the node can take the port between
// the reservation and the server's bind (main build #455).
func TestReservedAddrIsOutsideTheEphemeralRange(t *testing.T) {
	lo, hi := EphemeralPorts()
	seen := map[int]bool{}
	for range 200 {
		addr, release, err := Reserve()
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		p := portOf(t, addr)
		if p < 1024 {
			t.Fatalf("%s is not a fixed port (a :0 address asks the kernel for an ephemeral one)", addr)
		}
		if p >= lo && p <= hi {
			t.Fatalf("%s is inside the ephemeral range %d-%d", addr, lo, hi)
		}
		if seen[p] {
			t.Fatalf("%s handed out twice while held", addr)
		}
		seen[p] = true
	}
}

// A port another process listens on is never handed out.
func TestReservedAddrSkipsAPortSomeoneHolds(t *testing.T) {
	first, last := ReservablePorts(EphemeralPorts())
	var open []net.Listener
	defer func() {
		for _, ln := range open {
			_ = ln.Close()
		}
	}()
	taken := map[int]bool{}
	for p := first; p <= last && len(taken) < 300; p++ {
		if ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p)); err == nil {
			open = append(open, ln)
			taken[p] = true
		}
	}
	for range 100 {
		addr, release, err := Reserve()
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if p := portOf(t, addr); taken[p] {
			t.Fatalf("%s is held by another listener", addr)
		}
	}
}

// A released port may be handed out again; one still held is not.
func TestReleasedAddrLeavesTheHeldSet(t *testing.T) {
	addr, release, err := Reserve()
	if err != nil {
		t.Fatal(err)
	}
	p := portOf(t, addr)
	held.Lock()
	in := held.ports[p]
	held.Unlock()
	if !in {
		t.Fatalf("%s not recorded as held", addr)
	}
	release()
	held.Lock()
	in = held.ports[p]
	held.Unlock()
	if in {
		t.Fatalf("%s still held after release", addr)
	}
}

func TestReservablePortsLieOutsideTheRangeTheyAreGiven(t *testing.T) {
	for _, c := range []struct{ lo, hi, first, last int }{
		{32768, 60999, 10000, 32767},
		{10500, 60999, 61000, 65535},
		{11000, 20000, 10000, 10999},
	} {
		first, last := ReservablePorts(c.lo, c.hi)
		if first != c.first || last != c.last {
			t.Errorf("ReservablePorts(%d,%d) = %d-%d, want %d-%d", c.lo, c.hi, first, last, c.first, c.last)
		}
	}
}
