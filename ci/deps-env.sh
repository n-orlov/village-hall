# deps-env.sh: sourced (never executed) by ci/run.sh and ci/jenkins-image.sh before
# they forward variables or pass build args. The Jenkins site points Go, npm and
# Trivy at the LAN dependency cache through GOPROXY, npm_config_registry,
# COREPACK_NPM_REGISTRY, DEPS_TRIVY_DB_REPOSITORY and DEPS_TRIVY_JAVA_DB_REPOSITORY,
# and names the cache's health endpoint in DEPS_HEALTH_URL. This probes that
# endpoint once per call (curl: 3 s to connect, 5 s in all). HTTP 200 leaves every
# variable as it is. Any other answer, or none, drops the cache: the four registry
# and repository variables are unset and GOPROXY becomes the part after its first
# '|' (unset when it has none), so every tool reaches upstream. DEPS_HEALTH_URL
# unset: nothing is probed and nothing changes. The one line printed to stderr
# never carries the URL or any credential.
# shellcheck shell=sh

if [ -n "${DEPS_HEALTH_URL:-}" ]; then
    deps_code=$(curl --silent --output /dev/null --write-out '%{http_code}' \
        --connect-timeout 3 --max-time 5 --url "$DEPS_HEALTH_URL" 2>/dev/null) || deps_code=000
    if [ "$deps_code" = 200 ]; then
        echo "deps: cache healthy" >&2
    else
        case $deps_code in
        [1-5][0-9][0-9]) ;;
        *) deps_code="no answer" ;;
        esac
        echo "deps: cache unhealthy ($deps_code), upstream" >&2
        unset npm_config_registry COREPACK_NPM_REGISTRY \
            DEPS_TRIVY_DB_REPOSITORY DEPS_TRIVY_JAVA_DB_REPOSITORY
        if [ -n "${GOPROXY+set}" ]; then
            case $GOPROXY in
            *'|'*) GOPROXY=${GOPROXY#*|} ;;
            *) unset GOPROXY ;;
            esac
        fi
    fi
    unset deps_code
fi
