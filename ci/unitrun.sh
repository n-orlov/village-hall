#!/bin/sh
# ci/unitrun.sh — run one CI unit's command under a time bound, keep whatever
# it wrote when it fails or is cut, and say which tests failed.
#
#   ci/unitrun.sh <unit name> <bound seconds> <results dir> -- <command> [args...]
#
# The Jenkinsfile runs the Suite and E2E units and the three full mutation
# units through it (unitSh in the Jenkinsfile; docs/ci.md "Unit runs").
#
# - The command runs under timeout(1) (its own process group, TERM at the
#   bound, KILL 15 s later). A command that outlives the bound is cut: the
#   script exits 124, whatever timeout(1) itself exited with (GNU's gives 124;
#   busybox's, on the pool's phones, the command's own 143), and removes the sibling containers of this attempt
#   (label ralphd.run=$RALPHD_RUN_ID with ralphd.role=sibling, by exact ID,
#   never the job's own container) so nothing keeps writing while the
#   results are stashed. Any other exit status is passed through.
# - Nothing is deleted. The results directory (ci-results in the pipeline)
#   keeps every junit-*.xml, log, flaky-*.txt and finished report the command
#   wrote before it failed or was cut, and the Jenkinsfile's stash and archive
#   steps take them from there. unit-kept-<slug>.txt lists them.
# - On a failure or a cut, unit-failure-<slug>.txt in the results directory,
#   and the console, get a failure summary: how the unit ended, then every
#   failing test read from the results directory's junit-*.xml (the test's
#   classname and name: spec file and title for Playwright and Vitest,
#   package and test for Go, feature file and scenario for Godog), one line
#   each, grouped by JUnit file. A pass writes no summary.
#
# <bound seconds> is the part of the unit's own limit left for its command;
# the Jenkinsfile passes the attempt's limit less the time already spent and
# a grace for this script's own summary. The bound is only ever lower than
# the unit's limit, never higher.
set -u

usage() {
    echo "usage: ci/unitrun.sh <unit name> <bound seconds> <results dir> -- <command> [args...]" >&2
    exit 2
}

[ $# -ge 5 ] || usage
name=$1
bound=$2
outdir=$3
shift 3
[ "$1" = "--" ] || usage
shift
case $bound in
    '' | *[!0-9]*) usage ;;
esac
[ "$bound" -gt 0 ] || usage

slug=$(printf '%s' "$name" | tr '[:upper:]' '[:lower:]' | sed 's/[^a-z0-9][^a-z0-9]*/-/g; s/^-//; s/-$//')
summary="$outdir/unit-failure-$slug.txt"
kept="$outdir/unit-kept-$slug.txt"
mkdir -p "$outdir"
rm -f "$summary" "$kept"

started=$(date +%s)
timeout -k 15 "$bound" "$@"
rc=$?
elapsed=$(($(date +%s) - started))

if [ "$rc" -eq 0 ]; then
    exit 0
fi

cut=no
if { [ "$rc" -eq 124 ] || [ "$rc" -eq 137 ] || [ "$rc" -eq 143 ]; } && [ "$elapsed" -ge "$bound" ]; then
    cut=yes
    rc=124
    # Sibling containers of this attempt only: the id names the job, the
    # build and the unit, and the role keeps the job's own container out.
    if [ -n "${RALPHD_RUN_ID:-}" ] && command -v docker >/dev/null 2>&1; then
        ids=$(docker ps -aq --filter "label=ralphd.run=$RALPHD_RUN_ID" --filter label=ralphd.role=sibling 2>/dev/null)
        # shellcheck disable=SC2086 # $ids is a newline-separated list of container ids: it is split on purpose
        [ -z "$ids" ] || docker rm -f $ids >/dev/null 2>&1
    fi
fi

