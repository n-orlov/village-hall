package repocheck

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A Jenkinsfile unit that fails the build must also draw its own stage red in
// the stage view. catchError's stageResult marks the nearest enclosing stage,
// so the mark lands on the stage the unit's catchError runs in:
//   - a unit in a parallel branch (the Web UI unit, the map's lanes and shards,
//     the Stability runs, the full mutation units) runs in the stage unitBranch
//     opens for it, around unitMarkingStage;
//   - a unit run straight in a declarative stage (Mutation diff, Mutation
//     gate, Perf) marks that stage, and opens no stage of its
//     own: a nested stage takes the mark and leaves the declarative stage
//     green (build 463's Perf failure drew every stage green).
//
// The check walks the Jenkinsfile's block structure (strings and comments
// skipped), so it follows the code that runs rather than a registration line:
// every runUnit call must sit directly inside a marking catchError, no
// catchError anywhere may leave its stage unmarked, and the branch maps the
// parallel steps run are written only through unitBranch.

const stageMark = "catchError(buildResult: 'FAILURE', stageResult: 'FAILURE')"

var (
	markedCoreUnits = []string{"Web UI", "Lint", "Vitest", "Image build", "Deployed check", "Release dry run", "Allure smoke", "Two builds"}
	markedStability = []string{"Stability 1", "Stability 2", "Stability 3"}
	markedFullUnits = []string{"Mutation base", "Mutation logic", "Mutation tasks", "Mutation logic-rest", "Mutation server-ops",
		"Mutation server-streams", "Mutation server-core", "Mutation cli", "Mutation cli-core", "Mutation Stryker"}
	markedDiffUnits = []string{"Mutation diff", "Mutation diff Stryker"}
	// Every catchError marks its stage FAILURE; buildResult varies by design
	// (SUCCESS: Mutation plan and the Allure report).
	markingCatchRE = regexp.MustCompile(`^catchError\(buildResult: '(FAILURE|SUCCESS)', stageResult: 'FAILURE'(, catchInterruptions: false)?\)$`)
	funcDefRE      = regexp.MustCompile(`^(def|int|Map|String|boolean|void) \w+\(`)
)

const stabilityUnits = "def units = [stabilityUnit(1, ''), stabilityUnit(2, ''), stabilityUnit(3, 'BOARD_STABILITY_PARALLEL=1 ')]"

// jfBlock is one brace block: the code before its '{' on the same statement
// (header), and its extent.
type jfBlock struct {
	header      string
	open, close int
	parent      *jfBlock
}

type jfTree struct {
	src    string
	code   []bool // code[i]: src[i] is code (not in a string or comment)
	blocks []*jfBlock
	err    string
}

// parseJenkinsfile marks strings ('...', "...", ”'...”', """...""") and
// comments (// and /* */) as non-code and builds the brace block tree.
func parseJenkinsfile(src string) *jfTree {
	t := &jfTree{src: src, code: make([]bool, len(src))}
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "//"):
			j := strings.IndexByte(src[i:], '\n')
			if j < 0 {
				j = len(src) - i
			}
			i += j
		case strings.HasPrefix(src[i:], "/*"):
			j := strings.Index(src[i+2:], "*/")
			if j < 0 {
				t.err = "unterminated comment"
				return t
			}
			i += j + 4
		case strings.HasPrefix(src[i:], "'''") || strings.HasPrefix(src[i:], `"""`):
			j := strings.Index(src[i+3:], src[i:i+3])
			if j < 0 {
				t.err = "unterminated triple-quoted string"
				return t
			}
			i += j + 6
		case src[i] == '\'' || src[i] == '"':
			q := src[i]
			j := i + 1
			for ; j < len(src) && src[j] != q; j++ {
				if src[j] == '\\' {
					j++
				}
			}
			if j >= len(src) {
				t.err = "unterminated string"
				return t
			}
			i = j + 1
		default:
			t.code[i] = true
			i++
		}
	}
	var stack []*jfBlock
	for i := 0; i < len(src); i++ {
		if !t.code[i] {
			continue
		}
		switch src[i] {
		case '{':
			b := &jfBlock{header: t.header(i), open: i}
			if len(stack) > 0 {
				b.parent = stack[len(stack)-1]
			}
			stack = append(stack, b)
			t.blocks = append(t.blocks, b)
		case '}':
			if len(stack) == 0 {
				t.err = fmt.Sprintf("unbalanced '}' at line %d", t.line(i))
				return t
			}
			stack[len(stack)-1].close = i
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) > 0 {
		t.err = fmt.Sprintf("unclosed '{' at line %d", t.line(stack[len(stack)-1].open))
	}
	return t
}

