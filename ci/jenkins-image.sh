#!/bin/sh
# jenkins-image.sh: on a Jenkins agent, provide the board-ci:local image that
# ci/run.sh uses and make the Go cache volume ($BOARD_CI_CACHE_VOLUME) usable by
# the agent's uid.
#
# The image is built here unless the site names a registry in BOARD_CI_REGISTRY
# (its address, with an optional path). Then <registry>/board-ci:<tag>-<arch> is
# pulled and tagged board-ci:local: <tag> is ci/image-tag.sh's hash of the image's
# inputs and <arch> the node's own, amd64 or arm64. BOARD_CI_REGISTRY_USER with
# REGISTRY_PASSWORD (the Jenkinsfile binds it from the credential named by
# BOARD_CI_REGISTRY_CREDENTIALS_ID) logs in first, in a docker config of its own
# that is removed again; the password goes on stdin, never on a command line. A
# registry that does not answer, a missing tag, a refused login or any other
# failure there falls back to the local build.
set -eu

# The LAN dependency cache is probed once, before the build args below are passed
# by name: an unhealthy cache is dropped, so the image build reaches upstream.
# shellcheck disable=SC1091 # linted on its own, as ci/deps-env.sh
. "$(dirname "$0")/deps-env.sh"

: "${BOARD_CI_CACHE_VOLUME:?set BOARD_CI_CACHE_VOLUME}"

# A subshell: the temporary docker config and its trap stay inside it. A login is
# cut after 60 s and a pull after 10 minutes, so a registry that stops answering
# part-way still ends in the local build.
pull_image() (
  case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "ci-image: no published image for $(uname -m)" >&2; exit 1 ;;
  esac
  tag=$(sh "$(dirname "$0")/image-tag.sh") || exit 1
  ref=${BOARD_CI_REGISTRY%/}/board-ci:$tag-$arch
  if [ -n "${BOARD_CI_REGISTRY_USER:-}" ] && [ -n "${REGISTRY_PASSWORD:-}" ]; then
    config=$(mktemp -d) || exit 1
    trap 'rm -rf "$config"' EXIT
    trap 'exit 1' INT TERM
    export DOCKER_CONFIG="$config"
    printf '%s\n' "$REGISTRY_PASSWORD" |
      timeout 60 docker login "${BOARD_CI_REGISTRY%%/*}" \
        --username "$BOARD_CI_REGISTRY_USER" --password-stdin >/dev/null || exit 1
  fi
  timeout 600 docker pull "$ref" || exit 1
  docker tag "$ref" board-ci:local || exit 1
  echo "ci-image: pulled the toolchain image $tag-$arch"
)

if [ -z "${BOARD_CI_REGISTRY:-}" ] || ! pull_image; then
  [ -z "${BOARD_CI_REGISTRY:-}" ] ||
    echo "ci-image: no toolchain image from the registry, building it here" >&2
  # The LAN dependency mirror reaches the build by name: an unset variable adds nothing.
  docker build --build-arg GOPROXY --build-arg npm_config_registry \
    --build-arg npm_config_fetch_timeout --build-arg npm_config_fetch_retries \
    -t board-ci:local -f ci/Dockerfile ci
fi
# The image owns /go-cache as 1000:1000; the agent runs as its own uid, so the
# cache volume is chowned to it once.
me="$(id -u):$(id -g)"
fix_volume() { # name, mount point, label
  docker volume inspect "$1" >/dev/null 2>&1 ||
    docker volume create --label "board.cache=$3" "$1" >/dev/null
  owner=$(docker run --rm --user 0 --entrypoint stat \
    --mount "type=volume,src=$1,dst=$2" board-ci:local -c %u:%g "$2")
  if [ "$owner" != "$me" ]; then
    echo "chowning $1 from $owner to $me"
    # An empty volume is populated from the image again at every container
    # start, which resets its owner: the marker file keeps it non-empty.
    docker run --rm --user 0 --entrypoint sh \
      --mount "type=volume,src=$1,dst=$2" board-ci:local -c 'touch "$1/.board-cache" && chown -R "$2" "$1"' sh "$2" "$me"
  fi
}
fix_volume "$BOARD_CI_CACHE_VOLUME" /go-cache go
