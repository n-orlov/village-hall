package tasks

import (
	"errors"
	"strings"
	"time"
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

// ETag is the validator of a task whose updated_at is t: the timestamp exactly
// as a task document carries it in its JSON, quoted.
func ETag(t time.Time) string {
	return t.Format(`"` + time.RFC3339Nano + `"`)
}

// Matches reports whether an If-Match header value names a task last updated
// at t: `*` standing alone as the whole value, or a comma-separated list of tags
// one of which equals the task's ETag, with or without the quotes. A `*` inside
// a list is not a tag and matches nothing.
func Matches(ifMatch string, t time.Time) bool {
	if strings.TrimSpace(ifMatch) == "*" {
		return true
	}
	tag := ETag(t)
	for _, token := range strings.Split(ifMatch, ",") {
		token = strings.TrimSpace(token)
		if token == tag || token == strings.Trim(tag, `"`) {
			return true
		}
	}
	return false
}
