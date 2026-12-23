// control_test.go holds the decision on a parent to a control: the same tests run
// with every subtest passing. The parent counts beside its failed subtests when it
// fails there too, and not when it passes there.
package main

import (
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
)

var (
	broken   = os.Getenv("BROKEN") != ""
	mismatch = os.Getenv("MISMATCH") != ""
	_ = []any{errors.New, slices.Sort[[]int], strings.TrimSpace, sync.OnceFunc, time.Now, atomic.AddInt32, help.Verify}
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
}

func TestParentCountsAsItsControlDoes(t *testing.T) {
	names := slices.Sorted(func(yield func(string) bool) {
		for name := range controls {
			if !yield(name) {
				return
			}
		}
	})
	dir := t.TempDir()
	write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
	write(t, dir, "help/help.go", "package help\n\nimport \"testing\"\n\nfunc Verify(t *testing.T, n int, bad bool) {\nif n != 1 || (n == 1 && bad) {\nt.Error(\"no\")\n}\n}\n")
	for i, name := range names {
		write(t, dir, "p"+strconv.Itoa(i)+"/a_test.go", controlled(controls[name].body, controls[name].more))
	}
	for _, mismatch := range []string{"", "1"} {
		t.Run("mismatch "+mismatch, func(t *testing.T) {
			t.Parallel()
			setting := "MISMATCH=" + mismatch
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
			data, alone, _ := judgedWith(t, dir, []string{"BROKEN=1", setting})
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
		})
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
