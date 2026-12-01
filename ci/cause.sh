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
#   timing  a pkgtime or perf budget gate failed under trusted load: the Quality
#           unit failed on its command, quality-gates-rc.txt (written beside the
#           gates' own results) is 0 and pkgtime.txt holds a "FAIL ... under
#           trusted load" line; or the Perf unit failed on its command and
#           perf.json says "timing_breach": true (ci/perf/judge: the run failed
#           under trusted load on measured latency or throughput breaches
#           alone; a gate with no measurement or a breached idle RSS is a test
#           cause).
#   flaky   ci/flakygate.sh fires: a flaky-*.txt or leg-divergence.txt with a
#           line in it. A unit whose command failed because of that very list is
#           not a test cause: ci/suite.sh fails the Suite unit when the database
#           legs disagree, so its row ends fail:<status> beside the list. Such a
#           failure is a consequence when the unit's own summary
#           (unit-failure-<unit>.txt, which ci/unitrun.sh writes) names no
#           failing test the lists do not name (the aggregate TestFeatures and
#           the red leg's scenario are named by the divergence), and the outcome
#           is fail:<status>, not fail:timeout. The Suite unit with a divergence
#           and no failing test named at all is one too. A unit that also names
#           an unlisted failing test, or ran out its bound, is a test cause.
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
quality=0
if [ -f "$dir/pkgtime.txt" ] && grep -q '^FAIL .*under trusted load' "$dir/pkgtime.txt" &&
    [ -f "$dir/quality-gates-rc.txt" ] && [ "$(tr -d '[:space:]' <"$dir/quality-gates-rc.txt")" = 0 ]; then
    quality=1
fi
perf=0
if [ -f "$dir/perf.json" ] && grep -q '"timing_breach": *true' "$dir/perf.json"; then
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
        function slug(s) {
            s = tolower(s); gsub(/[^a-z0-9]+/, "-", s); gsub(/^-|-$/, "", s)
            return s
        }
        # Whether the failing test "classname :: name" is named by one of the
        # lists (the aggregate TestFeatures is named by any divergence).
        function listed(t,   i, k) {
            # Godog names a scenario by its feature and its name, gotestsum by
            # package and subtest: the name itself is the common part.
            if (index(t, " :: ")) t = substr(t, index(t, " :: ") + 4)
            k = norm(t)
            if (k == "  ") return 0
            for (i = 1; i <= nlists; i++) {
                if (index(listlines[i], k) || index(k, listlines[i])) return 1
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
                t = raw[i]
                # a divergence line is "DIVERGENT <test>: leg=outcome ..."
                sub(/^DIVERGENT /, "", t)
                sub(/: [A-Za-z0-9_-]+=[a-z]+( [A-Za-z0-9_-]+=[a-z]+)*$/, "", t)
                if (norm(t) != "  ") listlines[++nlists] = norm(t)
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
                    if ((u == "Quality" && quality) || (u == "Perf" && perf)) slow = 1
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
