#!/bin/sh
# ci/cause.sh <results dir> — the one cause of a failed Jenkins build, for the
# build description (SPEC §15.4, docs/ci.md).
#
# It prints one line, "cause: <test|timing|flaky|infra>", and nothing when no
# record names a cause. It reads only the records the units already write and
# needs nothing but a POSIX shell, grep and awk: the report step runs it on the
# agent itself, with no CI image and no Docker, so a build whose units failed on
# infrastructure (Docker gone among them) still gets its cause. The four causes,
# tried in this order so the one a person can act on first wins:
#
#   test    a unit's command failed: its row of distributed/timing.md ended
#           "fail" and its last attempt's outcome is fail:<status> or
#           fail:timeout, except a failure the timing records explain and a
#           failure ci/flakygate.sh's lists explain (below).
#   timing  a pkgtime or perf budget gate failed under trusted load and that
#           verdict is the unit's recorded failure: the unit's last attempt
#           ended fail:3, the status ci/pkgtime and ci/perf/judge exit with
#           for a failure on the trusted budget verdict alone and for nothing
#           else (any other failure of theirs, a write error among them, is 1;
#           the Jenkinsfile runs them through ci/goexec.sh, which keeps the
#           status go run would make 1). For the Quality unit,
#           quality-gates-rc.txt (written beside the gates' own results) is 0
#           and pkgtime.txt holds a "FAIL ... under trusted load" line and no
#           other FAIL line (a missing testsuite or an unknown load is no
#           budget verdict); for the Perf unit, perf-harness-rc.txt is 0 (the
#           harness itself finished) and perf.json says "timing_breach": true
#           (ci/perf/judge: the run failed under trusted load on measured
#           latency or throughput breaches alone; a gate with no measurement
#           or a breached idle RSS is a test cause). A budget record beside an
#           attempt timeout (fail:timeout), another exit status (the gate's
#           fail:1 among them) or a harness or gates failure does not explain
#           the unit: it stays a test cause.
#   flaky   ci/flakygate.sh fires: a flaky-*.txt or leg-divergence.txt with a
#           line in it. A unit whose command failed because of that very list is
#           not a test cause: ci/suite.sh fails the Suite unit when the database
#           legs disagree, so its row ends fail:<status> beside the list. Such a
#           failure is a consequence when the unit's own summary
#           (unit-failure-<unit>.txt, which ci/unitrun.sh writes) names no
#           failing test the lists do not name, and the outcome is
#           fail:<status>, not fail:timeout. A list names a test only by its
#           exact name, byte for byte (a-b, a b, a.b and A b are four
#           scenarios), under the same classname when both carry one, never
#           by a name that contains or is contained in it. The records are read
#           as plain text, so a backslash in a title is a backslash (awk gets
#           them through its environment, never -v), and nothing in them is
#           decoded again: ci/legcompare and ci/unitrun.sh already decoded each
#           JUnit name's XML references exactly once (an apostrophe gotestsum
#           wrote as &#39; is the apostrophe in both), so a title that spells
#           out "&#39;" is another scenario than one with the apostrophe. A
#           failing scenario in Godog's own JUnit (junit-features.xml and
#           junit-features-<suite>.xml, written on the SQLite leg, a title
#           with no classname, " #k" after it when its feature repeats it) is
#           listed when it pairs with a divergent TestFeatures subtest red on
#           the SQLite leg that no other failing Godog scenario takes, and
#           that Go could have named it: the title (or the title before its
#           " #k") rewritten the way Go names a subtest, a space an underscore
#           and a control character escaped, alone or followed by the #01,
#           #02, ... Go gives a name already taken anywhere in TestFeatures.
#           Go numbers those in the order the scenarios start, so neither
#           number is read from the other: "review allocation" after a
#           "review_allocation" is review_allocation#01, and the row Godog
#           calls "publish draft #2" after a "publish_draft" is
#           publish_draft#02. gotestsum's record of the same run names each
#           of those subtests by its exact name, red on both legs or not; the
#           aggregate
#           TestFeatures is named by a divergence of its own package. The Suite
#           unit with a divergence and no failing test named at all is one too.
#           A unit that also names an unlisted failing test (a scenario red on
#           both legs among them), or ran out its bound, is a test cause.
#   infra   a unit ended "fail" with three attempts whose outcome is infra:*.
#
# Exit 0: a cause or none. Exit 2: a usage error.
set -eu

