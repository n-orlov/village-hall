#!/bin/sh
# Run a command in a throwaway sibling container that has the project toolchain
# (Go, Node 24, the Playwright browsers and the gate tools). Works both inside a
# ralphd job container and directly on the host.
#
#   ci/run.sh go test ./...
#   ci/run.sh sh -c 'cd web && npm run test'
#   BOARD_GODOG_PATHS=initiatives.feature ci/run.sh go test ./features/ -run TestFeatures
#
# Invariants that matter:
#   - the bind source must be a HOST path, because siblings run on the host daemon;
#     inside a ralphd job that path is $RALPHD_HOST_WORKSPACE, not /workspace
#   - the sibling runs as the calling uid/gid, so it never leaves root-owned files
#   - only the Go build cache (GOCACHE) and govulncheck's cache live in a named
#     volume shared across runs (/go-cache); the Go module cache, the npm cache, golangci-lint's
#     cache and the Trivy cache live inside the sibling and go with it, so the volume holds
#     nothing a dependency download refills (SPEC 15.3)
#   - a sibling starts with a fresh environment, so every BOARD_* variable the
#     caller set in front of ci/run.sh is forwarded explicitly (see below), and
#     nothing else is: without that, selectors like BOARD_GODOG_PATHS were
#     silently dropped and the whole feature suite ran instead of the named files
#   - BOARD_CI_MEMORY=<size> (docker's units, e.g. 12g) puts a hard memory limit
#     on the sibling's cgroup, swap included (--memory = --memory-swap): a
#     process that runs away is killed by the cgroup's own OOM killer, alone,
#     instead of the host's global one picking anything on the agent. The
#     Jenkinsfile sets it on every full-mode mutation unit (SPEC 15.3), where
#     a mutated cli.test once grew to 54 GB. Containers the sibling starts
#     through the docker socket (Postgres testcontainers) are outside it.
#   - BOARD_CI_CPUS=<n> (docker's --cpus, e.g. 4) caps the sibling's CPU time:
#     the kernel throttles its threads at n CPUs, and a throttled thread is not
#     runnable, so it does not count in the host's load average. The Jenkinsfile
#     sets it on every Core unit (R6: load at most 12 on int21h-ws, 12 hardware
#     threads, where an uncapped Go build of a cold cache ran 25-30 threads).
#     Empty or unset: no cap.
#   - the image is BOARD_CI_IMAGE, else the one ci/image-name.sh names:
#     board-ci:<hash of this checkout's image inputs> in a Jenkins build,
#     where a node's daemon is shared by builds, and board-ci:local elsewhere
set -eu

# The LAN dependency cache is probed once per call, before anything is forwarded: an
# unhealthy cache is dropped here, so the sibling reaches upstream (ci/deps-env.sh).
# shellcheck disable=SC1091 # linted on its own, as ci/deps-env.sh
. "$(dirname "$0")/deps-env.sh"

workspace=${RALPHD_HOST_WORKSPACE:-$PWD}
image=${BOARD_CI_IMAGE:-$(sh "$(dirname "$0")/image-name.sh" toolchain)}
volume=${BOARD_CI_CACHE_VOLUME:-board-go-cache}
memory=${BOARD_CI_MEMORY:-}
cpus=${BOARD_CI_CPUS:-}

if ! docker image inspect "$image" >/dev/null 2>&1; then
    echo "error: image $image not found; build it with:" >&2
    echo "  docker build -t $image -f ci/Dockerfile ci" >&2
    exit 1
fi

# Deliberately shared across runs: the Go build cache is the whole point, so the volume is
# named after the toolchain rather than a run id. Remove it to force a cold build.
if ! docker volume inspect "$volume" >/dev/null 2>&1; then
    docker volume create --label board.cache=go "$volume" >/dev/null
fi

# The sibling command is assembled by appending the docker prefix *after* the
# caller's own argv and then rotating that argv to the end, so the forwarded `env`
# assignments can sit between the image name and the command being run.
user_argc=$#

