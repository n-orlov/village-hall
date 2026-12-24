#!/bin/sh
# ci/summary.sh — renders a build's Markdown CI summary from one results
# directory (ci-results of a Jenkins build, or a ci/suite.sh output directory);
# the Jenkins build's "CI summary" page shows it (ci/jenkins-report.sh). Four
# sections come first, always in this order:
#
#   failures        what failed and why, with each thing's cause
#                   (ci/cause.sh --failures)
#   passed on a second node or on Playwright's retry
#   infrastructure retries   (ci/attempts-summary.sh)
#   timing          shard, node, tries, queue and run minutes, one row a unit
#
# A build that ran Perf has a "Perf gates" section after them, from
# perf-verdict.txt (ci/perf/judge's lines): every gate that breached or was not
# measured in any run, with what each run read, FAIL when it failed the build,
# advisory on a green Perf, unconfirmed while a run was still owed; and the
# verdict. The pass/fail/skip/flaky counts, the slowest packages and the coverage follow.
#
#   ci/summary.sh <ci/suite.sh output dir> > summary.md
#
# The first four read distributed/timing.md (the Jenkinsfile's table of tries),
# second-opinion-<shard>.tsv and the records ci/cause.sh names. The rest reads
# the files ci/suite.sh and ci/shard-merge.sh write:
#   junit-merged/junit-go.xml, junit-merged/junit-features.xml (or, in a
#   results dir written before junit-merged/ existed, the top-level
#   junit-go.xml, junit-features.xml)
#                                       — every <testcase> for the pass/fail/
#                                         skip counts, one test per distinct
#                                         test with its last attempt's
#                                         outcome, exactly as the Allure
#                                         report counts the same tests
#                                         (count_junit below), and
#                                         each <testsuite name= time=> child
#                                         (one Go package, or one Godog
#                                         feature file) for the slowest-N
#                                         table.
#   flaky-go.txt, flaky-features.txt   — one line per test/scenario that
#                                         failed once then passed on retry;
#                                         counted, and listed by name.
#   second-opinion-<shard>.tsv          — the tests a second node ran again;
#                                         those that passed there are listed by
#                                         name, the others among the failures.
#   junit-playwright.xml                — its <flakyFailure>/<flakyError>
#                                         cases (passed on Playwright's one
#                                         retry): counted as flaky, listed (from
#                                         the shards' junit-e2e-<n>.xml when
#                                         there is no merged file).
#   coverage-summary.txt                — ci/suite.sh's own package-by-package
#                                         table (unit + features/ black-box),
#                                         reprinted verbatim (R146 criterion 3).
# A missing file (e.g. features/ never ran because the unit pass itself
# never produced output) is skipped rather than treated as an error, so a
# partial ci-results directory still renders whatever it has.
#
# An optional second argument is the Allure report link (R146 criterion 3);
# omitted, the summary simply has no "Allure report" line.
#
#   ci/summary.sh --cause <results dir>
#
# prints the cause text a failed build's description gets: ci/cause.sh's one
# line, whole ("cause: test, gate": every cause that applies, in the order
# test, gate, infrastructure, timeout, joined by ", "), or nothing when no record names
# a cause. The Jenkinsfile's report step appends exactly this text to the build
# description; it needs only a POSIX shell, grep and awk (ci/cause.sh's own).
set -eu

