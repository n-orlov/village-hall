#!/bin/sh
# ci/cause.sh <results dir> — the cause of a failed Jenkins build, for the build
# description, and with --failures what failed and why, for the build summary
# (SPEC §15.4, docs/ci.md "The colour, the summary and the cause line").
#
# It prints one line, "cause: <cause>[, <cause>...]", and nothing when no record
# names a cause. The line names every cause that applies, in the fixed order
# test, gate, infrastructure, timeout, joined by ", " ("cause: test, gate"); one
# cause prints as a single word. ci/summary.sh --cause carries the line into the
# build description.
#
#   ci/cause.sh --failures <results dir>
#
# prints one "- <unit> (<cause>): <reason>" line for each thing that failed, the
# list ci/summary.sh puts first; the cause line is the union of their causes. A
# test that failed again on a second node has a line of its own, with both nodes.
#
# It reads only the records the units already write and needs nothing but a
# POSIX shell, grep and awk: the report step runs it on the agent itself, with
# no CI image and no Docker, so a build whose units failed on infrastructure
# (Docker gone among them) still gets its cause. What failed is every unit whose
# row of distributed/timing.md did not end "pass", by its last try's outcome,
# the build itself when it reached its outer limit (outer-limit.txt), and every
# line of leg-divergence.txt. A flaky list is no failure
# (ci/flakygate.sh). The causes:
#
#   test            a test unit's command failed (fail:<status>): a shard,
#                   Vitest, a Stability run or a shard's second opinion.
#   gate            any other unit's command failed (Lint, Quality, the image
#                   lanes, Web UI, mutation, Perf), a test unit failed on
#                   something that is no test (gate-<id>.txt, ci/shard.sh), or
#                   the SQLite and Postgres legs gave different final answers
#                   (leg-divergence.txt).
#   infrastructure  a unit's last try ended infra:<why> (ci/attempt-class.sh),
#                   or a failing test's output holds a dependency fetch that
#                   failed on the network: npm's "npm error code" ECONNRESET,
#                   ETIMEDOUT, EAI_AGAIN, ECONNREFUSED, ENOTFOUND or E5xx, an
#                   "npm error network" line or a 5xx "- GET https://..." line
#                   (npm ERR! for older npm), or Go's "go: <module>@<version>:"
#                   (or "verifying <module>@<version>:") error reading the module
#                   proxy's /@v/ or the checksum database's /lookup/ with a 5xx
#                   status, or its Get "https://..." failing on dial tcp, an i/o
#                   timeout, a connection reset by peer or a TLS handshake
#                   timeout. Each pattern is anchored on the tool's own wording,
#                   so prose that says "network" is no match. The output is read
#                   where a unit keeps it: each stability run ci/stability.sh
#                   labelled FAIL (its run-<k>.log under
#                   ci-results/stability/run-<i>/, one "--- FAIL:" block per
#                   failing test) for the unit Stability <i>, junit-<id>.xml for
#                   a go shard, and junit-go.xml for the Suite unit of
#                   ci/suite.sh when "error: Go package matrix" is the only
#                   reason its suite-failures.txt holds. A unit whose every
#                   failure is such a fetch is infrastructure and not test; one
#                   with any other failure beside it (another test's assertion,
#                   a panic, a package that did not build, a stability run with
#                   no tally) is test, and infrastructure as well when one of
#                   its failing tests was a fetch.
#   timeout         a unit's last try ran out its bound (fail:timeout), or the
#                   build reached its outer limit, whose line names the units
#                   that were still waiting.
#
# A unit whose failure does not fail the build (the toolchain publish units,
# Mutation plan) and one that did not end (aborted) are listed with no cause.
# A Quality or Perf unit that ended fail:3, the status ci/pkgtime and
# ci/perf/judge exit with for the trusted-load budget verdict alone (any other
# failure of theirs is 1; the Jenkinsfile runs them through ci/goexec.sh, which
# keeps the status go run would make 1), is reported as over its budget when the
# rest of the unit passed: for Quality, quality-gates-rc.txt is 0 and
# pkgtime.txt holds a "FAIL ... under trusted load" line and no other FAIL line;
# for Perf, perf-harness-rc.txt is 0 and perf.json says "timing_breach": true.
#
# Exit 0: a cause or none. Exit 2: a usage error.
set -eu

mode=line
if [ "${1:-}" = --failures ]; then
    mode=failures
    shift
