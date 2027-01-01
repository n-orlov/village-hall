#!/bin/sh
# ci/image-goproxy-check.sh -- runs ci/image-build.sh against a fake Go module proxy, for
# each way the Jenkins site's dependency cache can look to a build, and fails when the
# proxy the build was given is anywhere it should not be. On the Jenkins agent, outside
# ci/run.sh (it needs the docker CLI), in the Deployed check lane, run by ci/image-check.sh.
#
# A throwaway container (the Dockerfile's own Go image) answers on two ports of its bridge
# address: 8080 stands for the cache (it also serves /healthy, 200, and /unhealthy, 503,
# which DEPS_HEALTH_URL names) and 8081 for upstream; both answer every module 404 and log
# the request. The build is the real ci/image-build.sh and the real Dockerfile, in a
# scratch repository of one module with no dependencies (or, for a failing download, one
# that no proxy has), so no product code and no internet are involved. Cases:
#
#   healthy    GOPROXY=<cache>|<upstream>, health 200: the cache is asked, then upstream
#   unhealthy  the same, health 503: ci/deps-env.sh drops the cache, only upstream is asked
#   unset      neither GOPROXY nor a health URL: no proxy of ours is asked
#
# Each case with a proxy runs the failing download once, and two successful builds, one of
# the final image and one of the Dockerfile's Go stage (BOARD_IMAGE_TARGET=build; the
# intermediate image is where a build arg would be kept). Then ci/goproxy-leak-scan.sh looks
# for any part of the case's GOPROXY in: the failing build's output, the BuildKit build
# record of every build each ci/image-build.sh run started (ci/buildx-records.sh: every
# ref its history gained, both builds of a successful run, so `docker buildx history
# inspect` of each: build args, secrets, frontend attributes), and each image's
# `docker history --no-trunc` and `docker image inspect`.
#
#   ci/image-goproxy-check.sh
set -eu

repo_root=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo_root"

buildx_image='docker/buildx-bin:0.27.0@sha256:d989e4378c270b8ae1b05ee52c99b9be6a75f1aa06fd5564beac05cddbedb86b'
buildkit_image='moby/buildkit:v0.26.0@sha256:93da6a53287490dd3b35952f73a109654ed9f260f2e6434db925125fa3ac6b2a'
# The Dockerfile's `build` stage image: it runs the fake proxy too, so nothing new is pulled.
# shellcheck disable=SC2016 # $BUILDPLATFORM is the Dockerfile's own text, matched literally
go_image=$(sed -n 's/^FROM --platform=\$BUILDPLATFORM \(golang:[^ ]*\) AS build$/\1/p' Dockerfile)
[ -n "$go_image" ] || { echo "ci/image-goproxy-check.sh: no golang image on the Dockerfile's build stage" >&2; exit 1; }

work=$(mktemp -d)
server="board-goproxy-probe-$$"
builder="board-goproxy-probe-$$"
images=""
cleanup() {
	docker buildx rm --force "$builder" >/dev/null 2>&1 || true
	docker rm --force "$server" >/dev/null 2>&1 || true
	# shellcheck disable=SC2086 # images is a list of names this script made
	[ -z "$images" ] || docker rmi --force $images >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT INT TERM

mkdir -p "$work/config/cli-plugins"
holder=$(docker create "$buildx_image" /buildx)
docker cp "$holder:/buildx" "$work/config/cli-plugins/docker-buildx"
docker rm "$holder" >/dev/null
export DOCKER_CONFIG="$work/config"
docker buildx create --name "$builder" --driver docker-container \
	--driver-opt "image=$buildkit_image" >/dev/null

cat >"$work/proxy.go" <<'GO'
package main

import (
	"fmt"
	"net/http"
	"os"
)

func serve(name, addr string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(os.Stderr, "%s %s\n", name, r.URL.Path)
		switch r.URL.Path {
		case "/healthy":
			w.WriteHeader(http.StatusOK)
		case "/unhealthy":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	})
	go func() { fmt.Fprintln(os.Stderr, http.ListenAndServe(addr, mux)); os.Exit(1) }()
}

