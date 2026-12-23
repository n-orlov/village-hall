#!/bin/sh
# image-name.sh: print the name under which the node's docker daemon holds an
# image of this checkout.
#
#   ci/image-name.sh toolchain   # what ci/jenkins-image.sh provides and ci/run.sh runs
#   ci/image-name.sh product     # what ci/image-build.sh loads and ci/image-check.sh runs
#
# A pool node's daemon is shared by the builds that run on it, so in a Jenkins
# build (JOB_NAME and BUILD_NUMBER both set) no name is one another build can
# move:
#
#   toolchain  board-ci:<hash of the image's inputs, ci/image-tag.sh>
#              owned by the builds with those inputs, which may share it
#   product    board:ci-<job>-<8 hex of the job's name>-<build number>
#              owned by that build; a lane removes it when it ends
#
# Anywhere else they are board-ci:local and board:ci.
set -eu

jenkins=
if [ -n "${JOB_NAME:-}" ] && [ -n "${BUILD_NUMBER:-}" ]; then
	jenkins=yes
fi

case ${1:-} in
toolchain)
	if [ -z "$jenkins" ]; then
		echo board-ci:local
	else
		hash=$(sh "$(dirname "$0")/image-tag.sh")
		echo "board-ci:$hash"
	fi
	;;
product)
	if [ -z "$jenkins" ]; then
		echo board:ci
	else
		# A tag holds letters, digits, '_', '.' and '-', 128 at most. Two job
		# names can read alike after that, so the hash tells them apart.
		job=$(printf '%s' "$JOB_NAME" | tr -c 'A-Za-z0-9_.' '-' | cut -c1-80)
		sum=$(printf '%s' "$JOB_NAME" | sha256sum)
		printf 'board:ci-%s-%.8s-%s\n' "$job" "$sum" "$BUILD_NUMBER"
	fi
	;;
*)
	echo "usage: ci/image-name.sh toolchain|product" >&2
	exit 2
	;;
esac