set -- "$@" docker run --rm \
    --user "$(id -u):$(id -g)" \
    --workdir /w \
    --mount "type=bind,src=$workspace,dst=/w" \
    --mount "type=volume,src=$volume,dst=/go-cache" \
    ${memory:+--memory=$memory --memory-swap=$memory} \
    ${cpus:+--cpus=$cpus} \
    ${RALPHD_RUN_ID:+--label ralphd.run=$RALPHD_RUN_ID} \
    ${RALPHD_RUN_ID:+--label ralphd.role=sibling}

# The docker socket (the Postgres leg of the feature matrix): the sibling mounts
# the host daemon's socket, joins the socket's group so the non-root uid can use
# it (the group of the link's target when the path is a symbolic link, since a
# link has a group of its own that grants nothing), and resolves
# host.docker.internal to the docker host. Containers the
# features harness starts through testcontainers are siblings of this one, on
# the host daemon; their published ports are on the host, so the harness reaches
# them at host.docker.internal (BOARD_CI_DOCKER_HOST) and labels them as
# siblings with the run id (BOARD_CI_RUN_ID). The socket's HOST path is the same
# path the caller sees, since a ralphd job container mounts it at that path.
sock=${BOARD_CI_DOCKER_SOCK:-/var/run/docker.sock}
# The module, npm, golangci-lint and Trivy caches sit in the sibling's own filesystem (not under /go-cache, on
# no volume): `docker run --rm` removes them with the container, and a download fills them
# from the LAN cache or upstream. The Trivy cache is ci/quality.sh's and ci/release-build.sh's own
# directory under the sibling's /tmp.
extra_env="GOMODCACHE=/tmp/gomod npm_config_cache=/tmp/npm-cache GOLANGCI_LINT_CACHE=/tmp/golangci"
if [ -S "$sock" ]; then
    sock_gid=$(stat -L -c %g "$sock" 2>/dev/null || stat -L -f %g "$sock")
    set -- "$@" \
        --mount "type=bind,src=$sock,dst=/var/run/docker.sock" \
        --group-add "$sock_gid" \
        --add-host host.docker.internal:host-gateway
    extra_env="$extra_env BOARD_CI_DOCKER_HOST=host.docker.internal"
fi
if [ -n "${RALPHD_RUN_ID:-}" ]; then
    extra_env="$extra_env BOARD_CI_RUN_ID=$RALPHD_RUN_ID"
fi
set -- "$@" "$image"

# Forward every BOARD_* variable present in the caller's environment, as an `env`
# prefix on the command itself. This makes
#   BOARD_GODOG_PATHS=x ci/run.sh go test ./features/ -run TestFeatures
# behave exactly like the longhand form
#   ci/run.sh env BOARD_GODOG_PATHS=x go test ./features/ -run TestFeatures
# which keeps working unchanged. The BOARD_CI_* values above come first, so a
# caller's own value of the same name wins.
# The LAN dependency mirror (GOPROXY, npm, and the two Trivy database repositories) is
# forwarded the same way when the Jenkins folder sets it, so go, npm and trivy in the
# sibling fetch through it.
forwarded=$(env | sed -n 's/^\(BOARD_[A-Za-z0-9_]*\|GOPROXY\|npm_config_registry\|npm_config_fetch_timeout\|npm_config_fetch_retries\|COREPACK_NPM_REGISTRY\|DEPS_TRIVY_DB_REPOSITORY\|DEPS_TRIVY_JAVA_DB_REPOSITORY\)=.*/\1/p' | sort -u)
if [ -n "$forwarded" ] || [ -n "$extra_env" ]; then
    set -- "$@" env
    for assignment in $extra_env; do
        set -- "$@" "$assignment"
    done
    for name in $forwarded; do
        eval "set -- \"\$@\" \"$name=\${$name}\""
    done
fi

rotated=0
while [ "$rotated" -lt "$user_argc" ]; do
    head=$1
    shift
    set -- "$@" "$head"
    rotated=$((rotated + 1))
done

exec "$@"
