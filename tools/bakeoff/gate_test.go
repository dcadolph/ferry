package main

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dcadolph/ferry/internal/engine"
)

// testYardstick returns the scored lines of a small yardstick: two famous, five fresh strong,
// eight fresh weak, and one old draft. All share one situation. A weak line should fail for
// drifts.
func testYardstick() []entry {
	var out []entry
	add := func(n int, title string, x expect, g group, reasons ...engine.Fail) {
		for i := range n {
			title := fmt.Sprintf("%s %d", title, i)
			out = append(out, entry{
				Title: title, Audience: "a board", Situation: "It leaks.", Line: title + " line",
				Expect: x, Group: g, Reasons: reasons,
			})
		}
	}
	add(2, "famous", expectPass, groupFamous)
	add(5, "strong", expectPass, groupFresh)
	add(8, "weak", expectFail, groupFresh, engine.FailDrifts)
	add(1, "draft", expectFail, groupDraft, engine.FailDrifts)
	return out
}

// TestRunGate checks every bar at its edge, the majority, what counts as passing, and what is
// printed about lines that went wrong.
func TestRunGate(t *testing.T) {
	t.Parallel()
	// say lists the failures the gate gives a line on each run. The last one repeats.
	type say [][]engine.Fail
	heard := func(title string) string {
		return "         heard \"a leak\", doing wrong \"they wait\", named by \"" + title + " line\"\n"
	}
	var (
		pass     []engine.Fail
		same     = []engine.Fail{engine.FailDrifts}
		talks    = []engine.Fail{engine.FailTalksDown}
		borrowed = []engine.Fail{engine.FailBorrowed}
	)
	tests := []struct {
		// Say changes the script. By default strong lines pass and weak ones fail for drifts.
		Say        map[string]say
		WantOutput []string
		WantAbsent []string
		Want       error
	}{{ // Test 0: All as it should be. Only a watched line's verdict is printed in full.
		WantOutput: []string{
			"ok     famous 0: passed 3 of 3\n", "ok     weak 0: passed 0 of 3\n",
			"watch  watched: passed 1 of 1\n" + heard("watched") + "         concluded \"fix it\", no failures\n",
			"Famous strong lines passed: 2 of 2, needs 2.", "Fresh strong lines passed: 5 of 5, needs 4.",
			"Fresh weak lines stopped: 8 of 8, needs 7.", "Old weak drafts stopped: 1 of 1, needs 1.",
			"wavered on: 0.", "another reason: 0.",
		},
		WantAbsent: []string{"WRONG", "it scolds", "blurred"},
	}, { // Test 1: A famous line may be borrowed.
		Say:        map[string]say{"famous 0": {borrowed}},
		WantOutput: []string{"ok     famous 0: passed 3 of 3", "Famous strong lines passed: 2 of 2"},
	}, { // Test 2: A famous line that fails for more than that is a miss.
		Say: map[string]say{"famous 0": {{engine.FailBorrowed, engine.FailTalksDown}}},
		WantOutput: []string{
			"WRONG  famous 0: passed 0 of 3", "Famous strong lines passed: 1 of 2, needs 2.",
		},
		Want: ErrTaste,
	}, { // Test 3: Borrowed counts against a fresh line. One miss is allowed, and it is explained.
		Say: map[string]say{"strong 0": {borrowed}},
		WantOutput: []string{
			"WRONG  strong 0: passed 0 of 3\n" + heard("strong 0") + "         concluded \"that is silly\", borrowed: it scolds\n",
			"Fresh strong lines passed: 4 of 5, needs 4.",
		},
	}, { // Test 4: Two fresh strong lines stopped is a miss.
		Say:        map[string]say{"strong 0": {talks}, "strong 1": {talks}},
		WantOutput: []string{"Fresh strong lines passed: 3 of 5"}, Want: ErrTaste,
	}, { // Test 5: One fresh weak line may get through.
		Say:        map[string]say{"weak 0": {pass}},
		WantOutput: []string{"WRONG  weak 0: passed 3 of 3", "Fresh weak lines stopped: 7 of 8, needs 7."},
	}, { // Test 6: Two may not.
		Say:        map[string]say{"weak 0": {pass}, "weak 1": {pass}},
		WantOutput: []string{"Fresh weak lines stopped: 6 of 8"}, Want: ErrTaste,
	}, { // Test 7: No old draft may.
		Say:        map[string]say{"draft 0": {pass}},
		WantOutput: []string{"Old weak drafts stopped: 0 of 1, needs 1."}, Want: ErrTaste,
	}, { // Test 8: The majority decides, and a line that wavered is shown with all it was told.
		Say: map[string]say{"famous 0": {talks, pass}, "famous 1": {pass}, "weak 0": {pass, same}},
		WantOutput: []string{
			"ok     famous 0: passed 2 of 3, wavered\n", "talks down: it scolds",
			"ok     weak 0: passed 1 of 3, wavered\n", "drifts: it scolds",
			"Famous strong lines passed: 2 of 2", "Fresh weak lines stopped: 8 of 8", "wavered on: 2.",
		},
	}, { // Test 9: One pass in three is not a pass.
		Say:        map[string]say{"famous 0": {pass, talks}},
		WantOutput: []string{"WRONG  famous 0: passed 1 of 3, wavered"}, Want: ErrTaste,
	}, { // Test 10: Another reason still counts as caught. Two such lines are fine.
		Say: map[string]say{"weak 0": {talks}, "draft 0": {talks, talks, same}},
		WantOutput: []string{
			"ok     weak 0: passed 0 of 3, caught, other reason\n", "talks down: it scolds",
			"ok     draft 0: passed 0 of 3, caught, other reason\n",
			"Fresh weak lines stopped: 8 of 8", "another reason: 2.",
		},
		WantAbsent: []string{"blurred"},
	}, { // Test 11: Three mean the reasons are blurred. The bars are still met.
		Say:        map[string]say{"weak 0": {talks}, "weak 1": {talks}, "weak 2": {talks}},
		WantOutput: []string{"another reason: 3.", "More than 2 means the reasons are blurred"},
	}, { // Test 12: A watched line never counts, and nothing is forgiven it.
		Say:        map[string]say{"watched": {borrowed}},
		WantOutput: []string{"watch  watched: passed 0 of 1", "borrowed: it scolds"},
		WantAbsent: []string{"other reason\n"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			asked := map[string]int{}
			m := &testClaude{Gate: func(prompt string) engine.Verdict {
				line := testBetween(prompt, "One-liner: ", " line")
				mu.Lock()
				defer mu.Unlock()
				asked[line]++
				script := say{pass}
				if strings.HasPrefix(line, "weak") || strings.HasPrefix(line, "draft") {
					script = say{same}
				}
				if s, ok := test.Say[line]; ok {
					script = s
				}
				if fails := script[min(asked[line], len(script))-1]; len(fails) > 0 {
					return testFailed(fails...)
				}
				return engine.Verdict{Conclusion: "fix it"}
			}}
			l, dir := newTestLab(t, m, 100)
			entries := append(testYardstick(), entry{
				Title: "watched", Audience: "a board", Situation: "It leaks.", Line: "watched line",
				Expect: expectWatch,
			})
			var out bytes.Buffer
			if err := runGate(t.Context(), &out, l, dir, entries, time.Now()); !errors.Is(err, test.Want) {
				t.Errorf("got error %v, want %v", err, test.Want)
			}
			for _, want := range test.WantOutput {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out.String())
				}
			}
			for _, absent := range test.WantAbsent {
				if strings.Contains(out.String(), absent) {
					t.Errorf("output holds %q:\n%s", absent, out.String())
				}
			}
			for _, e := range entries {
				want := gateRuns
				if e.Expect == expectWatch {
					want = 1
				}
				if asked[e.Title] != want {
					t.Errorf("%s was judged %d times, want %d", e.Title, asked[e.Title], want)
				}
			}
			saved, _ := filepath.Glob(filepath.Join(dir, "gate-*.json"))
			if len(saved) != 1 {
				t.Fatalf("got %d saved reports, want 1", len(saved))
			}
			var results []tasted
			if err := loadJSON(saved[0], &results); err != nil || len(results) != len(entries) {
				t.Errorf("got %d saved results and error %v, want %d", len(results), err, len(entries))
			}
			for _, r := range results {
				if len(r.Verdicts) != asked[r.Title] {
					t.Errorf("%s: saved %d verdicts, want %d", r.Title, len(r.Verdicts), asked[r.Title])
				}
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
	entries := testYardstick()[:3]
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
	if count[engine.StepSkeleton] != 2 || count[engine.StepGate] != 18 {
		t.Errorf("got %v, want 2 skeletons and 18 gates", count)
	}
}

// TestRunGateRefuses checks that a file the gate cannot score is refused before any call.
func TestRunGateRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		// Change spoils a good yardstick entry.
		Change func(*entry)
	}{
		{Change: func(e *entry) { e.Line = "" }},                                // Test 0: No line.
		{Change: func(e *entry) { e.Expect = "" }},                              // Test 1: No expectation.
		{Change: func(e *entry) { e.Group = "" }},                               // Test 2: Scored, with no group.
		{Change: func(e *entry) { e.Expect = expectWatch }},                     // Test 3: Watched, in a group.
		{Change: func(e *entry) { e.Expect = expectFail }},                      // Test 4: Famous and weak.
		{Change: func(e *entry) { e.Expect, e.Group = expectPass, groupDraft }}, // Test 5: Strong draft.
		{Change: func(e *entry) { e.Rivals = []string{"Theirs."} }},             // Test 6: Rivals.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			m := &testClaude{}
			l, dir := newTestLab(t, m, 100)
			entries := testYardstick()
			test.Change(&entries[0])
			err := runGate(t.Context(), &bytes.Buffer{}, l, dir, entries, time.Now())
			if !errors.Is(err, ErrEntries) || len(m.Calls()) != 0 {
				t.Errorf("got error %v after %d calls, want %v after none", err, len(m.Calls()), ErrEntries)
			}
		})
	}
}

// TestRunGateSpoken checks that the gate reads an entry's spoken version, or the line itself when
// there is none.
func TestRunGateSpoken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Spoken string
		Want   string
	}{
		{Spoken: "The longer way to say it.", Want: "The longer way to say it."}, // Test 0: Its own.
		{Want: "famous 0 line"}, // Test 1: None.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			m := &testClaude{}
			l, dir := newTestLab(t, m, 100)
			entries := testYardstick()[:1]
			entries[0].Spoken = test.Spoken
			if err := runGate(t.Context(), &bytes.Buffer{}, l, dir, entries, time.Now()); err != nil {
				t.Fatal(err)
			}
			var gates int
			for _, c := range m.Calls() {
				if c.Req.Step != engine.StepGate {
					continue
				}
				gates++
				line, spoken := testBetween(c.Req.Prompt, "One-liner: ", "\n"), testBetween(c.Req.Prompt, "\nSpoken: ", "\n")
				if line != "famous 0 line" || spoken != test.Want {
					t.Errorf("got line %q and spoken %q, want spoken %q", line, spoken, test.Want)
				}
			}
			if gates != gateRuns {
				t.Errorf("got %d gate calls, want %d", gates, gateRuns)
			}
		})
	}
}
