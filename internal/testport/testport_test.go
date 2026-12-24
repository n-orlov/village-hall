package testport

import (
	"net"
	"strconv"
	"testing"
	"testing/fstest"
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

// A port Chromium refuses to open is never handed out, not even when it is the
// only one of the range (branch build #69: net::ERR_UNSAFE_PORT on 10080).
func TestReserveNeverHandsOutAPortABrowserRefuses(t *testing.T) {
	held.Lock()
	defer held.Unlock()
	if addr, release, err := reserveIn(10080, 10080); err == nil {
		release()
		t.Fatalf("%s handed out", addr)
	}
	for port, want := range map[int]bool{6000: true, 6666: true, 10080: true, 10079: false, 10081: false, 32767: false} {
		if got := BrowserRefuses(port); got != want {
			t.Errorf("BrowserRefuses(%d) = %v, want %v", port, got, want)
		}
	}
}

// The range is the sysctl file's when it holds two sane numbers, else the
// common Linux default; each bound of "sane" is its own case.
func TestEphemeralPortsFromTheSysctlFile(t *testing.T) {
	for _, c := range []struct {
		name, content string
		lo, hi        int
	}{
		{"a range", "40000 50000\n", 40000, 50000},
		{"lowest port", "1 2\n", 1, 2},
		{"one port", "5000 5000\n", 5000, 5000},
		{"highest port", "1000 65535\n", 1000, 65535},
		{"port zero", "0 50000\n", 32768, 60999},
		{"high below low", "5000 4999\n", 32768, 60999},
		{"past the last port", "1000 65536\n", 32768, 60999},
		{"one number", "5000\n", 32768, 60999},
		{"no numbers", "\n", 32768, 60999},
	} {
		fsys := fstest.MapFS{"range": {Data: []byte(c.content)}}
		if lo, hi := ephemeralPortsFrom(fsys, "range"); lo != c.lo || hi != c.hi {
			t.Errorf("%s: %q gave %d-%d, want %d-%d", c.name, c.content, lo, hi, c.lo, c.hi)
		}
	}
	if lo, hi := ephemeralPortsFrom(fstest.MapFS{}, "range"); lo != 32768 || hi != 60999 {
		t.Errorf("a missing file gave %d-%d, want the default 32768-60999", lo, hi)
	}
}

// freeWindow finds n consecutive free loopback ports at or above 10000.
func freeWindow(t *testing.T, n int) (first, last int) {
	t.Helper()
	for start := 10000; start < 30000; start++ {
		var open []net.Listener
		for p := start; p < start+n; p++ {
			ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
			if err != nil {
				break
			}
			open = append(open, ln)
		}
		for _, ln := range open {
			_ = ln.Close()
		}
		if len(open) == n {
			return start, start + n - 1
		}
	}
	t.Fatalf("no window of %d free ports", n)
	return 0, 0
}

// Every port of the range is a candidate, the last one included: a range of
// three ports hands out all three, and a fourth reservation finds none.
func TestReserveInDrawsFromTheWholeRange(t *testing.T) {
	first, last := freeWindow(t, 3)
	held.Lock()
	defer held.Unlock()
	got := map[int]bool{}
	for range 3 {
		addr, _, err := reserveIn(first, last)
		if err != nil {
			t.Fatal(err)
		}
		got[portOf(t, addr)] = true
	}
	defer func() {
		for p := first; p <= last; p++ {
			delete(held.ports, p)
		}
	}()
	for p := first; p <= last; p++ {
		if !got[p] {
			t.Errorf("port %d of %d-%d never handed out", p, first, last)
		}
	}
	if addr, _, err := reserveIn(first, last); err == nil {
		t.Errorf("a fourth reservation from three held ports gave %s", addr)
	}
}

// A range of exactly one port is a range, an empty one is an error.
func TestReserveInAOnePortRange(t *testing.T) {
	p, _ := freeWindow(t, 1)
	held.Lock()
	defer held.Unlock()
	addr, _, err := reserveIn(p, p)
	if err != nil {
		t.Fatalf("a one-port range: %v", err)
	}
	delete(held.ports, p)
	if want := "127.0.0.1:" + strconv.Itoa(p); addr != want {
		t.Errorf("got %s, want %s", addr, want)
	}
	if addr, _, err := reserveIn(p, p-1); err == nil {
		t.Errorf("an empty range gave %s", addr)
	}
}
