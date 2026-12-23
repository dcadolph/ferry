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

// testSets returns two sets for the judge and a line for the gate that the judge should skip.
func testSets() []entry {
	return []entry{
		{Title: "one", Audience: "a board", Situation: "It leaks.", Line: "Mine.",
			Rivals: []string{"Joke.", "Jargon."}, Expect: expectFirst},
		{Title: "two", Audience: "a board", Situation: "It burns.", Line: "Mine.",
			Rivals: []string{"Joke."}, Expect: expectFirst},
		{Title: "gated", Audience: "a board", Situation: "It sinks.", Line: "A line.", Expect: expectWatch},
	}
}

// TestRunJudge checks that a set counts only when its line wins in both orders.
func TestRunJudge(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Judge      func(prompt string) string
		WantOutput []string
		Want       error
	}{{ // Test 0: The right line always wins.
		Judge: func(string) string { return "Mine." },
		WantOutput: []string{
			"ok     one\n         order 1: \"Mine.\" came first. it bites\n         order 2: \"Mine.\"",
			"ok     two\n", "right in both orders: 2 of 2, needs 2.",
		},
	}, { // Test 1: A rival wins one set.
		Judge: func(prompt string) string {
			if strings.Contains(prompt, "It leaks.") {
				return "Joke."
			}
			return "Mine."
		},
		WantOutput: []string{"WRONG  one\n         order 1: \"Joke.\"", "ok     two\n", "1 of 2, needs 2."},
		Want:       ErrTaste,
	}, { // Test 2: The line wins only when it is listed first.
		Judge: func(prompt string) string {
			if strings.Contains(prompt, "\nA\n") {
				return "Mine."
			}
			return "Joke."
		},
		WantOutput: []string{
			"WRONG  one\n         order 1: \"Mine.\" came first. it bites\n         order 2: \"Joke.\"",
			"0 of 2, needs 2.",
		},
		Want: ErrTaste,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			m := &testClaude{Judge: test.Judge}
			l, dir := newTestLab(t, m, 100)
			var out bytes.Buffer
			if err := runJudge(t.Context(), &out, l, dir, testSets(), time.Now()); !errors.Is(err, test.Want) {
				t.Errorf("got error %v, want %v", err, test.Want)
			}
			for _, want := range test.WantOutput {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out.String())
				}
			}
			count := map[engine.Step]int{}
			for _, c := range m.Calls() {
				count[c.Req.Step]++
			}
			if count[engine.StepSkeleton] != 2 || count[engine.StepJudge] != 4 || len(count) != 2 {
				t.Errorf("got %v, want 2 skeletons and 4 judges", count)
			}
			if _, calls := l.ledger.total("judge/"); calls != 4 {
				t.Errorf("got %d judge charges, want 4", calls)
			}
			if saved, _ := filepath.Glob(filepath.Join(dir, "judge-*.json")); len(saved) != 1 {
				t.Errorf("got %d saved reports, want 1", len(saved))
			}
		})
	}
}

// TestRunJudgeFails checks that a judge call that fails ends the command.
func TestRunJudgeFails(t *testing.T) {
	t.Parallel()
	broken := errors.New("broken")
	m := &testClaude{Err: func(req engine.Request) error {
		if req.Step == engine.StepJudge && strings.Contains(req.Prompt, "\nA\n") {
			return broken
		}
		return nil
	}}
	l, dir := newTestLab(t, m, 100)
	err := runJudge(t.Context(), &bytes.Buffer{}, l, dir, testSets(), time.Now())
	if !errors.Is(err, broken) {
		t.Errorf("got error %v, want %v", err, broken)
	}
}

// TestRunJudgeRefuses checks that sets that cannot be ranked are refused before any call.
func TestRunJudgeRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		// Change spoils good sets.
		Change func([]entry) []entry
	}{
		{Change: func(s []entry) []entry { return s[2:] }},                       // Test 0: No sets.
		{Change: func(s []entry) []entry { s[0].Line = ""; return s }},           // Test 1: No line.
		{Change: func(s []entry) []entry { s[0].Rivals = nil; return s }},        // Test 2: No rival.
		{Change: func(s []entry) []entry { s[0].Group = groupFamous; return s }}, // Test 3: A group.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			m := &testClaude{}
			l, dir := newTestLab(t, m, 100)
			err := runJudge(t.Context(), &bytes.Buffer{}, l, dir, test.Change(testSets()), time.Now())
			if !errors.Is(err, ErrEntries) || len(m.Calls()) != 0 {
				t.Errorf("got error %v after %d calls, want %v after none", err, len(m.Calls()), ErrEntries)
			}
		})
	}
}
