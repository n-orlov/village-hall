// control_test.go holds the decision on a parent to a control: the same tests run
// with every subtest passing. The parent counts beside its failed subtests when it
// fails there too, and not when it passes there.
package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// controlled is a package with one TestParent, whose subtests fail when broken is
// set and whose own check fails when mismatch is.
func controlled(body, more string) string {
	return `package scratch

import (
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"scratch/help"
	"scratch/plain"
)

var (
	broken   = os.Getenv("BROKEN") != ""
	mismatch = os.Getenv("MISMATCH") != ""
	_ = []any{errors.New, slices.Sort[[]int], strings.TrimSpace, sync.OnceFunc, time.Now, atomic.AddInt32, help.Verify, plain.Equal}
)

type reply struct {
	status int
	body   string
}

func load() (int, error) {
	if broken {
		return 0, errors.New("broken")
	}
	return 3, nil
}

func fetch() (*reply, error) {
	if broken {
		return nil, errors.New("broken")
	}
	return &reply{200, "yes"}, nil
}

func value() int {
	if broken {
		return 7
	}
	return 3
}

func fail(t *testing.T) {
	if broken {
		t.Error("no")
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("no: %v", err)
	}
}

func TestParent(t *testing.T) {
	ok := t.Run("child", fail)
	_ = ok
` + body + `
}
` + more
}

const setsReady = `var ready bool
	t.Run("setup", func(t *testing.T) {
		if broken {
			t.Fatal("no")
		}
		ready = true
	})
`

