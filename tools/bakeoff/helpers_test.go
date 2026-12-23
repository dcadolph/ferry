package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.uber.org/zap"

	"github.com/dcadolph/ferry/internal/claude"
	"github.com/dcadolph/ferry/internal/engine"
	"github.com/dcadolph/ferry/internal/logutil"
)

// plainLine is the plain line the mock writes, which its gate always stops.
const plainLine = "We restart it."

// testCall is one request the mock model got, with the model it was meant for.
type testCall struct {
	// Model is the model the client options chose for the step.
	Model string
	// Req is the request.
	Req engine.Request
}

// testClaude is a mock of Claude. It answers every step from a script, logs each call the way
// the real client does, and records what it was asked. It is safe for concurrent use.
type testClaude struct {
	// Gate answers the gate and the recheck, except for the plain lines. Nil passes everything.
	Gate func(prompt string) engine.Verdict
	// Judge picks the one-liner that wins a ranking. Nil ranks drafts in the order written.
	Judge func(prompt string) string
	// Err, when set, returns the error for a request, or nil to answer it.
	Err func(req engine.Request) error
	// mu guards calls.
	mu sync.Mutex
	// calls records every request in arrival order.
	calls []testCall
}

// New is a clientFactory whose clients answer from the script.
func (m *testClaude) New(opts claude.Options) (engine.Completer, error) {
	return engine.CompleterFunc(func(ctx context.Context, req engine.Request) (string, error) {
		model := opts.Model
		if s := opts.StepModels[req.Step]; s != "" {
			model = s
		}
		m.mu.Lock()
		m.calls = append(m.calls, testCall{Model: model, Req: req})
		m.mu.Unlock()
		if m.Err != nil {
			if err := m.Err(req); err != nil {
				return "", err
			}
		}
		logutil.UnwrapLogger(ctx).Debug("model call",
			zap.String("step", string(req.Step)), zap.String("model", model),
			zap.Int64("input_tokens", 1000), zap.Int64("cache_write_tokens", 0),
			zap.Int64("cache_read_tokens", 0), zap.Int64("output_tokens", 1000))
		return m.reply(model, req)
	}), nil
}

// Calls returns a copy of the calls so far.
func (m *testClaude) Calls() []testCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.calls)
}

// reply returns the scripted reply to req.
func (m *testClaude) reply(model string, req engine.Request) (string, error) {
	switch req.Step {
	case engine.StepPlain:
		if req.Schema != nil {
			line := func(s string) engine.PlainLine {
				return engine.PlainLine{OneLiner: s, Spoken: s, BreaksDown: "It is cheap."}
			}
			return testJSON(engine.PlainLines{Lines: []engine.PlainLine{
				line(plainLine), {OneLiner: "It leaks.", Spoken: plainLine, BreaksDown: "It is cheap."},
			}}), nil
		}
		return "**\"The plain line from " + model + ".\"**\n", nil
	case engine.StepHear:
		return testJSON(engine.Hearing{
			About: "a leak", Wrong: "they wait", Names: testBetween(req.Prompt, "<said>\n", "\n"),
		}), nil
	case "taught":
		return testJSON(taughtReply{Line: "The taught line."}), nil
	case engine.StepSkeleton:
		return testJSON(engine.Skeleton{
			Players:    []engine.Player{{Name: "the team", Role: "restarts it"}},
			Constraint: "no time", Tradeoff: "speed for safety", CostOfInaction: "it breaks",
			Decision: "fix it", Point: "fix it now", Belief: "the restart is free",
			Act: "restart it, because it works", Undoes: "nobody looks for the leak",
			Turn: "the restart is the cost", Stakes: "a night of orders",
			Moves: []engine.Move{engine.MoveTrap}, Chain: []string{"It leaks.", "It breaks."},
		}), nil
	case engine.StepScout:
		var s engine.Scouted
		for i := range 10 {
			s.Images = append(s.Images, engine.Image{
				World: fmt.Sprintf("world %d", i+1), Scene: "A bear eats.", SameAct: "it eats",
				Mechanism: "it returns",
				Move:      engine.Move(engine.MoveTrap.Enum()[i%6]),
			})
		}
		s.Keep = []int{1, 2, 3, 4}
		return testJSON(s), nil
	case engine.StepDraft:
		return testJSON(testCandidate("We feed the bear.", testBetween(req.Prompt, "World: ", "\n"))), nil
	case engine.StepSharpen:
		world := testBetween(req.Prompt, "<world>", "</world>")
		return testJSON(testCandidate("Sharp: "+world+" keeps the bear fed.", world)), nil
	case engine.StepGate, engine.StepRecheck:
		if strings.Contains(req.Prompt, "\nSpoken: "+plainLine+"\n") {
			return testJSON(testFailed(engine.FailDrifts)), nil
		}
		if m.Gate != nil {
			return testJSON(m.Gate(req.Prompt)), nil
		}
		return testJSON(engine.Verdict{Conclusion: "it gets worse"}), nil
	case engine.StepJudge:
		var labels []string
		for line := range strings.Lines(testBetween(req.Prompt, "<finalists>", "</finalists>")) {
			if line = strings.TrimSpace(line); len(line) == 1 {
				labels = append(labels, line)
			}
		}
		if !slices.Contains(labels, "A") {
			slices.Reverse(labels)
		}
		if m.Judge != nil {
			before, _, _ := strings.Cut(req.Prompt, "\nOne-liner: "+m.Judge(req.Prompt)+"\n")
			best := before[len(before)-1:]
			labels = append([]string{best}, slices.DeleteFunc(labels, func(s string) bool { return s == best })...)
		}
		return testJSON(engine.Ranking{Order: labels, Note: "it bites"}), nil
	default:
		return "", fmt.Errorf("no reply for step %q", req.Step)
	}
}

// testCandidate returns a comparison that breaks no rule.
func testCandidate(line, world string) engine.Candidate {
	return engine.Candidate{
		World: world, Move: engine.MoveTrap, OneLiner: line, Spoken: line + " It brought a friend.",
		Mappings: []engine.Mapping{
			{Analogy: "the bear", Real: "the bug"}, {Analogy: "the food", Real: "the restart"},
		},
		BreaksDown: "A bear can leave.",
	}
}

// testFailed returns a verdict that lists fails.
func testFailed(fails ...engine.Fail) engine.Verdict {
	return engine.Verdict{Conclusion: "that is silly", Fails: fails, Problems: []string{"it scolds"}}
}

// testJSON returns v as JSON. It panics on a value that does not encode, a mistake in the test.
func testJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// testBetween returns the part of s between the first open and the end after it.
func testBetween(s, open, end string) string {
	_, rest, _ := strings.Cut(s, open)
	out, _, _ := strings.Cut(rest, end)
	return out
}

// newTestLab returns a lab on a new folder that may spend limit dollars, and the folder.
func newTestLab(t *testing.T, m *testClaude, limit float64) (lab, string) {
	t.Helper()
	dir := t.TempDir()
	return lab{ledger: newTestLedger(t, dir, limit), newClient: m.New}, dir
}

// newTestLedger opens the ledger in dir.
func newTestLedger(t *testing.T, dir string, limit float64) *ledger {
	t.Helper()
	l, err := openLedger(dir, limit)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	return l
}

// testSituations returns the first n of the bake-off's situations.
func testSituations(t *testing.T, n int) []entry {
	t.Helper()
	all, err := parseEntries(situationsText)
	if err != nil {
		t.Fatalf("situations: %v", err)
	}
	return all[:n]
}
