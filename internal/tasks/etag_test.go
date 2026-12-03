package tasks

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestETagIsTheQuotedTimestampAsTheDocumentCarriesIt(t *testing.T) {
	for _, at := range []time.Time{
		time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		time.Date(2026, 1, 2, 3, 4, 5, 123000000, time.UTC),
		time.UnixMilli(1767323045007).UTC(),
	} {
		doc, err := json.Marshal(struct {
			UpdatedAt time.Time `json:"updated_at"`
		}{at})
		if err != nil {
			t.Fatal(err)
		}
		var back struct {
			UpdatedAt json.RawMessage `json:"updated_at"`
		}
		if err := json.Unmarshal(doc, &back); err != nil {
			t.Fatal(err)
		}
		if got := ETag(at); got != string(back.UpdatedAt) {
			t.Errorf("ETag(%v) = %s, the document carries %s", at, got, back.UpdatedAt)
		}
	}
}

func TestMatchesTakesOnlyTheWholeValueAsTheTagTheBareTimestampOrAStar(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 123000000, time.UTC)
	other := at.Add(time.Millisecond)
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{`"2026-01-02T03:04:05.123Z"`, true},
		{`2026-01-02T03:04:05.123Z`, true},
		{`*`, true},
		{` * `, true},
		{`"2026-01-02T03:04:05.124Z"`, false},
		{` "2026-01-02T03:04:05.123Z" `, true},
		{`"2026-01-01T00:00:00Z", "2026-01-02T03:04:05.123Z"`, false},
		{`"2026-01-02T03:04:05.123Z", "2026-01-01T00:00:00Z"`, false},
		{`"2026-01-02T03:04:05.123Z","2026-01-02T03:04:05.123Z"`, false},
		{`"2026-01-02T03:04:05.123Z", *`, false},
		{`"2026-01-01T00:00:00Z","2026-01-03T00:00:00Z"`, false},
		{``, false},
		{`nonsense`, false},
		{`"`, false},
		{`nonsense,*`, false},
		{`"2026-01-01T00:00:00Z", *`, false},
		{`*, "2026-01-02T03:04:05.123Z"`, false},
		{`*,*`, false},
		{"\t2026-01-02T03:04:05.123Z\r\n", true},
		{"\t\"2026-01-02T03:04:05.123Z\" ", true},
		{"\t*\n", true},
		{`W/"2026-01-02T03:04:05.123Z"`, false},
		{`"*"`, false},
		{`**`, false},
		{`2026-01-02T03:04:05.123000Z`, false},
		{`"2026-01-02T03:04:05.123Z`, false},
		{`2026-01-02T03:04:05.123Z"`, false},
	} {
		if got := Matches(tc.header, at); got != tc.want {
			t.Errorf("Matches(%q, %v) = %v, want %v", tc.header, at, got, tc.want)
		}
	}
	if Matches(ETag(at), other) {
		t.Errorf("the tag of %v matched a task updated at %v", at, other)
	}
}

func TestStaleErrorNamesTheTaskAndIsErrStale(t *testing.T) {
	err := error(StaleError{Ref: "aa-1"})
	if err.Error() != "task aa-1 changed since you read it" {
		t.Errorf("text %q", err.Error())
	}
	if !errors.Is(err, ErrStale) || errors.Is(err, ErrConflict) {
		t.Errorf("errors.Is: stale %v, conflict %v", errors.Is(err, ErrStale), errors.Is(err, ErrConflict))
	}
}
