package features

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing/fstest"

	gherkin "github.com/cucumber/gherkin/go/v42"
	messages "github.com/cucumber/messages/go/v34"
)

// Godog's ":<line>" picks a scenario by its own line, so it can take a scenario
// outline only whole. A selector may also name the line of one example row (the
// second opinion of a failed row, ci/shardmerge -second): godog is then given
// the outline's line, and reads the file with the outline's other rows blanked.
// The path, the line numbers and the scenario's identity in the reports stay.

// selectRows resolves the row selectors among paths, files of the directory dir.
// It returns the paths to hand godog and the file system it reads them from,
// nil when no path names a row.
func selectRows(dir fs.FS, paths []string) ([]string, fs.FS, error) {
	outlines := map[string]map[int64]*outline{} // by file and line
	var out []string
	chosen := map[*outline][]int64{}
	whole := map[*outline]bool{}
	for _, path := range paths {
		file, line, ok := splitLine(path)
		if !ok {
			out = append(out, path)
			continue
		}
		byLine := outlines[file]
		if byLine == nil {
			var err error
			if byLine, err = outlinesOf(dir, file); err != nil {
				return nil, nil, err
			}
			outlines[file] = byLine
		}
		o := byLine[line]
		switch {
		case o == nil:
			out = append(out, path)
			continue
		case line == o.line:
			whole[o] = true
		default:
			chosen[o] = append(chosen[o], line)
		}
		if at := file + ":" + strconv.FormatInt(o.line, 10); !slices.Contains(out, at) {
			out = append(out, at)
		}
	}
	blanked := map[string][]int64{}
	for o, rows := range chosen {
		if whole[o] {
			continue
		}
		for _, row := range o.rows {
			if !slices.Contains(rows, row) {
				blanked[o.file] = append(blanked[o.file], row)
			}
		}
	}
	if len(chosen) == 0 {
		return out, nil, nil
	}
	overlay, err := blankLines(dir, blanked)
	return out, overlay, err
}

func splitLine(path string) (string, int64, bool) {
	i := strings.LastIndex(path, ".feature:")
	if i < 0 {
		return path, 0, false
	}
	line, err := strconv.ParseInt(path[i+len(".feature:"):], 10, 64)
	return path[:i+len(".feature")], line, err == nil
}

// An outline is a scenario with example rows.
type outline struct {
	file string
	line int64
	rows []int64
}

// outlinesOf is the outlines of a feature file, each under its own line and
// under each of its rows'.
func outlinesOf(dir fs.FS, file string) (map[int64]*outline, error) {
	data, err := fs.ReadFile(dir, file)
	if err != nil {
		return nil, err
	}
	doc, err := gherkin.ParseGherkinDocument(bytes.NewReader(data), (&messages.Incrementing{}).NewId)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	byLine := map[int64]*outline{}
	for _, s := range scenariosOf(doc.Feature) {
		o := &outline{file: file, line: s.Location.Line}
		for _, examples := range s.Examples {
			for _, row := range examples.TableBody {
				o.rows = append(o.rows, row.Location.Line)
				byLine[row.Location.Line] = o
			}
		}
		if len(o.rows) > 0 {
			byLine[o.line] = o
		}
	}
	return byLine, nil
}

// scenariosOf is every scenario of a feature, those under a Rule too.
func scenariosOf(f *messages.Feature) []*messages.Scenario {
	if f == nil {
		return nil
	}
	var out []*messages.Scenario
	for _, child := range f.Children {
		if child.Scenario != nil {
			out = append(out, child.Scenario)
		}
		if child.Rule == nil {
			continue
		}
		for _, inRule := range child.Rule.Children {
			if inRule.Scenario != nil {
				out = append(out, inRule.Scenario)
			}
		}
	}
	return out
}

// overlay is a directory with some files replaced.
type overlay struct {
	files fstest.MapFS
	dir   fs.FS
}

func (o overlay) Open(name string) (fs.File, error) {
	if _, ok := o.files[name]; ok {
		return o.files.Open(name)
	}
	return o.dir.Open(name)
}

// blankLines is dir with the lines of each file emptied: an empty line in an
// Examples table is no row, and every other line keeps its number.
func blankLines(dir fs.FS, blanked map[string][]int64) (fs.FS, error) {
	o := overlay{files: fstest.MapFS{}, dir: dir}
	for file, lines := range blanked {
		data, err := fs.ReadFile(dir, file)
		if err != nil {
			return nil, err
		}
		text := strings.Split(string(data), "\n")
		for _, line := range lines {
			text[line-1] = ""
		}
		o.files[file] = &fstest.MapFile{Data: []byte(strings.Join(text, "\n"))}
	}
	return o, nil
}

// featureDir is this package's directory, what godog reads its paths from.
func featureDir() fs.FS { return os.DirFS(".") }
