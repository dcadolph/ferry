package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/ferry/internal/engine"
)

// TestSituations checks that the bake-off has its twelve situations and that none gives away a
// line.
func TestSituations(t *testing.T) {
	t.Parallel()
	got := testSituations(t, 12)
	if all, _ := parseEntries(situationsText); len(all) != 12 {
		t.Fatalf("got %d situations, want 12", len(all))
	}
	for _, e := range got {
		if e.Line != "" || e.Expect != "" {
			t.Errorf("%s holds a line or an expectation", e.Title)
		}
	}
}

// TestParseEntries checks what a file of entries may hold.
func TestParseEntries(t *testing.T) {
	t.Parallel()
	const head = "Notes: ignored\n\n## One\nAudience: a board\nSituation: It leaks: a lot.\n"
	base := entry{Title: "One", Audience: "a board", Situation: "It leaks: a lot."}
	with := func(f func(*entry)) []entry {
		e := base
		f(&e)
		return []entry{e}
	}
	tests := []struct {
		In         string
		WantResult []entry
		Want       error
	}{{ // Test 0: A situation alone, with a colon in its text.
		In: head, WantResult: []entry{base},
	}, { // Test 1: A strong line.
		In: head + "Expect: pass\nLine: A line.",
		WantResult: with(func(e *entry) {
			e.Expect, e.Line = expectPass, "A line."
		}),
	}, { // Test 2: A weak line with two reasons.
		In: head + "Expect: fail same_problem, borrowed",
		WantResult: with(func(e *entry) {
			e.Expect = expectFail
			e.Reasons = []engine.Fail{retiredSameProblem, engine.FailBorrowed}
		}),
	}, { // Test 3: A weak line with no reason.
		In: head + "Expect: fail", Want: ErrEntries,
	}, { // Test 4: A reason the gate does not have.
		In: head + "Expect: fail dull", Want: ErrEntries,
	}, { // Test 5: A strong line with a reason.
		In: head + "Expect: pass borrowed", Want: ErrEntries,
	}, { // Test 6: An expectation that does not exist.
		In: head + "Expect: maybe", Want: ErrEntries,
	}, { // Test 7: An unknown key.
		In: head + "Mood: calm", Want: ErrEntries,
	}, { // Test 8: A line with no key.
		In: head + "just text", Want: ErrEntries,
	}, { // Test 9: No audience.
		In: "## One\nSituation: It leaks.", Want: ErrEntries,
	}, { // Test 10: The same title twice.
		In: head + head[len("Notes: ignored\n\n"):], Want: ErrEntries,
	}, { // Test 11: Nothing at all.
		In: "", Want: ErrEntries,
	}, { // Test 12: A group.
		In: head + "Group: fresh", WantResult: with(func(e *entry) { e.Group = groupFresh }),
	}, { // Test 13: A group that does not exist.
		In: head + "Group: stale", Want: ErrEntries,
	}, { // Test 14: A line for the judge, with two rivals.
		In: head + "Expect: first\nLine: A line.\nRival: Two.\nRival: Three.",
		WantResult: with(func(e *entry) {
			e.Expect, e.Line, e.Rivals = expectFirst, "A line.", []string{"Two.", "Three."}
		}),
	}, { // Test 15: A line with a longer version to say.
		In: head + "Expect: pass\nLine: A line.\nSpoken: A longer line: this one.",
		WantResult: with(func(e *entry) {
			e.Expect, e.Line, e.Spoken = expectPass, "A line.", "A longer line: this one."
		}),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := parseEntries(test.In)
			if !errors.Is(err, test.Want) {
				t.Fatalf("got error %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