// header is the text before the '{' at i, back to the line start or the
// nearest code '{', '}' or ';' on that line.
func (t *jfTree) header(i int) string {
	j := i - 1
	for ; j >= 0 && t.src[j] != '\n'; j-- {
		if t.code[j] && strings.IndexByte("{};", t.src[j]) >= 0 {
			break
		}
	}
	return strings.TrimSpace(t.src[j+1 : i])
}

func (t *jfTree) line(pos int) int { return strings.Count(t.src[:pos], "\n") + 1 }

// chain is the blocks enclosing pos, innermost first.
func (t *jfTree) chain(pos int) []*jfBlock {
	var inner *jfBlock
	for _, b := range t.blocks {
		if b.open < pos && pos < b.close && (inner == nil || b.open > inner.open) {
			inner = b
		}
	}
	var c []*jfBlock
	for b := inner; b != nil; b = b.parent {
		c = append(c, b)
	}
	return c
}

// calls is the positions of the code calls of name (definitions excluded).
func (t *jfTree) calls(name string) []int {
	var out []int
	for off := 0; ; {
		i := strings.Index(t.src[off:], name+"(")
		if i < 0 {
			return out
		}
		i += off
		off = i + 1
		if !t.code[i] || (i > 0 && (isIdent(t.src[i-1]) || t.src[i-1] == '.')) {
			continue
		}
		ls := strings.LastIndexByte(t.src[:i], '\n') + 1
		if funcDefRE.MatchString(t.src[ls : i+len(name)+1]) {
			continue
		}
		out = append(out, i)
	}
}

