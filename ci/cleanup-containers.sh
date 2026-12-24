#!/bin/sh
# ci/cleanup-containers.sh <attempt id> — remove the sibling and Testcontainers
# containers of one unit attempt: those labelled ralphd.run=<attempt id>
# (ci/attempt-id.sh), by that exact id and by nothing else. A node's Docker
# daemon is shared by the builds that run on it, so a selection by role, image
# or pattern would remove another build's containers (R9). The Jenkinsfile's
# cleanUpTry and ci/two-builds-check.sh both run this script.
set -eu

if [ $# -ne 1 ] || [ -z "$1" ]; then
    echo "usage: ci/cleanup-containers.sh <attempt id>" >&2
    exit 2
fi

ids=$(docker ps -aq --filter "label=ralphd.run=$1")
[ -z "$ids" ] || {
    echo "removing leftover containers: $ids"
    # One id to a word.
    # shellcheck disable=SC2086
    docker rm -f $ids
}