# Every failing test of one JUnit file as "classname :: name", one per line.
# A <testcase> that holds a <failure> or an <error> fails; one with only
# <skipped>, or a self-closing one, does not. The file is read as one line,
# split at each <testcase>, so attribute order and line breaks do not matter.
# An attribute's references are decoded in one pass, left to right: the five
# named entities and every character reference, decimal or hex (Go's
# encoding/xml, which gotestsum and Godog write with, gives an apostrophe as
# &#39; and a double quote as &#34;), so a test is named here as its writer
# named it, as ci/legcompare and ci/junitflaky name it too. A reference to a
# character outside Unicode, or an unknown entity, is left as it stands. The
# awk runs in the C locale so a character above ASCII is written as its UTF-8
# bytes.
failing_tests() {
    tr '\n\r' '  ' <"$1" |
        sed 's/<testcase[ >]/\
&/g; s/<\/testsuite>/\
/g' |
        LC_ALL=C awk '
            function hexval(h,   i, v) {
                v = 0; h = tolower(h)
                for (i = 1; i <= length(h); i++) v = v * 16 + index("0123456789abcdef", substr(h, i, 1)) - 1
                return v
            }
            function utf8(n) {
                if (n < 128) return sprintf("%c", n)
                if (n < 2048) return sprintf("%c%c", 192 + int(n / 64), 128 + n % 64)
                if (n < 65536) return sprintf("%c%c%c", 224 + int(n / 4096), 128 + int(n / 64) % 64, 128 + n % 64)
                return sprintf("%c%c%c%c", 240 + int(n / 262144), 128 + int(n / 4096) % 64, 128 + int(n / 64) % 64, 128 + n % 64)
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
                        if (n > 0 && n <= 1114111 && (n < 55296 || n > 57343)) c = utf8(n)
                    }
                    out = out c
                }
                return out s
            }
            function attr(tag, key,   m, s) {
                s = tag
                if (match(s, "[ ]" key "=\"[^\"]*\"") == 0) return ""
                m = substr(s, RSTART + length(key) + 3, RLENGTH - length(key) - 4)
                return unesc(m)
            }
            /^<testcase[ >]/ {
                if ($0 !~ /<failure[ >\/]/ && $0 !~ /<error[ >\/]/) next
                tag = $0
                sub(/>.*/, "", tag)
                cn = attr(tag, "classname"); tn = attr(tag, "name")
                if (cn != "" && tn != "") print cn " :: " tn
                else if (tn != "") print tn
                else if (cn != "") print cn
                else print "(unnamed test case)"
            }'
}

{
    if [ "$cut" = yes ]; then
        echo "unit $name: cut at $((bound / 60)) min $((bound % 60)) s (its bound); the command was killed, results so far kept"
    else
        echo "unit $name: failed with exit status $rc after $((elapsed / 60)) min $((elapsed % 60)) s"
    fi
    total=0
    list=$(mktemp)
    for f in "$outdir"/junit-*.xml; do
        [ -f "$f" ] || continue
        failing_tests "$f" | sort -u >"$list.one"
        n=$(wc -l <"$list.one" | tr -d ' ')
        [ "$n" -gt 0 ] || continue
        total=$((total + n))
        base=$(basename "$f")
        sed "s|^|  $base: |" "$list.one" >>"$list"
    done
    if [ "$total" -eq 0 ]; then
        junits=$(find "$outdir" -maxdepth 1 -name 'junit-*.xml' | wc -l | tr -d ' ')
        echo "failing tests: none named (junit-*.xml files read: $junits)"
    else
        echo "failing tests: $total"
        head -n 200 "$list"
        [ "$total" -le 200 ] || echo "  ... and $((total - 200)) more in the junit files"
    fi
    rm -f "$list" "$list.one"
} >"$summary"

find "$outdir" -type f \( -name 'junit-*.xml' -o -name '*.log' -o -name 'flaky-*.txt' -o -name '*.json' \) 2>/dev/null | sort >"$kept"

cat "$summary"
exit "$rc"
