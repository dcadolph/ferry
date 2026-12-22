package main

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/ferry/internal/engine"
)

// testYardstick returns as many strong lines as asked for and one weak one. All share one situation.
func testYardstick(strong int) []entry {
	var out []entry
	add := func(title string, x expect, reasons ...engine.Fail) {
		out = append(out, entry{
			Title: title, Audience: "a board", Situation: "It leaks.", Line: title + " line",
			Expect: x, Reasons: reasons,
		})
	}
	for i := range strong {
		add(fmt.Sprintf("strong %d", i), expectPass)
	}
	add("weak", expectFail, engine.FailSameProblem)
	return out
}

// TestRunGate checks the two targets, what counts as passing, and what the gate is shown.
func TestRunGate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		// Fails maps a line's title to the failures the gate lists for it.
		Fails      map[string][]engine.Fail
		Watch      bool
		WantOutput []string
		Want       error
	}{{ // Test 0: All as it should be. A famous line may be borrowed.
		Fails: map[string][]engine.Fail{
			"strong 0": {engine.FailBorrowed}, "weak": {engine.FailSameProblem},
		},
		WantOutput: []string{
			"ok     strong 0: passed", "ok     weak: failed, same problem: it scolds",
			"Strong lines passed: 10 of 10, needs 9.",
			"Weak lines stopped: 1 of 1, needs all. For a reason we named: 1.",
		},
	}, { // Test 1: One strong line stopped is still enough.
		Fails: map[string][]engine.Fail{
			"strong 0": {engine.FailBorrowed, engine.FailTalksDown}, "weak": {engine.FailBorrowed},
		},
		WantOutput: []string{
			"WRONG  strong 0: failed", "passed: 9 of 10, needs 9",
			"stopped: 1 of 1, needs all. For a reason we named: 0.",
		},
	}, { // Test 2: Two strong lines stopped is a miss.
		Fails: map[string][]engine.Fail{
			"strong 0": {engine.FailTalksDown}, "strong 1": {engine.FailTalksDown},
			"weak": {engine.FailSameProblem},
		},
		WantOutput: []string{"passed: 8 of 10, needs 9"}, Want: ErrTaste,
	}, { // Test 3: A weak line let through is a miss.
		WantOutput: []string{"WRONG  weak: passed", "stopped: 0 of 1"}, Want: ErrTaste,
	}, { // Test 4: A watched line never counts.
		Watch:      true,
		Fails:      map[string][]engine.Fail{"weak": {engine.FailSameProblem}, "watched": {engine.FailWrongRoom}},
		WantOutput: []string{"watch  watched: failed", "passed: 10 of 10"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			m := &testClaude{Gate: func(prompt string) engine.Verdict {
				line := testBetween(prompt, "One-liner: ", " line")
				if fails := test.Fails[line]; len(fails) > 0 {
					return testFailed(fails...)
				}
				return engine.Verdict{Conclusion: "fix it"}
			}}
			l, dir := newTestLab(t, m, 100)
			entries := testYardstick(10)
			if test.Watch {
				entries = append(entries, entry{
					Title: "watched", Audience: "a board", Situation: "It leaks.", Line: "watched line",
					Expect: expectWatch,
				})
			}
			var out bytes.Buffer
			if err := runGate(t.Context(), &out, l, dir, entries, time.Now()); !errors.Is(err, test.Want) {
				t.Errorf("got error %v, want %v", err, test.Want)
			}
			for _, want := range test.WantOutput {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out.String())
				}
			}
			if saved, _ := filepath.Glob(filepath.Join(dir, "gate-*.json")); len(saved) != 1 {
				t.Errorf("got %d saved reports, want 1", len(saved))
			}
			for _, c := range m.Calls() {
				if c.Model != opus {
					t.Errorf("step %s ran on %s", c.Req.Step, c.Model)
				}
			}
		})
	}
}

// TestRunGateSkeletons checks that lines on one situation share a skeleton and that a second run
// uses the saved one.
func TestRunGateSkeletons(t *testing.T) {
	t.Parallel()
	m := &testClaude{}
	l, dir := newTestLab(t, m, 100)
	entries := testYardstick(3)[:3]
	entries[2].Audience = "someone else"
	for run := range 2 {
		var out bytes.Buffer
		if err := runGate(t.Context(), &out, l, dir, entries, time.Now()); err != nil {
			t.Fatalf("run %d: %v\n%s", run, err, out.String())
		}
	}
	count := map[engine.Step]int{}
	for _, c := range m.Calls() {
		count[c.Req.Step]++
	}
	if count[engine.StepSkeleton] != 2 || count[engine.StepGate] != 6 {
		t.Errorf("got %v, want 2 skeletons and 6 gates", count)
	}
}

// TestRunGateNeedsLines checks that a file of situations alone is refused before any call.
func TestRunGateNeedsLines(t *testing.T) {
	t.Parallel()
	m := &testClaude{}
	l, dir := newTestLab(t, m, 100)
	err := runGate(t.Context(), &bytes.Buffer{}, l, dir, testSituations(t, 1), time.Now())
	if !errors.Is(err, ErrEntries) || len(m.Calls()) != 0 {
		t.Errorf("got error %v after %d calls, want %v after none", err, len(m.Calls()), ErrEntries)
	}
}
