#!/bin/sh
# ci/attempt-class.sh <try> <stage> <status> [<log file>...] — what ended a try
# of a unit that did not pass, and whether the unit gets another try (R5).
#
#   <try>     the number of the try that just ended: 1, 2, 3, ...
#   <stage>   what the try was doing: docker (asking for the Docker daemon),
#             checkout, image (pulling or building the toolchain image), unstash,
#             race (ci/race-probe.sh), or run (the unit's own command)
#   <status>  how it ended: the step's exit status, or lost (the agent is gone),
#             silent (the agent stopped answering; so are status -1 and -2), bound (the
#             unit ran out its time bound; so is status 124 of a run) or abort
#             (a person or a newer build stopped it)
#   <log>     what the try printed; a file that is not there is skipped
#
# It prints one line and exits 0:
#
#   retry: <cause>   run the unit again on another node (ci/node-label.sh)
#   stop: <cause>    the unit ends red with this cause
#
# The causes: agent lost, agent silent, Docker unavailable, disk full, checkout
# failed, image pull failed, unstash failed, shard bound reached, race detector
# unavailable, test failure, abort. The first nine are retried, 3 tries in all;
# after the third the cause reads "timed out on 3 nodes" (the bound) or
# "infrastructure: <cause> on 3 nodes". A test failure and an abort are never
# retried.
#
# Exit 2: arguments it cannot read, a passed try (status 0) among them.
#
# Plain sh, so ci/repocheck can run it against every cause.
set -eu

tries=3

usage() {
    echo "usage: ci/attempt-class.sh <try> <docker|checkout|image|unstash|race|run> <exit status|lost|silent|bound|abort> [<log file>...]" >&2
    exit 2
}

[ $# -ge 3 ] || usage
try=$1
stage=$2
status=$3
shift 3

case $try in
    '' | *[!0-9]* | 0*) usage ;;
esac
case $stage in
    docker | checkout | image | unstash | race | run) ;;
    *) usage ;;
esac
case $status in
    lost | silent | bound | abort | -1 | -2) ;;
    '' | *[!0-9]* | 0) usage ;;
esac

# logged <extended regular expression> <log file>...: a line of a log matches.
logged() {
    pattern=$1
    shift
    for log in "$@"; do
        [ -f "$log" ] || continue
        if grep -E -a -q -e "$pattern" "$log"; then
            return 0
        fi
    done
    return 1
}

# The tools' own wording. The Docker client starts its line with it, so a test
# that quotes it further along a line is not taken for the daemon being gone.
disk_full='[Nn]o space left on device|ENOSPC|[Dd]isk quota exceeded'
no_docker='^(docker: |ERROR: )?(Cannot connect to the Docker daemon|error during connect:)'
# A -race binary ends before its first test on a kernel whose address space the
# race detector does not support (some phones): the node's fault, not a test's.
# It is the whole line, indented when a test printed the output of a run it
# started (ci/suitecheck runs ci/suite.sh under -race).
no_race='^[[:space:]]*FATAL: ThreadSanitizer: unsupported VMA range[[:space:]]*$'

if [ "$status" = abort ]; then
    cause="abort"
elif [ "$status" = lost ]; then
    cause="agent lost"
elif [ "$status" = silent ] || [ "$status" = -1 ] || [ "$status" = -2 ]; then
    cause="agent silent"
elif [ "$status" = bound ] || { [ "$stage" = run ] && [ "$status" = 124 ]; }; then
    cause="shard bound reached"
elif logged "$disk_full" "$@"; then
    cause="disk full"
elif [ "$stage" = docker ] || logged "$no_docker" "$@" ||
    { { [ "$stage" = run ] || [ "$stage" = race ]; } && [ "$status" = 125 ]; }; then
    # 125 is `docker run`'s own failure, not the command's.
    cause="Docker unavailable"
elif [ "$stage" = run ] && logged "$no_race" "$@"; then
    cause="race detector unavailable"
else
    case $stage in
        checkout) cause="checkout failed" ;;
        image) cause="image pull failed" ;;
        unstash) cause="unstash failed" ;;
        race) cause="race detector unavailable" ;;
        *) cause="test failure" ;;
    esac
fi

case $cause in
    "test failure" | "abort")
        echo "stop: $cause"
        exit 0
        ;;
esac

if [ "$try" -lt "$tries" ]; then
    echo "retry: $cause"
elif [ "$cause" = "shard bound reached" ]; then
    echo "stop: timed out on $tries nodes"
else
    echo "stop: infrastructure: $cause on $tries nodes"
fi
