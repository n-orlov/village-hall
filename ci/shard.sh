#!/bin/sh
# ci/shard.sh — run one shard of the committed plan, ci/shards.json (R3), on a
# node or a workstation, under ci/run.sh:
#
#   ci/shard.sh <id>              # run the shard, e.g. ci/shard.sh go-01
#   ci/shard.sh --dry-run <id>    # print the two commands a run makes, run nothing
#   ci/shard.sh --results <id>    # print the names the run may write in the outdir
#
# This runs the go, features-sqlite and features-postgres kinds. It exits 0 when
# the shard is green, 1 when it is not and 2 on a usage error, an unknown id
# included. The results go to $BOARD_CI_OUT (ci-results when unset), a directory
# inside the checkout, under names that carry the shard id (docs/ci.md "Running
# one shard"). BOARD_CI_GO_EXTRA_FLAGS (the nightly's -race) reaches `go test`.
#
# The shard's container is limited so that two shards of its class fit on the
# smallest node the class may use: 2500m of memory for a light shard (a 6 GB
# node), 3g for a docker one (an 8 GB node, which also holds each shard's
# Postgres container, outside this limit), and half the node's CPUs, at most 4.
#
# `ci/shard.sh --inside <id>` is the half that runs in the container; only this
# script calls it.
set -eu
set -f # no word here is ever a file pattern

usage() {
    echo "usage: ci/shard.sh [--dry-run|--results] <shard id>" >&2
    exit 2
}

mode=run
case "${1:-}" in
    --dry-run) mode=dry; shift ;;
    --results) mode=results; shift ;;
    --inside) mode=inside; shift ;;
esac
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
    $1 == "\"members\":" { members = 1; next }
    members && $1 ~ /^\]/ { members = 0; next }
    members { split($0, q, "\""); print "member", q[2] }
' "$plan")
kind=$(printf '%s\n' "$shard" | sed -n 's/^kind //p')
class=$(printf '%s\n' "$shard" | sed -n 's/^class //p')
members=$(printf '%s\n' "$shard" | sed -n 's/^member //p' | tr '\n' ' ')
members=${members% }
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
        go) echo "junit-$id.xml covdata-$id allure-results-$id" ;;
        features-*) echo "junit-$id.xml junit-$id-serial.xml junit-$id-gotestsum.xml covdata-$id allure-results-$id" ;;
        e2e) echo "junit-$id.xml allure-results-$id playwright-$id" ;;
    esac
    echo "web-build-$id.log $id.log"
}
if [ "$mode" = results ]; then
    for name in $(result_names); do
        echo "$name"
    done
    exit 0
fi

case "$kind" in
    go | features-sqlite | features-postgres) ;;
    *)
        echo "ci/shard.sh: shard $id is of kind $kind, which this script does not run" >&2
        exit 2
        ;;
esac
if [ -z "$members" ]; then
    echo "ci/shard.sh: shard $id of $plan lists no member" >&2
    exit 2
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
ci_run_id=${BOARD_CI_RUN_ID:-}
ci_docker_host=${BOARD_CI_DOCKER_HOST:-}
gotestsum_pkg="gotest.tools/gotestsum@${GOTESTSUM_VERSION:-v1.13.0}" # as ci/suite.sh pins it

# test_command <function>: hands the shard's test command, under $outdir, to it.
test_command() {
    action=$1
    case "$kind" in
        go)
            # Every test of the packages but TestFeatures, whose scenarios are the
            # features shards'. shellcheck: the flags are a space-separated list.
            # shellcheck disable=SC2086
            set -- go run "$gotestsum_pkg" --format testname --junitfile "$outdir/junit-$id.xml" --packages "$members" \
                -- -p=2 -count=1 -skip '^TestFeatures$' "-timeout=$unit_test_timeout" "-covermode=$covermode" -cover -coverpkg=./... \
                $go_extra_flags -args "-test.gocoverdir=$outdir/covdata-$id"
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
        echo "BOARD_CI_CPUS=$cpus BOARD_CI_MEMORY=$memory ci/run.sh ci/shard.sh --inside $id"
        outdir=$out
        test_command show
        exit 0
    fi
    export BOARD_CI_CPUS="$cpus" BOARD_CI_MEMORY="$memory"
    exec ci/run.sh ci/shard.sh --inside "$id"
fi

# --- in the container ---
# No BOARD_* or VH_* variable of the caller reaches a test (as in ci/suite.sh).
for name in $(env | sed -n -e 's/^\(BOARD_[A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p' -e 's/^\(VH_[A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p' | sort -u); do
    unset "$name"
done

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

run_shard() {
    echo "ci/shard.sh: shard $id ($kind, $class): $members"
    # The binary embeds the web UI: the pipeline's stashed build (ci/web-build.sh)
    # is used as it is, else the UI is built here.
    if [ -f web/package.json ] && ! { [ -f internal/webui/dist/.ci-stashed-build ] && [ -f internal/webui/dist/index.html ]; }; then
        if ! (cd web && npm ci --no-audit --no-fund && npm run build) > "$outdir/web-build-$id.log" 2>&1; then
            echo "ci/shard.sh: the web build failed (see $out/web-build-$id.log)"
            return 1
        fi
    fi
    mkdir -p "$outdir/covdata-$id" "$outdir/allure-results-$id"
    result=0
    test_command run_it || result=1
    if [ "$kind" = go ]; then
        junit=$outdir/junit-$id.xml
        if [ -s "$junit" ]; then
            go run ./ci/junit2allure -group unit -o "$outdir/allure-results-$id" "$junit" || result=1
        fi
    else
        junit=$outdir/junit-$id-gotestsum.xml
    fi
    if [ ! -s "$junit" ]; then
        echo "ci/shard.sh: the run wrote no JUnit file"
        result=1
    fi
    if [ -z "$(find "$outdir/covdata-$id" -type f -name 'covcounters.*' -size +0c)" ]; then
        echo "ci/shard.sh: the run wrote no coverage data"
        result=1
    fi
    if [ "$result" -eq 0 ]; then
        echo "ci/shard.sh: shard $id is green"
    else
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
