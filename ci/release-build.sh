#!/bin/sh
# ci/release-build.sh -- builds every release asset (SPEC 12.5) into one
# directory and pushes, uploads and tags nothing:
#
#   vh_<os>_<arch>.tar.gz      linux and darwin x amd64 and arm64, each holding
#                              `vh` at its root, built with CGO_ENABLED=0 and
#                              -trimpath, the version and the revision stamped in
#   vh_<os>_<arch>.cdx.json    a CycloneDX SBOM per tarball (Trivy)
#   village-hall-image.cdx.json  the SBOM of the linux/amd64 image
#   install.sh, INSTALL-AGENT.md  copied from this commit
#   checksums.txt              `<sha256>  <file>` for every other file above
#   image/board-image-oci.tar  the multi-arch image `village-hall:<version>` as an
#                              OCI layout (linux/amd64 and linux/arm64), built by
#                              ci/image-build.sh; not a release asset: the publish
#                              step pushes it (ci/release-publish.sh)
#
# The image is built once per architecture. A release builds it here. The dry run
# (ci/release-check.sh, the Release dry run lane) sets BOARD_RELEASE_IMAGE_DIR to the
# directory holding the board-image-oci.tar and board-image.tar the unit's own
# ci/image-build.sh already produced: this script then builds no image, names the
# OCI layout's image village-hall:<version> (ci/oci-name.sh, which changes only the
# index and leaves every image blob as it was) and scans that docker-save tar for
# the SBOM, so the image the release check inspects is the image under test.
#
# The files at the top of <outdir> are the release's assets; image/ holds the
# image. Run it on the CI agent outside ci/run.sh (the image build needs the
# docker CLI); the Go, npm, tar and Trivy parts go through ci/run.sh, so <outdir>
# must be inside this checkout. ci/release-check.sh runs it as the dry run.
# The web UI is built here only when no build of this CI run is stashed beside
# the source (internal/webui/dist/.ci-stashed-build, ci/web-build.sh).
#
#   ci/release-build.sh <version> <outdir>    # version: vMAJOR.MINOR.PATCH[-pre]
#
# The revision is BOARD_IMAGE_REVISION or the checked-out commit.
set -eu

repo_root=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo_root"

die() {
	echo "ci/release-build.sh: $*" >&2
	exit 1
}

