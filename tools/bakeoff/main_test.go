package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBakeoffUsage checks that a command line that is wrong, or that spends with no limit, is
// refused before any call.
func TestBakeoffUsage(t *testing.T) {
	t.Parallel()
	tests := []string{
		"",                                    // Test 0: No command.
		"bake --dir x",                        // Test 1: No such command.
		"vote",                                // Test 2: No folder.
		"gate --dir x --yardstick y",          // Test 3: The gate with no limit.
		"run --dir x --sources B",             // Test 4: The run with no limit.
		"run --dir x --sources B --limit 0",   // Test 5: A limit of nothing.
		"run --dir x --sources B --limit NaN", // Test 6: A limit that is no number.
		"run --dir x --sources B --limit Inf", // Test 7: No real limit.
		"gate --dir x --limit 5",              // Test 8: No yardstick.
		"run --dir x --limit 5",               // Test 9: Source A with no binary.
		"run --dir x --limit 5 --only 13 --sources B",    // Test 10: No such situation.
		"run --dir x --limit 5 --sources G",              // Test 11: No such source.
		"run --dir x --limit 5 --sources B --parallel 0", // Test 12: No work at once.
		"score --dir x extra",                            // Test 13: A stray word.
		"score --dir x --limit 5",                        // Test 14: A flag it does not take.
		"judge --dir x --yardstick y",                    // Test 15: The judge with no limit.
		"judge --dir x --limit 5",                        // Test 16: The judge with no yardstick.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			m := &testClaude{}
			args := strings.Fields(strings.ReplaceAll(test, "--dir x", "--dir "+t.TempDir()))
			err := bakeoff(t.Context(), args, strings.NewReader(""), &bytes.Buffer{}, m.New)
			if !errors.Is(err, ErrUsage) || len(m.Calls()) != 0 {
				t.Errorf("got error %v after %d calls, want %v after none", err, len(m.Calls()), ErrUsage)
			}
		})
	}
}

// TestBakeoffWhole takes one folder through every command, from the gate to the score.
func TestBakeoffWhole(t *testing.T) {
	t.Parallel()
	dir, m := t.TempDir(), &testClaude{}
	yardstick := filepath.Join(dir, "yardstick.md")
	text := "## Strong\nExpect: pass\nGroup: famous\nAudience: a board\nSituation: It leaks.\nLine: A line.\n" +
		"## Set\nExpect: first\nAudience: a board\nSituation: It leaks.\nLine: Mine.\nRival: Theirs.\n"
	if err := os.WriteFile(yardstick, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	old := newTestOldFerry(t, `echo '{"analogy": {"spoken": "An old line."}}'`)
	var out bytes.Buffer
	do := func(stdin string, args ...string) {
		t.Helper()
		args = append(args, "--dir", dir)
		if err := bakeoff(t.Context(), args, strings.NewReader(stdin), &out, m.New); err != nil {
			t.Fatalf("%s: %v\n%s", args[0], err, out.String())
		}
	}
	do("", "gate", "--yardstick", yardstick, "--limit", "100")
	do("", "judge", "--yardstick", yardstick, "--limit", "100")
	do("", "run", "--limit", "100", "--old-ferry", old, "--only", "1,2,3")
	do("", "run", "--limit", "100", "--old-ferry", old)
	do(strings.Repeat("1 2 3\n\n", 12), "vote")
	do("", "score")
	for _, want := range []string{
		"right in both orders: 1 of 1", "18 lines to get, 0 already saved.", "54 lines to get, 18 already saved.",
		"All 12 are answered.", "B against F:", "the steps:",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q", want)
		}
	}
}

// TestBakeoffSituations checks that the run takes its situations from a file in place of the
// built-in ones, and that a file it cannot use costs nothing.
func TestBakeoffSituations(t *testing.T) {
	t.Parallel()
	tests := []struct {
		// Text is what the file holds. Empty means there is no file.
		Text string
		Only string
		Want error
	}{
		{Text: "## Mine\nAudience: a board\nSituation: It leaks.\n", Only: "1"},                 // Test 0: Used.
		{Text: "## Mine\nAudience: a board\nSituation: It leaks.\n", Only: "2", Want: ErrUsage}, // Test 1: Past its end.
		{Text: "## Mine\nAudience: a board\n", Only: "1", Want: ErrEntries},                     // Test 2: Half an entry.
		{Only: "1", Want: ErrStore}, // Test 3: No file.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir, m := t.TempDir(), &testClaude{}
			file := filepath.Join(dir, "situations.md")
			if test.Text != "" {
				if err := os.WriteFile(file, []byte(test.Text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			err := bakeoff(t.Context(), []string{
				"run", "--dir", dir, "--limit", "100", "--sources", "B", "--situations", file, "--only", test.Only,
			}, strings.NewReader(""), &out, m.New)
			if !errors.Is(err, test.Want) {
				t.Fatalf("got error %v, want %v", err, test.Want)
			}
			if test.Want != nil {
				if len(m.Calls()) != 0 {
					t.Errorf("got %d calls, want none", len(m.Calls()))
				}
				return
			}
			var cells []cell
			if err := loadJSON(filepath.Join(dir, linesFile), &cells); err != nil {
				t.Fatal(err)
			}
			if len(cells) != 1 || cells[0].Situation != "Mine" {
				t.Errorf("got %+v, want one line for Mine", cells)
			}
		})
	}
}
