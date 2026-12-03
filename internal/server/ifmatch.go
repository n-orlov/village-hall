package server

import (
	"net/http"
	"strings"
)

// ifMatchHeader is the conditional-edit header of PATCH /api/v1/tasks/{ref}.
const ifMatchHeader = "If-Match"

// foldIfMatch joins several If-Match field lines into one comma-separated line
// before next reads the request. RFC 9110 section 5.3 makes the two forms the
// same list, so a list sent as separate lines meets the same rule as one sent
// on a single line: it is not the task's ETag, so the edit is 409, never a 400
// from the generated binder, which accepts only one line per header.
func foldIfMatch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lines := r.Header.Values(ifMatchHeader); len(lines) > 1 {
			r = r.Clone(r.Context())
			r.Header.Set(ifMatchHeader, strings.Join(lines, ", "))
		}
		next.ServeHTTP(w, r)
	})
}
