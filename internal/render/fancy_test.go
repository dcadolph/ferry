package render

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/ferry/internal/engine"
)

// testANSI matches the escape codes the styled output writes.
var testANSI = regexp.MustCompile("\x1b\\[[0-9;:]*m") //nolint:gochecknoglobals // Not modified, simplifies testing.

// testStrip returns s without escape codes.
func testStrip(s string) string {
	return testANSI.ReplaceAllString(s, "")
}

// TestFancyText checks that the styled output has its panel, tables, pills, and cards, lists the
// drafts that passed first, keeps every line inside the width, puts the second best finalist
// closest to the panel, and ends on the panel with the lines to say.
func TestFancyText(t *testing.T) {
	t.Parallel()
	res := testResult()
	long := strings.Repeat("a very long world name ", 5)
	res.Checked[1].Candidate.World = strings.TrimSpace(long)
	tests := []struct {
		WantParts []string
		Cols      int
		Dark      bool
		ShowWork  bool
	}{{ // Test 0: Without the work, only the finalists.
		Cols: 80, Dark: true,
		WantParts: []string{
			"╭", "Say it like this", "the feeding", " → ", "Where it breaks", "World: bear",
			"Two more", "Breaks: A sharp listener says the tide can leave.",
			"or, with a moment longer",
		},
	}, { // Test 1: With the work, every section.
		Cols: 100, Dark: true, ShowWork: true,
		WantParts: []string{
			"Skeleton", "│ Player", "the ops team", "Cost of inaction", "Belief", "Turn", "Stakes",
			"trap, small ask", "Cause and effect", "Images", "Round 2", "✓ 1  bear · trap",
			"  3  wasps · unmask", "Drafts", "│ #", " PASSED ", " DROPPED ", "talks down, easy out",
			"▸ It scolds the listener.", "No problems found.", "Listener concludes:", "Rankings",
			"Undoes", "Stranger hears: a campsite", "Named by: the bear", "1 bear (F)", "The bear bites back.", "Sharpened", "Silly tide.",
		},
	}, { // Test 2: A light background renders the same layout.
		Cols: 60, ShowWork: true, WantParts: []string{"╭", " PASSED ", "▸ "},
	}, { // Test 3: The narrowest width still fits.
		Cols: minWidth, Dark: true, ShowWork: true, WantParts: []string{"╭", "Say it like this"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			raw := newFancy(test.Cols, test.Dark).textOut(res, test.ShowWork)
			got := testStrip(raw)
			for _, want := range test.WantParts {
				if !strings.Contains(got, want) {
					t.Errorf("output lacks %q:\n%s", want, got)
				}
			}
			for i, line := range strings.Split(raw, "\n") {
				if w := lipgloss.Width(line); w > test.Cols {
					t.Errorf("line %d is %d wide, over %d: %q", i, w, test.Cols, testStrip(line))
				}
			}
			if test.ShowWork && strings.Index(got, "#3  choir") > strings.Index(got, "#4  a very") {
				t.Errorf("a dropped draft comes before one that passed:\n%s", got)
			}
			more, say := strings.Index(got, "Two more"), strings.Index(got, "Say it like this")
			if more < 0 || say < more {
				t.Fatalf("the other finalists do not come before the panel:\n%s", got)
			}
			rest := got[more:say]
			if third, second := strings.Index(rest, "choir"), strings.Index(rest, "tide"); third < 0 || second < third {
				t.Errorf("second best is not closest to the panel:\n%s", rest)
			}
			end := got[say:]
			for _, line := range []string{"We feed the bear.", "or, with a moment longer", "It brought"} {
				i := strings.Index(end, line)
				if i < 0 {
					t.Fatalf("the panel lacks %q in order:\n%s", line, got[say:])
				}
				end = end[i:]
			}
			lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
			if last := lines[len(lines)-1]; !strings.HasPrefix(last, " ╰") {
				t.Errorf("output ends on %q, not the panel:\n%s", last, got)
			}
			if n := strings.Count(got[say:], "╰"); n != 1 {
				t.Errorf("%d boxes close after the last title, want 1:\n%s", n, got[say:])
			}
		})
	}
}

// TestFancyPlain checks that a plain line shows no world, mappings, or move, as the winner, as
// another finalist, and in the work.
func TestFancyPlain(t *testing.T) {
	t.Parallel()
	plain := engine.Finalist{Candidate: testPlain(), Verdict: testPass()}
	res := engine.Result{
		Finalists: []engine.Finalist{plain, plain},
		Checked:   []engine.Checked{{Candidate: testPlain(), Verdict: testPass(), Round: 1}},
	}
	got := testStrip(newFancy(80, true).textOut(res, true))
	for _, want := range []string{
		"Where a sharp listener would push", "Pushback: They may say", "The plain version",
		"said plainly   PASSED   round 1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"What stands for what", "World", "Where it breaks", "Breaks:", " · round"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("output has %q:\n%s", unwanted, got)
		}
	}
}

// TestFancyWorkEmpty checks that an empty result prints placeholders and no empty sections.
func TestFancyWorkEmpty(t *testing.T) {
	t.Parallel()
	got := testStrip(newFancy(80, true).work(engine.Result{}))
	if diff := cmp.Diff(4, strings.Count(got, none)); diff != "" {
		t.Errorf("placeholder count mismatch (-want +got):\n%s\n%s", diff, got)
	}
	for _, unwanted := range []string{"Rankings", "Sharpened"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("output has an empty %q section:\n%s", unwanted, got)
		}
	}
}

// TestPassedFirst checks that drafts that passed come first, each group in its own order, and
// that the input is left alone.
func TestPassedFirst(t *testing.T) {
	t.Parallel()
	c := func(world string, v engine.Verdict) engine.Checked {
		return engine.Checked{Candidate: engine.Candidate{World: world}, Verdict: v}
	}
	in := []engine.Checked{
		c("a", testDrop()), c("b", testPass()), c("c", engine.Verdict{}), c("d", testPass()),
	}
	var got []string
	for _, r := range passedFirst(in) {
		got = append(got, r.Candidate.World)
	}
	if diff := cmp.Diff([]string{"b", "d", "a", "c"}, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff("a", in[0].Candidate.World); diff != "" {
		t.Errorf("input was reordered (-want +got):\n%s", diff)
	}
}

// TestTextStyled checks that Text and Work take the styled path when color is on, cut the
// colors for a writer that is not a terminal, and surface a write failure.
func TestTextStyled(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Write    func(w *bytes.Buffer) error
		WantPart string
	}{{ // Test 0: Text.
		Write:    func(w *bytes.Buffer) error { return Text(w, testResult(), true, NewStyle(true), 80) },
		WantPart: "╭",
	}, { // Test 1: Work on a light background.
		Write:    func(w *bytes.Buffer) error { return Work(w, testResult(), NewStyle(true).OnLight(true), 80) },
		WantPart: " DROPPED ",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := test.Write(&buf); err != nil {
				t.Fatalf("write: %v", err)
			}
			if !strings.Contains(buf.String(), test.WantPart) {
				t.Errorf("output lacks %q:\n%s", test.WantPart, buf.String())
			}
			if strings.Contains(buf.String(), "\x1b[") {
				t.Errorf("output to a buffer kept escape codes:\n%q", buf.String())
			}
		})
	}
	err := Text(testFailWriter{}, testResult(), true, NewStyle(true), 80)
	if !errors.Is(err, ErrWrite) {
		t.Errorf("error = %v, want %v", err, ErrWrite)
	}
}
