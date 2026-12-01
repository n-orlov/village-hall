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
#           exact name, byte for byte (a-b, a b, a.b and A b are four scenarios; a
#           Godog title is rewritten the way Go names a subtest, a space an
#           underscore, before it meets gotestsum's name, and #01, #02 meet
#           Godog's outline rows #2, #3), under the same classname when both
#           carry one, never by a title that contains or is contained in it;
#           the records are read as plain text, so a backslash in a title is a
#           backslash (awk gets them through its environment, never -v); both names
#           compare with their XML references decoded (an apostrophe gotestsum
#           wrote as &#39; is the apostrophe ci/legcompare prints); the aggregate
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
        # The names a record gives one scenario, as the Go testing package
        # would name it, one per line. gotestsum calls it TestFeatures/<name>
        # (the name already rewritten by Go) and numbers a repeated name #01,
        # #02, ... after an unnumbered first; Godog calls it <title> and
        # numbers the rows of an outline #1, #2, .... So a gotestsum name is
        # its own spelling (and, for a name ending #NN, also the first row
        # that the NN-th repeat stands for), and a Godog title is rewritten
        # the Go way, its "#k" row suffix becoming the Go repeat #(k-1), the
        # first row being the unnumbered one. Nothing else is folded: the
        # spelling is compared exactly, byte for byte, so "a-b", "a b" and
        # "a.b" stay three scenarios and so do "A" and "a".
        function forms(t,   k, base) {
            if (substr(t, 1, 13) == "TestFeatures/") return substr(t, 14)
            if (match(t, / #[0-9]+$/)) {
                k = substr(t, RSTART + 2) + 0
                base = gofy(substr(t, 1, RSTART - 1))
                if (k == 1) return base "\n" gofy(t)
                if (k > 1) return base sprintf("#%02d", k - 1) "\n" gofy(t)
            }
            return gofy(t)
        }
        # Whether two newline-separated sets of names share one.
        function share(a, b,   i, j, na, nb, xa, xb) {
            na = split(a, xa, "\n"); nb = split(b, xb, "\n")
            for (i = 1; i <= na; i++) for (j = 1; j <= nb; j++) if (xa[i] == xb[j]) return 1
            return 0
        }
        # A name as its writer named it: the five XML entities and every
        # character reference, decimal or hex, decoded in one pass left to
        # right. The encoding/xml of Go (gotestsum, Godog) writes an
        # apostrophe as &#39; and a double quote as &#34;; ci/unitrun.sh
        # decodes them and ci/legcompare and ci/junitflaky read them decoded,
        # and both sides go through here again so a name compares alike
        # however a record escaped it. A character above ASCII is written as
        # its UTF-8 bytes, as ci/unitrun.sh writes it.
        function hexval(h,   i, v) {
            v = 0; h = tolower(h)
            for (i = 1; i <= length(h); i++) v = v * 16 + index("0123456789abcdef", substr(h, i, 1)) - 1
            return v
        }
        function utf8(n) {
            if (n < 128) return sprintf("%c", n)
            if (n < 2048) return sprintf("%c%c", 192 + int(n / 64), 128 + n % 64)
            if (n < 65536) return sprintf("%c%c%c", 224 + int(n / 4096), 128 + int(n / 64) % 64, 128 + n % 64)
            return sprintf("%c%c%c%c", 240 + int(n / 262144), 128 + int(n / 4096) % 64, 128 + int(n / 64) % 64, 128 + n % 64)
        }
        function unesc(s,   out, ent, n, c) {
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
                else if (ent ~ /^#/) {
                    if (ent ~ /^#[xX]/) n = hexval(substr(ent, 3))
                    else n = substr(ent, 2) + 0
                    if (n > 0 && n <= 1114111 && (n < 55296 || n > 57343)) c = utf8(n)
                }
                out = out c
            }
            return out s
        }
        function slug(s) {
            s = tolower(s); gsub(/[^a-z0-9]+/, "-", s); gsub(/^-|-$/, "", s)
            return s
        }
        # Whether the failing test "classname :: name" (or a bare Godog name)
        # is the very test a list line names: the same scenario under the
        # names forms() gives, never one that merely contains or is contained
        # in it, and the same classname when both records carry one. The
        # aggregate TestFeatures is named by any divergence of its own package.
        function listed(t) {
            t = unesc(t)
            split_class(t)
            if (listed_as(scls, sname)) return 1
            # " :: " may be part of a Godog title that has no classname.
            return scls != "" && listed_as("", t)
        }
        function listed_as(c, t,   k, i) {
            if (t == "TestFeatures") {
                for (i = 1; i <= nlists; i++) if (ldiv[i] && lcls[i] == c) return 1
                return 0
            }
            if (t == "") return 0
            k = forms(t)
            for (i = 1; i <= nlists; i++) {
                if (share(lkey[i], k) && (c == "" || lcls[i] == "" || lcls[i] == c)) return 1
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
        # Whether unit u failed only because of the flaky or leg-divergence
        # list: its summary names no failing test the lists leave out.
        function consequence(u,   f, line, t, ok, named) {
            if (nlists == 0) return 0
            if (last[u] !~ /^fail:[0-9]+$/) return 0
            f = dir "/unit-failure-" slug(u) ".txt"
            ok = 1
            while ((getline line < f) > 0) {
                if (line ~ /^  \.\.\. and /) ok = 0
                else if (line ~ /^  [^ ]+: /) {
                    t = line; sub(/^  [^ ]+: /, "", t)
                    named++
                    if (!listed(t)) ok = 0
                }
            }
            close(f)
            # No failing test named (no summary, or none read from the junit
            # files): the divergence alone explains the Suite unit, nothing else.
            if (named == 0) return u == "Suite" && diverged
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
                t = unesc(raw[i]); c = ""; d = 0
                if (t ~ /^DIVERGENT /) {
                    # "DIVERGENT <classname> <name>: leg=outcome ..." (ci/legcompare)
                    d = 1
                    t = substr(t, 11)
                    sub(/: [A-Za-z0-9_-]+=[a-z]+( [A-Za-z0-9_-]+=[a-z]+)*$/, "", t)
                    if (index(t, " ")) {
                        c = substr(t, 1, index(t, " ") - 1)
                        t = substr(t, index(t, " ") + 1)
                    }
                } else {
                    # a flaky list line, "classname :: name" or a bare name
                    split_class(t)
                    c = scls; t = sname
                }
                if (t == "") continue
                nlists++
                lcls[nlists] = c; lkey[nlists] = forms(t); ldiv[nlists] = d
                if (!d && c != "") {
                    # " :: " may be part of a Godog title that has no classname.
                    nlists++
                    lcls[nlists] = ""; lkey[nlists] = forms(unesc(raw[i])); ldiv[nlists] = 0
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
