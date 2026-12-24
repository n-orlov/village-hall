package repocheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// runGroovy starts a second container while the first runs, and no third. This
// test stays serial: it replaces startGroovy, which the parallel tests read.
func TestRunGroovyRunsTwoContainersAtATime(t *testing.T) {
	entered, release := make(chan string, 3), make(chan struct{})
	container := startGroovy
	t.Cleanup(func() { startGroovy = container })
	startGroovy = func(_ *testing.T, script string, _ map[string]string) string {
		entered <- script
		<-release
		return script
	}
	var runs sync.WaitGroup
	defer runs.Wait()
	defer close(release)
	for _, script := range []string{"a", "b", "c"} {
		runs.Go(func() { runGroovy(t, script, nil) })
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			t.Fatal("fewer than two Groovy containers run at a time")
		}
	}
	select {
	case script := <-entered:
		t.Errorf("%s started beside two Groovy containers", script)
	case <-time.After(200 * time.Millisecond):
	}
}

// Every test of this package that reaches runGroovy starts with t.Parallel, so
// that no new one puts the Groovy containers one after another again.
func TestGroovyTestsRunInParallel(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	functions := map[string]*ast.FuncDecl{}
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			if f, ok := decl.(*ast.FuncDecl); ok && f.Recv == nil {
				functions[f.Name.Name] = f
			}
		}
	}
	reach := functionsReaching(functions, "runGroovy")
	delete(reach, "TestRunGroovyRunsTwoContainersAtATime")
	var tests []string
	for name := range reach {
		if strings.HasPrefix(name, "Test") {
			tests = append(tests, name)
		}
	}
	slices.Sort(tests)
	if !slices.Contains(tests, "TestRunUnitAbortsFromATrysCleanup") {
		t.Fatalf("the search finds no test that runs Groovy through a helper: %v", tests)
	}
	for _, name := range tests {
		if !startsParallel(functions[name]) {
			t.Errorf("%s runs a Groovy container and does not start with t.Parallel()", name)
		}
	}
}

// functionsReaching is the functions that name target, directly or through
// another of them.
func functionsReaching(functions map[string]*ast.FuncDecl, target string) map[string]bool {
	reach := map[string]bool{target: true}
	for grown := true; grown; {
		grown = false
		for name, f := range functions {
			if !reach[name] && namesOneOf(f.Body, reach) {
				reach[name], grown = true, true
			}
		}
	}
	return reach
}

func namesOneOf(body *ast.BlockStmt, names map[string]bool) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		ident, ok := n.(*ast.Ident)
		found = found || ok && names[ident.Name]
		return !found
	})
	return found
}

// startsParallel reports whether the first statement of f is t.Parallel().
func startsParallel(f *ast.FuncDecl) bool {
	if len(f.Body.List) == 0 {
		return false
	}
	statement, ok := f.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := statement.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	receiver, ok := selector.X.(*ast.Ident)
	return ok && receiver.Name == "t" && selector.Sel.Name == "Parallel"
}