if [ $# -ne 1 ] || [ -z "$1" ]; then
    echo "usage: ci/cause.sh <results dir>" >&2
    exit 2
fi
dir=$1

# The units whose failure the budget gates explain.
# A record only says what a budget gate decided. It explains a unit's failure
# when nothing else in the unit failed: the gate (or the harness) that ran
# beside it finished with status 0, the gate's own output holds no failure that
# is not a trusted budget verdict, and the unit ended on exactly the gate's
# budget status (the awk below checks that: fail:3, never fail:1, fail:timeout
# or another status).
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

# The lines of the lists ci/flakygate.sh reads, newline-separated.
lists=
for list in "$dir"/flaky-*.txt "$dir"/leg-divergence.txt; do
    if [ -f "$list" ]; then
        lists="$lists
$(grep '[^[:space:]]' "$list" || true)"
    fi
done

# 1 when leg-divergence.txt has a line: only ci/suite.sh's Suite unit fails on it.
diverged=0
if [ -f "$dir/leg-divergence.txt" ] && grep -q '[^[:space:]]' "$dir/leg-divergence.txt"; then
    diverged=1
fi

# test, timing or infra from timing.md's rows:
# | unit | result | attempt | node | queue (min) | run (min) | outcome |
units=
if [ -f "$dir/distributed/timing.md" ]; then
    units=$(CAUSE_DIR="$dir" CAUSE_LISTS="$lists" LC_ALL=C awk -F'|' -v quality="$quality" -v perf="$perf" -v diverged="$diverged" '
        function trim(s) { gsub(/^[ \t]+|[ \t]+$/, "", s); return s }
        # A name as the Go testing package writes a subtest name: a space
        # of any kind becomes an underscore and a control character is escaped as
        # strconv.Quote would (\n, \t, \x01). Built a character at a time:
        # no replacement string is ever read for its escapes, so a backslash
        # in a scenario title stays the one backslash it is.
        function gofy(s,   out, i, ch, o) {
            out = ""
            for (i = 1; i <= length(s); i++) {
                ch = substr(s, i, 1); o = ord[ch]
                if (ch == " " || o >= 9 && o <= 13) out = out "_"
                else if (o == 194 && (substr(s, i + 1, 1) == "\205" || substr(s, i + 1, 1) == "\240")) {
                    out = out "_"; i++
                }
                else if (o == 225 && substr(s, i, 3) == "\341\232\200") { out = out "_"; i += 2 }
                else if (o == 226 && (substr(s, i, 3) ~ /^\342\200[\200-\212\250\251\257]$/ || substr(s, i, 3) == "\342\201\237")) { out = out "_"; i += 2 }
                else if (o == 227 && substr(s, i, 3) == "\343\200\200") { out = out "_"; i += 2 }
                else if (o > 0 && o < 32 || o == 127) {
                    if (o in esc) out = out "\\" esc[o]
                    else out = out sprintf("\\x%02x", o)
                } else out = out ch
            }
            return out
        }
        # Whether the Go subtest name n is what Go makes of a title whose
        # rewrite is b: b itself, or b with the "#01", "#02", ... Go appends
        # (once or more) to a name already taken in the run.
        function goname_of(n, b) {
            if (n == b) return 1
            return substr(n, 1, length(b)) == b && substr(n, length(b) + 1) ~ /^(#[0-9][0-9]+)+$/
        }
        # Whether the failing Godog scenario g (its JUnit name: the title, a
        # " #k" after it when the feature holds that title k times) can be the
        # TestFeatures subtest Go named n. Go numbers a repeated name across
        # the whole run in the order the scenarios started, so the #NN says
        # nothing about the Godog #k; only the title, rewritten the Go way, is
        # compared, byte for byte.
        function could_be(g, n) {
            if (goname_of(n, gofy(g))) return 1
            if (match(g, / #[0-9]+$/)) return goname_of(n, gofy(substr(g, 1, RSTART - 1)))
            return 0
        }
        # Kuhn augmenting path: whether the Godog scenario gi can take a
        # partner of its own among the divergent subtests.
        function pair(gi,   p) {
            for (p = 1; p <= npart; p++) {
                if (fit[gi, p] && !seen[p]) {
                    seen[p] = 1
                    if (!(p in owner) || pair(owner[p])) { owner[p] = gi; return 1 }
                }
            }
            return 0
        }
        # Whether the failing Godog scenarios gname[1..ng] are each a distinct
        # subtest a divergence names red on the SQLite leg (the one leg
        # ci/suite.sh has Godog write its JUnit on). the gotestsum record of the
        # same run names each of them too, by its exact Go name, and is
        # checked against the lists on its own; this check keeps one listed
        # subtest from standing for two Godog scenarios.
        function godog_paired(   i, p) {
            split("", owner)
            for (i = 1; i <= ng; i++) for (p = 1; p <= npart; p++) fit[i, p] = could_be(gname[i], part[p])
            for (i = 1; i <= ng; i++) {
                split("", seen)
                if (!pair(i)) return 0
            }
            return 1
        }
        # The records already hold each name as its writer named it, decoded
        # exactly once: ci/legcompare reads JUnit with encoding/xml and
        # ci/unitrun.sh decodes every XML reference of an attribute in one
        # pass. So a name is never decoded here again: a title that spells
        # out a reference ("&#39;", "&amp;") is that text, another scenario
        # than the one with the character it would stand for.
        function slug(s) {
            s = tolower(s); gsub(/[^a-z0-9]+/, "-", s); gsub(/^-|-$/, "", s)
            return s
        }
        # Whether the failing test "classname :: name" is the very test a list
        # line names: the same name, byte for byte, never one that merely
        # contains or is contained in it, and the same classname when both
        # records carry one. The aggregate TestFeatures is named by any
        # divergence of its own package.
        function listed(t) {
            split_class(t)
            if (listed_as(scls, sname)) return 1
            # " :: " may be part of a name that has no classname.
            return scls != "" && listed_as("", t)
        }
        function listed_as(c, t,   i) {
            if (t == "TestFeatures") {
                for (i = 1; i <= nlists; i++) if (ldiv[i] && lcls[i] == c) return 1
                return 0
            }
            if (t == "") return 0
            for (i = 1; i <= nlists; i++) {
                if (lname[i] == t && (c == "" || lcls[i] == "" || lcls[i] == c)) return 1
            }
            return 0
        }
        # "classname :: name" into scls and sname; a text with no " :: "
        # after a classname (which never holds a space) is all name.
        function split_class(t,   i) {
            scls = ""; sname = t
            i = index(t, " :: ")
            if (i > 1 && index(substr(t, 1, i - 1), " ") == 0) {
                scls = substr(t, 1, i - 1)
                sname = substr(t, i + 4)
            }
        }
        # Whether a summary line comes from one of the JUnit files Godog writes
        # (junit-features.xml, junit-features-<suite>.xml): Godog names a
        # scenario by its title alone, with no classname, so the whole text is
        # the title. the files of gotestsum end -gotestsum.xml, and the aborted-pass
        # marker is no scenario.
        function godog_file(f) {
            return f ~ /^junit-features(-[A-Za-z0-9_]+)?\.xml$/ && f !~ /-gotestsum\.xml$/ && f != "junit-features-aborted.xml"
        }
        # Whether unit u failed only because of the flaky or leg-divergence
        # list: its summary names no failing test the lists leave out.
        function consequence(u,   f, line, t, file, ok, named) {
            if (nlists == 0) return 0
            if (last[u] !~ /^fail:[0-9]+$/) return 0
            f = dir "/unit-failure-" slug(u) ".txt"
            ok = 1; ng = 0
            while ((getline line < f) > 0) {
                if (line ~ /^  \.\.\. and /) ok = 0
                else if (line ~ /^  [^ ]+: /) {
                    file = substr(line, 3); file = substr(file, 1, index(file, ": ") - 1)
                    t = line; sub(/^  [^ ]+: /, "", t)
                    named++
                    if (godog_file(file)) {
                        # A flaky list of Godog names names it as written.
                        if (!listed_as("", t)) gname[++ng] = t
                    } else if (!listed(t)) ok = 0
                }
            }
            close(f)
            # No failing test named (no summary, or none read from the junit
            # files): the divergence alone explains the Suite unit, nothing else.
            if (named == 0) return u == "Suite" && diverged
            if (ok && ng > 0) ok = godog_paired()
            return ok
        }
        BEGIN {
            dir = ENVIRON["CAUSE_DIR"]
            for (i = 1; i < 32; i++) ord[sprintf("%c", i)] = i
            ord[sprintf("%c", 127)] = 127
            for (i = 128; i < 256; i++) ord[sprintf("%c", i)] = i
            esc[7] = "a"; esc[8] = "b"; esc[12] = "f"; esc[10] = "n"; esc[13] = "r"; esc[9] = "t"; esc[11] = "v"
            m = split(ENVIRON["CAUSE_LISTS"], raw, "\n")
            for (i = 1; i <= m; i++) {
                t = raw[i]; c = ""; d = 0; legs = ""
                if (t ~ /^DIVERGENT /) {
                    # "DIVERGENT <classname> <name>: leg=outcome ..." (ci/legcompare)
                    d = 1
                    t = substr(t, 11)
                    if (match(t, /: [A-Za-z0-9_-]+=[a-z]+( [A-Za-z0-9_-]+=[a-z]+)*$/)) {
                        legs = " " substr(t, RSTART + 2) " "
                        t = substr(t, 1, RSTART - 1)
                    }
                    if (index(t, " ")) {
                        c = substr(t, 1, index(t, " ") - 1)
                        t = substr(t, index(t, " ") + 1)
                    }
                    # A subtest red on the SQLite leg: the Godog record of that
                    # leg names it by its title (godog_paired).
                    if (substr(t, 1, 13) == "TestFeatures/" && index(legs, " sqlite=red ")) part[++npart] = substr(t, 14)
                } else {
                    # a flaky list line, "classname :: name" or a bare name
                    split_class(t)
                    c = scls; t = sname
                }
                if (t == "") continue
                nlists++
                lcls[nlists] = c; lname[nlists] = t; ldiv[nlists] = d
                if (!d && c != "") {
                    # " :: " may be part of a name that has no classname.
                    nlists++
                    lcls[nlists] = ""; lname[nlists] = raw[i]; ldiv[nlists] = 0
                }
            }
        }
        /^\|/ && NF >= 9 {
            name = trim($2)
            if (name == "unit" || name ~ /^-*$/) next
            if (!(name in result)) order[++n] = name
            result[name] = trim($3)
            last[name] = trim($8)
            if (last[name] ~ /^infra/) infras[name]++
        }
        END {
            for (i = 1; i <= n; i++) {
                u = order[i]
                if (result[u] != "fail") continue
                if (last[u] ~ /^fail/) {
                    if (last[u] == "fail:3" && ((u == "Quality" && quality) || (u == "Perf" && perf))) slow = 1
                    else if (!consequence(u)) test = 1
                } else if (infras[u] >= 3) infra = 1
            }
            if (test) print "test"
            else if (slow) print "timing"
            else if (infra) print "infra"
        }' "$dir/distributed/timing.md")
fi

case $units in
test | timing)
    echo "cause: $units"
    exit 0
    ;;
esac
for list in "$dir"/flaky-*.txt "$dir"/leg-divergence.txt; do
    if [ -f "$list" ] && grep -q '[^[:space:]]' "$list"; then
        echo "cause: flaky"
        exit 0
    fi
done
if [ "$units" = infra ]; then
    echo "cause: infra"
fi
