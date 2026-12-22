#!/bin/sh
# ci/cause.sh <results dir> — the one cause of a failed Jenkins build, for the
# build description (SPEC §15.4, docs/ci.md).
#
# It prints one line, "cause: <cause>[, <cause>...]", and nothing when no record
# names a cause. The line names every cause that applies, in the fixed order
# test, timing, flaky, infra, joined by ", " ("cause: test, flaky"); one cause
# prints as a single word. ci/summary.sh --cause carries the line into the
# build description. It reads only the records the units already write and
# needs nothing but a POSIX shell, grep and awk: the report step runs it on the
# agent itself, with no CI image and no Docker, so a build whose units failed on
# infrastructure (Docker gone among them) still gets its cause. The four causes,
# listed in this order, the one a person can act on first leading:
#
#   test    a unit's command failed: its row of distributed/timing.md ended
#           "fail" and its last attempt's outcome is fail:<status> or
#           fail:timeout, except a failure the timing records explain, a
#           failure ci/flakygate.sh's lists explain and one a dependency fetch
#           that failed on the network explains (below).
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
#           " #k") rewritten exactly as Go 1.26 testing/match.go rewrite does:
#           each space rune isSpace holds (a tab among them) an underscore,
#           each rune strconv.IsPrint rejects its strconv.QuoteRune escape
#           without the quotes (\u200b, \u00ad, \x01, \U000e0001), alone or
#           followed by the #01, #02, ... Go gives a name already taken
#           anywhere in TestFeatures.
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
#           both legs among them), or ran out its bound, is a test cause. So is
#           a Suite unit whose suite-failures.txt (ci/suite.sh writes one line
#           per reason it fails) holds a reason other than "divergence" or
#           "scenarios <leg>": a command error beside the list (a report
#           converter that failed, the Go package matrix, Vitest, an install,
#           missing coverage) that no list explains, so the line is
#           "cause: test, flaky".
#   infra   a unit ended "fail" with three attempts whose outcome is infra:*,
#           or a failing test's output holds a dependency fetch that failed on
#           the network: npm's "npm error code" ECONNRESET, ETIMEDOUT,
#           EAI_AGAIN, ECONNREFUSED, ENOTFOUND or E5xx, an "npm error network"
#           line or a 5xx "- GET https://..." line (npm ERR! for older npm), or
#           Go's "go: <module>@<version>:" (or "verifying <module>@<version>:")
#           error reading the module proxy's /@v/ or the checksum database's
#           /lookup/ with a 5xx status, or its Get "https://..." failing on
#           dial tcp, an i/o timeout, a connection reset by peer or a TLS
#           handshake timeout. Each pattern is anchored on the tool's own
#           wording, so prose that says "network" is no match. The output is
#           read where a unit keeps it: each stability run ci/stability.sh
#           labelled FAIL (its run-<k>.log under ci-results/stability/run-<i>/,
#           one "--- FAIL:" block per failing test) for the Stability runs
#           unit, and the <failure> text of junit-go.xml's testcases for the
#           Suite unit when "error: Go package matrix" is the only reason its
#           suite-failures.txt holds. A unit (fail:<status>, not fail:timeout)
#           whose every failure is such a fetch is infra and not test; one with
#           any other failure beside it (another test's assertion, a panic, a
#           package that did not build, a stability run with no tally, another
#           suite-failures.txt reason) is test, and infra as well when one of
#           its failing tests was a fetch ("cause: test, infra").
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

# The stability runs' summaries (ci/stability.sh, run with TMPDIR at
# ci-results/stability/run-<i>), one path a line: "-" for a run directory that
# holds none.
stab=
for run in "$dir"/stability/run-*; do
    [ -d "$run" ] || continue
    one=-
    for s in "$run"/board-stability.*/summary.log; do
        if [ -f "$s" ]; then
            if [ "$one" = - ]; then one=$s; else one="$one
$s"; fi
        fi
    done
    stab="$stab
$one"
done

