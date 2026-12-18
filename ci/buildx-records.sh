#!/bin/sh
# ci/buildx-records.sh -- the BuildKit build records a buildx builder kept, for
# ci/image-goproxy-check.sh, which needs every record a ci/image-build.sh run left, not
# just the newest: that script runs two builds (the OCI layout of both platforms, then the
# amd64 image it loads), and a build arg given to either one is kept in that build's record.
#
#   ci/buildx-records.sh refs <builder>
#       prints the ref of every build in the builder's history, one per line
#   ci/buildx-records.sh since <builder> <refs-file> <min> <out>
#       writes `docker buildx history inspect --format json` of every build whose ref is
#       not a line of <refs-file> (what `refs` printed before the builds) to <out>, one
#       after another, each under a `## build record <ref>` line
#
# Exit status 1 when the history cannot be listed, a new record cannot be inspected, or
# there are fewer than <min> new records, so a record that went missing fails the probe
# instead of passing it unscanned; 2 on bad use. ci/repocheck/goproxyscan_test.go runs it
# against a stub docker.
set -eu

usage() {
	echo "usage: ci/buildx-records.sh refs <builder> | since <builder> <refs-file> <min> <out>" >&2
	exit 2
}

list() {
	docker buildx history ls --builder "$1" --format '{{.Ref}}' ||
		{ echo "ci/buildx-records.sh: cannot list the build history of builder $1" >&2; exit 1; }
}

[ "$#" -ge 2 ] || usage
case $1 in
refs)
	[ "$#" -eq 2 ] || usage
	list "$2"
	;;
since)
	[ "$#" -eq 5 ] || usage
	builder=$2
	before=$3
	min=$4
	out=$5
	[ -r "$before" ] || { echo "ci/buildx-records.sh: cannot read $before" >&2; exit 2; }
	case $min in '' | *[!0-9]*) usage ;; esac
	all=$(list "$builder")
	: >"$out"
	count=0
	for ref in $all; do
		if grep -qxF -- "$ref" "$before"; then
			continue
		fi
		count=$((count + 1))
		printf '## build record %s\n' "$ref" >>"$out"
		docker buildx history inspect "$ref" --builder "$builder" --format json >>"$out" ||
			{ echo "ci/buildx-records.sh: cannot inspect build record $ref" >&2; exit 1; }
	done
	if [ "$count" -lt "$min" ]; then
		echo "ci/buildx-records.sh: $count new build records on builder $builder, want at least $min" >&2
		exit 1
	fi
	;;
*) usage ;;
esac