fi
if [ $# -ne 1 ] || [ -z "$1" ]; then
    echo "usage: ci/cause.sh [--failures] <results dir>" >&2
    exit 2
fi
dir=$1

# The units whose failure is a budget verdict alone.
quality=0
if [ -f "$dir/pkgtime.txt" ] && grep -q '^FAIL .*under trusted load' "$dir/pkgtime.txt" &&
    ! grep '^FAIL ' "$dir/pkgtime.txt" | grep -qv 'under trusted load' &&
    [ -f "$dir/quality-gates-rc.txt" ] && [ "$(tr -d '[:space:]' <"$dir/quality-gates-rc.txt")" = 0 ]; then
    quality=1
fi
perf=0
if [ -f "$dir/perf.json" ] && grep -q '"timing_breach": *true' "$dir/perf.json" &&
    [ -f "$dir/perf-harness-rc.txt" ] && [ "$(tr -d '[:space:]' <"$dir/perf-harness-rc.txt")" = 0 ]; then
    perf=1
fi
harness=0
if [ -f "$dir/perf-harness-rc.txt" ] && [ "$(tr -d '[:space:]' <"$dir/perf-harness-rc.txt")" != 0 ]; then
    harness=1
fi

# The stability runs' summaries (ci/stability.sh, run with TMPDIR at
# ci-results/stability/run-<i>), one path a line.
stab=
for s in "$dir"/stability/run-*/board-stability.*/summary.log; do
    [ -f "$s" ] || continue
    stab="$stab
$s"
done

# timing.md's rows:
# | unit | result | attempt | node | queue (min) | run (min) | outcome |
timing="$dir/distributed/timing.md"
[ -f "$timing" ] || timing=/dev/null

CAUSE_DIR="$dir" CAUSE_STAB="$stab" LC_ALL=C awk -F'|' -v mode="$mode" -v quality="$quality" -v perf="$perf" -v harness="$harness" '
        function trim(s) { gsub(/^[ \t]+|[ \t]+$/, "", s); return s }
        function slug(s) {
            s = tolower(s); gsub(/[^a-z0-9]+/, "-", s); gsub(/^-|-$/, "", s)
            return s
        }
        # Whether one line of a failing test output is a dependency fetch
        # that failed on the network: npm reaching its registry, the Go
        # module proxy or checksum database. Anchored on the wording of the tools
        # themselves, so a test whose message merely says "network" is no match.
        function fetchnet(l) {
            sub(/\r$/, "", l)
            # npm 7+ prints "npm error", older npm "npm ERR!".
            if (l ~ /^[ \t]*npm (error|ERR!) code (ECONNRESET|ETIMEDOUT|EAI_AGAIN|ECONNREFUSED|ENOTFOUND|E5[0-9][0-9])[ \t]*$/) return 1
            if (l ~ /^[ \t]*npm (error|ERR!) network([ \t]|$)/) return 1
            if (l ~ /^[ \t]*npm (error|ERR!) 5[0-9][0-9] [^ \t].* - GET https?:\/\//) return 1
            # go: <module>@<version>: reading https://<proxy>/<module>/@v/<file>: 502 Bad Gateway
            # (and verifying <module>@<version>: ... the checksum database /lookup/)
            if (l ~ /(^|[ \t])(go: |verifying )[^ \t]+@[^ \t]+: (.*: )?reading https?:\/\/[^ \t]+\/(@v|lookup)\/[^ \t]*: 5[0-9][0-9]( |$)/) return 1
            # go: <module>@<version>: Get "https://...": dial tcp ...: i/o timeout
            if (l ~ /(^|[ \t])(go: |verifying )[^ \t]+@[^ \t]+: (.*: )?Get "https?:\/\/[^"]+": .*(dial tcp[ :]|i\/o timeout|connection reset by peer|TLS handshake timeout)/) return 1
            return 0
        }
        # netlog(f): reads one failed go test log (a stability run,
        # run-<k>.log) into nnet (failing tests whose output holds a fetch
        # failure) and ngen (every other failure). A "--- FAIL:" block runs to
        # the next verdict line; a block with no output of its own (a parent of
        # failing subtests) counts as neither. A panic, a race, a package that
        # did not build or failed with no failing test, or a log with no
        # failure in it at all, is a failure of its own.
        function netlog(f,   line, inb, bmsg, bsig, nb, before) {
            inb = 0; nb = 0; before = nnet + ngen
            while ((getline line < f) > 0) {
                sub(/\r$/, "", line)
                if (line ~ /^[ \t]*--- (FAIL|PASS|SKIP): / || line ~ /^(FAIL|ok|PASS|panic:|\?|=== |WARNING: DATA RACE)/) {
                    if (inb) { if (bsig) nnet++; else if (bmsg) ngen++ }
                    inb = 0
                }
                if (line ~ /^[ \t]*--- FAIL: /) { inb = 1; bmsg = 0; bsig = 0; nb++ }
                else if (line ~ /^(panic:|WARNING: DATA RACE)/) ngen++
                else if (line ~ /^FAIL[ \t]+[^ \t]+[ \t]+\[/) ngen++
                else if (line ~ /^FAIL[ \t]+[^ \t]/) { if (nb == 0) ngen++; nb = 0 }
                else if (line ~ /^(ok|\?)[ \t]/) nb = 0
                else if (inb && line ~ /[^ \t]/) { bmsg = 1; if (fetchnet(line)) bsig = 1 }
            }
            close(f)
            if (inb) { if (bsig) nnet++; else if (bmsg) ngen++ }
            if (nnet + ngen == before) ngen++
        }
        # The text of an XML character data run, its references decoded
        # (the ones that stand for ASCII, enough for fetchnet; gotestsum
        # writes a newline as &#xA; and a double quote as &#34;).
        function xmltext(s,   out, ent, c, n, h, k) {
            out = ""
            while (match(s, /&(#[0-9]+|#[xX][0-9a-fA-F]+|[a-z]+);/)) {
                out = out substr(s, 1, RSTART - 1)
                ent = substr(s, RSTART + 1, RLENGTH - 2)
                c = substr(s, RSTART, RLENGTH)
                s = substr(s, RSTART + RLENGTH)
                if (ent == "amp") c = "&"
                else if (ent == "lt") c = "<"
                else if (ent == "gt") c = ">"
                else if (ent == "quot") c = "\""
                else if (ent == "apos") c = "\047"
                else if (ent ~ /^#[xX]/) {
                    h = tolower(substr(ent, 3)); n = 0
                    for (k = 1; k <= length(h); k++) n = n * 16 + index("0123456789abcdef", substr(h, k, 1)) - 1
                    if (n > 0 && n < 128) c = sprintf("%c", n)
                } else if (ent ~ /^#/) {
                    n = substr(ent, 2) + 0
                    if (n > 0 && n < 128) c = sprintf("%c", n)
                }
                out = out c
            }
            return out s
        }
        # netjunit(f): the failing testcases of one JUnit file into nnet and
        # ngen, by whether the failure text holds a fetch failure.
        function netjunit(f,   line, x, n, parts, i, c, body, j, ls, m, k, s) {
            x = ""
            while ((getline line < f) > 0) x = x line "\n"
            close(f)
            n = split(x, parts, "<testcase")
            for (i = 2; i <= n; i++) {
                c = parts[i]
                if (!match(c, /<(failure|error)[ >\/]/)) continue
                c = substr(c, RSTART)
                j = index(c, ">")
                body = ""
                if (substr(c, j - 1, 1) != "/") {
                    body = substr(c, j + 1)
                    if (match(body, /<\/(failure|error)>/)) body = substr(body, 1, RSTART - 1)
                    gsub(/<!\[CDATA\[|\]\]>/, "", body)
                    body = xmltext(body)
                }
                m = split(body, ls, "\n"); s = 0
                for (k = 1; k <= m; k++) if (fetchnet(ls[k])) s = 1
                if (s) nnet++; else ngen++
            }
        }
        # Whether unit u failed only because a dependency fetch failed on
        # the network, every failing test explained by one; nnet says
        # whether any was. The unit Stability <i> reads each run that
        # ci/stability.sh labelled FAIL in run-<i> (no summary there, or a
        # summary with no final tally, is a failure of its own); a go shard
        # reads its own junit-<id>.xml, and a gate-<id>.txt line is a failure
        # of its own; the Suite unit (ci/suite.sh) reads junit-go.xml when the
        # Go package matrix is the only reason it recorded. No other unit
        # records the output of its tests.
        function fetchonly(u,   m, i, s, line, done, d, k, ok, seen, own) {
            nnet = 0; ngen = 0
            if (last[u] !~ /^fail:[0-9]+$/) return 0
            if (u ~ /^Stability [0-9]+$/) {
                own = dir "/stability/run-" substr(u, 11) "/"
                m = split(ENVIRON["CAUSE_STAB"], stabs, "\n")
                for (i = 1; i <= m; i++) {
                    s = stabs[i]
                    if (index(s, own) != 1) continue
                    seen++
                    d = substr(s, 1, length(s) - length("summary.log"))
                    done = 0
                    while ((getline line < s) > 0) {
                        if (line ~ /^[0-9]+\/[0-9]+ passed$/) done = 1
                        if (line ~ /^=== RUN [0-9]+: FAIL /) {
                            k = line; sub(/^=== RUN /, "", k); sub(/:.*/, "", k)
                            netlog(d "run-" k ".log")
                        }
                    }
                    close(s)
                    if (!done) ngen++
                }
                if (!seen) ngen++
            } else if (u == "Suite") {
                ok = 1; seen = 0
                while ((getline line < (dir "/suite-failures.txt")) > 0) {
                    if (line == "error: Go package matrix") seen = 1
                    else if (line ~ /[^ \t]/) ok = 0
                }
                close(dir "/suite-failures.txt")
                netjunit(dir "/junit-go.xml")
                if (!ok || !seen) ngen++
            } else if (u ~ /^go-[0-9]+$/) {
                while ((getline line < (dir "/gate-" u ".txt")) > 0) if (line ~ /[^ \t]/) ngen++
                close(dir "/gate-" u ".txt")
                netjunit(dir "/junit-" u ".xml")
            } else return 0
            return nnet > 0 && ngen == 0
        }
        # A list joined with "; ", at most five of its n entries.
        function few(list, n,   i, out) {
            for (i = 1; i <= n && i <= 5; i++) out = out (i > 1 ? "; " : "") list[i]
            if (n > 5) out = out "; and " (n - 5) " more"
            return out
        }
        # A message cut at a space, so no character is cut apart.
        function clip(s) {
            if (length(s) <= 200) return s
            s = substr(s, 1, 200)
            sub(/ [^ ]*$/, "", s)
            return s " ..."
        }
        # The tests ci/unitrun.sh named in the summary of unit u.
        function failing(u,   f, line, t, names, seen, n, more, out) {
            f = dir "/unit-failure-" slug(u) ".txt"
            while ((getline line < f) > 0) {
                if (line ~ /^  \.\.\. and [0-9]+ more/) { t = line; sub(/^  \.\.\. and /, "", t); more = t + 0 }
                else if (line ~ /^  [^ ]+: /) {
                    t = line; sub(/^  [^ ]+: /, "", t)
                    if (!(t in seen)) { seen[t] = 1; names[++n] = t }
                }
            }
            close(f)
            out = few(names, n)
            if (more) out = out "; and " more " more in the junit files"
            return out
        }
        # The lines of a file, joined with "; ".
        function joined(f,   line, lines, n) {
            while ((getline line < f) > 0) if (line ~ /[^ \t]/) lines[++n] = trim(line)
            close(f)
            return few(lines, n)
        }
        # What the Quality unit says failed: its gates with a failed verdict and
        # the package time budget check.
        function quality_reason(   f, line, name, gates, n, out) {
            f = dir "/quality-report.txt"
            while ((getline line < f) > 0) {
                if (line ~ /^=== .* gate ===$/) { name = line; sub(/^=== /, "", name); sub(/ gate ===$/, "", name) }
                else if (line == "gate verdict: failed" && name != "") gates[++n] = name
            }
            close(f)
            if (n) out = "; failed gates: " few(gates, n)
            f = dir "/pkgtime.txt"
            while ((getline line < f) > 0) if (line ~ /^FAIL /) { out = out "; " clip(line); break }
            close(f)
            return out
        }
        # The cause words of the flags given, in the fixed order.
        function words(t, g, i, o,   out) {
            if (t) out = out ", test"
            if (g) out = out ", gate"
            if (i) out = out ", infrastructure"
            if (o) out = out ", timeout"
            return substr(out, 3)
        }
        function item(who, causes, text,   k, m, c) {
            m = split(causes, c, ", ")
            for (k = 1; k <= m; k++) has[c[k]] = 1
            if (mode == "failures") print "- " who (causes == "" ? "" : " (" causes ")") ": " text
        }
        function testunit(u) {
            return u ~ /^(go|features-sqlite|features-postgres|e2e)-[0-9]+( second opinion)?$/ || u == "Vitest" || u ~ /^Stability [0-9]+$/ || u == "Suite" || u == "E2E"
        }
        function on_nodes(u) {
            return " on " tries[u] (tries[u] == 1 ? " node" : " nodes") (nodes[u] == "" ? "" : " (" nodes[u] ")")
        }
        # A unit u whose command failed.
        function failed(u,   t, g, i, names, gates, so, causes, text, f, line, x, k) {
            if (testunit(u)) {
                if (fetchonly(u)) i = 1
                else { t = 1; i = nnet > 0 }
            } else g = 1
            names = failing(u)
            gates = joined(dir "/gate-" u ".txt")
            if (gates != "") { g = 1; if (names == "") t = 0 }
            causes = words(t, g, i, 0)
            so = u " second opinion"
            if (last[so] ~ /^fail:[0-9]+$/) {
                f = dir "/second-opinion-" u ".tsv"
                while ((getline line < f) > 0) {
                    split(line, x, "\t")
                    if (x[5] != "failed again") continue
                    k++
                    item(u, causes, x[1] " failed on " x[3] " and again on " x[4] ": " clip(x[8]))
                }
                close(f)
                if (!k) item(u, causes, "failed on " lastnode[u] " and again on " lastnode[so] (names == "" ? "" : "; failing tests: " names))
                return
            }
            text = "failed with status " substr(last[u], 6) (lastnode[u] == "" ? "" : " on " lastnode[u])
            if (last[u] == "fail:3" && u == "Quality" && quality) text = text "; a package was over its test time budget under trusted load"
            else if (last[u] == "fail:3" && u == "Perf" && perf) text = text "; a timing budget was exceeded under trusted load"
            else if (u == "Quality") text = text quality_reason()
            else if (u == "Perf" && harness) text = text "; the harness failed"
            if (names != "") text = text "; failing tests: " names
            if (gates != "") text = text "; " gates
            if (u ~ /^Toolchain / || u == "Mutation plan") { causes = ""; text = text "; this does not fail the build" }
            item(u, causes, text)
        }
        # A unit that did not end "pass". A second opinion whose tests failed
        # again is told in the lines of its shard.
        function report(u,   o, base, why, advisory) {
            o = last[u]
            advisory = u ~ /^Toolchain / || u == "Mutation plan"
            if (u ~ / second opinion$/) {
                base = substr(u, 1, length(u) - 15)
                if (o ~ /^fail:[0-9]+$/ && result[base] != "pass" && last[base] ~ /^fail:[0-9]+$/) return
            }
            if (o == "fail:timeout") item(u, advisory ? "" : "timeout", "timed out" on_nodes(u))
            else if (o ~ /^infra/) {
                why = substr(o, index(o, ":") + 1)
                gsub(/-/, " ", why)
                item(u, advisory ? "" : "infrastructure", "infrastructure: " why on_nodes(u))
            } else if (o ~ /^fail/) failed(u)
            else item(u, "", "did not end (" (o == "aborted" ? "aborted" : "no outcome") ")")
        }
        BEGIN { dir = ENVIRON["CAUSE_DIR"] }
        /^\|/ && NF >= 9 {
            name = trim($2)
            if (name == "unit" || name ~ /^-*$/) next
            if (!(name in result)) order[++n] = name
            result[name] = trim($3)
            last[name] = trim($8)
            tries[name]++
            node = trim($5)
            if (node != "-") {
                lastnode[name] = node
                if (!((name, node) in ran)) {
                    ran[name, node] = 1
                    nodes[name] = nodes[name] (nodes[name] == "" ? "" : ", ") node
                }
            }
        }
        END {
            f = dir "/outer-limit.txt"
            while ((getline line < f) > 0) if (line ~ /[^ \t]/) item("the build", "timeout", trim(line))
            close(f)
            for (i = 1; i <= n; i++) if (result[order[i]] != "pass") report(order[i])
            f = dir "/leg-divergence.txt"
            while ((getline line < f) > 0) if (line ~ /[^ \t]/) item("leg divergence", "gate", trim(line))
            close(f)
            causes = words(has["test"], has["gate"], has["infrastructure"], has["timeout"])
            if (mode == "line" && causes != "") print "cause: " causes
        }' "$timing"