var controls = map[string]struct {
	body, more string
	parent     string // the one in question, TestParent if none
}{
	"what a subtest got ready and a condition": {body: setsReady + `
		if !ok || (ready && mismatch) { t.Error("no") }`},
	"in the other order": {body: setsReady + `
		if (mismatch && ready) || !ok { t.Error("no") }`},
	"got ready, alone": {body: setsReady + `
		if !ok || !ready { t.Error("no") }`},
	"got ready, or a condition": {body: setsReady + `
		if !ready || mismatch { t.Error("no") }`},
	"in a branch": {body: setsReady + `
		if ready {
			if mismatch { t.Error("no") }
		} else {
			t.Error("not ready")
		}`},
	"in an early return": {body: setsReady + `
		if ok && !(ready && mismatch) { return }
		t.Error("no")`},
	"stored": {body: setsReady + `
		bad := ready && mismatch
		if !ok || bad { t.Error("no") }`},
	"in a switch": {body: setsReady + `
		switch {
		case !ok, ready && mismatch: t.Error("no")
		}`},
	"in a helper": {body: setsReady + `verify(t, ok, ready)`,
		more: `func verify(t *testing.T, ok, ready bool) { if !ok || (ready && mismatch) { t.Error("no") } }`},
	"told by a helper": {body: setsReady + `if !ok || wrong(ready) { t.Error("no") }`,
		more: `func wrong(ready bool) bool { return ready && mismatch }`},
	"in another package's helper": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			if broken { t.Fatal("no") }
			n = 1
		})
		if ok { help.Verify(t, n, mismatch) } else { t.Error("no") }`},
	"set where the check held": {body: `var ready bool
		t.Run("setup", func(t *testing.T) {
			if _, err := load(); err == nil { ready = true } else { t.Error(err) }
		})
		if !ok || (ready && mismatch) { t.Error("no") }`},
	"set in the branch that fails": {body: `var bad bool
		t.Run("setup", func(t *testing.T) {
			if broken { bad = true; t.FailNow() }
		})
		if !ok || (bad && mismatch) { t.Error("no") }`},
	"set in the branch that fails, denied": {body: `var bad bool
		t.Run("setup", func(t *testing.T) {
			if broken { bad = true; t.FailNow() }
		})
		if !ok || (!bad && mismatch) { t.Error("no") }`},
	"set in the branch that fails, by a value": {body: `var bad string
		t.Run("setup", func(t *testing.T) {
			if err := errors.Join(nil); broken || err != nil { bad = "seen"; t.FailNow() }
		})
		if !ok || (bad == "" && mismatch) { t.Error("no") }`},
	"a value that was not loaded": {body: `var n int
		t.Run("loads", func(t *testing.T) {
			got, err := load()
			if err != nil { t.Fatal(err) }
			n = got
		})
		if !ok || (n == 3 && mismatch) { t.Error("no") }`},
	"a value that was not loaded, or a condition": {body: `var n int
		t.Run("loads", func(t *testing.T) {
			got, err := load()
			if err != nil { t.Fatal(err) }
			n = got
		})
		if n != 3 || mismatch { t.Error("no") }`},
	"a value that was not loaded, alone": {body: `var n int
		t.Run("loads", func(t *testing.T) {
			got, err := load()
			must(t, err)
			n = got * 2
		})
		if !ok || n != 6 { t.Error("no") }
		if mismatch { t.Error("its own") }`},
	"a value beside one of the parent's in a struct": {body: `var s struct{ n, own int }
		if !mismatch { s.own = 1 }
		t.Run("loads", func(t *testing.T) {
			got, err := load()
			must(t, err)
			s.n = got
		})
		if s.n != 3 || s.own != 1 { t.Error("no") }`},
	"a wrong value": {body: `n := 0
		t.Run("computes", func(t *testing.T) {
			n = value()
			if n != 3 { t.Errorf("got %d", n) }
		})
		if !ok || (n == 3 && mismatch) { t.Error("no") }`},
	"a wrong value, or a condition": {body: `n := 0
		t.Run("computes", func(t *testing.T) {
			n = value()
			if n != 3 { t.Errorf("got %d", n) }
		})
		if n != 3 || mismatch { t.Error("no") }`},
	"a subtest that cannot go on": {body: `var body string
		t.Run("fetches", func(t *testing.T) {
			r, err := fetch()
			if err != nil { t.Fatal(err) }
			if r.status != 200 { t.Fatal(r.status) }
			body = r.body
		})
		if !ok || (body == "yes" && mismatch) { t.Error("no") }`},
	"a subtest that cannot go on, or a condition": {body: `var body string
		t.Run("fetches", func(t *testing.T) {
			r, err := fetch()
			if err != nil { t.Fatal(err) }
			body = r.body
		})
		if body != "yes" || mismatch { t.Error("no") }`},
	"a helper that loads": {body: `n := 0
		t.Run("loads", func(t *testing.T) { n = mustLoad(t) })
		if !ok || n != 3 || mismatch { t.Error("no") }`,
		more: `func mustLoad(t *testing.T) int { n, err := load(); if err != nil { t.Fatal(err) }; return n }`},
	"a helper that both use": {body: `n := 0
		t.Run("loads", func(t *testing.T) { n = mustGive(t, 1) })
		if own := mustGive(t, 0); !ok || n != 4 || own != 3 && !mismatch || own == 3 && mismatch { t.Error("no") }`,
		more: `func mustGive(t *testing.T, more int) int {
			n := 3
			var err error
			if more > 0 { n, err = load() }
			if err != nil { t.Fatal(err) }
			return n + more
		}`},
	"a check that both use": {body: `n := 0
		check := func(t *testing.T, got, want int) { if got != want { t.Errorf("got %d", got) } }
		t.Run("computes", func(t *testing.T) { n = value(); check(t, n, 3) })
		if mismatch { check(t, 1, 2) }
		if n != 3 { t.Error("no") }`},
	"counted in a table": {body: `done, own := 0, 3
		if mismatch { own = 2 }
		for i := range 3 {
			t.Run(strings.Repeat("x", i+1), func(t *testing.T) {
				if broken && i != 1 { t.Fatal("no") }
				done++
			})
		}
		if !ok || done != own { t.Error("no") }`},
	"counted without the failures": {body: `var failures []string
		for _, name := range []string{"a", "b"} {
			t.Run(name, func(t *testing.T) {
				if broken { failures = append(failures, name); t.Error("no"); return }
			})
		}
		if len(failures) > 0 || len(failures) == 0 && mismatch { t.Errorf("%q", failures) }`},
	"parallel subtests, looked at in a cleanup": {body: `var done atomic.Int32
		t.Cleanup(func() { if t.Failed() || done.Load() == 2 && mismatch { t.Error("no") } })
		for _, name := range []string{"a", "b"} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				if broken { t.Fatal("no") }
				done.Add(1)
			})
		}`},
	"a map that two fill": {body: `filled, mu := map[string]int{}, sync.Mutex{}
		for i, name := range []string{"a", "b"} {
			t.Run(name, func(t *testing.T) {
				if broken && name == "a" { t.Fatal("no") }
				mu.Lock()
				defer mu.Unlock()
				filled[name] = i + 1
			})
		}
		if _, there := filled["a"]; !there || filled["b"] == 2 && mismatch { t.Error("no") }`},
	"a subtest under a subtest": {body: `ready := false
		t.Run("outer", func(t *testing.T) {
			inner := false
			t.Run("inner", func(t *testing.T) {
				if broken { t.Fatal("no") }
				inner = true
			})
			if !inner { t.Fatal("no") }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a check in a switch": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			switch n, err := load(); {
			case err != nil: t.Fatal(err)
			case n != 3: t.Fatal(n)
			default: ready = true
			}
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a check after an early return": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if _, err := load(); err == nil { ready = true; return }
			t.Error("no")
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a subtest that waits": {body: `ready := false
		t.Run("waits", func(t *testing.T) {
			for start := time.Now(); broken; time.Sleep(time.Millisecond) {
				if time.Since(start) > 20*time.Millisecond { t.Fatal("never") }
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a subtest that waits, by select": {body: `ready := false
		t.Run("waits", func(t *testing.T) {
			done := make(chan bool, 1)
			if !broken { done <- true }
			select {
			case <-done:
			case <-time.After(20 * time.Millisecond): t.Fatal("never")
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a method that is the subtest": {body: `s := &state{}
		t.Run("setup", s.setup)
		if !ok || s.ready && mismatch { t.Error("no") }`,
		more: `type state struct { ready bool }
		func (s *state) setup(t *testing.T) { if broken { t.Fatal("no") }; s.ready = true }`},
	"a helper that always fails": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if _, err := load(); err != nil { stop(t, err) }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `func stop(t *testing.T, err error) { t.Helper(); t.Fatalf("no: %v", err) }`},
	"got ready before it failed": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			ready = true
			if broken { t.Fatal("no") }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"asked by a literal": {body: setsReady + `isReady := func() bool { return ready }
		if !ok || isReady() && mismatch { t.Error("no") }`},
	"a value asked by a literal": {body: `n := 0
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		current := func() int { return n }
		if current() != 3 || mismatch { t.Error("no") }`},
	"a value of the package, asked by a function": {body: `count = 0
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); count = got })
		if !ok || current() == 3 && mismatch { t.Error("no") }`,
		more: `var count int
		func current() int { return count }`},
	"filled through a pointer": {body: `ready, n := false, 0
		t.Run("setup", func(t *testing.T) { setup(t, &ready, &n) })
		if !ready || n != 3 || mismatch { t.Error("no") }`,
		more: `func setup(t *testing.T, ready *bool, n *int) {
			got, err := load()
			if err != nil { t.Fatal(err) }
			*n = got
			*ready = true
		}`},
	"set by whether it failed": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			defer func() { ready = !t.Failed() }()
			fail(t)
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"sent on a channel": {body: `sent := make(chan int, 1)
		t.Run("sends", func(t *testing.T) { got, err := load(); must(t, err); sent <- got })
		select {
		case got := <-sent: if got != 3 || mismatch { t.Error("no") }
		default: t.Error("nothing sent")
		}`},
	"an error of the parent's": {body: `var err error
		n := 0
		t.Run("loads", func(t *testing.T) { if n, err = load(); err != nil { t.Fatal(err) } })
		if err != nil || n > 0 && mismatch { t.Errorf("no: %v", err) }`},
	"an error of the parent's, denied": {body: `var err error
		t.Run("loads", func(t *testing.T) { if _, err = load(); err != nil { t.Fatal(err) } })
		if !ok || err == nil && mismatch { t.Error("no") }`},
	"a message of what was not fetched": {body: `var r *reply
		t.Run("fetches", func(t *testing.T) { var err error; r, err = fetch(); must(t, err) })
		if !ok { t.Error("no") }
		if r != nil && r.status == 200 && mismatch { t.Errorf("%s", r.body) }`},
	"a helper for any type": {body: `n := 0
		t.Run("computes", func(t *testing.T) { got := value(); equal(t, got, 3); n = got })
		if n != 3 || mismatch { t.Error("no") }`,
		more: `func equal[T comparable](t *testing.T, got, want T) { t.Helper(); if got != want { t.Errorf("got %v", got) } }`},
	"a helper that says whether": {body: `ready := false
		t.Run("computes", func(t *testing.T) { if !isThree(t, value()) { return }; ready = true })
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `func isThree(t *testing.T, got int) bool { if got != 3 { t.Errorf("got %v", got); return false }; return true }`},
	"one way of several": {body: `ready := false
		t.Run("computes", func(t *testing.T) {
			if got := value(); got == 3 { ready = true } else if got > 3 { t.Errorf("got %d", got) }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"one way of several, by a value": {body: `ready := false
		t.Run("computes", func(t *testing.T) {
			switch got := value(); got {
			case 3: ready = true
			default: t.Errorf("got %d", got)
			}
		})
		if !ready || mismatch { t.Error("no") }`},
	"one way of several, in a switch": {body: `ready := false
		t.Run("computes", func(t *testing.T) {
			got := value()
			switch {
			case got > 3: t.Errorf("got %d", got)
			case got == 3: ready = true
			}
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"computed once more": {body: `total := 0
		for _, name := range []string{"a", "b"} {
			t.Run(name, func(t *testing.T) {
				if value() != 3 { t.Error("no") }
				total += value()
			})
		}
		if total != 6 || mismatch { t.Error("no") }`},
	"a branch on what was not loaded": {body: `positive := 0
		t.Run("loads", func(t *testing.T) {
			got, err := load()
			if err != nil { t.Fatal(err) }
			if got > 0 { positive++ }
		})
		if !ok || positive == 1 && mismatch { t.Error("no") }`},
	"an else of the parent's": {body: setsReady + `
		if !ready { t.Log("nothing to look at") } else if mismatch { t.Error("no") }
		if !ok { t.Error("no") }`},
	"a loop over what was loaded": {body: `var all []int
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); all = append(all, got) })
		for _, n := range all { if n != 3 || mismatch { t.Error("no") } }
		if !ok || len(all) != 1 { t.Error("no") }`},
	"goroutines of a subtest": {body: `var n atomic.Int32
		t.Run("works", func(t *testing.T) {
			var wg sync.WaitGroup
			for range 3 { wg.Go(func() { if broken { t.Error("no"); return }; n.Add(1) }) }
			wg.Wait()
		})
		if n.Load() != 3 || mismatch { t.Error("no") }`},
	"a suite and its methods": {body: `s := &loads{own: 3}
		if mismatch { s.own = 4 }
		t.Run("loads", func(t *testing.T) { s.load(t) })
		s.verify(t, ok)`,
		more: `type loads struct { n, own int }
		func (s *loads) load(t *testing.T) { got, err := load(); must(t, err); s.n = got }
		func (s *loads) verify(t *testing.T, ok bool) { if !ok || s.n != 3 || s.own != 3 { t.Error("no") } }`},
	"results of a table": {body: `want := []int{3, 3}
		if mismatch { want[1] = 5 }
		results := make([]int, 2)
		for i := range want {
			t.Run(strings.Repeat("x", i+1), func(t *testing.T) {
				if i == 1 { results[i] = 3; return }
				got, err := load()
				must(t, err)
				results[i] = got
			})
		}
		if !ok || results[0] == 0 || want[1] != 3 { t.Error("no") }`},
	"in a deferred function": {body: `n := 0
		defer func() { if !ok || n == 3 && mismatch { t.Error("no") } }()
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); n = got })`},
	"a setup done once": {body: `var once sync.Once
		ready := false
		setup := func(t *testing.T) { once.Do(func() { if _, err := load(); err != nil { t.Error(err); return }; ready = true }) }
		for _, name := range []string{"a", "b"} { t.Run(name, func(t *testing.T) { setup(t) }) }
		if !ok || ready && mismatch { t.Error("no") }`},
	"a helper that tries": {body: `n := 0
		t.Run("loads", func(t *testing.T) { got, done := try(t); if !done { return }; n = got })
		if !ok || n > 0 && mismatch { t.Error("no") }`,
		more: `func try(t *testing.T) (int, bool) { n, err := load(); if err != nil { t.Error(err); return 0, false }; return n, true }`},
	"an atomic": {body: `var ready atomic.Bool
		t.Run("setup", func(t *testing.T) { if broken { t.Fatal("no") }; ready.Store(true) })
		if !ok || ready.Load() && mismatch { t.Error("no") }`},
	"an atomic with what was loaded": {body: `var n atomic.Int64
		t.Run("setup", func(t *testing.T) { got, err := load(); must(t, err); n.Store(int64(got)) })
		if n.Load() != 3 || mismatch { t.Error("no") }`},
	"given to a check": {body: setsReady + `check(t, !ready || !mismatch, ok)`,
		more: `func check(t *testing.T, conditions ...bool) { for _, c := range conditions { if !c { t.Error("no") } } }`},
	"given to a check, with what was loaded": {body: `n := 0
		t.Run("setup", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		check(t, n == 3, !mismatch, ok)`,
		more: `func check(t *testing.T, conditions ...bool) { for _, c := range conditions { if !c { t.Error("no") } } }`},
	"a switch on it": {body: setsReady + `
		switch ready {
		case true: if mismatch { t.Error("no") }
		default: t.Error("not ready")
		}`},
	"a bit of it": {body: `flags := 0
		t.Run("setup", func(t *testing.T) { if broken { t.Fatal("no") }; flags |= 2 })
		if !ok || flags&2 != 0 && mismatch { t.Error("no") }`},
	"compared with a constant": {body: setsReady + `
		if ready != true || ready == true && mismatch { t.Error("no") }`},
	"a check of two sides": {body: `ready, tried := false, false
		t.Run("setup", func(t *testing.T) {
			tried = true
			if broken && tried { t.Error("no"); t.SkipNow() }
			ready = true
		})
		if !tried || !ready || mismatch { t.Error("no") }`},
	"an error of a kind": {body: `var err error
		t.Run("setup", func(t *testing.T) { if _, err = load(); err != nil { t.Error(err) } })
		if errors.Is(err, os.ErrNotExist) || !ok || err == nil && mismatch { t.Error("no") }`},
	"a parent under a parent": {parent: "TestParent/outer", body: `t.Run("outer", func(t *testing.T) {
			n := 0
			passed := t.Run("inner", func(t *testing.T) { got, err := load(); must(t, err); n = got })
			if !passed || n == 3 && mismatch { t.Error("no") }
		})`},
	"a parent under one that stops": {parent: "TestParent/outer", body: `if !t.Run("outer", func(t *testing.T) {
			ready := false
			t.Run("inner", func(t *testing.T) { if broken { t.Fatal("no") }; ready = true })
			if !ready || mismatch { t.Fatal("no") }
		}) { t.FailNow() }`},
	"a variable set again": {body: `n, err := 0, error(nil)
		t.Run("loads", func(t *testing.T) { if n, err = load(); err != nil { t.Fatal(err) } })
		if !ok || n != 3 { t.Error("no") }
		n, err = 3, nil
		if mismatch { n = 4 }
		if err != nil || n != 3 { t.Error("its own") }`},
	"an error set again": {body: `var err error
		t.Run("loads", func(t *testing.T) { if _, err = load(); err != nil { t.Fatal(err) } })
		if err != nil { t.Error("no") }
		if err = own(); err != nil { t.Error("its own") }`,
		more: `func own() error { if mismatch { return errors.New("mismatch") }; return nil }`},
	"one helper for both values": {body: `n, own := 0, 3
		if mismatch { own = 4 }
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		equal(t, n, 3)
		equal(t, own, 3)`,
		more: `func equal[T comparable](t *testing.T, got, want T) { t.Helper(); if got != want { t.Errorf("got %v", got) } }`},
	"one helper for both values, the parent's first": {body: `n, own := 0, 3
		if mismatch { own = 4 }
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); equal(t, got, 3); n = got })
		if !same(own, 3) || !same(n, 3) { t.Error("no") }`,
		more: `func same(a, b int) bool { return a == b }
		func equal[T comparable](t *testing.T, got, want T) { t.Helper(); if got != want { t.Errorf("got %v", got) } }`},
	"two structs of a type": {body: `var theirs, own reply
		own.status = 200
		if mismatch { own.status = 500 }
		t.Run("fetches", func(t *testing.T) { r, err := fetch(); must(t, err); theirs.status = r.status })
		if !ok || theirs.status != 200 || own.status != 200 { t.Error("no") }`},
	"a value passed through a function": {body: `n, own := 0, 3
		if mismatch { own = 4 }
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		a, b := twice(n), twice(own)
		if a != 6 { t.Error("no") }
		if b != 6 { t.Error("its own") }`,
		more: `func twice(n int) int { if n < 0 { return 0 }; return 2 * n }`},
	"an error set again on some ways": {body: `n, err := 0, error(nil)
		t.Run("loads", func(t *testing.T) { if n, err = load(); err != nil { t.Fatal(err) } })
		if ok { n, err = 3, nil } else if n == 0 { n = 3 }
		if mismatch { n, err = 5, errors.New("mismatch") }
		if !ok || err != nil || n != 3 { t.Error("no") }`},
	"counted by the parent too": {body: `n := 0
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		n += 2
		if !ok || n != 5 || mismatch { t.Error("no") }`},
	"set again by a literal": {body: `n := 0
		loads := func(t *testing.T) { got, err := load(); must(t, err); n = got }
		n = 7
		t.Run("loads", loads)
		if n != 3 || mismatch { t.Error("no") }`},
	"a helper that is no condition": {body: `n, own := 0, 3
		if mismatch { own = 4 }
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		if !all(3, n) || !all(3, own, 3) { t.Error("no") }`,
		more: `func all(want int, got ...int) bool { for _, g := range got { if g != want { return false } }; return true }`},
	"a subtest that hangs once it goes on": {body: `ready, own := false, 3
		if mismatch { own = 4 }
		t.Run("waits", func(t *testing.T) {
			done := make(chan int, 1)
			if broken { t.Fatal("no") } else { done <- 1 }
			<-done
			ready = true
		})
		if !ready || own != 3 { t.Error("no") }`},
	"a subtest that crashes once it goes on": {body: `n, own := 0, 3
		if mismatch { own = 4 }
		t.Run("fetches", func(t *testing.T) {
			r, err := fetch()
			if err != nil { t.Fatal(err) }
			got := make(chan int)
			go func() { got <- r.status }()
			n = <-got
		})
		if !ok || n != 200 || own != 3 { t.Error("no") }`},
	"both looked at, neither known": {body: `a, b := 0, 0
		t.Run("a", func(t *testing.T) { got, err := load(); must(t, err); a = got })
		t.Run("b", func(t *testing.T) { got, err := load(); must(t, err); b = got })
		if a != 0 && b != 3 || a == 3 && b == 3 && mismatch { t.Error("no") }`},
	"a copy of a struct": {body: `var got reply
		own := reply{status: 200}
		if mismatch { own.status = 500 }
		t.Run("fetches", func(t *testing.T) { r, err := fetch(); must(t, err); got = *r })
		all := []reply{got, own}
		first, second := got, own
		if first.status != 200 || len(all) != 2 { t.Error("no") }
		if second.status != 200 { t.Error("its own") }`},
	"by an interface": {body: `var source interface{ value() int } = &held{}
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); source.(*held).n = got })
		if source.value() != 3 || mismatch { t.Error("no") }`,
		more: `type held struct { n int }
		func (h *held) value() int { return h.n }`},
	"a closure over the parent's test": {body: `n := 0
		check := func(good bool) { t.Helper(); if !good { t.Error("no") } }
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		check(n == 3)
		check(ok && !mismatch)`},
	"a text of what was loaded": {body: `text := ""
		t.Run("loads", func(t *testing.T) { r, err := fetch(); must(t, err); text = strings.ToUpper(r.body) })
		if !strings.Contains(text, "YES") || strings.Contains(text, "YES") && mismatch { t.Error("no") }`},
	"a first failure that ends the table": {body: `done := 0
		for _, name := range []string{"a", "b", "c"} {
			if !t.Run(name, func(t *testing.T) { if broken && name == "b" { t.Fatal("no") }; done++ }) { break }
		}
		if done != 3 || mismatch { t.Error("no") }`},
	"a max of what was measured": {body: `most := 0
		for i := range 3 {
			t.Run(strings.Repeat("m", i+1), func(t *testing.T) {
				got := i + 1
				if broken { got += 10 }
				if got > 5 { t.Errorf("%d is too much", got) }
				most = max(most, got)
			})
		}
		if most > 5 || most > 0 && mismatch { t.Error("no") }`},
	"not come to for what was not ready": {body: setsReady + `
		if ready && mismatch { t.Error("no") }`},
	"not come to for a subtest that failed": {body: `if ok && mismatch { t.Error("no") }`},
	"a state with an order": {body: `const ( idle = iota; started; done )
		state := idle
		t.Run("starts", func(t *testing.T) { state = started; if _, err := load(); err != nil { t.Fatal(err) }; state = done })
		if state < done || state == done && mismatch { t.Error("no") }`},
	"a slice of what was seen": {body: `var seen []string
		t.Run("sees", func(t *testing.T) { r, err := fetch(); if err != nil { t.Fatalf("no: %v", err) }; seen = append(seen, r.body) })
		if !ok || slices.Contains(seen, "yes") && mismatch { t.Error("no") }`},
	"a slice of what was seen, compared": {body: `var seen []string
		want := []string{"yes"}
		t.Run("sees", func(t *testing.T) { r, err := fetch(); if err != nil { t.Fatalf("no: %v", err) }; seen = append(seen, r.body) })
		if !slices.Equal(seen, want) || mismatch { t.Error("no") }`},
	"counted of a table with an expectation": {body: `failures := 0
		for _, c := range []struct{ name string; in, want int }{{"a", 1, 2}, {"b", 2, 4}} {
			t.Run(c.name, func(t *testing.T) {
				got := c.in * 2
				if broken { got++ }
				if got != c.want { failures++; t.Errorf("got %d, want %d", got, c.want) }
			})
		}
		if failures != 0 { t.Errorf("%d failures", failures) }
		if failures == 0 && mismatch { t.Error("its own") }`},
	"a flag that is on while it works": {body: `working := false
		t.Run("works", func(t *testing.T) { working = true; must(t, func() error { _, err := load(); return err }()); working = false })
		if working || !working && mismatch { t.Error("no") }`},
	"a deferred reset": {body: `depth := 0
		t.Run("works", func(t *testing.T) { depth++; defer func() { depth-- }(); if broken { t.FailNow() } })
		if depth != 0 || !ok || mismatch { t.Error("no") }`},
	"a parent's helper that runs the subtests": {body: `n := run(t)
		if n != 3 || mismatch { t.Error("no") }`,
		more: `func run(t *testing.T) (n int) {
			t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); n = got })
			return n
		}`},
	"a parent's helper that runs a subtest and counts": {body: `passed := 0
		step := func(name string, f func(*testing.T) error) {
			if t.Run(name, func(t *testing.T) { if err := f(t); err != nil { t.Fatal(err) } }) { passed++ }
		}
		step("a", func(*testing.T) error { _, err := load(); return err })
		step("b", func(*testing.T) error { return nil })
		if passed < 2 || passed == 2 && mismatch { t.Error("no") }`},
	"a guard that returns": {body: setsReady + `
		if !ok || !ready { t.Log("stopped"); return }
		if mismatch { t.Error("no") }`},
	"a guard that skips the rest": {body: `n := 0
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		if n != 3 { return }
		if mismatch { t.Fatal("no") }`},
	"a nested guard": {body: `n := 0
		t.Run("loads", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		if n > 0 { if n == 3 { if mismatch { t.Fatal("no") } } else { t.Error("wrong") } } else { t.Error("none") }`},
	"a check of joined errors": {body: `var errs []error
		t.Run("loads", func(t *testing.T) { if _, err := load(); err != nil { errs = append(errs, err); t.Fail() } })
		if err := errors.Join(errs...); err != nil { t.Error(err) } else if mismatch { t.Error("its own") }`},
	"an error kept and shown": {body: `var last error
		t.Run("loads", func(t *testing.T) { _, last = load(); if last != nil { t.Error(last) } })
		if last != nil || mismatch { t.Errorf("last: %v", last) }`},
	"a wait group of subtests' work": {body: `var once sync.Once
		n := 0
		t.Run("works", func(t *testing.T) {
			t.Cleanup(func() { once.Do(func() { n++ }) })
			if broken { t.FailNow() }
			n++
		})
		if n != 2 || n == 2 && mismatch { t.Error("no") }`},
	// A failing call by any other name.
	"a method value": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if broken {
				report := t.Errorf
				report("setup %s", "failed")
				return
			}
			ready = true
		})
		if !ok || (ready && mismatch) { t.Error("no") }`},
	"a method value, of what was loaded": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			stop := t.Fatal
			got, err := load()
			if err != nil { stop(err) }
			n = got
		})
		if !ok || n != 3 || mismatch { t.Error("no") }`},
	"a method value that goes on": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			n = value()
			if n != 3 { report("got %d", n) }
		})
		if n < 3 || n > 3 || mismatch { t.Error("no") }`},
	"a method value of the parent's own too": {body: `n := 0
		report := t.Errorf
		t.Run("setup", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		if !ok || n < 3 || mismatch { report("no") }`},
	"a method value of the parent's own, failing no more": {body: `n := 0
		report := t.Fatal
		t.Run("setup", func(t *testing.T) { got, err := load(); must(t, err); n = got })
		if n == 0 || n < 2 { report("no") }
		if n == 3 && mismatch { report("its own") }`},
	"a method value given to a helper": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			got := value()
			equalBy(t.Errorf, got, 3)
			n = got
		})
		if n != 3 || mismatch { t.Error("no") }`,
		more: `func equalBy(report func(string, ...any), got, want int) {
			if got != want { report("got %d, want %d", got, want) }
		}`},
	"a method value given to a helper that says whether": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if _, err := load(); !none(t.Error, err) { return }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `func none(report func(...any), err error) bool {
			if err != nil {
				report(err)
				return false
			}
			return true
		}`},
	"a method expression": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if broken {
				(*testing.T).Fatalf(t, "no: %d", 1)
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a method expression in a variable": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			fails := (*testing.T).FailNow
			if broken { fails(t) }
			ready = true
		})
		if !ready || mismatch { t.Error("no") }`},
	"a function that makes the failing call": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			stop := stopper(t, "setup")
			if _, err := load(); err != nil { stop(err) }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `func stopper(t *testing.T, name string) func(error) {
			return func(err error) {
				t.Helper()
				t.Fatalf("%s: %v", name, err)
			}
		}`},
	"a function that makes the check": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			is := comparer(t)
			got := value()
			is(got, 3)
			n = got
		})
		if n != 3 || mismatch { t.Error("no") }`,
		more: `func comparer(t *testing.T) func(int, int) {
			return func(got, want int) {
				if got != want {
					t.Errorf("got %d, want %d", got, want)
				}
			}
		}`},
	"a field": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			e := env{stop: t.Fatal}
			if broken { e.stop("no") }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `type env struct { stop func(...any) }`},
	"a field that a function sets": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			e := newEnv(t)
			if broken { e.stop("no"); return }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `type env struct { stop func(string) }
		func newEnv(tb *testing.T) *env {
			e := &env{}
			e.stop = func(m string) { tb.Error(m) }
			return e
		}`},
	"a map of them": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			say := map[string]func(string, ...any){"note": t.Logf, "error": t.Errorf}
			how := "note"
			if broken { how = "error" }
			if how == "error" {
				say[how]("no")
				return
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a variable that is one or the other": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			say := t.Logf
			say("setup")
			say = t.Errorf
			if broken {
				say("no")
				return
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"an interface of its own": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if _, err := load(); !noError(t, err) { return }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `type reporter interface { Errorf(string, ...any) }
		func noError(r reporter, err error) bool {
			if err != nil {
				r.Errorf("no: %v", err)
				return false
			}
			return true
		}`},
	"a type around the test": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			s := soft{t}
			got := value()
			if got != 3 { s.complain("got %d", got) }
			n = got
		})
		if n != 3 || mismatch { t.Error("no") }`,
		more: `type soft struct { t *testing.T }
		func (s soft) complain(format string, args ...any) { s.t.Helper(); s.t.Errorf(format, args...) }`},
	"a type that is a test": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			s := &suite{T: t}
			if broken { s.Fatal("no") }
			s.ready = true
			ready = s.ready
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `type suite struct { *testing.T; ready bool }`},
	"a test that a method gives": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			s := holder{t}
			got, err := load()
			if err != nil { s.T().Fatal(err) }
			n = got
		})
		if !ok || n != 3 || mismatch { t.Error("no") }`,
		more: `type holder struct { t *testing.T }
		func (h holder) T() *testing.T { return h.t }`},
	"a goroutine that reports by a value": {body: `var n atomic.Int32
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			var wg sync.WaitGroup
			for range 2 {
				wg.Go(func() {
					if broken {
						report("no")
						return
					}
					n.Add(1)
				})
			}
			wg.Wait()
		})
		if n.Load() != 2 || mismatch { t.Error("no") }`},
	"a method value before the write": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			ready = true
			if broken { report("no") }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a flag set beside a method value": {body: `bad := false
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			if broken {
				bad = true
				report("no")
			}
		})
		if !ok || bad && mismatch || !bad && mismatch { t.Error("no") }`},
	"a flag set beside a method value, alone": {body: `bad := false
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			if broken {
				bad = true
				report("no")
			}
		})
		if bad && mismatch || !ok { t.Error("no") }`},
	"a value returned with the failure": {body: `n := 0
		t.Run("setup", func(t *testing.T) { n = tryBy(t.Error) })
		if n != 3 || mismatch { t.Error("no") }`,
		more: `func tryBy(report func(...any)) int {
			got, err := load()
			if err != nil {
				report(err)
				return -1
			}
			return got
		}`},
	"a failure given back": {body: `ready := false
		t.Run("setup", func(t *testing.T) { ready = prepare(t) })
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `func prepare(t *testing.T) bool {
			if broken {
				return failed(t.Errorf, "no")
			}
			return true
		}
		func failed(report func(string, ...any), format string) bool {
			report(format)
			return false
		}`},
	"a list of problems": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			var problems []string
			if _, err := load(); err != nil { problems = append(problems, err.Error()) }
			for _, p := range problems {
				t.Error(p)
			}
			if len(problems) > 0 { return }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a parent's helper used by a subtest": {body: `n := 0
		stop := func(err error) { if err != nil { t.Fatal(err) } }
		t.Run("setup", func(t *testing.T) { got, err := load(); stop(err); n = got })
		if n != 3 || mismatch { t.Error("no") }`},
	"a parent's helper by a value": {body: `n := 0
		stop := t.Fatal
		t.Run("setup", func(t *testing.T) {
			got, err := load()
			if err != nil { stop(err) }
			n = got
		})
		if n < 3 || mismatch { t.Error("no") }`},
	"another subtest's value beside a method value": {body: `n, own := 0, 0
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			got, err := load()
			if err != nil { report(err); return }
			n = got
		})
		t.Run("other", func(t *testing.T) { own = 3; if mismatch { own = 4 } })
		if n != 3 || own != 3 { t.Error("no") }`},
	"a check of a package that knows no tests": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			got := value()
			plain.Equal(t, got, 3)
			n = got
		})
		if n != 3 || mismatch { t.Error("no") }`},
	"a check of a package that knows no tests, asked": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if !plain.Equal(t, value(), 3) { return }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a check of a package that knows no tests, the parent's too": {body: `n, own := 0, 3
		if mismatch { own = 4 }
		t.Run("setup", func(t *testing.T) {
			got := value()
			if !plain.Equal(t, got, 3) { return }
			n = got
		})
		plain.Equal(t, n, 3)
		plain.Equal(t, own, 3)`},
	"a list reported by a value": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			var problems []error
			if _, err := load(); err != nil { problems = append(problems, err) }
			for _, p := range problems { report(p) }
			ready = len(problems) == 0
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a method of a function": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			check := checker(t.Fatalf)
			got := value()
			check.equal(got, 3)
			n = got
		})
		if n != 3 || mismatch { t.Error("no") }`,
		more: `type checker func(string, ...any)
		func (c checker) equal(got, want int) {
			if got != want {
				c("got %d, want %d", got, want)
			}
		}`},
	"a value of the package": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			complain = t.Error
			if broken {
				complain("no")
				return
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `var complain func(...any)`},
	"a method value under a subtest": {body: `ready := false
		t.Run("outer", func(t *testing.T) {
			inner := false
			t.Run("inner", func(t *testing.T) {
				report := t.Error
				if broken { report("no"); return }
				inner = true
			})
			if report := t.Fatal; !inner { report("not set") }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"method values of parallel subtests": {body: `filled, mu := map[string]int{}, sync.Mutex{}
		t.Run("group", func(t *testing.T) {
			for i, name := range []string{"a", "b"} {
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					stop := t.Fatal
					if broken && name == "a" { stop("no") }
					mu.Lock()
					defer mu.Unlock()
					filled[name] = i + 1
				})
			}
		})
		if _, there := filled["a"]; !there || filled["b"] == 2 && mismatch { t.Error("no") }`},
	"an interface held in a type": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			s := &checks{fails: t}
			s.three(value())
			if s.bad { return }
			n = 3
		})
		if n != 3 || mismatch { t.Error("no") }`,
		more: `type fails interface { Fail(); Log(...any) }
		type checks struct { fails; bad bool }
		func (c *checks) three(got int) {
			if got != 3 {
				c.Log("got", got)
				c.bad = true
				c.Fail()
			}
		}`},
	"a method value in a switch": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			switch got := value(); {
			case got < 3:
				report("%d is too low", got)
			case got > 3:
				report("%d is too high", got)
			default:
				ready = true
			}
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a method value in a switch on a value": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			switch got := value(); got {
			case 3:
				ready = true
			default:
				report("got %d", got)
			}
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a method value after an early return": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			if _, err := load(); err == nil {
				ready = true
				return
			}
			report("no")
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a method value called later": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			if broken {
				defer report("no")
				return
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a function called where it is": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if broken {
				func(report func(...any)) { report("no") }(t.Error)
				return
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"told before the check": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			_, err := load()
			ready = err == nil
			if err != nil { t.Fatal(err) }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"set before the check": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			_, err := load()
			if err == nil { ready = true }
			if err != nil { t.Fatal(err) }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"set where the problem is not": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			problem := ""
			if broken { problem = "no" } else { ready = true }
			if problem != "" { t.Error(problem) }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"asked for before it is checked": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if _, err := load(); err == nil { ready = true }
			if !ready { t.Fatal("not ready") }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a value that a helper checks in a condition": {body: `n := 0
		t.Run("computes", func(t *testing.T) { got := value(); if !three(t, got) { return }; n = got })
		if n != 3 || mismatch { t.Error("no") }`,
		more: `func three(t *testing.T, got int) bool { if got != 3 { t.Errorf("got %v", got); return false }; return true }`},
	"a value that a function's check looks at in a condition": {body: `n := 0
		t.Run("computes", func(t *testing.T) {
			is := asker(t)
			got := value()
			if !is(got, 3) { return }
			n = got
		})
		if n != 3 || mismatch { t.Error("no") }`,
		more: `func asker(t *testing.T) func(int, int) bool {
			return func(got, want int) bool {
				if got != want {
					t.Errorf("got %d, want %d", got, want)
				}
				return got == want
			}
		}`},
	"a value that a function's check does not look at": {body: `n, own := 0, 0
		t.Run("computes", func(t *testing.T) {
			is := checkerOf(t)
			got, kept := value(), 3
			if mismatch { kept = 4 }
			is(got, 3)
			is(kept, kept)
			n, own = got, kept
		})
		if n != 3 || own != 3 { t.Error("no") }`,
		more: `func checkerOf(t *testing.T) func(int, int) {
			return func(got, want int) {
				if got != want { t.Errorf("got %d, want %d", got, want) }
			}
		}`},
	"set by what gave the error": {body: `ready := false
		prepare := func() error {
			if broken { return errors.New("no") }
			ready = true
			return nil
		}
		t.Run("setup", func(t *testing.T) {
			if err := prepare(); err != nil { t.Fatal(err) }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"set by a method that gave the error": {body: `s := &server{}
		t.Run("setup", func(t *testing.T) {
			err := s.start()
			if err != nil { t.Fatal(err) }
		})
		if !ok || s.up && mismatch { t.Error("no") }`,
		more: `type server struct { up bool }
		func (s *server) start() error {
			if err := listen(); err != nil { return err }
			s.up = true
			return nil
		}
		func listen() error { if broken { return errors.New("no") }; return nil }`},
	"set by a function that calls another": {body: `up = false
		t.Run("setup", func(t *testing.T) {
			if !started() { t.Fatal("no") }
		})
		if !ok || up && mismatch { t.Error("no") }`,
		more: `var up bool
		func started() bool { return !broken && setUp() }
		func setUp() bool { up = true; return true }`},
	"set in a goroutine that gave the error": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			errs := make(chan error, 1)
			go func() {
				if _, err := load(); err != nil {
					errs <- err
					return
				}
				ready = true
				errs <- nil
			}()
			if err := <-errs; err != nil { t.Fatal(err) }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"set in what a group runs": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			var g group
			g.run(func() error {
				if _, err := load(); err != nil { return err }
				ready = true
				return nil
			})
			if err := g.wait(); err != nil { t.Fatal(err) }
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `type group struct { err error }
		func (g *group) run(f func() error) { if err := f(); err != nil { g.err = err } }
		func (g *group) wait() error { return g.err }`},
	"an error told at the end": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			var err error
			defer func() { if err != nil { t.Error(err) } }()
			if _, err = load(); err != nil { return }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a panic that is told": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			defer func() { if r := recover(); r != nil { t.Errorf("panic: %v", r) } }()
			r, _ := fetch()
			if r.status != 200 { t.Log("other") }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a panic that a helper tells by a method value": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			calm(t.Error, func() {
				if broken { panic("no") }
				ready = true
			})
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `func calm(report func(...any), do func()) {
			defer func() { if r := recover(); r != nil { report(r) } }()
			do()
		}`},
	"a problem that a function words": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			problem := wrong(value())
			if problem != "" { report(problem) }
			ready = problem == ""
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `func wrong(got int) string { if got != 3 { return "wrong" }; return "" }`},
	"errors kept for the parent": {body: `var errs []error
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			if _, err := load(); err != nil { errs = append(errs, err); report(err) }
		})
		for _, err := range errs { t.Error(err) }
		if len(errs) == 0 && mismatch { t.Error("its own") }`},
	"a pointer that was filled": {body: `var r *reply
		t.Run("setup", func(t *testing.T) {
			stop := t.Fatalf
			got, err := fetch()
			if err != nil { stop("no: %v", err) }
			r = got
		})
		if !ok || r != nil && mismatch { t.Error("no") }`},
	"a result that a helper fills": {body: `r := &result{}
		t.Run("setup", func(t *testing.T) { fillIn(t.Errorf, r) })
		if !r.good || r.n != 3 || mismatch { t.Error("no") }`,
		more: `type result struct { good bool; n int }
		func fillIn(report func(string, ...any), r *result) {
			got, err := load()
			if err != nil { report("no: %v", err); return }
			r.n, r.good = got, true
		}`},
	"its own value after a method value": {body: `n, own := 0, 0
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			got := value()
			if got != 3 { report("no") }
			n = got
			own = 3
			if mismatch { own = 4 }
		})
		if n != 3 || own != 3 { t.Error("no") }`},
	"a value of a subtest that passed": {body: `n, own := 0, 0
		check := func(name string, into *int, get func() int) {
			t.Run(name, func(t *testing.T) {
				report := t.Error
				got := get()
				if got > 4 { report("too much"); return }
				*into = got
			})
		}
		check("fails", &n, value)
		check("passes", &own, func() int { if mismatch { return 4 }; return 3 })
		if own != 3 { t.Error("its own") }
		if n != 3 { t.Error("no") }`},
	"counted in a loop that goes on": {body: `done := 0
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			for i := range 3 {
				if broken && i == 1 {
					report("no %d", i)
					continue
				}
				done++
			}
		})
		if done != 3 || mismatch { t.Error("no") }`},
	"a case of its own": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			switch {
			case broken:
				report("no")
				return
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"the good way in the else": {body: `n := 0
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			if got := value(); got != 3 {
				report("got %d", got)
			} else {
				n = got
			}
		})
		if n != 3 || mismatch { t.Error("no") }`},
	"a wait that a method value ends": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			stop := t.Fatal
			done := make(chan struct{})
			go func() { if !broken { close(done) } }()
			select {
			case <-done:
				ready = true
			case <-time.After(20 * time.Millisecond):
				stop("never")
			}
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"what a setup gives": {body: `var s *state
		t.Run("setup", func(t *testing.T) { s = newState(t.Fatal) })
		if !ok || s != nil && s.ready && mismatch { t.Error("no") }`,
		more: `type state struct { ready bool }
		func newState(stop func(...any)) *state {
			s := &state{}
			if _, err := load(); err != nil { stop(err) }
			s.ready = true
			return s
		}`},
	"a result by whether it failed": {body: `setups := map[string]bool{}
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			t.Cleanup(func() { setups[t.Name()] = !t.Failed() })
			if broken { report("no") }
		})
		if !ok || setups["TestParent/setup"] && mismatch { t.Error("no") }`},
	"a table of checks": {body: `passed := map[string]bool{}
		for _, c := range []struct { name string; check func(func(string, ...any)) }{
			{"a", func(report func(string, ...any)) { if broken { report("no") } }},
			{"b", func(report func(string, ...any)) { report2 := report; if value() != 3 { report2("got %d", value()) } }},
		} {
			t.Run(c.name, func(t *testing.T) {
				c.check(t.Errorf)
				if t.Failed() { return }
				passed[c.name] = true
			})
		}
		if len(passed) == 2 && mismatch || !ok { t.Error("no") }`},
	"a method value of a type parameter": {body: `n := 0
		t.Run("setup", func(t *testing.T) { n = need(t, value(), 3) })
		if n != 3 || mismatch { t.Error("no") }`,
		more: `func need[T interface{ Fatalf(string, ...any) }, V comparable](t T, got, want V) V {
			stop := t.Fatalf
			if got != want { stop("got %v", got) }
			return got
		}`},
	"passed on by a method value": {body: `report := t.Error
		if !ok { report("a subtest failed") }
		if mismatch { report("its own") }`},
	"passed on by a method value after another": {body: `stop := t.FailNow
		t.Run("loads", func(t *testing.T) { if _, err := load(); err != nil { t.Fatal(err) } })
		if t.Failed() { stop() }
		if mismatch { stop() }`},
	"a check of several values": {body: `a, b := 0, 0
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			x, err := load()
			y := value()
			if err != nil || y != 3 { report("%v, %d", err, y); return }
			a, b = x, y
		})
		if a+b != 6 || mismatch { t.Error("no") }`},
	"a subtest that asks another": {body: `ready := false
		t.Run("outer", func(t *testing.T) {
			report := t.Error
			if !t.Run("inner", func(t *testing.T) { stop := t.Fatal; if broken { stop("no") } }) {
				report("inner failed")
				return
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"told by what the check asked": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			bad := value() > 3
			if bad { t.Error("no") }
			ready = !bad
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"told by what the check asked, the other way round": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			got := value()
			if !(got <= 3) { t.Error("no") }
			ready = 3 >= got
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"told by what one side of the check asked": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			got, err := load()
			if err != nil || got < 1 { t.Error("no") }
			if got < 1 { return }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a list of functions": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			ways := []func(...any){t.Log, t.Error}
			if _, err := load(); err != nil {
				for _, say := range ways { say(err) }
				return
			}
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"steps with errors": {body: `at := ""
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			for _, step := range []struct { name string; do func() error }{
				{"first", func() error { return nil }},
				{"second", func() error { _, err := load(); return err }},
				{"third", func() error { return nil }},
			} {
				if err := step.do(); err != nil {
					report("%s: %v", step.name, err)
					return
				}
				at = step.name
			}
		})
		if !ok || at == "third" && mismatch { t.Error("no") }`},
	"a parent that reports in a deferred function": {body: `n := 0
		report := t.Error
		defer func() {
			if n != 3 || mismatch { report("no") }
		}()
		t.Run("setup", func(t *testing.T) {
			stop := t.Fatal
			got, err := load()
			if err != nil { stop(err) }
			n = got
		})`},
	"a parent's helper by a value and its own": {body: `n, own := 0, 3
		if mismatch { own = 4 }
		t.Run("setup", func(t *testing.T) { got := value(); same(t.Errorf, got, 3); n = got })
		same(t.Errorf, n, 3)
		same(t.Errorf, own, 3)`,
		more: `func same(report func(string, ...any), got, want int) { if got != want { report("got %d", got) } }`},
	"two subtests, one method value each": {body: `a, b := false, false
		t.Run("a", func(t *testing.T) { report := t.Error; if broken { report("no"); return }; a = true })
		t.Run("b", func(t *testing.T) { report := t.Error; if value() != 3 { report("no") } else { b = true } })
		if a && b && mismatch || !ok { t.Error("no") }`},
	"a type switch": {body: `kind := ""
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			var got any = 3
			if broken { got = errors.New("no") }
			switch got := got.(type) {
			case error:
				report("no: %v", got)
			case int:
				kind = "int"
			}
		})
		if !ok || kind == "int" && mismatch { t.Error("no") }`},
	"a wrapper that counts": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			c := &counting{T: t}
			if _, err := load(); err != nil { c.Errorf("no: %v", err) }
			if c.n > 0 { return }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `type counting struct { *testing.T; n int }
		func (c *counting) Errorf(format string, args ...any) { c.n++; c.T.Errorf(format, args...) }`},
	"a method that passes on whether": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			is := asserts{t.Errorf}
			ready = is.equal(value(), 3) && is.none(func() error { _, err := load(); return err }())
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `type asserts struct { report func(string, ...any) }
		func (a asserts) equal(got, want int) bool {
			if got == want { return true }
			a.report("got %d", got)
			return false
		}
		func (a asserts) none(err error) bool {
			if err == nil { return true }
			a.report("no: %v", err)
			return false
		}`},
	"a closure kept for later": {body: `var later []func()
		ready := false
		t.Run("setup", func(t *testing.T) {
			later = append(later, func() { ready = true })
			if broken { later = nil; t.Fatal("no") }
		})
		for _, do := range later { do() }
		if !ok || ready && mismatch { t.Error("no") }`},
	"a failure by a name in a package": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if broken { stopNow(t); return }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`,
		more: `var stopNow = (*testing.T).FailNow`},
	"a failure by an embedded function": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			do := struct{ fail func() }{t.Fail}
			if broken { do.fail(); return }
			ready = true
		})
		if !ok || (ready && mismatch) { t.Error("no") }`},
	"a value by its address": {body: `n := 0
		at := &n
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			got := value()
			if got != 3 { report("got %d", got) }
			*at = got
		})
		if n != 3 || mismatch { t.Error("no") }`},
	"a channel closed when done": {body: `ready := make(chan struct{})
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			if broken { report("no"); return }
			close(ready)
		})
		select {
		case <-ready: if mismatch { t.Error("no") }
		default: if !ok { t.Error("a subtest") }
		}`},
	"only passed on, with a message by a function": {body: setsReady + `
		complain := func(report func(string, ...any)) { report("not ready: %v", ready) }
		if !ready { complain(t.Errorf) }
		if mismatch { complain(t.Fatalf) }`},
	"a value by another map's name": {body: `results := map[string]int{}
		t.Run("setup", func(t *testing.T) {
			report, into := t.Errorf, results
			got := value()
			if got != 3 { report("got %d", got) }
			into["a"] = got
		})
		if results["a"] != 3 || mismatch { t.Error("no") }`},
	"a value that a helper writes by an address": {body: `n := 0
		t.Run("setup", func(t *testing.T) { compute(t, &n) })
		if n != 3 || mismatch { t.Error("no") }`,
		more: `func compute(t *testing.T, into *int) {
			got := value()
			if got != 3 { t.Errorf("got %d", got) }
			*into = got
		}`},
	"a value given to a function that keeps it": {body: `var got int
		save := func(n int) { got = n }
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			n := value()
			if n != 3 { report("got %d", n) }
			save(n)
		})
		if got != 3 || mismatch { t.Error("no") }`},
	"a helper that gives a value and whether": {body: `var names []string
		t.Run("setup", func(t *testing.T) {
			got, good := collect(t.Error)
			if !good { return }
			names = got
		})
		if !ok || len(names) == 2 && mismatch { t.Error("no") }`,
		more: `func collect(report func(...any)) ([]string, bool) {
			r, err := fetch()
			if err != nil { report("no", err); return nil, false }
			return []string{r.body, "b"}, true
		}`},
	"a state that a literal's failure leaves": {body: `const ( off = iota; on )
		state := off
		t.Run("setup", func(t *testing.T) {
			fail := func() { t.Helper(); t.FailNow() }
			if _, err := load(); err != nil { fail() }
			state = on
		})
		switch {
		case !ok: t.Error("a subtest")
		case state == on && mismatch: t.Error("its own")
		}
		if state == on && mismatch { t.Error("again") }`},
	"a method value chosen by a flag": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			strict := true
			say := t.Logf
			if strict { say = t.Errorf }
			if _, err := load(); err != nil {
				say("no: %v", err)
				return
			}
			ready = true
		})
		if !ok || (ready && mismatch) { t.Error("no") }`},
	"a method value on both sides": {body: `report := t.Errorf
		ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			if broken { report("setup %s", "failed"); return }
			ready = true
		})
		if !ok || (ready && mismatch) { report("guard") }`},
	"a method value under a lock": {body: `var mu sync.Mutex
		ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			mu.Lock()
			defer mu.Unlock()
			if broken { report("no"); return }
			ready = true
		})
		mu.Lock()
		defer mu.Unlock()
		if !ok || (ready && mismatch) { t.Error("guard") }`},
	"a method value kept by a suite": {body: `s := &fixture{}
		t.Run("setup", s.setup)
		if !ok || s.count == 3 && mismatch { t.Error("guard") }`,
		more: `type fixture struct { report func(string, ...any); count int }
		func (s *fixture) setup(t *testing.T) {
			s.report = t.Errorf
			got, err := load()
			if err != nil { s.report("no: %v", err); return }
			s.count = got
		}`},
	"an error wrapped and kept": {body: `var last error
		n := 0
		t.Run("setup", func(t *testing.T) {
			stop := t.Fatal
			got, err := load()
			if err != nil { last = errors.Join(err, errors.New("setup")); stop(last) }
			n = got
		})
		if last != nil || n != 3 || mismatch { t.Error("guard", last) }`},
	"a loop that tries again": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			var err error
			for range 3 {
				if _, err = load(); err == nil { ready = true; break }
			}
			if err != nil { report("no: %v", err) }
		})
		if !ok || (ready && mismatch) { t.Error("guard") }`},
	"a loop until a time, by t itself": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			for end := time.Now().Add(20 * time.Millisecond); time.Now().Before(end); time.Sleep(time.Millisecond) {
				if !broken { ready = true; return }
			}
			t.Fatal("never")
		})
		if !ready || mismatch { t.Error("guard") }`},
	"a loop until a time": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			for end := time.Now().Add(20 * time.Millisecond); time.Now().Before(end); time.Sleep(time.Millisecond) {
				if !broken { ready = true; return }
			}
			report("never")
		})
		if !ok || (ready && mismatch) { t.Error("guard") }`},
	"a slice filled in part": {body: `results := make([]bool, 2)
		t.Run("setup", func(t *testing.T) {
			report := t.Error
			for i := range results {
				if broken && i == 1 { report("no"); break }
				results[i] = true
			}
		})
		if !ok || (results[0] && results[1] && mismatch) { t.Error("guard") }`},
	"a count beside the failing call": {body: `failed := 0
		t.Run("setup", func(t *testing.T) {
			report := func(m string) { failed++; t.Error(m) }
			if broken { report("no") }
		})
		if failed > 0 || mismatch { t.Error("guard") }`},
	"a count beside the failing call, denied": {body: `failed := 0
		t.Run("setup", func(t *testing.T) {
			report := func(m string) { failed++; t.Error(m) }
			if broken { report("no") }
		})
		if !ok || failed == 0 && mismatch { t.Error("guard") }`},
	"a failure put off": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			if broken {
				defer t.Error("no")
			} else {
				ready = true
			}
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a failure as the last thing to do": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			problem := ""
			defer func() {
				if problem != "" { t.Error(problem) }
			}()
			if broken { problem = "no"; return }
			ready = true
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a cleanup that reports": {body: `closed := false
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			t.Cleanup(func() {
				if _, err := load(); err != nil {
					report("no: %v", err)
					return
				}
				closed = true
			})
		})
		if !ok || closed && mismatch { t.Error("no") }`},
	"a check in a condition": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			report := t.Errorf
			check := func(good bool) bool { if !good { report("no") }; return good }
			if check(!broken) { ready = true }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
	"a check in a condition, passed on": {body: `ready := false
		t.Run("setup", func(t *testing.T) {
			no := func(why string) bool { t.Error(why); return false }
			if !broken || no("not ready") { ready = true }
		})
		if !ok || ready && mismatch { t.Error("no") }`},
}

func TestParentCountsAsItsControlDoes(t *testing.T) {
	const groups = 4
	names := slices.Sorted(maps.Keys(controls))
	for _, mismatch := range []string{"", "1"} {
		for group := range groups {
			t.Run(fmt.Sprintf("mismatch %s, group %d", mismatch, group), func(t *testing.T) {
				t.Parallel()
				var some []string
				for i := group; i < len(names); i += groups {
					some = append(some, names[i])
				}
				countAsControls(t, some, "MISMATCH="+mismatch)
			})
		}
	}
}

func countAsControls(t *testing.T, names []string, setting string) {
	dir := t.TempDir()
	write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
	write(t, dir, "help/help.go", "package help\n\nimport \"testing\"\n\nfunc Verify(t *testing.T, n int, bad bool) {\nif n != 1 || (n == 1 && bad) {\nt.Error(\"no\")\n}\n}\n")
	write(t, dir, "plain/plain.go", "package plain\n\ntype T interface{ Errorf(string, ...any) }\n\nfunc Equal(t T, got, want int) bool {\nif got != want {\nt.Errorf(\"got %d\", got)\n}\nreturn got == want\n}\n")
	for i, name := range names {
		write(t, dir, "p"+strconv.Itoa(i)+"/a_test.go", controlled(controls[name].body, controls[name].more))
	}
	control := map[string]bool{}
	for _, suite := range suitesOf(t, controlReport(t, dir, setting)) {
		for _, c := range suite.Cases {
			parent := parentOf(names, suite.Name)
			if c.failed() && !strings.HasPrefix(parent, c.Name) {
				t.Errorf("%s: %s fails in the control:\n%s", suite.Name, c.Name, c.Failure.Text)
			}
			if c.Name == parent {
				control[suite.Name] = c.failed()
			}
		}
	}
	data, alone, _ := judgedWith(t, dir, []string{"BROKEN=1", setting}, "-ldflags=-s -w")
	judged := 0
	for _, suite := range suitesOf(t, data) {
		i, err := strconv.Atoi(trimPackage(suite.Name))
		if err != nil {
			continue
		}
		judged++
		failures, err := independent(slices.DeleteFunc(suite.Cases, func(c junitCase) bool { return !c.failed() }),
			func() ([]junitSuite, error) { return suitesOf(t, alone), nil })
		if err != nil {
			t.Errorf("%s (%s): %v", names[i], suite.Name, err)
			continue
		}
		counted := slices.ContainsFunc(failures, func(f failure) bool { return f.name == parentOf(names, suite.Name) })
		if want, ok := control[suite.Name]; !ok || counted != want {
			t.Errorf("%s (%s): the parent counts %v, want %v (control %v)", names[i], suite.Name, counted, want, ok)
		}
	}
	if judged != len(names) {
		t.Errorf("judged %d of %d", judged, len(names))
	}
}

func parentOf(names []string, suite string) string {
	i, err := strconv.Atoi(trimPackage(suite))
	if err != nil || controls[names[i]].parent == "" {
		return "TestParent"
	}
	return controls[names[i]].parent
}

func trimPackage(name string) string { return strings.TrimPrefix(name, "scratch/p") }

// controlReport is the JUnit file of the tests with every subtest passing.
func controlReport(t *testing.T, dir string, env ...string) []byte {
	t.Helper()
	file := filepath.Join(t.TempDir(), "junit.xml")
	cmd := scratchGo(dir, "run", "gotest.tools/gotestsum@v1.13.0", "--junitfile", file, "--packages", "./...", "--", "-count=1")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	report, readErr := os.ReadFile(file)
	if readErr != nil {
		t.Fatalf("%v, %v\n%s", err, readErr, out)
	}
	return report
}