// codeOccurrences is the positions of the identifier word in code.
func (t *jfTree) codeOccurrences(word string) []int {
	var out []int
	for off := 0; ; {
		i := strings.Index(t.src[off:], word)
		if i < 0 {
			return out
		}
		i += off
		off = i + 1
		end := i + len(word)
		if t.code[i] && (i == 0 || !isIdent(t.src[i-1])) && (end >= len(t.src) || !isIdent(t.src[end])) {
			out = append(out, i)
		}
	}
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// findBlock is the first block whose header is exactly header.
func (t *jfTree) findBlock(header string) *jfBlock {
	for _, b := range t.blocks {
		if b.header == header {
			return b
		}
	}
	return nil
}

func (b *jfBlock) holds(pos int) bool { return b != nil && b.open < pos && pos < b.close }

// owner is the declarative stage (stage('X') holding a steps block) or the
// top-level function pos runs in.
func (t *jfTree) owner(pos int) string {
	c := t.chain(pos)
	for i, b := range c {
		if strings.HasPrefix(b.header, "stage('") && i > 0 && hasHeader(c[:i], "steps") {
			return strings.TrimSuffix(strings.TrimPrefix(b.header, "stage('"), "')")
		}
		if b.header == "post" {
			return "post"
		}
	}
	if len(c) > 0 {
		h := c[len(c)-1].header
		if m := regexp.MustCompile(`(\w+)\(`).FindStringSubmatch(h); m != nil {
			return m[1]
		}
	}
	return "top level"
}

func hasHeader(c []*jfBlock, h string) bool {
	for _, b := range c {
		if b.header == h {
			return true
		}
	}
	return false
}

// skippable headers are control flow and the declarative steps around code:
// they open no stage and catch nothing.
func skippable(h string) bool {
	return h == "try" || h == "else" || h == "script" || h == "steps" || h == "withinOuterLimit" ||
		strings.HasPrefix(h, "if (") || strings.HasPrefix(h, "else if (")
}

// markingCatch is the catchError block a call at pos runs directly in (only
// control flow between) when its header is exactly stageMark, or nil.
func (t *jfTree) markingCatch(pos int) *jfBlock {
	if b := t.anyCatch(pos); b != nil && b.header == stageMark {
		return b
	}
	return nil
}

// anyCatch is the stage-marking catchError block (any buildResult) a call at
// pos runs directly in, or nil.
func (t *jfTree) anyCatch(pos int) *jfBlock {
	for _, b := range t.chain(pos) {
		if skippable(b.header) {
			continue
		}
		if markingCatchRE.MatchString(b.header) {
			return b
		}
		return nil
	}
	return nil
}

// directIn: the code at pos sits in the declarative stage('name') (the one
// holding the steps block) with only script/steps/control flow and the outer
// limit between: no stage of its own, no other closure.
func (t *jfTree) directIn(pos int, name string) bool {
	steps := false
	for _, b := range t.chain(pos) {
		if b.header == "steps" {
			steps = true
		}
		if skippable(b.header) {
			continue
		}
		return steps && b.header == "stage('"+name+"')"
	}
	return false
}

// unitsOf names the listed units a problem at a code site in owner affects.
func unitsOf(owner string) []string {
	switch owner {
	case "Core":
		return append(append([]string{}, markedCoreUnits...), "Quality")
	case "laneUnits", "runMap":
		return markedCoreUnits
	case "unitBranch":
		return append(append(append([]string{}, markedCoreUnits...), markedStability...), unitsOf("runMutationUnits")...)
	case "runMutationUnits":
		return append(append([]string{}, markedFullUnits...), markedDiffUnits...)
	case "unitMarkingStage":
		return append(unitsOf("unitBranch"), "Perf")
	case "runStability", "Stability":
		return markedStability
	case "extendedBranches":
		return append(append([]string{}, markedStability...), "Mutation gate")
	case "runMutation":
		return []string{"Mutation gate"}
	case "runFullMutation":
		return append(append([]string{}, markedFullUnits...), "Mutation gate")
	case "runDiffMutation":
		return append(append([]string{}, markedDiffUnits...), "Mutation gate")
	case "Mutation":
		return []string{"Mutation gate"}
	case "Perf":
		return []string{"Perf"}
	case "post":
		return []string{"flakygate"}
	}
	return []string{owner}
}

// stageMarkProblems names every listed unit whose failure would not mark its
// stage.
func stageMarkProblems(jf string) []string {
	var problems []string
	seen := map[string]bool{}
	bad := func(unit, why string) {
		if p := unit + ": " + why; !seen[p] {
			seen[p] = true
			problems = append(problems, p)
		}
	}
	badAll := func(units []string, why string) {
		for _, u := range units {
			bad(u, why)
		}
	}
	t := parseJenkinsfile(jf)
	if t.err != "" {
		return []string{"the Jenkinsfile does not parse: " + t.err}
	}
	at := func(pos int) string { return fmt.Sprintf("line %d", t.line(pos)) }

	// No catchError anywhere leaves its stage unmarked.
	for _, b := range t.blocks {
		if strings.HasPrefix(b.header, "catchError") && !markingCatchRE.MatchString(b.header) {
			badAll(unitsOf(t.owner(b.open)), at(b.open)+": "+b.header+" does not mark its stage FAILURE")
		}
	}
	// Every runUnit call runs directly inside a stage-marking catchError
	// (Mutation plan's marks its stage and leaves the build SUCCESS by design;
	// the listed units' own sites are held to stageMark below). Those of
	// runShard, a shard and its second opinion, run under the catchError of its
	// one caller, the helper.
	runs := t.calls("runUnit")
	shard := t.findBlock("def runShard(Map u)")
	for _, p := range runs {
		if !shard.holds(p) && t.anyCatch(p) == nil {
			badAll(unitsOf(t.owner(p)), at(p)+": runUnit is not run directly inside a catchError that marks its stage FAILURE")
		}
	}

	// The one helper the parallel-branch units and the direct units share.
	helper := t.findBlock("def unitMarkingStage(Map u)")
	helperOK := false
	if helper != nil {
		// A shard runs through runShard, any other unit through runUnit: one
		// call of each.
		in, shards := 0, t.calls("runShard")
		helperOK = true
		for _, p := range append(slices.Clone(runs), shards...) {
			if helper.holds(p) {
				in++
				cb := t.markingCatch(p)
				helperOK = helperOK && cb != nil && cb.parent == helper
			}
		}
		helperOK = helperOK && in == 2 && len(shards) == 1 && helper.holds(shards[0])
	}
	// unitBranch: the unit's own stage, and in it either the helper or (as
	// before the helper existed) runUnit directly inside stageMark; one of the
	// two, once.
	branch := t.findBlock("def unitBranch(Map u)")
	ownStage := func(c []*jfBlock) bool {
		return len(c) == 3 && c[0].header == "stage(u.name)" && c[1].header == "return" && c[2] == branch
	}
	branchOK := false
	marks := t.calls("unitMarkingStage")
	if branch != nil {
		viaHelper, inline, ok := 0, 0, false
		for _, p := range marks {
			if branch.holds(p) {
				viaHelper++
				ok = ownStage(t.chain(p)) && helperOK
			}
		}
		for _, p := range runs {
			if branch.holds(p) {
				inline++
				cb := t.markingCatch(p)
				ok = cb != nil && ownStage(t.chain(cb.open))
			}
		}
		branchOK = ok && viaHelper+inline == 1
	}
	branchWhy := "unitBranch does not run the unit once in its own stage(u.name), directly inside " + stageMark + " or through unitMarkingStage (which must run it once directly inside " + stageMark + ")"
	helperWhy := "unitMarkingStage does not run the unit (once) directly inside " + stageMark

	// The branch maps the parallel steps run: written only by the unitBranch
	// registration (and Core's Quality branch).
	allowedBranchUse := map[string]bool{
		"def branches = [:]":                                   true,
		"branches[u.name] = unitBranch(u)":                     true,
		"branches['Quality'] =":                                true,
		"if (branches) {":                                      true,
		"parallel branches":                                    true,
		"units.each { u -> branches[u.name] = unitBranch(u) }": true,
		"before['Web UI'] = unitBranch(webUI)":                 true,
		"def units = laneUnits()":                              true,
		"units << shardUnit(shard, plan.pinned)":               true,
		"return units.collect { it.name }":                     true,
		"return units.collect { it.name } + secondUnits":       true,
		"return units":                                         true,
	}
	lineAt := func(pos int) string {
		ls := strings.LastIndexByte(jf[:pos], '\n') + 1
		le := strings.IndexByte(jf[pos:], '\n')
		if le < 0 {
			le = len(jf) - pos
		}
		return strings.TrimSpace(jf[ls : pos+le])
	}
	// Any line naming branches or units in Core, the map's functions or the
	// mutation functions is one of the known forms.
	core, _ := jenkinsStage(jf, "Core")
	full := t.findBlock("def runFullMutation(Map plan)")
	diffRun := t.findBlock("def runDiffMutation()")
	mutationRun := t.findBlock("def runMutationUnits(List units)")
	mutationUnitLines := map[string]bool{
		"def units = []": true,
		"units << mutationUnit(m, plan == null ? m.lanes : plan['group.' + m.dir], '4', false)": true,
		"units << u":              true,
		"runMutationUnits(units)": true,
	}
	lanes, runMap := t.findBlock("List laneUnits()"), t.findBlock("List runMap(Map plan)")
	coreStart := strings.Index(jf, core)
	runStability := t.findBlock("List runStability()")
	extended := t.findBlock("def extendedBranches()")
	extendedLines := map[string]bool{
		"def branches = [:]": true, "branches['Stability'] = {": true, "branches['Mutation'] = {": true, "return branches": true,
	}
	for _, word := range []string{"branches", "units"} {
		for _, p := range t.codeOccurrences(word) {
			inCore := core != "" && coreStart <= p && p < coreStart+len(core)
			inMap := lanes.holds(p) || runMap.holds(p)
			inStability := runStability.holds(p)
			inMutation := full.holds(p) || diffRun.holds(p) || mutationRun.holds(p)
			inExtended := extended.holds(p)
			if !inCore && !inMap && !inStability && !inMutation && !inExtended {
				continue
			}
			l := lineAt(p)
			ok := allowedBranchUse[l] || (word == "units" && inMap && (l == "def units = []" || strings.HasPrefix(l, "units << [name: '"))) ||
				(word == "units" && inMutation && mutationUnitLines[l]) ||
				(inStability && l == stabilityUnits) || (inExtended && extendedLines[l]) ||
				(runMap.holds(p) && l == "def branches = extendedBranches()")
			if !ok {
				owner := "runFullMutation"
				switch {
				case diffRun.holds(p):
					owner = "runDiffMutation"
				case mutationRun.holds(p):
					owner = "runMutationUnits"
				case inCore:
					owner = "Core"
				case inMap:
					owner = "runMap"
				case inStability:
					owner = "runStability"
				case inExtended:
					owner = "extendedBranches"
				}
				badAll(unitsOf(owner), at(p)+": "+l+" (the units run only through the unitBranch registration)")
			}
		}
	}
	// unitBranch is called only by the registrations, unitMarkingStage
	// only by unitBranch and the direct unit.
	for _, p := range t.calls("unitBranch") {
		if l := lineAt(p); !allowedBranchUse[l] {
			badAll(unitsOf(t.owner(p)), at(p)+": "+l+" calls unitBranch outside a parallel branch registration")
		}
	}

	// A unit in a parallel branch: its own stage, marked.
	const reg = "units.each { u -> branches[u.name] = unitBranch(u) }"
	coreReg := runMap != nil && strings.Count(jf[runMap.open:runMap.close], reg) == 1 && strings.Count(core, "runMap(") == 1
	for _, name := range markedCoreUnits {
		declared := strings.Count(lanesBody(jf), "units << [name: '"+name+"',") == 1 && coreReg
		if name == "Web UI" {
			declared = strings.Count(core, "def webUI = [name: 'Web UI',") == 1 && strings.Count(core, "before['Web UI'] = unitBranch(webUI)") == 1
		}
		switch {
		case !branchOK:
			bad(name, branchWhy)
		case !declared:
			bad(name, "the unit is not declared once and run through unitBranch")
		}
	}
	stabilityReg := runStability != nil && strings.Count(jf[runStability.open:runStability.close], reg) == 1 &&
		strings.Count(jf[runStability.open:runStability.close], stabilityUnits) == 1
	for _, name := range markedStability {
		switch {
		case !branchOK:
			bad(name, branchWhy)
		case !stabilityReg:
			bad(name, "the Stability units do not run through unitBranch")
		}
	}
	// The mutation units of both modes: runMutationUnits registers each
	// through unitBranch, and each mode's function hands it its units.
	mutationReg := mutationRun != nil && strings.Count(jf[mutationRun.open:mutationRun.close], reg) == 1
	handsOver := func(b *jfBlock) bool {
		return b != nil && strings.Count(jf[b.open:b.close], "runMutationUnits(units)") == 1
	}
	for names, fn := range map[*[]string]*jfBlock{&markedFullUnits: full, &markedDiffUnits: diffRun} {
		for _, name := range *names {
			switch {
			case !branchOK:
				bad(name, branchWhy)
			case strings.Count(jf, "[name: '"+name+"', dir:") != 1 || !mutationReg || !handsOver(fn):
				bad(name, "the mutation unit does not run through unitBranch")
			}
		}
	}

	// Quality: its own stage, the catchError directly in it around the unit.
	qOK := false
	for _, p := range runs {
		if strings.HasPrefix(jf[p:], "runUnit([name: 'Quality'") {
			cb := t.markingCatch(p)
			qOK = cb != nil && cb.parent != nil && cb.parent.header == "stage('Quality')"
		}
	}
	if !qOK {
		bad("Quality", "runUnit is not run directly inside "+stageMark+" directly in the Quality stage")
	}

	// Units run straight in a declarative stage: the helper, with no stage of
	// their own between the declarative stage and it.
	direct := func(unit, declarative, arg string) {
		n := 0
		for _, p := range marks {
			if strings.HasPrefix(jf[p:], "unitMarkingStage("+arg+")") && t.owner(p) == declarative {
				n++
				if !t.directIn(p, declarative) {
					bad(unit, at(p)+": it runs in a block or stage of its own inside the declarative "+declarative+" stage, which takes the mark and leaves "+declarative+" green")
				}
			}
		}
		switch {
		case n != 1:
			bad(unit, "the "+declarative+" stage does not run the unit once through unitMarkingStage("+arg+")")
		case !helperOK:
			bad(unit, helperWhy)
		}
	}
	direct("Perf", "Perf", "perf")
	for _, p := range marks {
		if !branch.holds(p) && t.owner(p) != "Perf" {
			badAll(unitsOf(t.owner(p)), at(p)+": unitMarkingStage is called outside unitBranch and the direct unit")
		}
	}

	// Mutation gate: in each mode's function, the catchError directly in it;
	// the function called straight from runMutation, and runMutation once, in
	// the map's Mutation stage: none of them opens a stage in between, so the
	// gate's mark lands on that stage.
	mutationModes := t.findBlock("def runMutation()")
	// within: the first block around pos that is no control flow is b.
	within := func(pos int, b *jfBlock) bool {
		for _, c := range t.chain(pos) {
			if !skippable(c.header) {
				return c == b
			}
		}
		return false
	}
	inStage := 0
	for _, p := range t.calls("runMutation") {
		cb := t.markingCatch(p)
		if cb != nil && cb.parent != nil && cb.parent.header == "stage('Mutation')" && extended.holds(p) {
			inStage++
		}
	}
	for name, fn := range map[string]*jfBlock{"runFullMutation": full, "runDiffMutation": diffRun} {
		gateOK := false
		for _, p := range runs {
			if strings.HasPrefix(jf[p:], "runUnit(gate)") && fn.holds(p) {
				cb := t.markingCatch(p)
				gateOK = cb != nil && cb.parent == fn
			}
		}
		calls := t.calls(name)
		for _, p := range calls {
			gateOK = gateOK && within(p, mutationModes)
		}
		if !gateOK || len(calls) == 0 || inStage != 1 || len(t.calls("runMutation")) != 1 {
			bad("Mutation gate", "it is not run inside "+stageMark+" straight in the Mutation stage ("+name+")")
		}
	}

	// The report's flakygate step, in the post section.
	flakyOK := false
	if i := strings.Index(jf, "sh 'ci/flakygate.sh"); i >= 0 && t.code[i] && strings.Count(jf, "ci/flakygate.sh \"") == 1 {
		c := t.chain(i)
		flakyOK = len(c) > 0 && c[0].header == stageMark && t.owner(i) == "post"
	}
	if !flakyOK {
		bad("flakygate", "the report's flakygate step is not inside "+stageMark)
	}
	return problems
}

// TestFailingUnitsMarkTheirStage: the units named in stageMarkProblems each
// mark their stage FAILURE when they fail, and removing the marking from any
// one of them is caught, by name.
func TestFailingUnitsMarkTheirStage(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	if p := stageMarkProblems(jf); len(p) > 0 {
		t.Fatalf("the committed Jenkinsfile leaves a failing unit's stage unmarked:\n%s", strings.Join(p, "\n"))
	}
	const reg = "units.each { u -> branches[u.name] = unitBranch(u) }"
	unmarkedBranch := func(name string) string {
		return "{ stage('" + name + "') { catchError(buildResult: 'FAILURE') { runUnit(units.find { it.name == '" + name + "' }) } } }"
	}
	// key -> the doctored Jenkinsfile and the unit it must name.
	type doctoring struct{ text, unit string }
	doctored := map[string]doctoring{
		"the helper marks nothing":                        {replaceOnce(t, jf, "def unitMarkingStage(Map u) {\n  "+stageMark, "def unitMarkingStage(Map u) {\n  catchError(buildResult: 'FAILURE')"), "Lint"},
		"the helper marks by name":                        {replaceOnce(t, jf, "def unitMarkingStage(Map u) {\n  "+stageMark, "def unitMarkingStage(Map u) {\n  catchError(buildResult: 'FAILURE', stageResult: u.name == 'Lint' ? 'SUCCESS' : 'FAILURE')"), "Lint"},
		"the helper runs the unit outside its catchError": {replaceOnce(t, jf, "def unitMarkingStage(Map u) {\n", "def unitMarkingStage(Map u) {\n  if (u.name == 'Lint') {\n    runUnit(u)\n    return\n  }\n"), "Lint"},
		"a branch stage without the helper":               {replaceOnce(t, jf, "      unitMarkingStage(u)\n    }\n  }\n}", "      runUnit(u)\n    }\n  }\n}"), "Vitest"},
		"the helper runs a shard outside its catchError":  {replaceOnce(t, jf, "def unitMarkingStage(Map u) {\n", "def unitMarkingStage(Map u) {\n  if (u.second) {\n    runShard(u)\n    return\n  }\n"), "Lint"},
		"unitBranch routes Lint unmarked":                 {replaceOnce(t, jf, "def unitBranch(Map u) {\n", "def unitBranch(Map u) {\n  if (u.name == 'Lint') {\n    return { stage(u.name) { catchError(buildResult: 'FAILURE') { runUnit(u) } } }\n  }\n"), "Lint"},
		"Core routes Lint unmarked by name":               {replaceOnce(t, jf, reg, "units.each { u -> branches[u.name] = u.name == 'Lint' ? "+unmarkedBranch("Lint")+" : unitBranch(u) }"), "Lint"},
		"Core runs a unit outside unitBranch":             {replaceOnce(t, jf, reg, "units.each { u -> branches[u.name] = { runUnit(u) } }"), "Vitest"},
		"Core declares a unit twice":                      {replaceOnce(t, jf, "  return units\n}", "  units << [name: 'Lint', minutes: 30, cpus: 2, body: { unitStep('ci/run.sh ci/lint.sh') }]\n  return units\n}"), "Lint"},
		"Perf in a stage of its own":                      {replaceOnce(t, jf, "          unitMarkingStage(perf)\n", "          unitBranch(perf).call()\n"), "Perf"},
		"Perf in a nested stage":                          {replaceOnce(t, jf, "          unitMarkingStage(perf)\n", "          stage('Perf') {\n            unitMarkingStage(perf)\n          }\n"), "Perf"},
		"Perf unmarked":                                   {replaceOnce(t, jf, "          unitMarkingStage(perf)\n", "          runUnit(perf)\n"), "Perf"},
		"Perf in an unmarked catchError":                  {replaceOnce(t, jf, "          unitMarkingStage(perf)\n", "          catchError(buildResult: 'FAILURE') {\n            runUnit(perf)\n          }\n"), "Perf"},
		"the Stability runs outside unitBranch":           {replaceOnce(t, jf, stabilityUnits+"\n  def branches = [:]\n  "+reg, stabilityUnits+"\n  def branches = [:]\n  units.each { u -> branches[u.name] = { runUnit(u) } }"), "Stability 2"},
		"a fourth Stability run unmarked":                 {replaceOnce(t, jf, "  "+stabilityUnits+"\n", "  "+stabilityUnits+"\n  units << stabilityUnit(4, '')\n"), "Stability 1"},
		"a diff unit run unmarked":                        {replaceOnce(t, jf, "    units << u\n  }\n", "    units << u\n    runUnit(u)\n  }\n"), "Mutation diff"},
		"diff units never handed over":                    {replaceOnce(t, jf, "    units << u\n  }\n  runMutationUnits(units)\n", "    units << u\n  }\n"), "Mutation diff Stryker"},
		"the diff gate unmarked":                          {replaceOnce(t, jf, stageMark+" {\n    runUnit(gate)\n  }\n}\n\n// The results of every unit", "catchError(buildResult: 'FAILURE') {\n    runUnit(gate)\n  }\n}\n\n// The results of every unit"), "Mutation gate"},
		"Mutation gate unmarked":                          {replaceOnce(t, jf, stageMark+" {\n    runUnit(gate)", "catchError(buildResult: 'FAILURE') {\n    runUnit(gate)"), "Mutation gate"},
		"Mutation gate in a stage of its own":             {replaceOnce(t, jf, "  "+stageMark+" {\n    runUnit(gate)\n  }\n", "  stage(gate.name) {\n    "+stageMark+" {\n    runUnit(gate)\n  }\n  }\n"), "Mutation gate"},
		"Quality unmarked":                                {replaceOnce(t, jf, "              "+stageMark+" {\n                env.QUALITY_RESULT = 'failing'", "              catchError(buildResult: 'FAILURE') {\n                env.QUALITY_RESULT = 'failing'"), "Quality"},
		"flakygate unmarked":                              {replaceOnce(t, jf, stageMark+" {\n                    sh 'ci/flakygate.sh", "catchError(buildResult: 'FAILURE') {\n                    sh 'ci/flakygate.sh"), "flakygate"},
		"flakygate outside its catchError":                {replaceOnce(t, jf, stageMark+" {\n                    sh 'ci/flakygate.sh \"$BOARD_CI_OUT\"'\n                  }", "sh 'ci/flakygate.sh \"$BOARD_CI_OUT\"'"), "flakygate"},
		"mutation units outside unitBranch":               {replaceOnce(t, jf, "branches[u.name] = unitBranch(u) }\n  if (branches)", "branches[u.name] = { runUnit(u) } }\n  if (branches)"), "Mutation base"},
		"a mutation unit routed unmarked":                 {replaceOnce(t, jf, "  if (branches) {\n    parallel branches", "  branches['Mutation server-core'] = { stage('Mutation server-core') { catchError(buildResult: 'FAILURE') { runUnit(units[0]) } } }\n  if (branches) {\n    parallel branches"), "Mutation server-core"},
	}
	// One unmarked branch per Core unit, run in place of its unitBranch: the
	// shape of a single unit losing its mark while the registration stays.
	for _, name := range markedCoreUnits {
		doctored["Core overrides "+name+"'s branch unmarked"] = doctoring{replaceOnce(t, jf, reg, reg+"\n          branches['"+name+"'] = "+unmarkedBranch(name)), name}
	}
	for key, d := range doctored {
		if d.text == jf {
			t.Errorf("%s: the doctoring changed nothing", key)
			continue
		}
		got := strings.Join(stageMarkProblems(d.text), "\n")
		if !strings.Contains(got, d.unit+": ") {
			t.Errorf("%s: %s is not named:\n%s", key, d.unit, got)
		}
	}
	// The helper losing its mark names every unit it serves.
	got := strings.Join(stageMarkProblems(doctored["the helper marks nothing"].text), "\n")
	for _, name := range append(unitsOf("unitBranch"), "Perf") {
		if !strings.Contains(got, name+": ") {
			t.Errorf("%s is not named when the helper's marking is removed", name)
		}
	}
}