if [ "${1:-}" = --cause ]; then
    if [ $# -ne 2 ] || [ -z "$2" ]; then
        echo "usage: ci/summary.sh --cause <results dir>" >&2
        exit 2
    fi
    here=$(dirname "$0")
    sh "$here/cause.sh" "$2" | grep '^cause: ' || true
    exit 0
fi

outdir=${1:?"usage: ci/summary.sh <ci/suite.sh output dir> [<allure report link>]"}
report_link=${2:-}

total_pass=0
total_failures=0
total_skipped=0
flaky_count=0

junit_dir="$outdir/junit-merged"
[ -d "$junit_dir" ] || junit_dir=$outdir

# count_junit prints "<passed> <failed> <skipped>" for one JUnit file,
# counting the way Allure does: one test per (testsuite name, testcase
# classname, testcase name) -- the key ci/junitflaky merges attempts by and
# ci/junit2allure derives a historyId from -- its outcome the LAST attempt's.
# So a test that failed on every attempt is one failure, not one per attempt.
# An attempt's outcome follows ci/junitflaky's outcomeOf: a <failure> or
# <error> child fails it, a <skipped> child skips it, otherwise godog's
# status attribute decides (failed/undefined/pending/ambiguous fail, skipped
# skips), otherwise it passed. <rerunFailure>/<rerunError> children are
# earlier attempts of a test that passed on retry and do not fail it.
count_junit() {
    awk 'BEGIN { RS = "<"; n = 0; key = "" }
    function attr(rec, name,   re) {
        re = "[ \t\n]" name "=\"[^\"]*\""
        if (match(rec, re)) return substr(rec, RSTART + length(name) + 3, RLENGTH - length(name) - 4)
        return ""
    }
    function close_case(   st) {
        if (key == "") return
        if (outcome == "") {
            st = status
            if (st == "failed" || st == "undefined" || st == "pending" || st == "ambiguous") outcome = "fail"
            else if (st == "skipped") outcome = "skip"
            else outcome = "pass"
        }
        if (!(key in last)) n++
        last[key] = outcome
        key = ""
    }
    /^testsuite[ \t\n\/>]/ { suite = attr($0, "name"); next }
    /^testcase[ \t\n\/>]/ {
        close_case()
        key = suite SUBSEP attr($0, "classname") SUBSEP attr($0, "name")
        status = attr($0, "status"); outcome = ""
        if ($0 ~ /\/>/) close_case()
        next
    }
    /^\/testcase>/ { close_case(); next }
    key != "" && /^(failure|error)[ \t\n\/>]/ { outcome = "fail"; next }
    key != "" && /^skipped[ \t\n\/>]/ { if (outcome == "") outcome = "skip"; next }
    END {
        close_case()
        p = 0; f = 0; s = 0
        for (k in last) {
            if (last[k] == "fail") f++
            else if (last[k] == "skip") s++
            else p++
        }
        printf "%d %d %d\n", p, f, s
    }' "$1"
}

# Besides the SQLite leg's junit-features.xml, ci/suite.sh writes one
# junit-features-<leg>.xml per further database leg (the Postgres leg), whose
# scenarios are separate tests. junit-features-sqlite.xml repeats the SQLite
# leg's scenarios for ci/legcompare and is not counted again.
leg_junits=""
for f in "$junit_dir"/junit-features-*.xml; do
    [ -f "$f" ] || continue
    case "$f" in *-sqlite.xml | *-aborted.xml) continue ;; esac
    leg_junits="$leg_junits $f"
done
leg_flakies=""
for f in "$outdir"/flaky-features-*.txt; do
    [ -f "$f" ] && leg_flakies="$leg_flakies $f"
done

# shellcheck disable=SC2086 # the leg lists are paths without spaces
for junit in "$junit_dir/junit-go.xml" "$junit_dir/junit-features.xml" "$outdir/junit-vitest.xml" "$outdir/junit-playwright.xml" $leg_junits; do
    [ -f "$junit" ] || continue
    counts=$(count_junit "$junit")
    set -- $counts
    total_pass=$((total_pass + ${1:-0}))
    total_failures=$((total_failures + ${2:-0}))
    total_skipped=$((total_skipped + ${3:-0}))
done

# shellcheck disable=SC2086
for flaky in "$outdir/flaky-go.txt" "$outdir/flaky-features.txt" "$outdir/flaky-vitest.txt" "$outdir/flaky-playwright.txt" $leg_flakies; do
    [ -f "$flaky" ] || continue
    n=$(grep -c . "$flaky" 2>/dev/null || true)
    flaky_count=$((flaky_count + ${n:-0}))
done

