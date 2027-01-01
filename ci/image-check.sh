#!/bin/sh
# ci/image-check.sh -- inspects what ci/image-build.sh built (SPEC 12.4),
# pushing nothing:
#
#   1. both platforms' manifests are in the OCI layout, each runs as a
#      non-root user from /vh, is titled "Village Hall", is 30 MB or less, and
#      each /vh is an ELF binary for that platform (ci/imagecheck, run through
#      ci/run.sh);
#   2. the image of this node's architecture (ci/image-name.sh: board:ci, in a
#      Jenkins build a tag with the build's id), loaded from
#      <dir>/board-image.tar on amd64 and <dir>/board-image-arm64.tar on arm64,
#      answers `vh version`;
#   3. the deployed configuration (command [serve], BOARD_* variables only, a
#      read-only root, tmpfs /tmp, a non-root uid, every capability dropped,
#      OIDC on a mock provider, /data holding a database written at the
#      0315466 schema) starts it and it serves that database: ci/imagecheck's
#      imagedeploy test, run through ci/run.sh, its JUnit in
#      <dir>/junit-image-deployed.xml;
#   4. a container of it answers GET /healthz with 200;
#   5. the Jenkins site's Go proxy reaches the image build when its cache is healthy,
#      upstream is used when it is not, and the address is kept nowhere
#      (ci/image-goproxy-check.sh, against a fake proxy and a scratch module).
#
# On the Jenkins agent, outside ci/run.sh for the docker parts (they need the
# docker CLI), in the Deployed check lane, which has <dir>'s tars from the
# Image build lane's ci/image-build.sh, perhaps built on another node.
#
# In a Jenkins build the tag it loads is this build's own, and it is removed
# when the script ends; no other tag is touched.
#
#   ci/image-check.sh [dir]    # default ci-results
set -eu

repo_root=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo_root"

dir=${1:-ci-results}
tag=$(sh ci/image-name.sh product)
name="board-image-check-$$"
probe_seconds=${BOARD_IMAGE_PROBE_SECONDS:-30}

# The container of the health probe goes first: it holds the image.
started=""
# shellcheck disable=SC2317 # invoked by the trap below
cleanup() {
	[ -z "$started" ] || docker rm --force "$name" >/dev/null 2>&1 || true
	[ "$tag" = board:ci ] || docker rmi --force "$tag" >/dev/null 2>&1 || true
}
trap cleanup EXIT
trap 'exit 1' INT TERM

ci/run.sh go run ./ci/imagecheck "$dir/board-image-oci.tar"

# The daemon's $tag becomes this build's image: the node may not have built
# it, or may hold the tag of another build.
case $(uname -m) in
x86_64 | amd64) image_tar=board-image.tar ;;
aarch64 | arm64) image_tar=board-image-arm64.tar ;;
*) echo "ci/image-check.sh: no image is built for $(uname -m)" >&2; exit 1 ;;
esac
docker load --input "$dir/$image_tar"

echo "ci/image-check.sh: vh version"
docker run --rm "$tag" version

echo "ci/image-check.sh: the Go proxy reaches the image build and is kept nowhere"
ci/image-goproxy-check.sh

echo "ci/image-check.sh: the deployed configuration on a database written at 0315466"
rm -f "$dir/junit-image-deployed.xml"
BOARD_IMAGE_REF=$tag ci/run.sh gotestsum --junitfile "$dir/junit-image-deployed.xml" --format testname -- \
	-tags imagedeploy -count=1 -run '^TestDeployedConfiguration' ./ci/imagecheck/
[ -s "$dir/junit-image-deployed.xml" ] || { echo "ci/image-check.sh: the deployed-configuration test wrote no JUnit file" >&2; exit 1; }

# BOARD_LISTEN is the image's :8080; publish it on a free loopback port.
started=yes
docker run --detach --name "$name" --publish 127.0.0.1::8080 "$tag" >/dev/null
port=$(docker port "$name" 8080/tcp | sed -n 's/.*://p' | head -n 1)
[ -n "$port" ] || { echo "ci/image-check.sh: no published port for $name" >&2; exit 1; }

echo "ci/image-check.sh: GET /healthz on 127.0.0.1:$port"
attempt=0
while [ "$attempt" -lt "$probe_seconds" ]; do
	if code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$port/healthz") && [ "$code" = 200 ]; then
		echo "ci/image-check.sh: /healthz answered 200"
		exit 0
	fi
	attempt=$((attempt + 1))
	sleep 1
done
echo "ci/image-check.sh: /healthz did not answer 200 within ${probe_seconds}s; container log:" >&2
docker logs "$name" >&2 || true
exit 1
