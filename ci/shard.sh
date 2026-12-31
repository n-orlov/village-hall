#!/bin/sh
# ci/shard.sh — run one shard of the committed plan, ci/shards.json (R3), on a
# node or a workstation, under ci/run.sh:
#
#   ci/shard.sh <id>              # run the shard, e.g. ci/shard.sh go-01
#   ci/shard.sh vitest            # run the Vitest lane, which is not in the plan
#   ci/shard.sh --dry-run <id>    # print the commands a run makes, run nothing
#   ci/shard.sh --results <id>    # print the names the run may write in the outdir
#   ci/shard.sh --only <file> <id>  # run only the shard's tests the file selects,
#                                 # the failed ones of a second opinion (R6)
#
# The file of --only is what `ci/shardmerge -second <id> -select <file>` wrote,
# by a path relative to the checkout: a line to each Go package (import path,
# tab, -run pattern), to each scenario (feature file:line) or to each spec file,
# whose tests are in <file>.part.json. It combines with --dry-run. Give the run
# a BOARD_CI_OUT of its own, so that the first run's results stay.
#
# A failure that is no test's is written to gate-<id>.txt: such a shard gets no
# second opinion.
#
# This runs every kind of the plan: go, features-sqlite, features-postgres and
# e2e. A go shard runs every test of its packages but TestFeatures, or its part of
# one package by test name. An e2e shard runs its spec files, or its part of one, without the
# projects they depend on (--no-deps): worker-isolation is a shard of its own.
# It exits 0 when the shard is green, 1 when it is not and 2 on a usage error,
# an unknown id included. The results go to $BOARD_CI_OUT (ci-results when unset), a directory
# inside the checkout, under names that carry the shard id (docs/ci.md "Running
# one shard"). BOARD_CI_GO_EXTRA_FLAGS (the nightly's -race) reaches `go test`.
#
# An e2e shard's Playwright worker count is the plan's: 1, on a phone as
# anywhere, but 2 for the shard of worker-isolation.spec.ts. Its coverage data is
# that of the board binary the specs run against (e2e/serve.sh).
#
# A shard that needs Docker (Postgres) or a browser is of the docker class. A
# light shard has no browser: PLAYWRIGHT_BROWSERS_PATH names no directory there,
# so a test that starts one and is not declared (docs/ci.md "The shard plan")
# fails.
#
# The shards of a node share one Go build cache. Before the tests, the container
# half tries it: it must be writable, a small program must build with it, and
# ci/gocache-check.sh must find no damaged output in it, each of the two within
# BOARD_CI_GOCACHE_TRY_LIMIT seconds (120). A shard whose try fails goes on with a
# cache of its own inside the container, and leaves the shared one as it is (R9).
#
# The shard's container is limited so that two shards of its class fit on the
# smallest node the class may use: 2500m of memory for a light shard (a 6 GB
# node), 3g for a docker one (an 8 GB node, which also holds each shard's
# Postgres container, outside this limit), and half the node's CPUs, at most 4.
#
# `ci/shard.sh --inside [--only <file>] <id>` is the half that runs in the container; only this
# script calls it.
set -eu
set -f # no word here is ever a file pattern

usage() {
    echo "usage: ci/shard.sh [--dry-run|--results] [--only <selection file>] <shard id>" >&2
    exit 2
}

mode=run
case "${1:-}" in
    --dry-run) mode=dry; shift ;;
    --results) mode=results; shift ;;
    --inside) mode=inside; shift ;;
