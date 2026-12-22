#!/bin/sh
# ci/node-label.sh <pool label> <online nodes> [<failed node>...] — the label
# expression a unit's next try asks for (R5).
#
#   <pool label>    the label expression the unit's first try asked for, from the
#                   pipeline's settings
#   <online nodes>  the names of the nodes matching it that are online now, one
#                   per line
#   <failed node>   each node the unit has already failed on; an empty name (a
#                   try that never got a node) is ignored
#
# It prints (<pool label>) && !"<failed node>" && ..., which excludes every node
# the unit failed on. When no other node of the pool is online it prints the
# pool label alone, so the unit may run on the same node again instead of
# waiting for a node that will not come. So it does before any failure.
#
# Exit 2: no pool label, or a node name a label expression cannot quote.
#
# Plain sh, so ci/repocheck can run it against every case.
set -eu

if [ $# -lt 2 ] || [ -z "$1" ]; then
    echo "usage: ci/node-label.sh <pool label> <online nodes, one per line> [<failed node>...]" >&2
    exit 2
fi
label=$1
online=$2
shift 2

excluded=""
failed=""
for node in "$@"; do
    [ -n "$node" ] || continue
    case $node in
        *'"'* | *\\*)
            echo "ci/node-label.sh: cannot quote the node name $node" >&2
            exit 2
            ;;
    esac
    if printf '%s\n' "$failed" | grep -F -x -q -e "$node"; then
        continue
    fi
    failed="$failed
$node"
    excluded="$excluded && !\"$node\""
done

other=no
while IFS= read -r node; do
    [ -n "$node" ] || continue
    printf '%s\n' "$failed" | grep -F -x -q -e "$node" || other=yes
done <<NODES
$online
NODES

if [ -n "$excluded" ] && [ "$other" = yes ]; then
    printf '(%s)%s\n' "$label" "$excluded"
else
    printf '%s\n' "$label"
fi
