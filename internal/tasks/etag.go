package tasks

import (
	"errors"
	"strings"
	"time"

	"github.com/n-orlov/village-hall/internal/store"
)

// ErrStale is a conditional edit whose If-Match no longer names the task's
// updated_at: somebody changed the task since the caller read it.
var ErrStale = errors.New("task changed since you read it")

// StaleError is the refusal of a conditional edit of the task Ref. It satisfies
// errors.Is(err, ErrStale).
type StaleError struct{ Ref string }

// Error is the sentence to show the caller.
func (e StaleError) Error() string { return "task " + e.Ref + " changed since you read it" }

// Is makes errors.Is(err, ErrStale) true for every StaleError.
func (e StaleError) Is(target error) bool { return target == ErrStale }

// touchSQL is the assignment every write to a task makes to updated_at, the
// task's version: the instant of the write, or one millisecond past the stored
// value when the stored value is not before that instant. The stored precision is
// one millisecond, so without the second branch two committed writes inside one
// millisecond would leave the version where it was, and an If-Match read between
// them would still match. It takes the arguments of touchArgs and works on both
// dialects (a CASE, not MAX or GREATEST).
const touchSQL = `updated_at = CASE WHEN updated_at >= ? THEN updated_at + 1 ELSE ? END`

// touchArgs are the two arguments of touchSQL for a write at now.
func touchArgs(now time.Time) []any {
	ms := store.EncodeTime(now)
	return []any{ms, ms}
}

// ETag is the validator of a task whose updated_at is t: the timestamp exactly
// as a task document carries it in its JSON, quoted.
func ETag(t time.Time) string {
	return t.Format(`"` + time.RFC3339Nano + `"`)
}

// Matches reports whether an If-Match header value names a task last updated
// at t. The whole value, surrounding spaces aside, must be the task's ETag, the
// bare timestamp it quotes, or `*`. A list of tags is not one of those, so it
// matches nothing even when one of its members is the current ETag or `*`.
func Matches(ifMatch string, t time.Time) bool {
	value := strings.TrimSpace(ifMatch)
	tag := ETag(t)
	return value == "*" || value == tag || value == strings.Trim(tag, `"`)
}
