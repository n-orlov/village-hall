#!/bin/sh
# A stand-in for a board binary whose `serve` ends before it listens
# (harness_listen_test.go).
case "$1" in
admin) sleep 1 ;;
serve)
	echo "serve: the store would not open" >&2
	exit 3
	;;
esac
