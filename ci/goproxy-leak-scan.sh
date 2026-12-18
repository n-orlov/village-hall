#!/bin/sh
# ci/goproxy-leak-scan.sh -- fails when a file holds any part of a Go proxy setting.
#
#   GOPROXY=<value> ci/goproxy-leak-scan.sh <label>=<file>...
#
# The value is read from the environment, never an argument. Its parts are the whole
# value, each element of it (split at '|' and ','; "direct" and "off" are not addresses),
# and of each element its userinfo, host with port and bare host. Each file is read as
# text; one that holds a part is reported by its label and line number, never by the part,
# and the exit status is 1. A file that cannot be read is exit status 2. ci/image-goproxy-
# check.sh runs it over everything a build could have kept the address in: the build's
# output, the buildx build metadata and history record, and the history and configuration
# of each image; ci/repocheck/goproxyscan_test.go gives it one leak in each place.
set -eu

[ -n "${GOPROXY:-}" ] || { echo "ci/goproxy-leak-scan.sh: GOPROXY is empty, there is nothing to look for" >&2; exit 2; }
[ "$#" -gt 0 ] || { echo "usage: GOPROXY=<value> ci/goproxy-leak-scan.sh <label>=<file>..." >&2; exit 2; }

status=0
for arg in "$@"; do
	label=${arg%%=*}
	file=${arg#*=}
	if [ ! -r "$file" ]; then
		echo "ci/goproxy-leak-scan.sh: $label: cannot read the file" >&2
		status=2
		continue
	fi
	awk -v label="$label" '
	BEGIN {
		value = ENVIRON["GOPROXY"]
		needle[++m] = value
		n = split(value, el, /[|,]/)
		for (i = 1; i <= n; i++) {
			e = el[i]
			if (e == "" || e == "direct" || e == "off") continue
			needle[++m] = e
			h = e
			sub(/^[A-Za-z][A-Za-z0-9+.-]*:\/\//, "", h)
			if (h ~ /@/) { u = h; sub(/@.*/, "", u); needle[++m] = u; sub(/^[^@]*@/, "", h) }
			sub(/[\/?#].*/, "", h)
			needle[++m] = h
			sub(/:[0-9]*$/, "", h)
			needle[++m] = h
		}
	}
	{
		for (i = 1; i <= m; i++)
			if (needle[i] != "" && index($0, needle[i])) { print label ": line " FNR " holds part of the Go proxy setting"; bad = 1; next }
	}
	END { exit bad }
	' "$file" >&2 || { [ $? -eq 1 ] && status=1 || status=2; }
done
exit "$status"