# test, timing or infra from timing.md's rows:
# | unit | result | attempt | node | queue (min) | run (min) | outcome |
units=
if [ -f "$dir/distributed/timing.md" ]; then
    units=$(CAUSE_DIR="$dir" CAUSE_LISTS="$lists" CAUSE_STAB="$stab" LC_ALL=C awk -F'|' -v quality="$quality" -v perf="$perf" -v diverged="$diverged" '
        function trim(s) { gsub(/^[ \t]+|[ \t]+$/, "", s); return s }
        # gofy:begin (the rewrite ci/cause/gofy_test.go checks against Go)
        # A name as the Go testing package writes a subtest name, as
        # testing/match.go rewrite does it (Go 1.26): each rune isSpace holds
        # is an underscore, each rune strconv.IsPrint rejects is the escape
        # strconv.QuoteRune gives it without its quotes (\a, \x01, ­,
        # \U000e0001), every other rune is itself. Built a rune at a time (the
        # text is read as bytes, LC_ALL=C): no replacement string is ever read
        # for its escapes, so a backslash in a scenario title stays the one
        # backslash it is. A byte that is no UTF-8 is what Go ranges over it,
        # U+FFFD.
        function gofy(s,   out, i, n, cp) {
            out = ""; n = length(s)
            for (i = 1; i <= n; i += glen) {
                cp = gorune(s, i)
                if (cp < 0) out = out "\357\277\275"
                else if (gospace(cp)) out = out "_"
                else if (gononprint(cp)) out = out goquote(cp)
                else out = out substr(s, i, glen)
            }
            return out
        }
        # The byte k of s, 0 beyond its end.
        function byteat(s, k) { return k > length(s) ? 0 : ord[substr(s, k, 1)] }
        # The code point of the UTF-8 sequence at byte i of s, with its length
        # in glen; -1 (length 1) for a byte that starts no valid sequence:
        # no overlong form, no surrogate, nothing above U+10FFFF.
        function gorune(s, i,   o, c1, c2, c3, lo, hi) {
            o = byteat(s, i); glen = 1
            if (o < 128) return o
            c1 = byteat(s, i + 1); c2 = byteat(s, i + 2); c3 = byteat(s, i + 3)
            if (o >= 194 && o <= 223) {
                if (c1 < 128 || c1 > 191) return -1
                glen = 2; return (o - 192) * 64 + c1 - 128
            }
            if (o >= 224 && o <= 239) {
                lo = (o == 224) ? 160 : 128; hi = (o == 237) ? 159 : 191
                if (c1 < lo || c1 > hi || c2 < 128 || c2 > 191) return -1
                glen = 3; return (o - 224) * 4096 + (c1 - 128) * 64 + c2 - 128
            }
            if (o >= 240 && o <= 244) {
                lo = (o == 240) ? 144 : 128; hi = (o == 244) ? 143 : 191
                if (c1 < lo || c1 > hi || c2 < 128 || c2 > 191 || c3 < 128 || c3 > 191) return -1
                glen = 4; return (o - 240) * 262144 + (c1 - 128) * 4096 + (c2 - 128) * 64 + c3 - 128
            }
            return -1
        }
        # testing/match.go isSpace: not the Unicode Z class (U+0085 is one,
        # and so is every rune of U+2000..U+200A).
        function gospace(cp) {
            if (cp < 8192) return cp == 32 || cp >= 9 && cp <= 13 || cp == 133 || cp == 160 || cp == 5760
            if (cp <= 8202) return 1
            return cp == 8232 || cp == 8233 || cp == 8239 || cp == 8287 || cp == 12288
        }
        # Whether strconv.IsPrint rejects cp: a binary search of the ranges gonp stored.
        function gononprint(cp,   lo, hi, mid) {
            lo = 1; hi = nnp
            while (lo <= hi) {
                mid = int((lo + hi) / 2)
                if (cp < nplo[mid]) hi = mid - 1
                else if (cp > nphi[mid]) lo = mid + 1
                else return 1
            }
            return 0
        }
        # strconv.QuoteRune of a rune it escapes, without the quotes. Its other
        # short escapes (\f \n \r \t \v) are spaces, rewritten before this.
        function goquote(cp) {
            if (cp == 7) return "\\a"
            if (cp == 8) return "\\b"
            if (cp < 32 || cp == 127) return sprintf("\\x%02x", cp)
            if (cp < 65536) return sprintf("\\u%04x", cp)
            return sprintf("\\U%08x", cp)
        }
        # Stores the ranges of a list of code points (decimal, "lo-hi" or one).
        function gonp(list,   k, m, r, d) {
            m = split(list, r, " ")
            for (k = 1; k <= m; k++) {
                d = index(r[k], "-"); nnp++
                if (d) { nplo[nnp] = substr(r[k], 1, d - 1) + 0; nphi[nnp] = substr(r[k], d + 1) + 0 }
                else { nplo[nnp] = r[k] + 0; nphi[nnp] = nplo[nnp] }
            }
        }
        function goinit(   i) {
            for (i = 1; i < 256; i++) ord[sprintf("%c", i)] = i
            nnp = 0
            # The code points strconv.IsPrint rejects (Go 1.26, Unicode 15.0.0),
            # as ascending ranges: the control, format, private-use, surrogate
            # and unassigned code points and the spaces but U+0020.
            gonp("0-31 127-160 173 888-889 896-899 907 909 930 1328 1367-1368 1419-1420 1424 1480-1487")
            gonp("1515-1518 1525-1541 1564 1757 1806-1807 1867-1868 1970-1983 2043-2044 2094-2095 2111")
            gonp("2140-2141 2143 2155-2159 2191-2199 2274 2436 2445-2446 2449-2450 2473 2481 2483-2485")
            gonp("2490-2491 2501-2502 2505-2506 2511-2518 2520-2523 2526 2532-2533 2559-2560 2564 2571-2574")
            gonp("2577-2578 2601 2609 2612 2615 2618-2619 2621 2627-2630 2633-2634 2638-2640 2642-2648 2653")
            gonp("2655-2661 2679-2688 2692 2702 2706 2729 2737 2740 2746-2747 2758 2762 2766-2767 2769-2783")
            gonp("2788-2789 2802-2808 2816 2820 2829-2830 2833-2834 2857 2865 2868 2874-2875 2885-2886")
            gonp("2889-2890 2894-2900 2904-2907 2910 2916-2917 2936-2945 2948 2955-2957 2961 2966-2968 2971")
            gonp("2973 2976-2978 2981-2983 2987-2989 3002-3005 3011-3013 3017 3022-3023 3025-3030 3032-3045")
            gonp("3067-3071 3085 3089 3113 3130-3131 3141 3145 3150-3156 3159 3163-3164 3166-3167 3172-3173")
            gonp("3184-3190 3213 3217 3241 3252 3258-3259 3269 3273 3278-3284 3287-3292 3295 3300-3301 3312")
            gonp("3316-3327 3341 3345 3397 3401 3408-3411 3428-3429 3456 3460 3479-3481 3506 3516 3518-3519")
            gonp("3527-3529 3531-3534 3541 3543 3552-3557 3568-3569 3573-3584 3643-3646 3676-3712 3715 3717")
            gonp("3723 3748 3750 3774-3775 3781 3783 3791 3802-3803 3808-3839 3912 3949-3952 3992 4029 4045")
            gonp("4059-4095 4294 4296-4300 4302-4303 4681 4686-4687 4695 4697 4702-4703 4745 4750-4751 4785")
            gonp("4790-4791 4799 4801 4806-4807 4823 4881 4886-4887 4955-4956 4989-4991 5018-5023 5110-5111")
            gonp("5118-5119 5760 5789-5791 5881-5887 5910-5918 5943-5951 5972-5983 5997 6001 6004-6015")
            gonp("6110-6111 6122-6127 6138-6143 6158 6170-6175 6265-6271 6315-6319 6390-6399 6431 6444-6447")
            gonp("6460-6463 6465-6467 6510-6511 6517-6527 6572-6575 6602-6607 6619-6621 6684-6685 6751")
            gonp("6781-6782 6794-6799 6810-6815 6830-6831 6863-6911 6989-6991 7039 7156-7163 7224-7226")
            gonp("7242-7244 7305-7311 7355-7356 7368-7375 7419-7423 7958-7959 7966-7967 8006-8007 8014-8015")
            gonp("8024 8026 8028 8030 8062-8063 8117 8133 8148-8149 8156 8176-8177 8181 8191-8207 8232-8239")
            gonp("8287-8303 8306-8307 8335 8349-8351 8385-8399 8433-8447 8588-8591 9255-9279 9291-9311")
            gonp("11124-11125 11158 11508-11512 11558 11560-11564 11566-11567 11624-11630 11633-11646")
            gonp("11671-11679 11687 11695 11703 11711 11719 11727 11735 11743 11870-11903 11930 12020-12031")
            gonp("12246-12271 12284-12288 12352 12439-12440 12544-12548 12592 12687 12772-12783 12831")
            gonp("42125-42127 42183-42191 42540-42559 42744-42751 42955-42959 42962 42964 42970-42993")
            gonp("43053-43055 43066-43071 43128-43135 43206-43213 43226-43231 43348-43358 43389-43391 43470")
            gonp("43482-43485 43519 43575-43583 43598-43599 43610-43611 43715-43738 43767-43776 43783-43784")
            gonp("43791-43792 43799-43807 43815 43823 43884-43887 44014-44015 44026-44031 55204-55215")
            gonp("55239-55242 55292-63743 64110-64111 64218-64255 64263-64274 64280-64284 64311 64317 64319")
            gonp("64322 64325 64451-64466 64912-64913 64968-64974 64976-65007 65050-65055 65107 65127")
            gonp("65132-65135 65141 65277-65280 65471-65473 65480-65481 65488-65489 65496-65497 65501-65503")
            gonp("65511 65519-65531 65534-65535 65548 65575 65595 65598 65614-65615 65630-65663 65787-65791")
            gonp("65795-65798 65844-65846 65935 65949-65951 65953-65999 66046-66175 66205-66207 66257-66271")
            gonp("66300-66303 66340-66348 66379-66383 66427-66431 66462 66500-66503 66518-66559 66718-66719")
            gonp("66730-66735 66772-66775 66812-66815 66856-66863 66916-66926 66939 66955 66963 66966 66978")
            gonp("66994 67002 67005-67071 67383-67391 67414-67423 67432-67455 67462 67505 67515-67583")
            gonp("67590-67591 67593 67638 67641-67643 67645-67646 67670 67743-67750 67760-67807 67827")
            gonp("67830-67834 67868-67870 67898-67902 67904-67967 68024-68027 68048-68049 68100 68103-68107")
            gonp("68116 68120 68150-68151 68155-68158 68169-68175 68185-68191 68256-68287 68327-68330")
            gonp("68343-68351 68406-68408 68438-68439 68467-68471 68498-68504 68509-68520 68528-68607")
            gonp("68681-68735 68787-68799 68851-68857 68904-68911 68922-69215 69247 69290 69294-69295")
            gonp("69298-69372 69416-69423 69466-69487 69514-69551 69580-69599 69623-69631 69710-69713")
            gonp("69750-69758 69821 69827-69839 69865-69871 69882-69887 69941 69960-69967 70007-70015 70112")
            gonp("70133-70143 70162 70210-70271 70279 70281 70286 70302 70314-70319 70379-70383 70394-70399")
            gonp("70404 70413-70414 70417-70418 70441 70449 70452 70458 70469-70470 70473-70474 70478-70479")
            gonp("70481-70486 70488-70492 70500-70501 70509-70511 70517-70655 70748 70754-70783 70856-70863")
            gonp("70874-71039 71094-71095 71134-71167 71237-71247 71258-71263 71277-71295 71354-71359")
            gonp("71370-71423 71451-71452 71468-71471 71495-71679 71740-71839 71923-71934 71943-71944")
            gonp("71946-71947 71956 71959 71990 71993-71994 72007-72015 72026-72095 72104-72105 72152-72153")
            gonp("72165-72191 72264-72271 72355-72367 72441-72447 72458-72703 72713 72759 72774-72783")
            gonp("72813-72815 72848-72849 72872 72887-72959 72967 72970 73015-73017 73019 73022 73032-73039")
            gonp("73050-73055 73062 73065 73103 73106 73113-73119 73130-73439 73465-73471 73489 73531-73533")
            gonp("73562-73647 73649-73663 73714-73726 74650-74751 74863 74869-74879 75076-77711 77811-77823")
            gonp("78896-78911 78934-82943 83527-92159 92729-92735 92767 92778-92781 92863 92874-92879")
            gonp("92910-92911 92918-92927 92998-93007 93018 93026 93048-93052 93072-93759 93851-93951")
            gonp("94027-94030 94088-94094 94112-94175 94181-94191 94194-94207 100344-100351 101590-101631")
            gonp("101641-110575 110580 110588 110591 110883-110897 110899-110927 110931-110932 110934-110947")
            gonp("110952-110959 111356-113663 113771-113775 113789-113791 113801-113807 113818-113819")
            gonp("113824-118527 118574-118575 118599-118607 118724-118783 119030-119039 119079-119080")
            gonp("119155-119162 119275-119295 119366-119487 119508-119519 119540-119551 119639-119647")
            gonp("119673-119807 119893 119965 119968-119969 119971-119972 119975-119976 119981 119994 119996")
            gonp("120004 120070 120075-120076 120085 120093 120122 120127 120133 120135-120137 120145")
            gonp("120486-120487 120780-120781 121484-121498 121504 121520-122623 122655-122660 122667-122879")
            gonp("122887 122905-122906 122914 122917 122923-122927 122990-123022 123024-123135 123181-123183")
            gonp("123198-123199 123210-123213 123216-123535 123567-123583 123642-123646 123648-124111")
            gonp("124154-124895 124903 124908 124911 124927 125125-125126 125143-125183 125260-125263")
            gonp("125274-125277 125280-126064 126133-126208 126270-126463 126468 126496 126499 126501-126502")
            gonp("126504 126515 126520 126522 126524-126529 126531-126534 126536 126538 126540 126544 126547")
            gonp("126549-126550 126552 126554 126556 126558 126560 126563 126565-126566 126571 126579 126584")
            gonp("126589 126591 126602 126620-126624 126628 126634 126652-126703 126706-126975 127020-127023")
            gonp("127124-127135 127151-127152 127168 127184 127222-127231 127406-127461 127491-127503")
            gonp("127548-127551 127561-127567 127570-127583 127590-127743 128728-128731 128749-128751")
            gonp("128765-128767 128887-128890 128986-128991 129004-129007 129009-129023 129036-129039")
            gonp("129096-129103 129114-129119 129160-129167 129198-129199 129202-129279 129620-129631")
            gonp("129646-129647 129661-129663 129673-129679 129726 129734-129741 129756-129759 129769-129775")
            gonp("129785-129791 129939 129995-130031 130042-131071 173792-173823 177978-177983 178206-178207")
            gonp("183970-183983 191457-194559 195102-196607 201547-201551 205744-917759 918000-1114111")
        }
        # gofy:end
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
            if (u == "Suite" && !suite_list_failures()) return 0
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
        # Whether every reason ci/suite.sh recorded for its failure
        # (suite-failures.txt, one per line) is one a list can explain: the
        # legs disagreeing ("divergence") or a leg failing on scenarios Godog
        # named ("scenarios <leg>", each then checked against the lists). Any
        # other line is a command error no list explains (a report converter
        # among them). Records from before the file existed hold none of it,
        # and are read as they were.
        function suite_list_failures(   f, line, ok) {
            f = dir "/suite-failures.txt"
            ok = 1
            while ((getline line < f) > 0) {
                if (line !~ /^(divergence|scenarios [A-Za-z0-9_-]+)$/ && line ~ /[^ \t]/) ok = 0
            }
            close(f)
            return ok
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
        # whether any was. The Stability runs unit reads each run that
        # ci/stability.sh labelled FAIL (a run directory with no summary, or
        # a summary with no final tally, is a failure of its own); a go shard
        # reads its own junit-<id>.xml, and a gate-<id>.txt line is a failure
        # of its own; the Suite unit (ci/suite.sh) reads junit-go.xml when the
        # Go package matrix is the only reason it recorded. No other unit
        # records the output of its tests.
        function fetchonly(u,   m, i, s, line, done, d, k, ok, seen) {
            nnet = 0; ngen = 0
            if (last[u] !~ /^fail:[0-9]+$/) return 0
            if (u == "Stability runs") {
                m = split(ENVIRON["CAUSE_STAB"], stabs, "\n")
                for (i = 1; i <= m; i++) {
                    s = stabs[i]
                    if (s == "") continue
                    if (s == "-") { ngen++; continue }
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
        BEGIN {
            dir = ENVIRON["CAUSE_DIR"]
            goinit()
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
                    else if (!consequence(u)) {
                        # A test that failed on a dependency fetch is infra; any
                        # other failure in the unit keeps it a test cause.
                        if (!fetchonly(u)) test = 1
                        if (nnet) infra = 1
                    }
                } else if (infras[u] >= 3) infra = 1
            }
            if (test) print "test"
            if (slow) print "timing"
            if (infra) print "infra"
        }' "$dir/distributed/timing.md")
fi

# Every cause that applies, in the fixed order test, timing, flaky, infra.
flaky=0
for list in "$dir"/flaky-*.txt "$dir"/leg-divergence.txt; do
    if [ -f "$list" ] && grep -q '[^[:space:]]' "$list"; then
        flaky=1
    fi
done
causes=
add_cause() {
    if [ -z "$causes" ]; then causes=$1; else causes="$causes, $1"; fi
}
case $units in *test*) add_cause test ;; esac
case $units in *timing*) add_cause timing ;; esac
if [ "$flaky" = 1 ]; then add_cause flaky; fi
case $units in *infra*) add_cause infra ;; esac
if [ -n "$causes" ]; then
    echo "cause: $causes"
fi
