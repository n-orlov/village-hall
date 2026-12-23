// Package help is a test helper in a package of its own.
package help

import (
	"fmt"
	"testing"
)

// Check fails the test unless ok.
func Check(t testing.TB, ok bool) {
	t.Helper()
	if !ok {
		t.Error("not ok")
	}
}

// Run runs a subtest that fails.
func Run(t *testing.T, name string) bool {
	return t.Run(name, func(t *testing.T) { t.Error("no") })
}

// Recorder counts what went wrong.
type Recorder struct{ bad int }

// NewRecorder is an empty one.
func NewRecorder() *Recorder { return &Recorder{} }

// Note counts a step unless it is ok.
func (r *Recorder) Note(ok bool) {
	if !ok {
		r.Bad()
	}
}

// Bad counts one.
func (r *Recorder) Bad() { r.bad++ }

// Count is how many there are.
func (r *Recorder) Count() int { return r.bad }

// Dump is the recorder to read.
func (r *Recorder) Dump() string { return fmt.Sprint("bad: ", r.bad) }
