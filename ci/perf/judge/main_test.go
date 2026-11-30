package main

import (
	"os"
	"testing"
)

func TestMainExitsWithTheJudgesCode(t *testing.T) {
	oldArgs, oldExit := os.Args, exit
	t.Cleanup(func() { os.Args, exit = oldArgs, oldExit })
	os.Args = []string{"judge", "-dir", t.TempDir()}
	code := -1
	exit = func(c int) { code = c }
	main()
	if code != 1 {
		t.Fatalf("judge over a directory with no perf.json exited %d, want 1", code)
	}
	os.Args = []string{"judge", "-nope"}
	main()
	if code != 2 {
		t.Fatalf("judge with an unknown flag exited %d, want 2 (usage)", code)
	}
}
