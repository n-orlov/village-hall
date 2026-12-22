#!/bin/sh
# image-publish.sh: publish the CI toolchain image for this node's architecture to
# the site's registry, when the registry does not hold it yet. Run from the
# repository root on a node of each architecture, amd64 and arm64; the image is
# built natively, never emulated.
#
# <registry>/board-ci:<tag>-<arch> is one architecture's image (what
# ci/jenkins-image.sh pulls) and <registry>/board-ci:<tag> the list of those
# published so far, so the one tag serves both architectures once a node of each
# has run this. <tag> is ci/image-tag.sh's hash of the image's inputs. An image
# that is there is not built again, and a list that names it is not written again.
#
# The registry is BOARD_CI_REGISTRY, with the login settings ci/jenkins-image.sh
# takes (ci/registry-env.sh); with no registry there is nothing to do. A refused
# login, a failed build or a failed push exits non-zero. No build needs this
# script to succeed: a node that finds no image builds its own.
set -eu

if [ -z "${BOARD_CI_REGISTRY:-}" ]; then
  echo "ci-image: no registry is set, nothing to publish"
  exit 0
fi
# The LAN dependency cache is probed once, before the build args below are passed
# by name: an unhealthy cache is dropped, so the image build reaches upstream.
# shellcheck disable=SC1091 # linted on its own, as ci/deps-env.sh
. "$(dirname "$0")/deps-env.sh"
# shellcheck disable=SC1091 # linted on its own, as ci/registry-env.sh
. "$(dirname "$0")/registry-env.sh"

arch=$(image_arch)
case $arch in
amd64) other=arm64 ;;
*) other=amd64 ;;
esac
tag=$(sh "$(dirname "$0")/image-tag.sh")
ref=${BOARD_CI_REGISTRY%/}/board-ci:$tag

config=$(mktemp -d)
trap 'rm -rf "$config"' EXIT
trap 'exit 1' INT TERM
registry_login "$config"

# published <ref>: the registry gives its manifest, which is left in
# $config/manifest. An answer that fails for any reason counts as not published:
# registries word a missing tag or repository differently, and a registry that is
# down fails the push.
published() {
  DOCKER_CONFIG="$config" timeout 60 docker manifest inspect "$1" >"$config/manifest"
}
# listed <arch>: the manifest last read is a list that names this architecture.
listed() {
  grep -Eq "\"architecture\": *\"$1\"" "$config/manifest"
}

built=
if published "$ref-$arch"; then
  echo "ci-image: $tag-$arch is published already, nothing to build"
else
  # The same build as ci/jenkins-image.sh's local one. No attestations: with them
  # one platform's image is pushed as a list, which cannot go into another list.
  BUILDX_NO_DEFAULT_ATTESTATIONS=1 docker build --build-arg GOPROXY --build-arg npm_config_registry \
    --build-arg npm_config_fetch_timeout --build-arg npm_config_fetch_retries \
    -t "$ref-$arch" -f ci/Dockerfile ci
  DOCKER_CONFIG="$config" timeout 1800 docker push "$ref-$arch"
  built=yes
fi

# The one tag. Read again after each write: the other architecture's node may
# have pushed its image and written the list while this one wrote it.
writes=0
while :; do
  set -- "$ref-$arch"
  ! published "$ref-$other" || set -- "$@" "$ref-$other"
  if [ -z "$built" ] && published "$ref" && listed "$arch" && { [ $# -eq 1 ] || listed "$other"; }; then
    break
  fi
  if [ "$writes" -ge 3 ]; then
    echo "ci-image: $ref does not list what was written to it" >&2
    exit 1
  fi
  writes=$((writes + 1))
  DOCKER_CONFIG="$config" timeout 60 docker manifest create "$ref" "$@" >/dev/null
  DOCKER_CONFIG="$config" timeout 600 docker manifest push --purge "$ref" >/dev/null
  built=
done
echo "ci-image: $ref serves this node's $arch image"
