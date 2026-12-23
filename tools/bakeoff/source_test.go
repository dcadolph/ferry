package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/ferry/internal/engine"
)

// ask runs the source called key on the first situation.
func ask(t *testing.T, l lab, key string) (answer, error) {
	t.Helper()
	for _, s := range l.sources() {
		if s.Key == key {
			return s.Ask(t.Context(), "run/"+key+"/x", testSituations(t, 1)[0])
		}
	}
	t.Fatalf("no source %q", key)
	return answer{}, nil
}

// TestNewFerry checks that the new ferry enters its sharpened first pick, and that the mix
// moves only the scout, the judge, and the sharpening to Fable.
func TestNewFerry(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Key       string
		WantFable map[engine.Step]bool
	}{
		{Key: "B"}, // Test 0: All Opus.
		{Key: "C", WantFable: map[engine.Step]bool{ // Test 1: The mix.
			engine.StepScout: true, engine.StepJudge: true, engine.StepSharpen: true,
		}},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			m := &testClaude{}
			l, _ := newTestLab(t, m, 100)
			got, err := ask(t, l, test.Key)
			if err != nil {
				t.Fatal(err)
			}
			if want := "Sharp: world 1 keeps the bear fed."; got.Line != want {
				t.Errorf("got line %q, want %q", got.Line, want)
			}
			calls := m.Calls()
			if len(calls) != 36 {
				t.Errorf("got %d calls, want 36", len(calls))
			}
			for _, c := range calls {
				if (c.Model == fable) != test.WantFable[c.Req.Step] {
					t.Errorf("step %s ran on %s", c.Req.Step, c.Model)
				}
			}
			if _, n := l.ledger.total("run/" + test.Key + "/"); n != 36 {
				t.Errorf("recorded %d calls, want 36", n)
			}
		})
	}
}

// TestNewFerryNoFit checks that a run where nothing passes is an answer and not a failure.
func TestNewFerryNoFit(t *testing.T) {
	t.Parallel()
	m := &testClaude{Gate: func(string) engine.Verdict { return testFailed(engine.FailTalksDown) }}
	l, _ := newTestLab(t, m, 100)
	got, err := ask(t, l, "B")
	if err != nil || !got.NoFit || got.Line != "" || got.Detail == nil {
		t.Errorf("got %+v and error %v, want no fit with its work", got, err)
	}
}

// TestNewFerryBudget checks that a run the limit cut into is thrown away, even though the engine
// could carry on without the calls that were turned down.
func TestNewFerryBudget(t *testing.T) {
	t.Parallel()
	m := &testClaude{}
	l, _ := newTestLab(t, m, 0.75+0.024*20)
	got, err := ask(t, l, "B")
	if !errors.Is(err, ErrBudget) {
		t.Errorf("got %+v and error %v, want %v", got, err, ErrBudget)
	}
	if spent, _ := l.ledger.total(""); spent > l.ledger.limit {
		t.Errorf("spent $%.3f over the limit $%.3f", spent, l.ledger.limit)
	}
}

// TestSingleCalls checks exactly what the three single call sources send.
func TestSingleCalls(t *testing.T) {
	t.Parallel()
	system, err := engine.SystemPrompt()
	if err != nil {
		t.Fatal(err)
	}
	e := testSituations(t, 1)[0]
	plain := "Here is a situation: " + e.Situation + " I'm explaining it to the garden committee. " +
		"Give me the best analogy or metaphor to say out loud, in one or two sentences. " +
		"Reply with only the line."
	tests := []struct {
		Key        string
		WantModel  string
		WantLine   string
		WantSystem string
		WantPrompt string
		WantSchema bool
	}{{ // Test 0: Opus with the plain prompt.
		Key: "D", WantModel: opus, WantLine: "The plain line from claude-opus-5-6.", WantPrompt: plain,
	}, { // Test 1: Fable with the plain prompt.
		Key: "E", WantModel: fable, WantLine: "The plain line from claude-fable-5-2.", WantPrompt: plain,
	}, { // Test 2: Fable with the new system prompt.
		Key: "F", WantModel: fable, WantLine: "The taught line.", WantSystem: system,
		WantPrompt: fmt.Sprintf(taughtPrompt, e.Situation, e.Audience), WantSchema: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			m := &testClaude{}
			l, _ := newTestLab(t, m, 100)
			got, err := ask(t, l, test.Key)
			if err != nil {
				t.Fatal(err)
			}
			calls := m.Calls()
			if len(calls) != 1 {
				t.Fatalf("got %d calls, want 1", len(calls))
			}
			c := calls[0]
			if got.Line != test.WantLine || c.Model != test.WantModel || c.Req.System != test.WantSystem {
				t.Errorf("got line %q from %s with system %q", got.Line, c.Model, c.Req.System)
			}
			if diff := cmp.Diff(test.WantPrompt, c.Req.Prompt); diff != "" {
				t.Errorf("prompt mismatch (-want +got):\n%s", diff)
			}
			if (len(c.Req.Schema) > 0) != test.WantSchema {
				t.Errorf("got schema %s", c.Req.Schema)
			}
		})
	}
}

