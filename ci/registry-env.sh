# shellcheck shell=sh
# registry-env.sh: what ci/jenkins-image.sh (pulls the toolchain image) and
# ci/image-publish.sh (publishes it) share about the site's registry. Sourced.

# image_arch: the published image's name for this node's architecture.
image_arch() {
  case $(uname -m) in
  x86_64 | amd64) echo amd64 ;;
  aarch64 | arm64) echo arm64 ;;
  *) echo "ci-image: no published image for $(uname -m)" >&2; return 1 ;;
  esac
}

# registry_login <dir>: make <dir> a docker config that holds the settings' login,
# or none; the caller runs its registry calls with DOCKER_CONFIG=<dir>. With
# BOARD_CI_REGISTRY_USER and BOARD_CI_REGISTRY_CREDENTIALS_ID both set it logs in
# with REGISTRY_PASSWORD, which goes on stdin, never on a command line.
#
# The config names one registry with no login: the docker CLI looks for a keychain
# helper on the node when a config holds no entry at all, and would read the node's
# logins from it (and leave ours in it). DOCKER_AUTH_CONFIG, a login in the
# environment, is dropped for the same reason.
registry_login() {
  printf '{"auths":{"none.invalid":{}}}\n' >"$1/config.json" || return 1
  unset DOCKER_AUTH_CONFIG
  if [ -n "${BOARD_CI_REGISTRY_USER:-}" ] && [ -n "${BOARD_CI_REGISTRY_CREDENTIALS_ID:-}" ]; then
    printf '%s\n' "${REGISTRY_PASSWORD:-}" |
      DOCKER_CONFIG="$1" timeout 60 docker login "${BOARD_CI_REGISTRY%%/*}" \
        --username "$BOARD_CI_REGISTRY_USER" --password-stdin >/dev/null || return 1
  fi
}
