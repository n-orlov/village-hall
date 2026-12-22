#!/bin/sh
# ci/attempts-summary.sh [--line] <timing.md> — the infrastructure tries of a
# build, read from the per-unit timing table the Jenkinsfile writes
# (ci-results/distributed/timing.md: | unit | result | attempt | node |
# queue (min) | run (min) | outcome |), for the published build summary.
#
# A try whose outcome is infra:<why> is an infrastructure try: the Jenkinsfile's
# runUnit takes <why> from ci/attempt-class.sh (docker-unavailable, agent-lost,
# ...). Time queued for a node is no try and no failure.
#
#   default  a Markdown section ("### Unit attempts": the count line, then a
#            table of every infrastructure try with its reason), which
#            ci/jenkins-report.sh appends to ci-summary/summary.md and so to the
#            CI summary page
#   --line   the count line alone ("3 infrastructure attempts", or "no
#            infrastructure attempt"), which ci/jenkins-report.sh writes to
#            ci-summary/attempts.txt for the Jenkinsfile's "Distributed" line
#            on the build page
#
# No timing table (the build stopped before the report wrote one): prints
# nothing and exits 0. Plain sh and awk, no Groovy.
set -eu

mode=section
if [ "${1:-}" = "--line" ]; then
    mode=line
    shift
fi
timing=${1:?"usage: ci/attempts-summary.sh [--line] <timing.md>"}
[ -f "$timing" ] || exit 0

awk -F'|' -v mode="$mode" '
function trim(s) { sub(/^[ \t]+/, "", s); sub(/[ \t]+$/, "", s); return s }
# A row of the table: | unit | result | attempt | node | queue | run | outcome |
/^\|/ {
    unit = trim($2)
    if (unit == "unit" || unit ~ /^-+$/) next
    outcome = $8
    for (i = 9; i < NF; i++) outcome = outcome "|" $i
    outcome = trim(outcome)
    if (outcome !~ /^infra/) next
    infra++
    why = substr(outcome, index(outcome, ":") + 1)
    gsub(/-/, " ", why)
    rows[infra] = "| " unit " | " trim($4) " | " trim($5) " | " trim($6) " | " outcome " | " why " |"
}
END {
    if (infra == 0) {
        line = "no infrastructure attempt"
    } else {
        line = infra " infrastructure attempt" (infra == 1 ? "" : "s")
    }
    if (mode == "line") { print line; exit }
    print ""
    print "### Unit attempts"
    print ""
    if (infra == 0) { print line; exit }
    print line ": infrastructure failures (a unit has three tries in all)"
    print ""
    print "| unit | attempt | node | queue (min) | outcome | reason |"
    print "|------|---------|------|-------------|---------|--------|"
    for (i = 1; i <= infra; i++) print rows[i]
}
' "$timing"