func main() {
	serve("cache", ":8080")
	serve("upstream", ":8081")
	select {}
}
GO
docker run --detach --name "$server" --env HOME=/tmp --env GOCACHE=/tmp/gocache --env CGO_ENABLED=0 \
	--env "SRC=$(cat "$work/proxy.go")" "$go_image" \
	sh -c 'printf "%s\n" "$SRC" > /tmp/proxy.go && cd /tmp && exec go run proxy.go' >/dev/null
ip=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$server")
[ -n "$ip" ] || { echo "ci/image-goproxy-check.sh: the fake proxy has no bridge address" >&2; exit 1; }
tries=0
until [ "$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 "http://$ip:8080/healthy" || true)" = 200 ]; do
	tries=$((tries + 1))
	[ "$tries" -lt 90 ] || { echo "ci/image-goproxy-check.sh: the fake proxy never answered" >&2; docker logs "$server" >&2 || true; exit 1; }
	sleep 1
done

# scratch_repo <dir> <requires-a-missing-module: yes|no> <label>: the real build script,
# the probe script it sources, the real Dockerfile and a module with one command. The
# label makes every go.mod differ, so no case reuses another's cached download.
scratch_repo() {
	dir=$1
	mkdir -p "$dir/ci" "$dir/cmd/vh" "$dir/internal/webui/dist"
	cp ci/image-build.sh ci/deps-env.sh "$dir/ci/"
	cp Dockerfile "$dir/Dockerfile"
	printf 'module example.test/probe\n\ngo 1.26\n\n// %s\n' "$3" >"$dir/go.mod"
	if [ "$2" = yes ]; then
		printf 'require example.test/missing v1.0.0\n' >>"$dir/go.mod"
	fi
	: >"$dir/go.sum"
	printf 'package main\n\nfunc main() {}\n' >"$dir/cmd/vh/main.go"
	: >"$dir/internal/webui/dist/.ci-stashed-build"
	printf '<!doctype html>\n' >"$dir/internal/webui/dist/index.html"
}

problems=0
fail() {
	echo "ci/image-goproxy-check.sh: $*" >&2
	problems=$((problems + 1))
}

# snapshot <file-prefix>: the refs of every build the builder has run so far, taken before
# a ci/image-build.sh run.
snapshot() {
	sh ci/buildx-records.sh refs "$builder" >"$1.before" ||
		fail "the build history of the probe's builder cannot be listed"
}

# record <file-prefix> <builds> <image-tag|"">: the build record of every build that run
# started (at least <builds> of them; ci/image-build.sh runs two when it succeeds, the
# multi-platform OCI build and the amd64 load, and stops after the first when it fails),
# and the history and configuration of the image it loaded.
record() {
	sh ci/buildx-records.sh since "$builder" "$1.before" "$2" "$1.record" ||
		fail "the build records of $1 are missing or cannot be read"
	if [ -n "$3" ]; then
		docker history --no-trunc --format '{{.CreatedBy}}' "$3" >"$1.history"
		docker image inspect "$3" >"$1.inspect"
	fi
}

# run_case <name> <health-path|""> <GOPROXY|""> <proxy-is-used: cache|upstream|none>
run_case() {
	name=$1
	health=$2
	proxy=$3
	asked=$4
	out="$work/$name"
	mkdir -p "$out"
	if [ -n "$proxy" ]; then
		GOPROXY=$proxy
		export GOPROXY
	else
		unset GOPROXY
	fi
	if [ -n "$health" ]; then
		DEPS_HEALTH_URL="http://$ip:8080/$health"
		export DEPS_HEALTH_URL
	else
		unset DEPS_HEALTH_URL
	fi
	before=$(docker logs "$server" 2>&1 | wc -l)

	if [ -n "$proxy" ]; then
		scratch_repo "$out/fail" yes "$name fail"
		snapshot "$out/fail"
		# A tag of this probe's own: ci/image-build.sh would otherwise take the
		# build's product tag, and remove it from under ci/image-check.sh.
		tag="board-goproxy-probe:$name-fail-$$"
		images="$images $tag"
		if (cd "$out/fail" && BOARD_IMAGE_BUILDER=$builder BOARD_IMAGE_TAG=$tag sh ci/image-build.sh "$out/fail/out/board-image.tar") >"$out/fail.out" 2>&1; then
			fail "$name: the build of a module no proxy has succeeded"
		fi
		record "$out/fail" 1 ""
		requests=$(docker logs "$server" 2>&1 | tail -n +"$((before + 1))" | grep -v ' /\(un\)\{0,1\}healthy$' || true)
		cache=$(printf '%s\n' "$requests" | grep -c '^cache ' || true)
		upstream=$(printf '%s\n' "$requests" | grep -c '^upstream ' || true)
		case $asked in
		cache)
			if [ "$cache" -eq 0 ] || [ "$upstream" -eq 0 ]; then
				fail "$name: the cache saw $cache requests and upstream $upstream, want some of each"
			fi
			;;
		upstream)
			if [ "$cache" -ne 0 ] || [ "$upstream" -eq 0 ]; then
				fail "$name: the cache saw $cache requests and upstream $upstream, want none and some"
			fi
			;;
		esac
		if ! grep -q 'go mod download' "$out/fail.out"; then
			fail "$name: the failing build's output does not show the go mod download step"
		fi
	fi

	n=0
	for target in "" build; do
		n=$((n + 1))
		scratch_repo "$out/ok$n" no "$name ok $n"
		tag="board-goproxy-probe:$name-$n-$$"
		images="$images $tag"
		snapshot "$out/ok$n"
		(cd "$out/ok$n" && BOARD_IMAGE_BUILDER=$builder BOARD_IMAGE_TARGET=$target BOARD_IMAGE_TAG=$tag \
			sh ci/image-build.sh "$out/ok$n/out/board-image.tar") >"$out/ok$n.out" 2>&1 ||
			{ cat "$out/ok$n.out" >&2; fail "$name: the build of a module with no dependencies failed"; continue; }
		# The image tars of all the cases together do not fit a phone's /tmp, which is
		# memory; the image is loaded and nothing reads them.
		rm -rf "$out/ok$n/out"
		record "$out/ok$n" 2 "$tag"
	done

	if [ "$asked" = none ]; then
		after=$(docker logs "$server" 2>&1 | wc -l)
		[ "$after" -eq "$before" ] || fail "$name: the fake proxy was asked $((after - before)) times with no proxy configured"
		return
	fi
	set -- "build-output=$out/fail.out" "fail-record=$out/fail.record"
	for n in 1 2; do
		set -- "$@" "build-$n-output=$out/ok$n.out" "build-$n-record=$out/ok$n.record" \
			"image-$n-history=$out/ok$n.history" "image-$n-inspect=$out/ok$n.inspect"
	done
	# The scan looks for the case's GOPROXY as given, so a dropped cache address counts too.
	if ! GOPROXY=$proxy sh ci/goproxy-leak-scan.sh "$@"; then
		fail "$name: part of the Go proxy setting was kept (see the lines above)"
	fi
}

proxies="http://$ip:8080|http://$ip:8081"
run_case healthy healthy "$proxies" cache
run_case unhealthy unhealthy "$proxies" upstream
run_case unset "" "" none

if [ "$problems" -ne 0 ]; then
	docker logs "$server" 2>&1 | tail -n 30 >&2 || true
	exit 1
fi
echo "ci/image-goproxy-check.sh: the Go proxy reached the build in each case and was kept nowhere"