# Playwright retries a failed test once (e2e/playwright.config.ts) and its
# junit reporter (includeRetries) writes a test that passed on the retry as one
# passing <testcase> holding a <flakyFailure>/<flakyError> child per failed
# attempt: counted above as a pass, and here as flaky and listed by name
# (classname :: name, entities decoded). Nothing writes these to a flaky-*.txt
# list, so ci/flakygate.sh does not fail the build on them.
playwright_files="$outdir/junit-playwright.xml"
if [ ! -f "$playwright_files" ]; then
    playwright_files=""
    for f in "$outdir"/junit-e2e-*.xml; do
        case "$f" in *-partial.xml) continue ;; esac
        [ -f "$f" ] && playwright_files="$playwright_files $f"
    done
fi
playwright_flaky=""
if [ -n "$playwright_files" ]; then
    # shellcheck disable=SC2086 # the list holds paths without spaces
    playwright_flaky=$(awk 'BEGIN { RS = "<"; key = "" }
    function attr(rec, name,   re) {
        re = "[ \t\n]" name "=\"[^\"]*\""
        if (match(rec, re)) return substr(rec, RSTART + length(name) + 3, RLENGTH - length(name) - 4)
        return ""
    }
    /^testcase[ \t\n\/>]/ { key = attr($0, "classname") " :: " attr($0, "name"); listed = 0; next }
    /^\/testcase>/ { key = ""; next }
    key != "" && !listed && /^flaky(Failure|Error)[ \t\n\/>]/ { print key; listed = 1 }' $playwright_files |
        sed -e 's/&#39;/'"'"'/g; s/&apos;/'"'"'/g; s/&quot;/"/g; s/&lt;/</g; s/&gt;/>/g; s/&amp;/\&/g')
fi
if [ -n "$playwright_flaky" ]; then
    n=$(printf '%s\n' "$playwright_flaky" | grep -c .)
    flaky_count=$((flaky_count + n))
fi

here=$(dirname "$0")
echo "### CI suite summary"
echo
if [ -n "$report_link" ]; then
    echo "Allure report: $report_link"
    echo
fi
timing="$outdir/distributed/timing.md"

echo "#### failures"
echo
failures=$(sh "$here/cause.sh" --failures "$outdir")
if [ -n "$failures" ]; then
    printf '%s\n' "$failures"
elif [ -f "$timing" ]; then
    echo "none"
else
    echo "none recorded (no timing table of the units' tries)"
fi
echo

echo "#### passed on a second node or on Playwright's retry"
echo
retried=0
# The tests a second opinion ran again on another node (R6), from each shard's
# second-opinion-<shard>.tsv (ci/shardmerge -verdict): test, file, first node,
# second node, outcome, both runs' seconds, the first failure's message.
second=$(for table in "$outdir"/second-opinion-*.tsv; do
    [ -f "$table" ] || continue
    awk -F'\t' 'FNR > 1 && $5 == "passed" { printf "- %s (%s, then %s): %s\n", $1, $3, $4, $8 }' "$table"
done)
if [ -n "$second" ]; then
    printf 'On a second node:\n\n%s\n\n' "$second"
    retried=1
fi
if [ -n "$playwright_flaky" ]; then
    printf 'On Playwright'"'"'s retry:\n\n'
    printf '%s\n' "$playwright_flaky" | sed 's/^/- /'
    echo
    retried=1
fi
listed=$(for flaky in "$outdir/flaky-go.txt" "$outdir/flaky-features.txt" "$outdir/flaky-vitest.txt" "$outdir/flaky-playwright.txt" $leg_flakies; do
    [ -f "$flaky" ] || continue
    grep . "$flaky" | sed 's/^/- /' || true
done)
if [ -n "$listed" ]; then
    printf 'In a flaky list:\n\n%s\n\n' "$listed"
    retried=1
fi
if [ "$retried" -eq 0 ]; then
    printf 'none\n\n'
fi

echo "#### infrastructure retries"
echo
if [ -f "$timing" ]; then
    sh "$here/attempts-summary.sh" "$timing"
else
    echo "(no timing table of the units' tries)"
