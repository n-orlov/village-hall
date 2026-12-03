package api

import (
	"os"
	"strings"
	"testing"
)

// leaseReadDescriptions returns the published description of each lease read:
// the two operations and the state of the Lease schema (SPEC 4.4, 5.1, 6.5).
func leaseReadDescriptions(t *testing.T) map[string]string {
	t.Helper()
	doc, err := JSON()
	if err != nil {
		t.Fatal(err)
	}
	dig := func(from any, keys ...string) map[string]any {
		cur, _ := from.(map[string]any)
		for _, k := range keys {
			if cur == nil {
				t.Fatalf("the document has no %v", keys)
			}
			cur, _ = cur[k].(map[string]any)
		}
		if cur == nil {
			t.Fatalf("the document has no %v", keys)
		}
		return cur
	}
	desc := func(m map[string]any) string {
		s, _ := m["description"].(string)
		return strings.Join(strings.Fields(s), " ")
	}
	return map[string]string{
		"GET /api/v1/leases":       desc(dig(doc, "paths", "/api/v1/leases", "get")),
		"GET /api/v1/leases/{ref}": desc(dig(doc, "paths", "/api/v1/leases/{ref}", "get")),
		"Lease.state":              desc(dig(doc, "components", "schemas", "Lease", "properties", "state")),
	}
}

// A lease read answers by the effective state at the request instant. Recording
// the due expiry is a side effect: no description may say the read expires the
// leases before it answers, which would make the answer wait on that record.
func TestLeaseReadsAreDescribedByEffectiveStateNotByTheExpiryRecord(t *testing.T) {
	for name, text := range leaseReadDescriptions(t) {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(text, "instant of the request") {
				t.Errorf("does not say the answer is judged at the instant of the request: %q", text)
			}
			if !strings.Contains(text, "whether or not its expiry is recorded yet") {
				t.Errorf("does not say the answer is the same whether or not the expiry is recorded: %q", text)
			}
			for _, bad := range []string{"after expiring", "expires the leases", "expired before the read"} {
				if strings.Contains(text, bad) {
					t.Errorf("describes the read as requiring the expiry record (%q): %q", bad, text)
				}
			}
		})
	}
}

// Both reads say how each database behaves while an expiry is uncommitted:
// PostgreSQL does not wait for it, SQLite waits for the one writer connection.
func TestLeaseReadsDescribeThePostgresNoWaitAndTheSQLiteWriterWait(t *testing.T) {
	d := leaseReadDescriptions(t)
	for _, op := range []string{"GET /api/v1/leases", "GET /api/v1/leases/{ref}"} {
		text := d[op]
		if !strings.Contains(text, "On PostgreSQL it does not wait for") {
			t.Errorf("%s does not state the PostgreSQL no-wait read: %q", op, text)
		}
		if !strings.Contains(text, "on SQLite it waits for the one writer connection") {
			t.Errorf("%s does not state the SQLite writer wait: %q", op, text)
		}
	}
}

// The generated TypeScript schema is checked in beside the document, so the
// published text reaches client code too.
func TestGeneratedClientCarriesTheEffectiveStateDescriptions(t *testing.T) {
	raw, err := os.ReadFile("../web/src/lib/api/schema.d.ts")
	if err != nil {
		t.Fatal(err)
	}
	ts := string(raw)
	if strings.Contains(ts, "Reads one lease by `L<n>` ref (either letter case) or ULID, after expiring") ||
		strings.Contains(ts, "A page of leases, oldest first, after expiring") {
		t.Error("the generated client still describes a lease read as expiring first")
	}
	if got := strings.Count(ts, "judged live or expired at the instant of the request"); got != 2 {
		t.Errorf("the generated client carries the effective-state description %d times, want 2 (list and detail)", got)
	}
}
