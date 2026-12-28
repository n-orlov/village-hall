package cli

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// raisers are the commands that take the option flags, each with the usage line
// its errors print. A case adds its flags to the command.
var raisers = []struct {
	name  string
	args  []string
	usage string
}{
	{"ask", []string{"ask", "aa-1", "q"}, AskUsage},
}

// pipe makes text what standard input holds for the length of the test.
func pipe(t *testing.T, text string) {
	t.Helper()
	was := stdin
	t.Cleanup(func() { stdin = was })
	stdin = strings.NewReader(text)
}

func textFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "text.md")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRaisePairsEachDescriptionAndRecommendationWithItsOption(t *testing.T) {
	file := textFile(t, "from a *file*\n")
	for _, r := range raisers {
		for _, c := range []struct {
			name    string
			flags   []string
			options []any
			multi   any
			details any
		}{
			{"labels stay strings", []string{"--option", "a", "--option=b"}, []any{"a", "b"}, nil, nil},
			{
				"a description goes to the option before it",
				[]string{"--option", "a", "--option", "b", "--desc", "- one\n- two", "--option", "c", "--desc=third", "--option", "d", "--desc", ""},
				[]any{"a", map[string]any{"label": "b", "description": "- one\n- two"}, map[string]any{"label": "c", "description": "third"}, "d"},
				nil, nil,
			},
			{
				"--desc - reads standard input and @FILE a file",
				[]string{"--option", "a", "--desc", "-", "--option", "b", "--desc", "@" + file},
				[]any{map[string]any{"label": "a", "description": "piped"}, map[string]any{"label": "b", "description": "from a *file*\n"}},
				nil, nil,
			},
			{
				"--desc @- is standard input",
				[]string{"--option", "a", "--desc", "@-"},
				[]any{map[string]any{"label": "a", "description": "piped"}},
				nil, nil,
			},
			{
				"--recommend before its option",
				[]string{"--recommend", "b", "--option", "a", "--option", "b"},
				[]any{"a", map[string]any{"label": "b", "recommended": true}},
				nil, nil,
			},
			{
				"--recommend between and after, the same label twice",
				[]string{"--option", " a ", "--recommend", "a", "--desc", "why", "--option", "b", "--recommend", "a "},
				[]any{map[string]any{"label": " a ", "description": "why", "recommended": true}, "b"},
				nil, nil,
			},
			{
				"two recommendations with --multi",
				[]string{"--recommend", "a", "--option", "a", "--option", "b", "--option", "c", "--recommend", "c", "--multi"},
				[]any{map[string]any{"label": "a", "recommended": true}, "b", map[string]any{"label": "c", "recommended": true}},
				true, nil,
			},
			{
				"--details - beside a --desc from a file",
				[]string{"--details", "-", "--option", "a", "--desc", "@" + file},
				[]any{map[string]any{"label": "a", "description": "from a *file*\n"}},
				nil, "piped",
			},
		} {
			t.Run(r.name+": "+c.name, func(t *testing.T) {
				pipe(t, "piped")
				code, _, body := sentBody(t, answering(201, askAnswer), append(append([]string{}, r.args...), c.flags...)...)
				if code != ExitOK {
					t.Fatalf("exit %d", code)
				}
				if !reflect.DeepEqual(body["options"], c.options) || body["multi"] != c.multi {
					t.Errorf("options %v multi %v", body["options"], body["multi"])
				}
				if c.details != nil && body["details"] != c.details {
					t.Errorf("details %v", body["details"])
				}
			})
		}
	}
}

func TestRaiseOptionUsageErrorsSendNothing(t *testing.T) {
	for _, r := range raisers {
		for _, c := range []struct {
			name  string
			flags []string
		}{
			{"--desc before any --option", []string{"--desc", "d", "--option", "a"}},
			{"--desc with no --option", []string{"--desc", "d"}},
			{"two --desc for one option", []string{"--option", "a", "--desc", "d", "--desc", "e"}},
			{"two --desc, the first empty", []string{"--option", "a", "--desc", "", "--desc", "e"}},
			{"--recommend naming no option", []string{"--option", "a", "--recommend", "b"}},
			{"--recommend with no option at all", []string{"--recommend", "a"}},
			{"two different --recommend without --multi", []string{"--option", "a", "--option", "b", "--recommend", "a", "--recommend", "b"}},
			{"--multi with no --option", []string{"--multi"}},
			{"--details - with --desc -", []string{"--details", "-", "--option", "a", "--desc", "-"}},
			{"--details - with --desc @-", []string{"--details", "-", "--option", "a", "--desc", "@-"}},
			{"two --desc -", []string{"--option", "a", "--desc", "-", "--option", "b", "--desc", "-"}},
			{"--multi with a value", []string{"--option", "a", "--multi=yes"}},
			{"--desc with no value", []string{"--option", "a", "--desc"}},
		} {
			t.Run(r.name+": "+c.name, func(t *testing.T) {
				pipe(t, "piped")
				f := answering(201, askAnswer)
				srv := httptest.NewServer(f)
				defer srv.Close()
				code, out, errs := runEnv(f.env(srv), append(append([]string{}, r.args...), c.flags...)...)
				if code != ExitUsage || out != "" || errs != r.usage+"\n" || len(f.requests) != 0 {
					t.Errorf("got %d %q %q with %d requests", code, out, errs, len(f.requests))
				}
			})
		}
	}
}

func TestRaiseWithADescriptionFileThatCannotBeReadSendsNothing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.md")
	for _, r := range raisers {
		f := answering(201, askAnswer)
		srv := httptest.NewServer(f)
		code, out, errs := runEnv(f.env(srv), append(append([]string{}, r.args...), "--option", "a", "--desc", "@"+missing)...)
		srv.Close()
		want := "cannot read the description file " + missing + "\n"
		if code != ExitError || out != "" || errs != want || len(f.requests) != 0 {
			t.Errorf("%s: got %d %q %q with %d requests", r.name, code, out, errs, len(f.requests))
		}
	}
}

func TestRaiseWithPollSendsTheOptions(t *testing.T) {
	answered := strings.Replace(askAnswer, `"state":"open"`, `"state":"answered"`, 1)
	_, _, body := sentBody(t, answering(201, answered), "ask", "aa-1", "q", "--poll", "1m", "--option", "a", "--desc", "d", "--multi")
	want := []any{map[string]any{"label": "a", "description": "d"}}
	if body["mode"] != "poll" || body["multi"] != true || !reflect.DeepEqual(body["options"], want) {
		t.Errorf("body %v", body)
	}
}