esac
only=
if [ "${1:-}" = --only ]; then
    [ $# -ge 2 ] || usage
    only=$2
    shift 2
    case "$only" in
        '' | -* | /* | *[!A-Za-z0-9_./-]*) usage ;;
    esac
fi
[ $# -eq 1 ] || usage
id=$1
case "$id" in
    '' | -* | *[!a-z0-9-]*) usage ;;
esac

cd "$(dirname "$0")/.."
plan=ci/shards.json

# The plan is read with awk: a node need have neither Go nor jq. It reads the
# form ci/shardplan writes, one field or member to a line.
shard=$(awk -v id="$id" '
    $1 == "\"id\":" { found = ($2 == "\"" id "\","); members = 0; next }
    !found { next }
    $1 == "\"kind\":" { split($0, q, "\""); print "kind", q[4]; next }
    $1 == "\"class\":" { split($0, q, "\""); print "class", q[4]; next }
    $1 == "\"workers\":" { sub(/,$/, "", $2); print "workers", $2; next }
    $1 == "\"tests\":" && $2 == "[" { print "part yes"; next }
    $1 == "\"rest\":" && $2 ~ /^true/ { print "part yes"; next }
    $1 == "\"members\":" { members = 1; next }
    members && $1 ~ /^\]/ { members = 0; next }
    members { split($0, q, "\""); print "member", q[2] }
' "$plan")
kind=$(printf '%s\n' "$shard" | sed -n 's/^kind //p')
class=$(printf '%s\n' "$shard" | sed -n 's/^class //p')
members=$(printf '%s\n' "$shard" | sed -n 's/^member //p' | tr '\n' ' ')
members=${members% }
workers=$(printf '%s\n' "$shard" | sed -n 's/^workers //p')
# Set for a part of a split spec file or Go package, empty for whole members.
part=$(printf '%s\n' "$shard" | sed -n 's/^part //p')
# The Vitest lane is one command of its own, not a shard of the plan.
if [ "$id" = vitest ]; then
    kind=vitest class=light members=web
fi
if [ -z "$kind" ]; then
    echo "ci/shard.sh: no shard $id in $plan" >&2
    exit 2
fi

out=${BOARD_CI_OUT:-ci-results}
case "$out" in
    /*)
        echo "ci/shard.sh: BOARD_CI_OUT must be a directory inside the checkout, relative to it (got $out)" >&2
        exit 2
        ;;
esac

# The names a shard may write in the outdir. Each holds the id, so the results of
# all shards can be put in one directory.
result_names() {
    case "$kind" in
        go) echo "junit-$id.xml covdata-$id allure-results-$id gate-$id.txt" ;;
        features-*) echo "junit-$id.xml junit-$id-serial.xml junit-$id-gotestsum.xml covdata-$id allure-results-$id gate-$id.txt" ;;
        e2e) echo "junit-$id.xml junit-$id-partial.xml covdata-$id allure-results-$id playwright-$id e2e-install-$id.log gate-$id.txt" ;;
        vitest) echo "junit-vitest.xml web-coverage" ;;
    esac
    [ "$kind" = vitest ] || echo "web-build-$id.log"
    echo "$id.log"
    echo "status-$id.txt"
}
if [ "$mode" = results ]; then
    for name in $(result_names); do
        echo "$name"
    done
    exit 0
fi

case "$kind" in
    go | features-sqlite | features-postgres | vitest) ;;
    e2e)
        case "$workers" in
            1 | 2 | 3) ;;
            *)
                echo "ci/shard.sh: shard $id needs a worker count from 1 to 3 (got '$workers')" >&2
                exit 2
                ;;
        esac
        ;;
    *)
        echo "ci/shard.sh: shard $id is of kind $kind, which this script does not run" >&2
        exit 2
        ;;
esac
if [ -z "$members" ]; then
    echo "ci/shard.sh: shard $id of $plan lists no member" >&2
    exit 2
fi
# A selection stands in for the members, or for a part of a split spec.
if [ -n "$only" ] && [ "$mode" != results ]; then
    if [ "$kind" = vitest ] || [ ! -s "$only" ] || { [ "$kind" = e2e ] && [ ! -s "$only.part.json" ]; }; then
        echo "ci/shard.sh: $only selects no tests of shard $id" >&2
        exit 2
    fi
    if [ "$kind" != go ]; then
        members=$(tr '\n' ' ' < "$only")
        members=${members% }
    fi
    [ "$kind" != e2e ] || part=yes
fi

# The tests of a go shard: every one but TestFeatures, whose scenarios are the
# features shards'. Of a split package a part runs the tests it lists, and the
# rest part every one that the package's other parts do not list. A listed name is
# a whole one: a Go identifier, with nothing in it a pattern would read.
go_run='' go_skip='^TestFeatures$'
if [ "$kind" = go ] && [ -n "$part" ] && [ -z "$only" ]; then
    listed=$(awk -v id="$id" -v package="$members" '
        $1 == "\"id\":" { own = ($2 == "\"" id "\","); go = members = tests = held = 0; next }
        $1 == "\"kind\":" { go = ($2 == "\"go\","); next }
        $1 == "\"members\":" { members = 1; next }
        $1 == "\"tests\":" && $2 == "[" { tests = 1; next }
        $1 == "\"rest\":" && own && $2 ~ /^true/ { rest = 1 }
        $1 ~ /^\]/ { members = tests = 0; next }
        { split($0, q, "\"") }
        members && go && q[2] == package { held = 1 }
        tests && held { if (own) { mine = mine "|" q[2] } else { others = others "|" q[2] } }
        END { print (rest ? "rest" others : "tests" mine) }
    ' "$plan")
    case "$listed" in
        'rest|'*) go_skip="^(TestFeatures|${listed#*|})\$" ;;
        'tests|'*) go_run="^(${listed#*|})\$" ;;
        *)
            echo "ci/shard.sh: shard $id is a part of $members, but $plan lists no test for it" >&2
            exit 2
            ;;
    esac
fi

case "$class" in
    light) memory=2500m ;;
    docker) memory=3g ;;
    *)
        echo "ci/shard.sh: shard $id has the unknown class '$class'" >&2
        exit 2
        ;;
esac

# The settings of the test command, read here because the container's half drops
# every BOARD_* variable before the tests start. Go's alarm is longer than the
# 20-minute bound of a test shard, so a hang is ended by the bound.
go_extra_flags=${BOARD_CI_GO_EXTRA_FLAGS:-}
covermode='set'
unit_test_timeout=${BOARD_CI_UNIT_TEST_TIMEOUT:-25m}
case " $go_extra_flags " in
    *' -race '*)
        covermode=atomic
        unit_test_timeout=${BOARD_CI_UNIT_TEST_TIMEOUT:-40m}
        ;;
esac
features_test_timeout=${BOARD_CI_FEATURES_TEST_TIMEOUT:-25m}
go_cache_try_limit=${BOARD_CI_GOCACHE_TRY_LIMIT:-120}
ci_run_id=${BOARD_CI_RUN_ID:-}
ci_docker_host=${BOARD_CI_DOCKER_HOST:-}
gotestsum_pkg="gotest.tools/gotestsum@${GOTESTSUM_VERSION:-v1.13.0}" # as ci/suite.sh pins it

# from_sub: sets sub_outdir, $outdir as seen from a directory of the checkout.
from_sub() {
    case "$outdir" in
        /*) sub_outdir=$outdir ;;
        *) sub_outdir=../$outdir ;;
    esac
}

# part_command <function>: hands the command that writes a spec part's titles to it.
part_command() {
    "$1" go run ./ci/shardplan -select "$id" -list "$outdir/playwright-$id/part.json"
}

# The `go test` runs of a Go selection, one to a package, as gotestsum's raw
# command: $1 is the selection, $2 the coverage directory, the rest the flags.
# shellcheck disable=SC2016 # expanded by the shell it is handed to
go_selected='file=$1; covdir=$2; shift 2; tab=$(printf "\t"); result=0
while IFS="$tab" read -r pkg pattern; do
    go test -json "$@" -run "$pattern" "$pkg" -args "-test.gocoverdir=$covdir" < /dev/null || result=1
done < "$file"
exit "$result"'

# test_command <function>: hands the shard's test command, under $outdir, to it.
test_command() {
    action=$1
    case "$kind" in
        go)
            # The flags are a space-separated list.
            # shellcheck disable=SC2086
            if [ -n "$only" ]; then
                set -- go run "$gotestsum_pkg" --format testname --junitfile "$outdir/junit-$id.xml" --raw-command \
                    -- sh -c "$go_selected" go-selected "$only" "$outdir/covdata-$id" \
                    -p=2 -count=1 -skip '^TestFeatures$' "-timeout=$unit_test_timeout" "-covermode=$covermode" -cover -coverpkg=./... \
                    $go_extra_flags
            else
                set -- go run "$gotestsum_pkg" --format testname --junitfile "$outdir/junit-$id.xml" --packages "$members" \
                    -- -p=2 -count=1 ${go_run:+-run "$go_run"} -skip "$go_skip" "-timeout=$unit_test_timeout" "-covermode=$covermode" -cover -coverpkg=./... \
                    $go_extra_flags -args "-test.gocoverdir=$outdir/covdata-$id"
            fi
            ;;
        features-*)
            # shellcheck disable=SC2086
            set -- go run "$gotestsum_pkg" --format standard-verbose --junitfile "$outdir/junit-$id-gotestsum.xml" --packages ./features/ \
                -- -p=1 -count=1 -run '^TestFeatures$' "-timeout=$features_test_timeout" $go_extra_flags
            set -- env "BOARD_DB_LEG=${kind#features-}" "BOARD_GODOG_PATHS=$(printf '%s' "$members" | tr ' ' ',')" \
                "BOARD_GODOG_JUNIT=$outdir/junit-$id.xml" "BOARD_GODOG_ALLURE=$outdir/allure-results-$id" \
                "BOARD_FEATURES_COVERMODE=$covermode" "GOCOVERDIR=$outdir/covdata-$id" \
                ${ci_run_id:+"BOARD_CI_RUN_ID=$ci_run_id"} ${ci_docker_host:+"BOARD_CI_DOCKER_HOST=$ci_docker_host"} "$@"
            ;;
        e2e)
            # Run from e2e/: a relative outdir (the dry run) is one level up.
            from_sub
            list=$sub_outdir/playwright-$id/part.json
            [ -z "$only" ] || list=../$only.part.json
            set --
            for member in $members; do
                # Playwright takes a file argument as a regular expression on the
                # path: bare, wide.spec.ts would run task-wide.spec.ts too.
                set -- "$@" "/$(printf '%s' "${member#e2e/}" | sed 's/\./\\./g')\$"
            done
            # The config's one retry (retries: 1) is left as it is. e2e/serve.sh
            # builds the board binary with -cover for the GOCOVERDIR it is given, and
            # e2e/part-reporter.ts keeps the tests of the part E2E_PART holds.
            set -- env -C e2e "E2E_WORKERS=$workers" "E2E_OUT=$sub_outdir/playwright-$id" \
                "E2E_PARTIAL_JUNIT=$sub_outdir/junit-$id-partial.xml" "GOCOVERDIR=$sub_outdir/covdata-$id" \
                "E2E_COVERMODE=$covermode" ${part:+"E2E_PART=$list"} npx playwright test --no-deps "$@"
            ;;
        vitest)
            from_sub
            set -- env -C web "WEB_JUNIT_FILE=$sub_outdir/junit-vitest.xml" "WEB_COVERAGE_DIR=$sub_outdir/web-coverage" npm run test
            ;;
    esac
    "$action" "$@"
}

# show <word>...: one line that a shell reads back as the same words.
# shellcheck disable=SC2317 # called through test_command
show() {
    line=
    for word in "$@"; do
        case "$word" in
            '' | *[!A-Za-z0-9_./=:,@-]*) word="'$word'" ;;
        esac
        line="$line${line:+ }$word"
    done
    printf '%s\n' "$line"
}

if [ "$mode" != inside ]; then
    cpus=$(($(getconf _NPROCESSORS_ONLN) / 2))
    [ "$cpus" -le 4 ] || cpus=4
    [ "$cpus" -ge 1 ] || cpus=1
    if [ "$mode" = dry ]; then
        echo "BOARD_CI_CPUS=$cpus BOARD_CI_MEMORY=$memory ci/run.sh ci/shard.sh --inside ${only:+--only $only }$id"
        outdir=$out
        [ "$kind" != e2e ] || [ -z "$part" ] || [ -n "$only" ] || part_command show
        test_command show
        exit 0
    fi
    export BOARD_CI_CPUS="$cpus" BOARD_CI_MEMORY="$memory"
    exec ci/run.sh ci/shard.sh --inside ${only:+--only "$only"} "$id"
fi

# --- in the container ---
# No BOARD_* or VH_* variable of the caller reaches a test (as in ci/suite.sh).
for name in $(env | sed -n -e 's/^\(BOARD_[A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p' -e 's/^\(VH_[A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p' | sort -u); do
    unset "$name"
done
if [ "$class" = light ]; then
    export PLAYWRIGHT_BROWSERS_PATH=/no-browser-in-a-light-shard
fi

mkdir -p "$out"
# Absolute: the features test binary runs in features/, not here.
outdir=$(cd "$out" && pwd)
# An earlier run's results would be taken for this one's.
for name in $(result_names); do
    rm -rf "${outdir:?}/$name"
done

# shellcheck disable=SC2317 # called through test_command
run_it() {
    "$@"
}

# cache_writable <dir>: the cache and the directories in it take new entries,
# and a file can be written there (a full disk cannot be seen from the modes).
cache_writable() {
    mkdir -p "$1" 2> /dev/null || return 1
    [ -z "$(find "$1" -maxdepth 1 -type d ! -writable 2> /dev/null)" ] || return 1
    written=$(mktemp "$1/try.XXXXXX" 2> /dev/null) || return 1
    wrote=0
    echo try 2> /dev/null > "$written" || wrote=1
    rm -f "$written"
    return "$wrote"
}

# try_go_cache: a shard goes on without a shared Go cache it finds locked or
# damaged. The try builds a program of its own, so that something is written,
# from standard packages the tests use, which are read from the cache. A lock
# that another process holds makes the go command wait: the limit ends that. The
# build reads a part of the cache, so ci/gocache-check.sh then reads all of it:
# the damaged output may be one of the repository's own packages. Nothing of the
# shared cache is removed.
try_go_cache() {
    shared=${GOCACHE:-}
    case "$shared" in
        '' | off) return 0 ;;
    esac
    why=
    if ! cache_writable "$shared"; then
        why="it cannot be written to"
    else
        trial=$(mktemp -d) || return 0
        echo 'module cachetry' > "$trial/go.mod"
        printf '%s\n' 'package main' 'import (' '_ "database/sql"' '_ "encoding/json"' '_ "net/http/httptest"' \
            '_ "os/exec"' '_ "testing"' ')' 'func main() {}' > "$trial/main.go"
        tried=0
        (cd "$trial" && timeout -k 10 "$go_cache_try_limit" go build -o "$trial/program" .) > "$trial/log" 2>&1 || tried=$?
        case "$tried" in
            0) ;;
            124 | 137) why="the try did not end within $go_cache_try_limit s" ;;
            *) why="the try failed: $(grep -v '^#' "$trial/log" | head -n 1)" ;;
        esac
        rm -rf "$trial"
        if [ -z "$why" ]; then
            checked=0
            damage=$(timeout -k 10 "$go_cache_try_limit" ci/gocache-check.sh "$shared" 2>&1) || checked=$?
            case "$checked" in
                0) ;;
                124 | 137) why="reading it did not end within $go_cache_try_limit s" ;;
                *) why="it is damaged: $(printf '%s\n' "$damage" | head -n 1)" ;;
            esac
        fi
    fi
    [ -n "$why" ] || return 0
    GOCACHE=$(mktemp -d "${TMPDIR:-/tmp}/gocache.XXXXXX") || return 1
    export GOCACHE
    echo "ci/shard.sh: not using the shared Go cache $shared ($why): this shard's cache is $GOCACHE, in its container"
}

# build_web: the binary embeds the web UI: the pipeline's stashed build
# (ci/web-build.sh) is used as it is, else the UI is built here.
build_web() {
    if [ -f web/package.json ] && ! { [ -f internal/webui/dist/.ci-stashed-build ] && [ -f internal/webui/dist/index.html ]; }; then
        if ! (cd web && npm ci --no-audit --no-fund && npm run build) > "$outdir/web-build-$id.log" 2>&1; then
            echo "ci/shard.sh: the web build failed (see $out/web-build-$id.log)"
            return 1
        fi
    fi
}

# gate <what>: a failure that is no test's. The shard fails and gets no second
# opinion (ci/shardmerge -second).
gate() {
    echo "ci/shard.sh: $1"
    echo "$1" >> "$outdir/gate-$id.txt"
    result=1
}

# need_junit <file>: a run that wrote no JUnit file is not green.
need_junit() {
    if [ ! -s "$1" ]; then
        echo "ci/shard.sh: the run wrote no JUnit file"
        result=1
    fi
}

# need_covdata: nor is a run that left no coverage counters. A test binary whose
# tests failed writes none, so it is a failure of its own only when they passed.
# Nor when the run is a selection (--only): its tests may be of a package that
# imports no code of the module (ci/suitecheck), so that there is nothing to
# count; ci/shard-merge.sh wants counters of one of the shard's two runs.
need_covdata() {
    if [ -z "$(find "$outdir/covdata-$id" -type f -name 'covcounters.*' -size +0c)" ]; then
        if [ "$tests_failed" -eq 0 ] && [ -z "$only" ]; then
            gate "the run wrote no coverage data"
        else
            echo "ci/shard.sh: the run wrote no coverage data"
        fi
    fi
}

# run_go: the go and features kinds.
run_go() {
    mkdir -p "$outdir/covdata-$id" "$outdir/allure-results-$id"
    test_command run_it || tests_failed=1
    [ "$tests_failed" -eq 0 ] || result=1
    if [ "$kind" = go ]; then
        junit=$outdir/junit-$id.xml
        if [ -s "$junit" ]; then
            go run ./ci/junit2allure -group unit -o "$outdir/allure-results-$id" "$junit" || gate "the Allure results could not be written"
        fi
    else
        junit=$outdir/junit-$id-gotestsum.xml
    fi
    need_junit "$junit"
    need_covdata
}

run_e2e() {
    if ! (cd e2e && npm ci --no-audit --no-fund) > "$outdir/e2e-install-$id.log" 2>&1; then
        echo "ci/shard.sh: e2e npm ci failed (see $out/e2e-install-$id.log)"
        result=1
        return
    fi
    mkdir -p "$outdir/playwright-$id" "$outdir/covdata-$id"
    if [ -n "$part" ] && [ -z "$only" ]; then
        if ! part_command run_it || [ ! -s "$outdir/playwright-$id/part.json" ]; then
            echo "ci/shard.sh: ci/shardplan wrote no titles for the part $id"
            result=1
            return
        fi
    fi
    test_command run_it || tests_failed=1
    [ "$tests_failed" -eq 0 ] || result=1
    if [ -f "$outdir/playwright-$id/junit.xml" ]; then
        cp "$outdir/playwright-$id/junit.xml" "$outdir/junit-$id.xml"
        # The run ended, so the complete file stands in for the partial one.
        rm -f "$outdir/junit-$id-partial.xml"
    fi
    if [ -d "$outdir/playwright-$id/allure-results" ]; then
        mv "$outdir/playwright-$id/allure-results" "$outdir/allure-results-$id"
    fi
    need_junit "$outdir/junit-$id.xml"
    need_covdata
}

run_vitest() {
    if ! (cd web && npm ci --no-audit --no-fund); then
        echo "ci/shard.sh: web npm ci failed"
        result=1
        return
    fi
    test_command run_it || result=1
    need_junit "$outdir/junit-vitest.xml"
    if [ ! -s "$outdir/web-coverage/coverage-summary.json" ]; then
        echo "ci/shard.sh: the run wrote no coverage data"
        result=1
    fi
}

run_shard() {
    echo "ci/shard.sh: shard $id ($kind, $class): $members"
    result=0
    tests_failed=0
    case "$kind" in
        vitest) run_vitest ;;
        e2e) if try_go_cache && build_web; then run_e2e; else result=1; fi ;;
        *) if try_go_cache && build_web; then run_go; else result=1; fi ;;
    esac
    # ci/shard-merge.sh counts a shard as passed on this word alone: a run that
    # was cut before it ended leaves none.
    if [ "$result" -eq 0 ]; then
        echo green > "$outdir/status-$id.txt"
        echo "ci/shard.sh: shard $id is green"
    else
        echo failed > "$outdir/status-$id.txt"
        echo "ci/shard.sh: shard $id failed"
    fi
    return "$result"
}

# The log holds what the console shows. A pipeline's status is tee's, so the
# shard's own goes through a file.
status_file=$(mktemp)
{
    if run_shard; then verdict=0; else verdict=1; fi
    echo "$verdict" > "$status_file"
} 2>&1 | tee "$outdir/$id.log"
status=$(cat "$status_file")
rm -f "$status_file"
exit "${status:-1}"
