#!/bin/sh
# jenkins-image.sh: on a Jenkins agent, provide the toolchain image that
# ci/run.sh uses and make the Go cache volume ($BOARD_CI_CACHE_VOLUME) usable by
# the agent's uid.
#
# ci/image-name.sh names the image, as it does for ci/run.sh: in a Jenkins build
# board-ci:<tag>, where <tag> is ci/image-tag.sh's hash of the image's inputs, so
# a build with other inputs on the same node cannot replace it; else
# board-ci:local.
#
# The image is built here unless the site names a registry in BOARD_CI_REGISTRY
# (its address, with an optional path). Then <registry>/board-ci:<tag> is pulled for
# the node's own architecture, amd64 or arm64, and tagged with that name:
# ci/image-publish.sh puts both architectures under <tag>. With BOARD_CI_REGISTRY_USER and
# BOARD_CI_REGISTRY_CREDENTIALS_ID both set it logs in first, with the
# REGISTRY_PASSWORD the Jenkinsfile binds from that credential; the password goes on
# stdin, never on a command line. Without them the pull is anonymous. Either way it
# runs in a docker config of its own, removed again: a registry login the node
# happens to hold is never used. A registry that does not answer, a missing tag, a
# refused login or any other failure there falls back to the local build.
set -eu

# The LAN dependency cache is probed once, before the build args below are passed
# by name: an unhealthy cache is dropped, so the image build reaches upstream.
# shellcheck disable=SC1091 # linted on its own, as ci/deps-env.sh
. "$(dirname "$0")/deps-env.sh"
# shellcheck disable=SC1091 # linted on its own, as ci/registry-env.sh
. "$(dirname "$0")/registry-env.sh"

: "${BOARD_CI_CACHE_VOLUME:?set BOARD_CI_CACHE_VOLUME}"
image=$(sh "$(dirname "$0")/image-name.sh" toolchain)

# A subshell: the temporary docker config and its trap stay inside it. A login is
# cut after 60 s and a pull after 10 minutes, so a registry that stops answering
# part-way still ends in the local build. ci/registry-env.sh makes the config, so
# the pull never uses a login the node holds; `docker tag` runs in the node's own
# config, so an image pulled into another daemon than the node's is not taken.
pull_image() (
  arch=$(image_arch) || exit 1
  tag=$(sh "$(dirname "$0")/image-tag.sh") || exit 1
  ref=${BOARD_CI_REGISTRY%/}/board-ci:$tag
  config=$(mktemp -d) || exit 1
  trap 'rm -rf "$config"' EXIT
  trap 'exit 1' INT TERM
  registry_login "$config" || exit 1
  DOCKER_CONFIG="$config" timeout 600 docker pull --platform "linux/$arch" "$ref" || exit 1
  docker tag "$ref" "$image" || exit 1
  echo "ci-image: pulled the toolchain image $tag for $arch"
)

if [ -z "${BOARD_CI_REGISTRY:-}" ] || ! pull_image; then
  [ -z "${BOARD_CI_REGISTRY:-}" ] ||
    echo "ci-image: no toolchain image from the registry, building it here" >&2
  # The LAN dependency mirror reaches the build by name: an unset variable adds nothing.
  docker build --build-arg GOPROXY --build-arg npm_config_registry \
    --build-arg npm_config_fetch_timeout --build-arg npm_config_fetch_retries \
    -t "$image" -f ci/Dockerfile ci
fi
# The image owns /go-cache as 1000:1000; the agent runs as its own uid, so the
# cache volume is chowned to it once.
me="$(id -u):$(id -g)"
fix_volume() { # name, mount point, label
  docker volume inspect "$1" >/dev/null 2>&1 ||
    docker volume create --label "board.cache=$3" "$1" >/dev/null
  owner=$(docker run --rm --user 0 --entrypoint stat \
    --mount "type=volume,src=$1,dst=$2" "$image" -c %u:%g "$2")
  if [ "$owner" != "$me" ]; then
    echo "chowning $1 from $owner to $me"
    # An empty volume is populated from the image again at every container
    # start, which resets its owner: the marker file keeps it non-empty.
    docker run --rm --user 0 --entrypoint sh \
      --mount "type=volume,src=$1,dst=$2" "$image" -c 'touch "$1/.board-cache" && chown -R "$2" "$1"' sh "$2" "$me"
  fi
}
fix_volume "$BOARD_CI_CACHE_VOLUME" /go-cache go