[ $# -eq 2 ] || die "usage: ci/release-build.sh <version> <outdir>"
version=$1
if ! printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'; then
	die "version \"$version\" is not vMAJOR.MINOR.PATCH[-pre]"
fi

rm -rf "$2"
mkdir -p "$2"
outdir=$(cd "$2" && pwd -P)
rel=${outdir#"$repo_root"/}
[ "$rel" != "$outdir" ] || die "$2 is not inside the checkout $repo_root"

revision=${BOARD_IMAGE_REVISION:-$(git rev-parse HEAD)}
epoch=$(git log -1 --format=%ct "$revision" 2>/dev/null || date +%s)
work="$rel/.work"
mkdir -p "$outdir/.work"
trap 'rm -rf "$outdir/.work"' EXIT INT TERM

targets="linux_amd64 linux_arm64 darwin_amd64 darwin_arm64"
ldflags="-s -w -X github.com/n-orlov/village-hall/internal/version.version=$version -X github.com/n-orlov/village-hall/internal/version.revision=$revision"

# The web UI is built once per CI build (ci/web-build.sh, the Jenkins Web UI unit):
# the Release dry run lane unstashes that build, and the marker ci/web-build.sh leaves beside
# it means the dry run builds none. A release (no marker) builds it here.
if [ -f internal/webui/dist/.ci-stashed-build ] && [ -f internal/webui/dist/index.html ]; then
	echo "ci/release-build.sh: the web UI, embedded into every binary (the stashed build, no second web build)"
else
	echo "ci/release-build.sh: the web UI, embedded into every binary"
	ci/run.sh sh -c '[ -x web/node_modules/.bin/vite ] || (cd web && npm ci --no-audit --no-fund); cd web && npm run build'
fi

for target in $targets; do
	os=${target%_*}
	arch=${target#*_}
	echo "ci/release-build.sh: vh $version for $os/$arch"
	mkdir -p "$outdir/.work/$target"
	ci/run.sh env CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
		go build -trimpath -buildvcs=false -tags timetzdata -ldflags "$ldflags" \
		-o "$work/$target/vh" ./cmd/vh
	# Same bytes for the same inputs: sorted, root-owned, the commit's own time.
	ci/run.sh sh -c "tar -C '$work/$target' --sort=name --owner=0 --group=0 --numeric-owner --mtime='@$epoch' --mode=0755 -cf - vh | gzip -n -9 > '$rel/vh_$target.tar.gz'"
done

# Trivy reads the module list a Go binary carries; the license scanner needs no
# vulnerability database, but a Java archive in the scanned tree or image makes Trivy ask for the
# Java database in either scanner mode. Every call therefore takes its database flags from the one
# function (trivyDBArgs, printed by ci/qualitycheck -trivy-db-args inside the same sibling, so they
# follow the health probe that sibling's ci/run.sh made). The sibling checks the helper's exit
# status before it runs trivy: a helper that fails stops the scan, and the release build with it,
# so no scan falls back to trivy's native defaults while a cache is configured. The cache
# directory is in the sibling's own /tmp, on no volume.
# shellcheck disable=SC2016 # the substitution and $? are meant for the sibling's shell
db_args_set='db_args=$(go run ./ci/qualitycheck -trivy-db-args) || { echo "ci/release-build.sh: ci/qualitycheck -trivy-db-args failed (exit $?), no trivy call without its database flags" >&2; exit 1; }'
for target in $targets; do
	echo "ci/release-build.sh: SBOM of vh_$target.tar.gz"
	ci/run.sh sh -c "$db_args_set && rm -rf /tmp/sbom && mkdir -p /tmp/sbom/vh_$target && cp '$work/$target/vh' /tmp/sbom/vh_$target/ && trivy rootfs --scanners license --format cyclonedx --output '$rel/vh_$target.cdx.json' --cache-dir /tmp/trivy-cache --skip-version-check --quiet \$db_args /tmp/sbom/vh_$target"
done

mkdir -p "$outdir/image"
if [ -n "${BOARD_RELEASE_IMAGE_DIR:-}" ]; then
	prebuilt=$(cd "$BOARD_RELEASE_IMAGE_DIR" 2>/dev/null && pwd -P) || die "BOARD_RELEASE_IMAGE_DIR $BOARD_RELEASE_IMAGE_DIR is not a directory"
	prebuilt_rel=${prebuilt#"$repo_root"/}
	[ "$prebuilt_rel" != "$prebuilt" ] || die "BOARD_RELEASE_IMAGE_DIR $BOARD_RELEASE_IMAGE_DIR is not inside the checkout $repo_root"
	for want in board-image-oci.tar board-image.tar; do
		[ -s "$prebuilt/$want" ] || die "$prebuilt_rel/$want is missing or empty: run ci/image-build.sh first, this script builds no image when BOARD_RELEASE_IMAGE_DIR is set"
	done
	echo "ci/release-build.sh: the multi-arch image village-hall:$version, from the image ci/image-build.sh built in $prebuilt_rel (no second build)"
	ci/run.sh sh ci/oci-name.sh "$prebuilt_rel/board-image-oci.tar" "$rel/image/board-image-oci.tar" "village-hall:$version"
	image_tar="$prebuilt_rel/board-image.tar"
else
	echo "ci/release-build.sh: the multi-arch image village-hall:$version"
	BOARD_IMAGE_VERSION=$version BOARD_IMAGE_REVISION=$revision \
		BOARD_IMAGE_NAME="village-hall:$version" BOARD_IMAGE_TAG="village-hall:$version" \
		ci/image-build.sh "$rel/image/board-image.tar"
	image_tar="$rel/image/board-image.tar"
fi
echo "ci/release-build.sh: SBOM of the image"
ci/run.sh sh -c "$db_args_set && trivy image --input '$image_tar' --scanners license --format cyclonedx --output '$rel/village-hall-image.cdx.json' --cache-dir /tmp/trivy-cache --skip-version-check --quiet \$db_args"
# The docker-save tar only fed the SBOM; the OCI layout is the image's artifact.
rm -f "$outdir/image/board-image.tar"

cp -p install.sh INSTALL-AGENT.md "$outdir/"

echo "ci/release-build.sh: checksums.txt"
ci/run.sh sh -c "cd '$rel' && sha256sum \$(ls -p | grep -v '/\$' | grep -vx checksums.txt | LC_ALL=C sort) > checksums.txt"

for want in $(for target in $targets; do echo "vh_$target.tar.gz vh_$target.cdx.json"; done) \
	village-hall-image.cdx.json install.sh INSTALL-AGENT.md checksums.txt image/board-image-oci.tar; do
	[ -s "$outdir/$want" ] || die "$want was not produced"
done
echo "ci/release-build.sh: $version at $revision built into $outdir"
