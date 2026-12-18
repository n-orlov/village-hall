# Village Hall container image (SPEC 12.4). Multi-stage, final stage FROM scratch with
# the binary, CA certificates and tzdata, running as a non-root uid. Every
# builder stage runs on the build host's own platform (--platform=$BUILDPLATFORM)
# and cross-compiles with GOOS/GOARCH from the target platform, so the linux/amd64
# and linux/arm64 images are built without emulation: the final stage only
# COPYs, it never RUNs anything. Every FROM is pinned by digest, and
# ci/repocheck (dockerfiledigest_test.go, dockerfile_test.go) fails on one that
# is not, on a final stage that is not scratch or distroless, on a root user and
# on a builder stage without --platform=$BUILDPLATFORM. CI builds both platforms
# on every build and does not push them (ci/image-build.sh, ci/image-check.sh).

# The Svelte UI, embedded into the binary by the `build` stage. It is built here
# only when nothing supplies it: a CI build builds the UI once, in its Web UI unit
# (ci/web-build.sh), and ci/image-build.sh hands that output in as the named build
# context `web` (--build-context web=internal/webui/dist), which BuildKit uses in
# place of the `web` stage below, so this stage never runs. A standalone
# `docker build .` (no named context) builds the UI in it, as before.
FROM --platform=$BUILDPLATFORM node:24-trixie-slim@sha256:0820eaa85e07d0490446dd01d14707e17e6108a36988cf374899cd057eb3812d AS webbuild
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
# npm run build writes ../internal/webui/dist.
RUN mkdir -p ../internal/webui/dist && npm run build

# The UI the binary embeds, as the root of this stage: the built one above, or the
# stashed CI build when the named context `web` replaces this stage.
FROM --platform=$BUILDPLATFORM scratch AS web
COPY --from=webbuild /src/internal/webui/dist/ /

FROM --platform=$BUILDPLATFORM golang:1.26.12-trixie@sha256:d4ca7b1da911392371dfaa6475e733b7a6426da36ab8d28ccc7b0899c8191cf9 AS build
ARG TARGETOS
ARG TARGETARCH
# VERSION and REVISION are stamped into the binary (internal/version), so `vh version`
# and GET /api/v1/meta report what the image was built as; the build context has no .git.
ARG VERSION=devel
ARG REVISION=
# GOMAXPROCS bounds the compiler's threads when the builder is given one (ci/image-build.sh
# passes its CPU cap): a BuildKit step cgroup does not show Go the builder's cpu quota, so
# without it each cross-compile starts a thread per hardware thread. Unset: Go's default.
ARG GOMAXPROCS
WORKDIR /src
COPY go.mod go.sum ./
# GOPROXY is the LAN Go module cache the Jenkins site provides, when ci/deps-env.sh found
# it healthy (ci/image-build.sh hands it over as the BuildKit secret `goproxy`; no secret:
# Go's default). A secret mount, not an ARG: an ARG is recorded in the build's metadata and
# in the image history of this stage, a mount is in neither. A failing download would print
# the proxy's URL, host and address, so its output is held back and printed only without
# the lines that name any part of GOPROXY (its elements, hosts and userinfo).
RUN --mount=type=secret,id=goproxy,env=GOPROXY,required=false \
    if ! go mod download >/tmp/download.log 2>&1; then \
      awk 'BEGIN { n = split(ENVIRON["GOPROXY"], el, /[|,]/); \
            for (i = 1; i <= n; i++) { e = el[i]; if (e == "" || e == "direct" || e == "off") continue; \
              needle[++m] = e; h = e; sub(/^[A-Za-z][A-Za-z0-9+.-]*:\/\//, "", h); \
              if (h ~ /@/) { u = h; sub(/@.*/, "", u); needle[++m] = u; sub(/^[^@]*@/, "", h) } \
              sub(/[\/?#].*/, "", h); needle[++m] = h; sub(/:[0-9]*$/, "", h); needle[++m] = h } } \
          { for (i = 1; i <= m; i++) if (needle[i] != "" && index($0, needle[i])) { \
              print "go mod download: a line naming the module proxy is withheld"; next } print }' \
        /tmp/download.log >&2; \
      exit 1; \
    fi; \
    rm -f /tmp/download.log
COPY . .
COPY --from=web / internal/webui/dist/
# timetzdata embeds the time zone database, so the scratch image needs no
# /usr/share/zoneinfo; there is no .git in the build context, hence -buildvcs=false.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=false -tags timetzdata -ldflags="-s -w -X github.com/n-orlov/village-hall/internal/version.version=$VERSION -X github.com/n-orlov/village-hall/internal/version.revision=$REVISION" -o /out/vh ./cmd/vh \
 && mkdir -p /out/data

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/vh /vh
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
LABEL org.opencontainers.image.title="Village Hall"
ENV BOARD_LISTEN=:8080
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/vh"]
CMD ["serve"]
