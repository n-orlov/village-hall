#!/bin/sh
# ci/shard-plan.sh <build number> [branch] -- regenerate the shard plan
# (ci/shards.json) from the JUnit files of one Jenkins build of village-hall/ci
# (docs/ci.md "The shard plan"). The branch is main unless given.
#
# JENKINS_URL names the Jenkins site; with JENKINS_USER and JENKINS_TOKEN set,
# the download logs in as that user (the token goes to curl on stdin). The files
# are kept under ci-results/shardplan/, and the planner runs in ci/run.sh.
set -eu

if [ $# -lt 1 ] || [ $# -gt 2 ]; then
    echo "usage: ci/shard-plan.sh <build number> [branch]" >&2
    exit 2
fi
number=$1
branch=${2:-main}
case "$number" in
    '' | *[!0-9]*)
        echo "ci/shard-plan.sh: the build number is not a number: $number" >&2
        exit 2
        ;;
esac
if [ -z "${JENKINS_URL:-}" ]; then
    echo "ci/shard-plan.sh: set JENKINS_URL to the Jenkins site" >&2
    exit 2
fi

cd "$(dirname "$0")/.."

# A branch job's name is the branch with "/" written %2F, encoded once more in
# the URL.
job=$(printf '%s' "$branch" | sed 's|/|%252F|g')
url="${JENKINS_URL%/}/job/village-hall/job/ci/job/$job/$number/artifact/ci-results"
dir="ci-results/shardplan/$(printf '%s' "$branch" | tr '/' '-')-$number"
mkdir -p "$dir"

# curl's config on stdin: the credential is in no process's arguments.
login() {
    if [ -n "${JENKINS_USER:-}" ] && [ -n "${JENKINS_TOKEN:-}" ]; then
        printf 'user = "%s:%s"\n' "$JENKINS_USER" "$JENKINS_TOKEN"
    fi
}

for file in junit-go.xml junit-features-gotestsum.xml junit-features-postgres-gotestsum.xml junit-playwright.xml; do
    login | curl -fsS -g -K - -o "$dir/$file" "$url/$file"
done

ci/run.sh go run ./ci/shardplan -junit "$dir" -build "$branch #$number"
