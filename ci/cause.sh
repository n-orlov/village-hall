#!/bin/sh
# ci/cause.sh <results dir> — the one cause of a failed Jenkins build, for the
# build description (SPEC §15.4, docs/ci.md).
#
# It prints one line, "cause: <test|timing|flaky|infra>", and nothing when no
# record names a cause. It reads only the records the units already write and
# needs nothing but a POSIX shell, grep and awk: the report step runs it on the
# agent itself, with no CI image and no Docker, so a build whose units failed on
# infrastructure (Docker gone among them) still gets its cause. The four causes,
# tried in this order so the one a person can act on first wins:
#
#   test    a unit's command failed: its row of distributed/timing.md ended
#           "fail" and its last attempt's outcome is fail:<status> or
#           fail:timeout, except a failure the timing records explain and a
#           failure ci/flakygate.sh's lists explain (below).
#   timing  a pkgtime or perf budget gate failed under trusted load and that
#           verdict is the unit's recorded failure: the unit's last attempt
#           ended fail:3, the status ci/pkgtime and ci/perf/judge exit with
#           for a failure on the trusted budget verdict alone and for nothing
#           else (any other failure of theirs, a write error among them, is 1;
#           the Jenkinsfile runs them through ci/goexec.sh, which keeps the
#           status go run would make 1). For the Quality unit,
#           quality-gates-rc.txt (written beside the gates' own results) is 0
#           and pkgtime.txt holds a "FAIL ... under trusted load" line and no
#           other FAIL line (a missing testsuite or an unknown load is no
#           budget verdict); for the Perf unit, perf-harness-rc.txt is 0 (the
#           harness itself finished) and perf.json says "timing_breach": true
#           (ci/perf/judge: the run failed under trusted load on measured
#           latency or throughput breaches alone; a gate with no measurement
#           or a breached idle RSS is a test cause). A budget record beside an
#           attempt timeout (fail:timeout), another exit status (the gate's
#           fail:1 among them) or a harness or gates failure does not explain
#           the unit: it stays a test cause.
#   flaky   ci/flakygate.sh fires: a flaky-*.txt or leg-divergence.txt with a
#           line in it. A unit whose command failed because of that very list is
#           not a test cause: ci/suite.sh fails the Suite unit when the database
#           legs disagree, so its row ends fail:<status> beside the list. Such a
#           failure is a consequence when the unit's own summary
#           (unit-failure-<unit>.txt, which ci/unitrun.sh writes) names no
#           failing test the lists do not name, and the outcome is
#           fail:<status>, not fail:timeout. A list names a test only by its
#           exact name (under the same classname when both carry one), never by
#           a title that contains or is contained in it, and both names
#           compare with their XML references decoded (an apostrophe gotestsum
#           wrote as &#39; is the apostrophe ci/legcompare prints); the aggregate
#           TestFeatures is named by a divergence of its own package. The Suite
#           unit with a divergence and no failing test named at all is one too.
#           A unit that also names an unlisted failing test (a scenario red on
#           both legs among them), or ran out its bound, is a test cause.
#   infra   a unit ended "fail" with three attempts whose outcome is infra:*.
#
# Exit 0: a cause or none. Exit 2: a usage error.
set -eu

