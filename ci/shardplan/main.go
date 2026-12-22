// Command shardplan cuts the test suite into the shards of ci/shards.json from
// the JUnit files of a named build (docs/ci.md "The shard plan"):
//
//	go run ./ci/shardplan -junit <dir> -build "main #142" [-out ci/shards.json]
//
// The members are what the checkout holds: every Go package, every feature file
// (once per database leg) and every e2e spec file. The JUnit files give their
// times; a member with none gets defaultSeconds. Shards are cut to
// targetSeconds, and a member above it is a shard alone, except a spec file,
// which is split by test title (split.go).
//
//	go run ./ci/shardplan -select <shard id> -list <file> [-out ci/shards.json]
//
// writes the Playwright test list of a part of a split spec to <file> and
// prints the flag to pass it with; a shard that runs its files whole gets
// neither.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	targetSeconds  = 240.0
	defaultSeconds = 60.0
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "shardplan:", err)
		os.Exit(1)
	}
}

type options struct {
	repo, junit, build, out string
	selectID, list          string
}

func parseOptions(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("shardplan", flag.ContinueOnError)
	flags.StringVar(&o.repo, "repo", ".", "the checkout whose members are planned")
	flags.StringVar(&o.junit, "junit", "", "directory holding the build's JUnit files")
	flags.StringVar(&o.build, "build", "", "the build the JUnit files are from, recorded in the plan")
	flags.StringVar(&o.out, "out", "ci/shards.json", "the plan file, relative to -repo")
	flags.StringVar(&o.selectID, "select", "", "write the test list of this shard of the plan instead of planning")
	flags.StringVar(&o.list, "list", "", "the file -select writes the test list to")
	if err := flags.Parse(args); err != nil {
		return o, err
	}
	planning := o.selectID == ""
	if (planning && (o.junit == "" || o.build == "")) || flags.NArg() != 0 {
		return o, errors.New("usage: shardplan -junit <dir> -build <name> [-repo <dir>] [-out <file>]\n" +
			"       shardplan -select <shard id> -list <file> [-repo <dir>] [-out <file>]")
	}
	return o, nil
}

func loadPlan(path string) (Plan, error) {
	var p Plan
	data, err := os.ReadFile(path) //nolint:gosec // G304: the plan file is the tool's own command-line argument
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return p, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

// pinnedIn is the pinned list of the plan already at path, empty when there is
// none.
func pinnedIn(path string) ([]Pin, error) {
	old, err := loadPlan(path)
	if errors.Is(err, fs.ErrNotExist) {
		return []Pin{}, nil
	}
	if err != nil {
		return nil, err
	}
	if old.Pinned == nil {
		return []Pin{}, nil
	}
	return old.Pinned, nil
}

func run(args []string, stdout io.Writer) error {
	o, err := parseOptions(args)
	if err != nil {
		return err
	}
	out := o.out
	if !filepath.IsAbs(out) {
		out = filepath.Join(o.repo, out)
	}
	if o.selectID != "" {
		return printSelection(o, out, stdout)
	}
	return writePlan(o, out, stdout)
}

// printSelection writes a shard's test list and prints the flag that takes it,
// and does neither for a shard that runs its files whole.
func printSelection(o options, plan string, stdout io.Writer) error {
	flag, err := writeSelection(plan, o.selectID, o.list)
	if err != nil || flag == "" {
		return err
	}
	_, err = fmt.Fprintln(stdout, flag)
	return err
}

// writePlan cuts the plan from the build's timings into the file out.
func writePlan(o options, out string, stdout io.Writer) error {
	times, err := readTimings(o.junit)
	if err != nil {
		return err
	}
	members, err := readMembers(o.repo, times)
	if err != nil {
		return err
	}
	plan := cutPlan(o.build, members)
	if plan.Pinned, err = pinnedIn(out); err != nil {
		return err
	}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false) // test titles hold "<" and "&"
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(plan); err != nil {
		return err
	}
	if err := os.WriteFile(out, data.Bytes(), 0o644); err != nil { //nolint:gosec // G306: the plan is a committed file, readable like the rest of the checkout
		return err
	}
	_, err = fmt.Fprintf(stdout, "shardplan: %d shards from %s written to %s\n", len(plan.Shards), o.build, out)
	return err
}
