#!/bin/sh
# ci/unit-step.sh <log> <command file> — runs one command of a Jenkins unit as
# `sh -xe <command file>`: its output goes to the console and to <log>, which
# ci/attempt-class.sh reads when the unit's try did not pass, and the script
# exits with the command's status.
#
# The console follows the log with tail, not through a pipe: a process the
# command leaves behind holds the log open and blocks nothing, where a pipe
# would hold the step until the unit's bound.
#
# Exit 2: usage.
set -u

if [ $# -ne 2 ] || [ -z "$1" ] || [ ! -f "$2" ]; then
    echo "usage: ci/unit-step.sh <log> <command file>" >&2
    exit 2
fi
log=$1
command_file=$2

mkdir -p "$(dirname "$log")" && : >"$log" || exit 2
tail -n +1 -f "$log" &
follower=$!
status=0
sh -xe "$command_file" >>"$log" 2>&1 || status=$?
# tail reads a grown file within a second.
sleep 2
kill "$follower" 2>/dev/null
wait "$follower" 2>/dev/null
exit "$status"
