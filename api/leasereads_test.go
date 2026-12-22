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
		// A "/" is a level to `go test`: the second path would run only with the first.
		t.Run(strings.ReplaceAll(name, "/", "_"), func(t *testing.T) {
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
// PostgreSQL skips a locked due row without waiting, SQLite waits for the one
// writer connection only when the read finds a due lease to record.
func TestLeaseReadsDescribeThePostgresSkipAndTheSQLiteConditionalWriterWait(t *testing.T) {
	d := leaseReadDescriptions(t)
	for _, op := range []string{"GET /api/v1/leases", "GET /api/v1/leases/{ref}"} {
		text := d[op]
		if !strings.Contains(text, "On PostgreSQL the attempt skips a due lease another transaction has locked, without waiting for it") {
			t.Errorf("%s does not state that PostgreSQL skips a locked due row without waiting: %q", op, text)
		}
		if !strings.Contains(text, "On SQLite a read waits for the one writer connection only when it finds a due lease to record") {
			t.Errorf("%s does not state that the SQLite writer wait happens only on a due lease: %q", op, text)
		}
	}
}

// Recording is an attempt, not a guarantee of every successful read: the two
// operations say so, and none of the three texts says the read records the
// expiry as a fact, or that a read waits for the writer without qualification.
func TestLeaseReadsDescribeRecordingAsAnAttemptNotAGuarantee(t *testing.T) {
	d := leaseReadDescriptions(t)
	for _, op := range []string{"GET /api/v1/leases", "GET /api/v1/leases/{ref}"} {
		text := d[op]
		if !strings.Contains(text, "attempts to record the due expir") {
			t.Errorf("%s does not say the read attempts to record the due expiries: %q", op, text)
		}
		if !strings.Contains(text, "does not promise that it did") {
			t.Errorf("%s does not say the attempt is not a promise: %q", op, text)
		}
	}
	for name, text := range d {
		for _, bad := range []string{
			"The read records", "each read records", "every read records", "waits for the one writer connection first",
			"does not wait for that uncommitted expiry", "does not wait for an expiry another",
		} {
			if strings.Contains(text, bad) {
				t.Errorf("%s states the unconditional wording %q: %q", name, bad, text)
			}
		}
	}
}

// The answer stays the effective state at the request instant, and the
// description of the answer never makes it depend on the attempt's outcome.
func TestLeaseReadAnswerIsStatedIndependentlyOfTheRecordingOutcome(t *testing.T) {
	d := leaseReadDescriptions(t)
	for _, op := range []string{"GET /api/v1/leases", "GET /api/v1/leases/{ref}"} {
		if !strings.Contains(d[op], "its answer never depends on that record") {
			t.Errorf("%s does not say the answer is independent of the record: %q", op, d[op])
		}
	}
	if text := d["Lease.state"]; strings.Contains(text, "attempt") || strings.Contains(text, "records the") {
		t.Errorf("the state schema describes the recording, not the effective state: %q", text)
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
	if got := strings.Count(ts, "attempts to record the due expir"); got != 2 {
		t.Errorf("the generated client carries the attempt wording %d times, want 2 (list and detail)", got)
	}
	if strings.Contains(ts, "The read records the") {
		t.Error("the generated client still says the read records the due expiries")
	}
}

// SPEC.md (4.4, 5.1, 6.5) states the same rule as the published descriptions:
// a lease read attempts to record the due expiries, PostgreSQL skips a locked
// due row, and SQLite waits for its writer only when the read finds a due lease.
// No passage may say a read waits for the writer, or expires leases, first and
// unconditionally.
func TestSpecStatesTheConditionalSQLiteLeaseReadWait(t *testing.T) {
	raw, err := os.ReadFile("../SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	spec := strings.Join(strings.Fields(string(raw)), " ")
	for _, want := range []string{
		"also attempts to record the due expiries first, without promising that it did",
		"On PostgreSQL that attempt skips a due lease another transaction has locked, without waiting for it",
		"a read waits for that writer only when it finds a due lease to record; a read that finds none answers at once even while another transaction holds the writer",
		"only a read that finds a due lease takes it to record the expiry (a read that finds none answers at once even while another transaction holds the writer)",
		"on SQLite a read waits for the one writer connection only when it finds a due lease to record",
	} {
		if !strings.Contains(spec, want) {
			t.Errorf("SPEC.md does not say %q", want)
		}
	}
	for _, stale := range []string{
		"it waits for the one writer connection first",
		"It also runs lazily first on every read",
		"reads still expire leases lazily",
		"the read first expires the due leases (§5.1)",
	} {
		if strings.Contains(spec, stale) {
			t.Errorf("SPEC.md still describes an unconditional lease-read expiry or writer wait: %q", stale)
		}
	}
}
