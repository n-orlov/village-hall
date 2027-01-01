#!/bin/sh
# ci/two-builds-check.sh [<shard id> <shard id>] — two builds' shards beside each
# other on one host (R9). Two shards of ci/shards.json (by default
# features-sqlite-03 and features-postgres-01) run at the same time, each in a
# checkout of its own of this one's HEAD, under .two-builds/, with a build id of
# its own. When the first of them ends, the pipeline's cleanup
# (ci/cleanup-containers.sh) removes that build's containers while the other's
# run. Beside its shard's containers each build holds one that cannot end by
# itself, as a try that was cut leaves one.
#
# It exits 0 when both shards are green, the cleanup left no container of its
# own build and the other build's container that cannot end by itself is still
# there; 1 when not, and 2 on a usage error. The shards' logs go to
# $BOARD_CI_OUT/two-builds/ (ci-results when unset).
set -eu
set -f # no word here is ever a file pattern

case $# in
    0 | 2) ;;
    *)
        echo "usage: ci/two-builds-check.sh [<shard id> <shard id>]" >&2
        exit 2
        ;;
esac
shard_a=${1:-features-sqlite-03}
shard_b=${2:-features-postgres-01}

cd "$(dirname "$0")/.."
# The checkouts are bind-mounted by the host's daemon, so under their HOST paths.
host=${RALPHD_HOST_WORKSPACE:-$PWD}
out=${BOARD_CI_OUT:-ci-results}/two-builds
work=.two-builds
image=${BOARD_CI_IMAGE:-$(sh ci/image-name.sh toolchain)}

job=two-builds/${JOB_NAME:-local}
build=${BUILD_NUMBER:-0}
id_a=$(ci/attempt-id.sh "$job" "$build-1" "$shard_a" "$$")
id_b=$(ci/attempt-id.sh "$job" "$build-2" "$shard_b" "$$")
# The shards are run as a push build runs them, under their own ids alone.
unset BOARD_CI_RUN_ID BOARD_CI_GO_EXTRA_FLAGS

# Whatever ends the check, no container or checkout of it stays. A shard that
# still runs ends when its container is removed; one that has none yet is waited
# for, so that it starts none behind the check's back.
started=
finish() {
    trap - EXIT
    tries=0
    while :; do
        ci/cleanup-containers.sh "$id_a" || :
        ci/cleanup-containers.sh "$id_b" || :
        if [ -z "$started" ] || [ "$tries" -ge 30 ] || { [ -f "$work/a.rc" ] && [ -f "$work/b.rc" ]; }; then
            break
        fi
        tries=$((tries + 1))
        sleep 1
    done
    rm -rf "$work"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM

fail() {
    echo "ci/two-builds-check.sh: $1" >&2
    for side in a b; do
        if [ -f "$out/$side.log" ]; then
            echo "--- $out/$side.log" >&2
            cat "$out/$side.log" >&2
        fi
    done
    exit 1
}

rm -rf "$work" "$out"
mkdir -p "$work" "$out"
sha=$(git rev-parse HEAD)
for side in a b; do
    git clone --quiet --no-checkout . "$work/$side"
    git -C "$work/$side" checkout --quiet --detach "$sha"
    # The pipeline's web build, when this checkout holds it (ci/web-build.sh).
    if [ -f internal/webui/dist/.ci-stashed-build ]; then
        mkdir -p "$work/$side/internal/webui/dist"
        cp -R internal/webui/dist/. "$work/$side/internal/webui/dist/"
    fi
done

# start <side> <shard> <id>: the shard in the background; its exit status goes to
# $work/<side>.rc when it ends.
start() {
    (
        rc=0
        (cd "$work/$1" && env "RALPHD_RUN_ID=$3" "RALPHD_HOST_WORKSPACE=$host/$work/$1" BOARD_CI_OUT=ci-results \
            ci/shard.sh "$2") > "$out/$1.log" 2>&1 || rc=$?
        echo "$rc" > "$work/$1.rc.new"
        mv "$work/$1.rc.new" "$work/$1.rc"
    ) &
    echo "ci/two-builds-check.sh: build $1: shard $2 as $3"
}

# running <id>: the ids of the running containers of an attempt.
running() {
    docker ps -q --filter "label=ralphd.run=$1"
}

start a "$shard_a" "$id_a"
start b "$shard_b" "$id_b"
started=yes

while [ -z "$(running "$id_a")" ] || [ -z "$(running "$id_b")" ]; do
    if [ -f "$work/a.rc" ] || [ -f "$work/b.rc" ]; then
        fail "a shard ended before the containers of both ran at the same time"
    fi
    sleep 1
done
echo "ci/two-builds-check.sh: the containers of both builds run at the same time"

# beside <id>: starts a container of the build that only a cleanup removes, and
# prints its id.
beside() {
    docker run -d --rm --label "ralphd.run=$1" --label ralphd.role=sibling "$image" sleep 3600
}
beside_a=$(beside "$id_a") || fail "no container could be started beside the shard of $id_a"
beside_b=$(beside "$id_b") || fail "no container could be started beside the shard of $id_b"

while [ ! -f "$work/a.rc" ] && [ ! -f "$work/b.rc" ]; do
    sleep 1
done
if [ -f "$work/a.rc" ]; then
    ended=a ended_id=$id_a other=b other_id=$id_b kept=$beside_b
else
    ended=b ended_id=$id_b other=a other_id=$id_a kept=$beside_a
fi
if [ -f "$work/$other.rc" ]; then
    fail "both shards had ended before the cleanup of build $ended ran, so nothing ran beside it"
fi

echo "ci/two-builds-check.sh: cleanup of build $ended while the containers of build $other run"
ci/cleanup-containers.sh "$ended_id" || fail "the cleanup of build $ended failed"
left=$(docker ps -aq --filter "label=ralphd.run=$ended_id")
[ -z "$left" ] || fail "the cleanup of build $ended left its containers: $(echo "$left" | tr '\n' ' ')"
# The shard's own containers may end by themselves while the cleanup runs, so the
# one that cannot is what shows a removal. A shard whose container was removed is
# red below.
docker ps -q --no-trunc --filter "label=ralphd.run=$other_id" | grep -qxF "$kept" ||
    fail "the cleanup of build $ended removed container $kept of build $other"
echo "ci/two-builds-check.sh: the cleanup of build $ended left build $other alone"

while [ ! -f "$work/a.rc" ] || [ ! -f "$work/b.rc" ]; do
    sleep 1
done
red=
for side in a b; do
    shard=$shard_a
    [ "$side" = a ] || shard=$shard_b
    status=$(cat "$work/$side/ci-results/status-$shard.txt" 2> /dev/null) || status=
    if [ "$(cat "$work/$side.rc")" = 0 ] && [ "$status" = green ]; then
        echo "ci/two-builds-check.sh: build $side: shard $shard is green"
    else
        red="$red $shard"
    fi
done
[ -z "$red" ] || fail "not green:$red"
echo "ci/two-builds-check.sh: passed"