if [ $# -ne 1 ] || [ -z "$1" ]; then
    echo "usage: ci/cause.sh <results dir>" >&2
    exit 2
fi
dir=$1

# The units whose failure the budget gates explain.
# A record only says what a budget gate decided. It explains a unit's failure
# when nothing else in the unit failed: the gate (or the harness) that ran
# beside it finished with status 0, the gate's own output holds no failure that
# is not a trusted budget verdict, and the unit ended on exactly the gate's
# budget status (the awk below checks that: fail:3, never fail:1, fail:timeout
# or another status).
quality=0
if [ -f "$dir/pkgtime.txt" ] && grep -q '^FAIL .*under trusted load' "$dir/pkgtime.txt" &&
    ! grep '^FAIL ' "$dir/pkgtime.txt" | grep -qv 'under trusted load' &&
    [ -f "$dir/quality-gates-rc.txt" ] && [ "$(tr -d '[:space:]' <"$dir/quality-gates-rc.txt")" = 0 ]; then
    quality=1
fi
perf=0
if [ -f "$dir/perf.json" ] && grep -q '"timing_breach": *true' "$dir/perf.json" &&
    [ -f "$dir/perf-harness-rc.txt" ] && [ "$(tr -d '[:space:]' <"$dir/perf-harness-rc.txt")" = 0 ]; then
    perf=1
fi

# The lines of the lists ci/flakygate.sh reads, newline-separated.
lists=
for list in "$dir"/flaky-*.txt "$dir"/leg-divergence.txt; do
    if [ -f "$list" ]; then
        lists="$lists
$(grep '[^[:space:]]' "$list" || true)"
    fi
done

# 1 when leg-divergence.txt has a line: only ci/suite.sh's Suite unit fails on it.
diverged=0
if [ -f "$dir/leg-divergence.txt" ] && grep -q '[^[:space:]]' "$dir/leg-divergence.txt"; then
    diverged=1
fi

# test, timing or infra from timing.md's rows:
# | unit | result | attempt | node | queue (min) | run (min) | outcome |
units=
if [ -f "$dir/distributed/timing.md" ]; then
    units=$(awk -F'|' -v quality="$quality" -v perf="$perf" -v dir="$dir" -v lists="$lists" -v diverged="$diverged" '
        function trim(s) { gsub(/^[ \t]+|[ \t]+$/, "", s); return s }
        # Words only, one space between and around them, so a Godog scenario
        # name, a gotestsum subtest and a list line compare alike.
        function norm(s) {
            s = tolower(s); gsub(/[^a-z0-9]+/, " ", s)
            return " " trim(s) " "
        }
        # The name a scenario goes by whichever record names it: gotestsum
        # calls it TestFeatures/<scenario> and numbers a repeated name #01,
        # #02, ... after an unnumbered first; Godog calls it <scenario> and
        # numbers the rows of an outline #1, #2, .... Both become the
        # unnumbered first row and #2, #3, ... after it.
        function key(t,   n) {
            if (substr(t, 1, 13) == "TestFeatures/") {
                t = substr(t, 14)
                if (match(t, /#[0-9]+$/)) {
                    n = substr(t, RSTART + 1) + 1
                    t = substr(t, 1, RSTART - 1) " #" n
                }
            } else sub(/ #1$/, "", t)
            return norm(t)
        }
        # A name as its writer named it: the five XML entities and every
        # character reference, decimal or hex, decoded in one pass left to
        # right. The encoding/xml of Go (gotestsum, Godog) writes an
        # apostrophe as &#39; and a double quote as &#34;; ci/unitrun.sh
        # decodes them and ci/legcompare and ci/junitflaky read them decoded,
        # and both sides go through here again so a name compares alike
        # however a record escaped it. A character above ASCII becomes a
        # space: norm() makes every such character a word break anyway.
        function hexval(h,   i, v) {
            v = 0; h = tolower(h)
            for (i = 1; i <= length(h); i++) v = v * 16 + index("0123456789abcdef", substr(h, i, 1)) - 1
            return v
        }
        function unesc(s,   out, ent, n, c) {
            out = ""
            while (match(s, /&(#[0-9]+|#[xX][0-9a-fA-F]+|[a-z]+);/)) {
                out = out substr(s, 1, RSTART - 1)
                ent = substr(s, RSTART + 1, RLENGTH - 2)
                c = substr(s, RSTART, RLENGTH)
                s = substr(s, RSTART + RLENGTH)
                if (ent == "amp") c = "&"
                else if (ent == "lt") c = "<"
                else if (ent == "gt") c = ">"
                else if (ent == "quot") c = "\""
                else if (ent == "apos") c = "\047"
                else if (ent ~ /^#/) {
                    if (ent ~ /^#[xX]/) n = hexval(substr(ent, 3))
                    else n = substr(ent, 2) + 0
                    if (n > 0 && n < 128) c = sprintf("%c", n)
                    else if (n >= 128 && n <= 1114111) c = " "
                }
                out = out c
            }
            return out s
        }
        function slug(s) {
            s = tolower(s); gsub(/[^a-z0-9]+/, "-", s); gsub(/^-|-$/, "", s)
            return s
        }
        # Whether the failing test "classname :: name" (or a bare Godog name)
        # is the very test a list line names: the same name, never one that
        # merely contains or is contained in it, and the same classname when
        # both records carry one. The aggregate TestFeatures is named by any
        # divergence of its own package.
        function listed(t,   c, k, i) {
            t = unesc(t); c = ""
            if (index(t, " :: ")) {
                c = substr(t, 1, index(t, " :: ") - 1)
                t = substr(t, index(t, " :: ") + 4)
            }
            if (t == "TestFeatures") {
                for (i = 1; i <= nlists; i++) if (ldiv[i] && lcls[i] == c) return 1
                return 0
            }
            k = key(t)
            if (k == "  ") return 0
            for (i = 1; i <= nlists; i++) {
                if (lkey[i] == k && (c == "" || lcls[i] == "" || lcls[i] == c)) return 1
            }
            return 0
        }
        # Whether unit u failed only because of the flaky or leg-divergence
        # list: its summary names no failing test the lists leave out.
        function consequence(u,   f, line, t, ok, named) {
            if (nlists == 0) return 0
            if (last[u] !~ /^fail:[0-9]+$/) return 0
            f = dir "/unit-failure-" slug(u) ".txt"
            ok = 1
            while ((getline line < f) > 0) {
                if (line ~ /^  \.\.\. and /) ok = 0
                else if (line ~ /^  [^ ]+: /) {
                    t = line; sub(/^  [^ ]+: /, "", t)
                    named++
                    if (!listed(t)) ok = 0
                }
            }
            close(f)
            # No failing test named (no summary, or none read from the junit
            # files): the divergence alone explains the Suite unit, nothing else.
            if (named == 0) return u == "Suite" && diverged
            return ok
        }
        BEGIN {
            m = split(lists, raw, "\n")
            for (i = 1; i <= m; i++) {
                t = unesc(raw[i]); c = ""; d = 0
                if (t ~ /^DIVERGENT /) {
                    # "DIVERGENT <classname> <name>: leg=outcome ..." (ci/legcompare)
                    d = 1
                    sub(/^DIVERGENT /, "", t)
                    sub(/: [A-Za-z0-9_-]+=[a-z]+( [A-Za-z0-9_-]+=[a-z]+)*$/, "", t)
                    if (index(t, " ")) {
                        c = substr(t, 1, index(t, " ") - 1)
                        t = substr(t, index(t, " ") + 1)
                    }
                } else if (index(t, " :: ")) {
                    # a flaky list line, "classname :: name" or a bare name
                    c = substr(t, 1, index(t, " :: ") - 1)
                    t = substr(t, index(t, " :: ") + 4)
                }
                t = trim(t)
                if (norm(t) == "  ") continue
                nlists++
                lcls[nlists] = trim(c); lkey[nlists] = key(t); ldiv[nlists] = d
            }
        }
        /^\|/ && NF >= 9 {
            name = trim($2)
            if (name == "unit" || name ~ /^-*$/) next
            if (!(name in result)) order[++n] = name
            result[name] = trim($3)
            last[name] = trim($8)
            if (last[name] ~ /^infra/) infras[name]++
        }
        END {
            for (i = 1; i <= n; i++) {
                u = order[i]
                if (result[u] != "fail") continue
                if (last[u] ~ /^fail/) {
                    if (last[u] == "fail:3" && ((u == "Quality" && quality) || (u == "Perf" && perf))) slow = 1
                    else if (!consequence(u)) test = 1
                } else if (infras[u] >= 3) infra = 1
            }
            if (test) print "test"
            else if (slow) print "timing"
            else if (infra) print "infra"
        }' "$dir/distributed/timing.md")
fi

case $units in
test | timing)
    echo "cause: $units"
    exit 0
    ;;
esac
for list in "$dir"/flaky-*.txt "$dir"/leg-divergence.txt; do
    if [ -f "$list" ] && grep -q '[^[:space:]]' "$list"; then
        echo "cause: flaky"
        exit 0
    fi
done
if [ "$units" = infra ]; then
    echo "cause: infra"
fi
