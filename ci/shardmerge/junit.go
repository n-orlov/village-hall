package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The merged JUnit files, under the names ci/suite.sh gives them: what
// ci/pkgtime, ci/legcompare, ci/summary.sh, the Jenkins test report and
// ci/shardplan read.
const (
	goReport          = "junit-go.xml"
	goMerged          = "junit-merged/junit-go.xml"
	sqliteMerged      = "junit-merged/junit-features.xml"
	postgresMerged    = "junit-merged/junit-features-postgres.xml"
	sqliteGotestsum   = "junit-features-gotestsum.xml"
	postgresGotestsum = "junit-features-postgres-gotestsum.xml"
	e2eReport         = "junit-playwright.xml"
)

// report is one merged JUnit file: the <testsuite> elements of its inputs, each
// copied as it was written. Nothing is folded by name: every test is in one
// shard, and two tests of different shards may share a name.
type report struct {
	suites                           [][]byte
	tests, failures, errors, skipped int
	seconds                          float64
}

func (r *report) add(other report) {
	r.suites = append(r.suites, other.suites...)
	r.tests += other.tests
	r.failures += other.failures
	r.errors += other.errors
	r.skipped += other.skipped
	r.seconds += other.seconds
}

func (r *report) bytes() []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	fmt.Fprintf(&b, "<testsuites tests=\"%d\" failures=\"%d\" errors=\"%d\" skipped=\"%d\" time=\"%f\">\n",
		r.tests, r.failures, r.errors, r.skipped, r.seconds)
	for _, s := range r.suites {
		b.Write(s)
		b.WriteByte('\n')
	}
	b.WriteString("</testsuites>\n")
	return b.Bytes()
}

// reports are the merged files by name. A file no shard gave anything to is
// not written, so that its reader says the input is missing.
type reports map[string]*report

func (rs reports) add(r report, names ...string) {
	for _, name := range names {
		if rs[name] == nil {
			rs[name] = &report{}
		}
		rs[name].add(r)
	}
}

func (rs reports) write(dir string) error {
	for name, r := range rs {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(path, r.bytes(), 0o644); err != nil { //nolint:gosec // G306: a report the build publishes
			return err
		}
	}
	return nil
}

// mergeJUnit reads every shard's JUnit files. unreadable names, by shard id, a
// file that could not be read as JUnit: its tests are in no merged file.
func mergeJUnit(dir string, shards []shard) (rs reports, unreadable map[string]string) {
	rs, unreadable = reports{}, map[string]string{}
	for _, s := range shards {
		read := func(name string, scenarios bool) (report, bool) {
			r, err := readReport(filepath.Join(dir, name), scenarios)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				unreadable[s.ID] = fmt.Sprintf("%s cannot be read: %v", name, err)
			}
			return r, err == nil
		}
		switch s.Kind {
		case kindGo:
			if r, ok := read("junit-"+s.ID+".xml", false); ok {
				rs.add(r, goReport, goMerged)
			}
		case kindE2E:
			addE2E(rs, s.ID, read)
		default:
			addFeatures(rs, s, read)
		}
	}
	return rs, unreadable
}

type reader func(name string, scenarios bool) (report, bool)

// addE2E takes a spec shard's JUnit, or the partial one of a run that was cut.
func addE2E(rs reports, id string, read reader) {
	r, ok := read("junit-"+id+".xml", false)
	if !ok {
		r, ok = read("junit-"+id+"-partial.xml", false)
	}
	if ok {
		rs.add(r, e2eReport)
	}
}

