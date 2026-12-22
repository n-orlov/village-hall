#!/bin/sh
# image-tag.sh: print the CI toolchain image's tag, a hash of its inputs:
# ci/Dockerfile, every file its COPY and ADD lines take from the build context
# (ci/) and, when there is one, the context's ignore file. Nothing else under ci/
# changes the tag. A source it cannot read back from the line (a wildcard, a
# variable, a URL, a JSON array, a heredoc) is an error, never a silent omission:
# name each file.
#
#   ci/image-tag.sh [context-dir]     # default: the directory of this script
set -eu

die() {
	echo "ci/image-tag.sh: $*" >&2
	exit 1
}

cd "${1:-$(dirname "$0")}"
[ -f Dockerfile ] || die "no Dockerfile in $PWD"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' INT TERM

# The context sources of every COPY and ADD line, one per line. A COPY --from
# takes from another image or stage, which the Dockerfile's own text pins.
awk '
/^[ \t]*#/ { next }
{ sub(/\r$/, ""); line = line $0 }
line ~ /\\[ \t]*$/ { sub(/\\[ \t]*$/, "", line); next }
{
	n = split(line, word)
	line = ""
	op = toupper(word[1])
	if (op != "COPY" && op != "ADD") next
	for (i = 2; i <= n && word[i] ~ /^--/; i++)
		if (word[i] ~ /^--from=/) next
	if (i >= n) { print "ci/image-tag.sh: " op " without a source and a destination" > "/dev/stderr"; exit 1 }
	for (; i < n; i++) {
		if (word[i] ~ /^\[/ || word[i] ~ /^<</ || word[i] ~ /[][$*?"\047]/ || word[i] ~ /:\/\// || word[i] ~ /^git@/) {
			print "ci/image-tag.sh: cannot tell which files " op " " word[i] " takes: name each file" > "/dev/stderr"
			exit 1
		}
		print word[i]
	}
}
' Dockerfile >"$work/sources" || die "cannot list the Dockerfile's inputs"

printf '%s\n' ./Dockerfile >"$work/files"
for ignore in ./.dockerignore ./Dockerfile.dockerignore; do
	if [ -f "$ignore" ]; then
		printf '%s\n' "$ignore" >>"$work/files"
	fi
done
while IFS= read -r src; do
	# docker reads a source from the context root, a leading slash included.
	while [ "${src#/}" != "$src" ]; do src=${src#/}; done
	[ -e "./$src" ] || die "the Dockerfile copies $src, which $PWD does not hold"
	find "./$src" \( -type f -o -type l \) >>"$work/files"
done <"$work/sources"

# One line per input: its mode (COPY keeps the executable bit), content and path.
LC_ALL=C sort -u "$work/files" >"$work/sorted"
while IFS= read -r file; do
	mode=-
	[ ! -x "$file" ] || mode=x
	[ ! -L "$file" ] || mode="l:$(readlink "$file")"
	sum=$(sha256sum <"$file") || die "cannot read $file"
	printf '%s %s %s\n' "$mode" "${sum%% *}" "$file"
done <"$work/sorted" >"$work/manifest"
sum=$(sha256sum <"$work/manifest")
printf '%.32s\n' "$sum"
