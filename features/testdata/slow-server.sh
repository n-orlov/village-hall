#!/bin/sh
# A stand-in for the board binary on a slow node (harness_listen_test.go):
# `serve` logs that it listens only after 16 seconds.
case "$1" in
admin) sleep 0.2 ;;
serve)
	sleep 16
	printf '{"msg":"listening","addr":"%s"}\n' "$BOARD_LISTEN"
	exec sleep 600
	;;
esac
