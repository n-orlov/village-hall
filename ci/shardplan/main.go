// Command shardplan cuts the test suite into the shards of ci/shards.json from
// the JUnit files of a named build (docs/ci.md "The shard plan"):
//
//	go run ./ci/shardplan -junit <dir> -build "main #142" [-out ci/shards.json]
//
// The members are what the checkout holds: every Go package, every feature file
// (once per database leg) and every e2e spec file. The JUnit files give their
// times; a member with none gets defaultSeconds. Shards are cut to
// targetSeconds, and a member above it is a shard alone.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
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
}

func parseOptions(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("shardplan", flag.ContinueOnError)
	fs.StringVar(&o.repo, "repo", ".", "the checkout whose members are planned")
	fs.StringVar(&o.junit, "junit", "", "directory holding the build's JUnit files")
	fs.StringVar(&o.build, "build", "", "the build the JUnit files are from, recorded in the plan")
	fs.StringVar(&o.out, "out", "ci/shards.json", "the plan file, relative to -repo")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if o.junit == "" || o.build == "" || fs.NArg() != 0 {
		return o, errors.New("usage: shardplan -junit <dir> -build <name> [-repo <dir>] [-out <file>]")
	}
	return o, nil
}

func run(args []string, stdout io.Writer) error {
	o, err := parseOptions(args)
	if err != nil {
		return err
	}
	times, err := readTimings(o.junit)
	if err != nil {
		return err
	}
	members, err := readMembers(o.repo, times)
	if err != nil {
		return err
	}
	plan := cutPlan(o.build, members)
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	out := o.out
	if !filepath.IsAbs(out) {
		out = filepath.Join(o.repo, out)
	}
	if err := os.WriteFile(out, append(data, '\n'), 0o644); err != nil { //nolint:gosec // G306: the plan is a committed file, readable like the rest of the checkout
		return err
	}
	_, err = fmt.Fprintf(stdout, "shardplan: %d shards from %s written to %s\n", len(plan.Shards), o.build, out)
	return err
}
