#!/bin/sh
# ci/gocache-check.sh <cache>: read a Go build cache and say whether an output in
# it is damaged. ci/shard.sh runs it on the shared cache before the tests (R9).
#
# The go command names an output by the SHA-256 of its content, <2 hex>/<hash>-d
# (a file, or for a program it built a directory with that one file in it), and
# trusts the name when it reads one: it compares the size only. This compares the
# content, of every output, so the packages a shard needs need not be known.
#
# An output counts as damaged when the go command would use it: an entry,
# <2 hex>/<action>-a, records it with the size it has. One of another size, or
# that no entry records, is still being written or was cut short; the go command
# builds that again. A file that cannot be read is damaged too.
#
# Exit 0 without a word when no output is damaged, else 1 with one line that says
# what is. It writes nothing in the cache.
set -eu
export LC_ALL=C

cd "$1"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 143' TERM

# wrong_outputs: of the NUL-separated ./<2 hex>/<hash>-d paths on the input, those
# whose content has another hash. What cannot be read goes to $work/errors, but
# for a file another build's trim removed meanwhile.
wrong_outputs() {
    xargs -0 -r -n 256 -P 4 sha256sum 2>> "$work/errors" |
        awk '{ path = substr($0, 67); split(path, part, "/"); if (part[3] != $1 "-d") print path }'
}

: > "$work/errors"
find . -type f \( -path './??/*-d' -o -path './??/*-d/*' \) -print0 2>> "$work/errors" |
    wrong_outputs > "$work/suspects"
unread=$(grep -v 'No such file or directory' "$work/errors" | head -n 1) || true
if [ -n "$unread" ]; then
    echo "an output cannot be read: $unread"
    exit 1
fi
[ -s "$work/suspects" ] || exit 0

# An entry is written after its output is complete. So the entries are read first
# and the suspects' content once more after them: an output that was only being
# written at the first look has its right content now, or no entry here.
# shellcheck disable=SC2016 # the fields are awk's
find . -type f -path './??/*-a' -print0 2> /dev/null |
    xargs -0 -r awk '$1 == "v1" && NF == 5 { print $3 "-d", $4 }' 2> /dev/null > "$work/entries" || true
tr '\n' '\0' < "$work/suspects" | xargs -0 -r stat -c '%s %n' 2> /dev/null |
    awk 'NR == FNR { entry[$0]; next }
        { path = substr($0, length($1) + 2); split(path, part, "/"); if ((part[3] " " $1) in entry) print path }' \
        "$work/entries" - | tr '\n' '\0' | wrong_outputs > "$work/damaged"
[ -s "$work/damaged" ] || exit 0
echo "$(wc -l < "$work/damaged") damaged outputs, the first $(head -n 1 "$work/damaged")"
exit 1
