package features

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// rememberETag keeps the ETag of the last answer for a later If-Match.
func (h *harness) rememberETag() error {
	tag := h.api.respHeader.Get("ETag")
	if tag == "" {
		return fmt.Errorf("the response has no ETag header (status %d, body %s)", h.status, h.api.body)
	}
	h.api.etag = tag
	return nil
}

// patchIfMatch patches a task with an If-Match header.
func (h *harness) patchIfMatch(ctx context.Context, ref, body, actor, value string) error {
	h.nextRequestCarries("If-Match", jsonQuotes(value))
	return h.sendTask(ctx, http.MethodPatch, "/api/v1/tasks/"+url.PathEscape(ref), body, actor)
}

// patchRememberedETag patches a task with the remembered ETag as If-Match.
func (h *harness) patchRememberedETag(ctx context.Context, ref, body, actor string) error {
	if h.api.etag == "" {
		return fmt.Errorf("no ETag was remembered")
	}
	return h.patchIfMatch(ctx, ref, body, actor, h.api.etag)
}

// patchRememberedETagIn patches a task with an If-Match value built from a
// template whose <etag> stands for the remembered ETag, so a scenario can send
// the current tag inside a list beside a stale tag or a *.
func (h *harness) patchRememberedETagIn(ctx context.Context, ref, body, actor, template string) error {
	if h.api.etag == "" {
		return fmt.Errorf("no ETag was remembered")
	}
	return h.patchIfMatch(ctx, ref, body, actor, strings.ReplaceAll(template, "<etag>", h.api.etag))
}

// patchRememberedETagLines patches a task with one If-Match field line per
// " | "-separated part of template, <etag> standing for the remembered ETag, so
// a scenario can send a list as separate header lines instead of one.
func (h *harness) patchRememberedETagLines(ctx context.Context, ref, body, actor, template string) error {
	if h.api.etag == "" {
		return fmt.Errorf("no ETag was remembered")
	}
	h.api.lines = http.Header{}
	for _, part := range strings.Split(template, " | ") {
		h.api.lines.Add("If-Match", jsonQuotes(strings.ReplaceAll(part, "<etag>", h.api.etag)))
	}
	return h.sendTask(ctx, http.MethodPatch, "/api/v1/tasks/"+url.PathEscape(ref), body, actor)
}

// etagIsUpdatedAt requires the ETag header to be the quoted text of a response path.
func (h *harness) etagIsUpdatedAt(path string) error {
	got, ok, err := h.responsePath(path)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("the response %s has no %q", h.api.body, path)
	}
	want := `"` + fieldText(got) + `"`
	if tag := h.api.respHeader.Get("ETag"); tag != want {
		return fmt.Errorf("the ETag header is %q, want %s (response %s)", tag, want, h.api.body)
	}
	return nil
}

// clockPastRememberedETag waits until the wall clock is a whole stored
// millisecond past the remembered ETag, so that a write now stamps a different
// updated_at (the store keeps milliseconds).
func (h *harness) clockPastRememberedETag(ctx context.Context) error {
	at, err := time.Parse(`"`+time.RFC3339Nano+`"`, h.api.etag)
	if err != nil {
		return fmt.Errorf("the remembered ETag %q is not a quoted timestamp: %w", h.api.etag, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !time.Now().After(at.Add(2 * time.Millisecond)) {
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("the clock never passed %s", at)
		}
		time.Sleep(time.Millisecond)
	}
	return nil
}

func registerTaskIfMatchSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Step(`^I remember the ETag of the response$`, h.rememberETag)
	sc.Step(`^I patch the task "([^"]*)" with body "([^"]*)" as actor "([^"]*)" with If-Match "([^"]*)"$`, h.patchIfMatch)
	sc.Step(`^I patch the task "([^"]*)" with body "([^"]*)" as actor "([^"]*)" with the remembered ETag as If-Match$`, h.patchRememberedETag)
	sc.Step(`^I patch the task "([^"]*)" with body "([^"]*)" as actor "([^"]*)" with If-Match "([^"]*)" holding the remembered ETag$`, h.patchRememberedETagIn)
	sc.Step(`^I patch the task "([^"]*)" with body "([^"]*)" as actor "([^"]*)" with the If-Match field lines "([^"]*)" holding the remembered ETag$`, h.patchRememberedETagLines)
	sc.Step(`^the response ETag is the quoted response path "([^"]*)"$`, h.etagIsUpdatedAt)
	sc.Step(`^the clock is past the remembered ETag$`, h.clockPastRememberedETag)
}