fi
echo

echo "#### timing"
echo
if [ -f "$timing" ]; then
    echo "| shard | node | tries | queue (min) | run (min) |"
    echo "| --- | --- | --- | --- | --- |"
    awk -F'|' '
    function trim(s) { sub(/^[ \t]+/, "", s); sub(/[ \t]+$/, "", s); return s }
    /^\|/ && NF >= 9 {
        unit = trim($2)
        if (unit == "unit" || unit ~ /^-*$/) next
        if (!(unit in tries)) order[++n] = unit
        tries[unit]++
        node = trim($5)
        if (node != "-" && !((unit, node) in seen)) {
            seen[unit, node] = 1
            nodes[unit] = nodes[unit] (nodes[unit] == "" ? "" : ", ") node
        }
        queue[unit] += $6
        if (trim($7) != "-") run[unit] += $7
    }
    END {
        for (i = 1; i <= n; i++) {
            u = order[i]
            printf "| %s | %s | %d | %.1f | %.1f |\n", u, nodes[u] == "" ? "-" : nodes[u], tries[u], queue[u], run[u]
        }
    }' "$timing"
else
    echo "(no timing table of the units' tries)"
fi
echo

# The judge's verdict over the Perf runs (R12): its gate lines and its last
# line, without what else the command printed.
if [ -f "$outdir/perf-verdict.txt" ]; then
    echo "#### Perf gates"
    echo
    perf_lines=$(grep -E '^(FAIL|advisory: |unconfirmed: |perf: )' "$outdir/perf-verdict.txt" || true)
    if [ -n "$perf_lines" ]; then
        printf '%s\n' "$perf_lines" | sed 's/^/- /'
    else
        echo "no verdict: the judge printed none"
    fi
    echo
fi

echo "#### counts"
echo
echo "| metric | count |"
echo "| --- | --- |"
echo "| pass | $total_pass |"
echo "| fail | $total_failures |"
echo "| skip | $total_skipped |"
echo "| flaky | $flaky_count |"
echo

echo "#### slowest packages / feature files"
echo

times=$(mktemp)
trap 'rm -f "$times"' EXIT

# shellcheck disable=SC2086
for junit in "$junit_dir/junit-go.xml" "$junit_dir/junit-features.xml" "$outdir/junit-vitest.xml" "$outdir/junit-playwright.xml" $leg_junits; do
    [ -f "$junit" ] || continue
    grep -oE '<testsuite [^>]*>' "$junit" | while IFS= read -r line; do
        # The attribute's XML entities are decoded (&amp; last), so the
        # summary carries the name as text and its HTML render escapes once.
        name=$(printf '%s' "$line" | grep -oE 'name="[^"]*"' | head -1 | sed -E 's/^name="//; s/"$//' |
            sed -e 's/&#39;/'"'"'/g; s/&apos;/'"'"'/g; s/&quot;/"/g; s/&lt;/</g; s/&gt;/>/g; s/&amp;/\&/g')
        # A suite need not carry a time: the partial JUnit of a cut Playwright
        # run (e2e/partial-junit-reporter.ts) has none, and is left out here.
        tm=$(printf '%s' "$line" | sed -n -E 's/.*[[:space:]]time="([0-9.]+)".*/\1/p')
        if [ -n "$name" ] && [ -n "$tm" ]; then
            printf '%s %s\n' "$tm" "$name"
        fi
    done
done >> "$times"

if [ -s "$times" ]; then
    echo "| package / feature | time (s) |"
    echo "| --- | --- |"
    sort -rn "$times" | head -10 | while IFS=' ' read -r tm rest; do
        printf '| %s | %s |\n' "$rest" "$tm"
    done
else
    echo "(no timed testsuite entries found)"
fi

if [ -f "$outdir/coverage-summary.txt" ]; then
    echo
    echo "#### coverage (unit -coverprofile, features/ black-box GOCOVERDIR)"
    echo
    echo '```'
    cat "$outdir/coverage-summary.txt"
    echo '```'
fi
