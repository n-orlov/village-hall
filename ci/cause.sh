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
#           fail:timeout, except a failure the timing records explain.
#   timing  a pkgtime or perf budget gate failed under trusted load: the Quality
#           unit failed on its command, quality-gates-rc.txt (written beside the
#           gates' own results) is 0 and pkgtime.txt holds a "FAIL ... under
#           trusted load" line; or the Perf unit failed on its command and
#           perf.json says "timing_breach": true (ci/perf/judge: the run failed
#           under trusted load on measured latency or throughput breaches
#           alone; a gate with no measurement or a breached idle RSS is a test
#           cause).
#   flaky   ci/flakygate.sh fires: a flaky-*.txt or leg-divergence.txt with a
#           line in it.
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

# test, timing or infra from timing.md's rows:
# | unit | result | attempt | node | queue (min) | run (min) | outcome |
units=
if [ -f "$dir/distributed/timing.md" ]; then
    units=$(awk -F'|' -v quality="$quality" -v perf="$perf" '
        function trim(s) { gsub(/^[ \t]+|[ \t]+$/, "", s); return s }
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
                    else test = 1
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