// newTestOldFerry writes a stand-in for the ferry v0.1.1 binary that runs script and returns its
// path.
func newTestOldFerry(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old-ferry")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestOldFerry checks how a run of the old binary is read and charged.
func TestOldFerry(t *testing.T) {
	t.Parallel()
	const log = `printf '%s\t%s\t%s\t%s\n' 2026 debug 'model call' ` +
		`'{"step": "draft", "model": "claude-opus-5-5", "input_tokens": 1000, "output_tokens": 2000}' >&2
echo 'ferry: a note' >&2
`
	tests := []struct {
		Script     string
		WantResult answer
		Want       error
	}{{ // Test 0: A line, with the situation on stdin and the audience as a flag.
		Script: log + `read -r first; case "$*" in *"--audience the garden committee --file -") ;; *) exit 9;; esac
case "$first" in "Our community garden"*) ;; *) exit 8;; esac
printf '%s' '{"analogy": {"spoken": "A  shed\nroof."}, "note": "rough"}'`,
		WantResult: answer{Line: "A shed roof.", Notes: []string{"rough"}},
	}, { // Test 1: Nothing held up.
		Script: log + "exit 3", WantResult: answer{NoFit: true},
	}, { // Test 2: The run broke.
		Script: log + "exit 1", Want: ErrSource,
	}, { // Test 3: The output is not JSON.
		Script: log + "echo hello", Want: ErrSource,
	}, { // Test 4: The output has no line.
		Script: log + "echo '{}'", Want: ErrSource,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			l, _ := newTestLab(t, &testClaude{}, 100)
			l.oldFerry = newTestOldFerry(t, test.Script)
			got, err := ask(t, l, "A")
			if !errors.Is(err, test.Want) {
				t.Fatalf("got error %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
			if spent, calls := l.ledger.total("run/A/"); calls != 1 || fmt.Sprintf("%.3f", spent) != "0.044" {
				t.Errorf("recorded $%.3f in %d calls, want $0.044 in 1", spent, calls)
			}
		})
	}
}

// TestOldFerryEnv checks that ferry settings in the environment do not reach the old binary.
func TestOldFerryEnv(t *testing.T) {
	t.Setenv("FERRY_WORLD", "cars")
	t.Setenv("BAKEOFF_TEST", "kept")
	l, _ := newTestLab(t, &testClaude{}, 100)
	l.oldFerry = newTestOldFerry(t, `echo "{\"analogy\": {\"spoken\": \"[$FERRY_WORLD][$BAKEOFF_TEST]\"}}"`)
	got, err := ask(t, l, "A")
	if err != nil || got.Line != "[][kept]" {
		t.Errorf("got %q and error %v", got.Line, err)
	}
}

// TestBare checks that marks around a line go and marks inside it stay.
func TestBare(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
	}{
		{In: ` "A line." `, WantResult: "A line."},                                 // Test 0: Straight quotes.
		{In: "“A line.”", WantResult: "A line."},                                   // Test 1: Curly quotes.
		{In: "**A\nline.**", WantResult: "A line."},                                // Test 2: Bold, two rows.
		{In: `*"A line."*`, WantResult: "A line."},                                 // Test 3: Both.
		{In: `"Go" is not "stop"`, WantResult: `"Go" is not "stop"`},               // Test 4: Quoted words.
		{In: `He said "stop."`, WantResult: `He said "stop."`},                     // Test 5: Only an end.
		{In: strings.Repeat(" ", 3), WantResult: ""},                               // Test 6: Nothing.
		{In: `*really* a trap, *really*`, WantResult: `*really* a trap, *really*`}, // Test 7: Emphasis.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := bare(test.In); got != test.WantResult {
				t.Errorf("got %q, want %q", got, test.WantResult)
			}
		})
	}
}