// addFeatures takes a features shard's two views of its run. The leg's merged
// file holds Godog's own, one testcase to a scenario under its feature, so that
// ci/legcompare knows a scenario again whatever shard ran it on either leg; the
// gotestsum view stands in when Godog wrote none (a run killed before it ended).
func addFeatures(rs reports, s shard, read reader) {
	merged, gotestsum := sqliteMerged, sqliteGotestsum
	if s.Kind == kindPostgres {
		merged, gotestsum = postgresMerged, postgresGotestsum
	}
	subtests, hasSubtests := read("junit-"+s.ID+"-gotestsum.xml", false)
	if hasSubtests {
		rs.add(subtests, gotestsum)
	}
	scenarios, ok := read("junit-"+s.ID+".xml", true)
	if ok {
		if serial, ok := read("junit-"+s.ID+"-serial.xml", true); ok {
			scenarios.add(serial)
		}
		rs.add(scenarios, merged)
		return
	}
	if hasSubtests {
		rs.add(subtests, merged)
	}
}

// legal replaces what XML does not allow, which Playwright writes into a title,
// byte for byte, so that offsets in the result are offsets in the file.
func legal(data []byte) []byte {
	out := bytes.Clone(data)
	for i := 0; i < len(out); {
		r, size := utf8.DecodeRune(out[i:])
		switch {
		case r < 0x20 && r != '\t' && r != '\n' && r != '\r':
			out[i] = '?'
		case r == 0xFFFE || r == 0xFFFF:
			copy(out[i:], string(utf8.RuneError))
		}
		i += size
	}
	return out
}

// readReport reads a JUnit file. With scenarios, a testcase with no classname
// is given its suite's name, the feature, as one.
func readReport(path string, scenarios bool) (report, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: a shard's result in the named directory
	if err != nil {
		return report{}, err
	}
	return parseReport(legal(data), scenarios)
}

// scanner walks one JUnit file, cutting out its outermost <testsuite> elements.
type scanner struct {
	data      []byte
	scenarios bool
	out       report
	depth     int    // of <testsuite> elements
	from      int64  // where the open suite's bytes not yet copied start
	suite     []byte // the open suite as copied so far
	name      string // the open suite's name
	verdict   string // the open testcase's failing or skipping child
	root      bool
}

func parseReport(data []byte, scenarios bool) (report, error) {
	s := &scanner{data: data, scenarios: scenarios}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		at := dec.InputOffset()
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return report{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			s.start(t, at)
		case xml.EndElement:
			s.end(t, dec.InputOffset())
		}
	}
	if !s.root {
		return report{}, errors.New("not a JUnit file")
	}
	return s.out, nil
}

func attr(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func (s *scanner) start(t xml.StartElement, at int64) {
	switch t.Name.Local {
	case "testsuites":
		s.root = true
	case "testsuite":
		s.startSuite(t, at)
	case "testcase":
		s.startCase(t, at)
	case "failure", "error", "skipped":
		s.verdict = t.Name.Local
	}
}

func (s *scanner) startSuite(t xml.StartElement, at int64) {
	s.root = true
	s.depth++
	if s.depth > 1 {
		return
	}
	s.from, s.suite, s.name = at, nil, attr(t, "name")
	seconds, err := strconv.ParseFloat(attr(t, "time"), 64)
	if err == nil {
		s.out.seconds += seconds
	}
}

func (s *scanner) startCase(t xml.StartElement, at int64) {
	s.out.tests++
	s.verdict = ""
	if !s.scenarios || s.depth == 0 || attr(t, "classname") != "" {
		return
	}
	var name strings.Builder
	_ = xml.EscapeText(&name, []byte(s.name)) // a Builder takes every write
	after := at + int64(len("<testcase"))
	s.suite = append(s.suite, s.data[s.from:after]...)
	s.suite = append(s.suite, ` classname="`+name.String()+`"`...)
	s.from = after
}

func (s *scanner) end(t xml.EndElement, after int64) {
	switch t.Name.Local {
	case "testcase":
		s.count()
	case "testsuite":
		s.depth--
		if s.depth == 0 {
			s.out.suites = append(s.out.suites, append(s.suite, s.data[s.from:after]...))
		}
	}
}

func (s *scanner) count() {
	switch s.verdict {
	case "failure":
		s.out.failures++
	case "error":
		s.out.errors++
	case "skipped":
		s.out.skipped++
	}
	s.verdict = ""
}
