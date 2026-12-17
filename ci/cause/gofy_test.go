package cause

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// goIsSpace is isSpace of Go 1.26's testing/match.go, copied: the spaces the
// testing package turns into an underscore in a subtest name. It is not the
// Unicode Z class (U+0085 is one, U+2000..U+200A all are).
func goIsSpace(r rune) bool {
	if r < 0x2000 {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', ' ', 0x85, 0xA0, 0x1680:
			return true
		}
	} else {
		if r <= 0x200a {
			return true
		}
		switch r {
		case 0x2028, 0x2029, 0x202f, 0x205f, 0x3000:
			return true
		}
	}
	return false
}

// goRewrite is rewrite of Go 1.26's testing/match.go, the name go test gives
// a subtest: a space is an underscore, a rune strconv.IsPrint rejects is the
// escape strconv.QuoteRune gives it without its quotes, a byte that is no
// UTF-8 is U+FFFD (ranging over a string), every other rune is itself.
func goRewrite(s string) string {
	b := []byte{}
	for _, r := range s {
		switch {
		case goIsSpace(r):
			b = append(b, '_')
		case !strconv.IsPrint(r):
			q := strconv.QuoteRune(r)
			b = append(b, q[1:len(q)-1]...)
		default:
			b = append(b, string(r)...)
		}
	}
	return string(b)
}

// rewriteProgram is the awk program that applies ci/cause.sh's rewrite (the
// gofy block of its awk program, between the markers) to each line of its
// input.
func rewriteProgram(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	_, rest, ok := strings.Cut(text, "# gofy:begin")
	if !ok {
		t.Fatal("ci/cause.sh has no gofy:begin marker")
	}
	block, _, ok := strings.Cut(rest, "# gofy:end")
	if !ok {
		t.Fatal("ci/cause.sh has no gofy:end marker")
	}
	// The rest of the marker line is a comment.
	_, block, _ = strings.Cut(block, "\n")
	return block + "\nBEGIN { goinit() }\n{ print gofy($0) }\n"
}

// scriptRewrite runs ci/cause.sh's rewrite, as the script runs it (the awk of
// bareEnv's PATH, LC_ALL=C), on each of titles and returns the rewrites.
func scriptRewrite(t *testing.T, titles []string) []string {
	t.Helper()
	prog := filepath.Join(t.TempDir(), "gofy.awk")
	if err := os.WriteFile(prog, []byte(rewriteProgram(t)), 0o644); err != nil {
		t.Fatal(err)
	}
	awk, err := exec.LookPath("awk")
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	cmd := exec.Command(awk, "-f", prog)
	cmd.Env = []string{"LC_ALL=C"}
	cmd.Stdin = strings.NewReader(strings.Join(titles, "\n") + "\n")
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("awk: %v: %s", err, errb.String())
	}
	got := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(got) != len(titles) {
		t.Fatalf("the rewrite printed %d lines for %d titles", len(got), len(titles))
	}
	return got
}

// TestCauseRewritesATitleAsGoDoes: ci/cause.sh's rewrite of a Godog title
// equals, rune by rune, the rewrite computed in Go from strconv.IsPrint,
// strconv.QuoteRune and testing's isSpace, over a closed set: every valid
// Unicode scalar value in the BMP but U+0000 and U+000A (neither occurs in a
// one-line title), and six supplementary-plane runes: a format character
// (U+1D173), an emoji, a tag (U+E0001), the first rune of plane 15 (private
// use), U+10000 (a letter) and the last code point.
func TestCauseRewritesATitleAsGoDoes(t *testing.T) {
	var runes []rune
	for r := rune(1); r <= 0xFFFF; r++ {
		if r == '\n' || r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		runes = append(runes, r)
	}
	runes = append(runes, 0x10000, 0x1D173, 0x1F600, 0xE0001, 0xF0000, 0x10FFFF)
	// Each rune sits between two letters, so a wrong length of its UTF-8
	// sequence shows in what follows it.
	titles := make([]string, len(runes))
	for i, r := range runes {
		titles[i] = "a" + string(r) + "b"
	}
	got := scriptRewrite(t, titles)
	bad := 0
	for i, r := range runes {
		if want := goRewrite(titles[i]); got[i] != want {
			t.Errorf("U+%04X: ci/cause.sh rewrites the title as %q, Go as %q", r, got[i], want)
			if bad++; bad == 20 {
				t.Fatal("stopping after 20 mismatches")
			}
		}
	}
}

// TestCauseRewritesBytesThatAreNoUTF8AsGoDoes: Go ranges over a byte that
// starts no valid UTF-8 sequence as U+FFFD, one for each such byte.
func TestCauseRewritesBytesThatAreNoUTF8AsGoDoes(t *testing.T) {
	titles := []string{
		"a\xffb", "a\x80b", "a\xc0\x80b", "a\xc2", "a\xe2\x80", "a\xe2\x80b", "a\xed\xa0\x80b",
		"a\xf4\x90\x80\x80b", "a\xf0\x80\x80\x80b", "a\xf8\x88\x80\x80\x80b", "a\xe0\x9f\xbfb",
	}
	got := scriptRewrite(t, titles)
	for i, title := range titles {
		if want := goRewrite(title); got[i] != want {
			t.Errorf("% x: ci/cause.sh rewrites the title as %q, Go as %q", title, got[i], want)
		}
	}
}
