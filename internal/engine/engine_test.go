package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/ferry/internal/schema"
)

// errTestModel is the error the scripted model returns when told to fail.
var errTestModel = errors.New("test model failure")

const (
	// testSummary is the summary the Run tests send.
	testSummary = "Our deploy pipeline breaks every week, and the team patches it by hand."
	// testProblem is the problem every failing test verdict names.
	testProblem = "they would think it can wait"
)

// testReply is one scripted answer from testModel.
type testReply struct {
	// Text is the reply text, returned when the fields below are unset.
	Text string
	// From builds the reply from the request, when set.
	From func(req Request) string
	// Err is returned in place of a reply when set.
	Err error
	// Cancel cancels the context of the run under test and returns the context's error.
	Cancel bool
}

// testModel is a scripted Completer. It answers by key: the step and the world for the steps
// that work on one world, such as "draft/sea", the step and 1 or 2 for the judge calls, and the
// step alone for the rest. A key with no replies falls back to the step and "*". Once a key's
// replies run out, the last one repeats.
type testModel struct {
	// replies maps a key to its replies in call order.
	replies map[string][]testReply
	// cancel cancels the context of the run under test.
	cancel context.CancelFunc
	// mu guards the fields below.
	mu sync.Mutex
	// calls counts the calls made for each key.
	calls map[string]int
	// prompts records the prompts sent for each key, in call order.
	prompts map[string][]string
	// requests records every request in arrival order.
	requests []Request
	// running counts the calls in progress.
	running int
	// peak is the most calls seen in progress at once.
	peak int
}

// newTestModel returns a testModel that answers from replies.
func newTestModel(replies map[string][]testReply) *testModel {
	return &testModel{replies: replies, calls: map[string]int{}, prompts: map[string][]string{}}
}

// testKey returns the key req is answered by.
func testKey(req Request) string {
	switch req.Step {
	case StepDraft, StepGate, StepSharpen, StepRecheck:
		return string(req.Step) + "/" + promptWorld(req.Prompt)
	case StepJudge:
		if strings.Contains(req.Prompt, "<finalists>\n\nA\n") {
			return "judge/1"
		}
		return "judge/2"
	default:
		return string(req.Step)
	}
}

// Complete answers req from the script.
func (m *testModel) Complete(ctx context.Context, req Request) (string, error) {
	key := testKey(req)
	m.mu.Lock()
	m.requests = append(m.requests, req)
	m.prompts[key] = append(m.prompts[key], req.Prompt)
	m.running++
	m.peak = max(m.peak, m.running)
	list, ok := m.replies[key]
	if !ok {
		list = m.replies[string(req.Step)+"/*"]
	}
	n := m.calls[key]
	m.calls[key]++
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.running--
		m.mu.Unlock()
	}()
	runtime.Gosched()
	if len(list) == 0 {
		return "", fmt.Errorf("no reply scripted for %s", key)
	}
	reply := list[min(n, len(list)-1)]
	switch {
	case reply.Cancel:
		m.cancel()
		return "", ctx.Err()
	case reply.Err != nil:
		return "", reply.Err
	case reply.From != nil:
		return reply.From(req), nil
	}
	return reply.Text, nil
}

// promptWorld returns the world a draft, gate, or sharpen prompt works on.
func promptWorld(prompt string) string {
	if _, rest, ok := strings.Cut(prompt, "<image>\nWorld: "); ok {
		world, _, _ := strings.Cut(rest, "\n")
		return world
	}
	_, rest, _ := strings.Cut(prompt, "<world>")
	world, _, _ := strings.Cut(rest, "</world>")
	return world
}

// toJSON returns v as JSON. It panics on a value that does not encode, a mistake in the test.
func toJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// says returns the script of one reply holding v as JSON.
func says(v any) []testReply {
	return []testReply{{Text: toJSON(v)}}
}

// testScript returns replies that let every step succeed, and then applies overrides. The gate
// stops both plain lines, so only comparisons are left unless a test passes "gate/". The scout
// keeps world1 to world4, and both judges rank them in that order.
func testScript(overrides map[string][]testReply) map[string][]testReply {
	replies := map[string][]testReply{
		"skeleton": says(testSkeleton()),
		"plain":    says(testPlain()),
		"hear": {{From: func(req Request) string {
			h := testHearing()
			_, h.Names, _ = strings.Cut(req.Prompt, "<said>\n")
			h.Names, _, _ = strings.Cut(h.Names, "\n")
			return toJSON(h)
		}}},
		"gate/": says(testFailed()),
		"scout": says(testScouted()),
		"draft/*": {{From: func(req Request) string {
			return toJSON(testCandidate(promptWorld(req.Prompt)))
		}}},
		"gate/*":  says(testPass()),
		"judge/*": {{From: func(req Request) string { return toJSON(testRanking(req.Prompt)) }}},
		"sharpen/*": {{From: func(req Request) string {
			return toJSON(testSharp(promptWorld(req.Prompt)))
		}}},
		"recheck/*": says(testPass()),
	}
	maps.Copy(replies, overrides)
	return replies
}

// testRanking ranks the drafts in a judge prompt by the names of their worlds, so both calls
// agree. It puts the worlds in first ahead of the rest.
func testRanking(prompt string, first ...string) Ranking {
	labels := map[string]string{}
	blocks := strings.Split(prompt, "\nOne-liner: The ")
	for i, block := range blocks[1:] {
		world, _, _ := strings.Cut(block, " ")
		labels[world] = blocks[i][len(blocks[i])-1:]
	}
	r := Ranking{Note: "it lands harder"}
	for _, world := range slices.Concat(first, slices.Sorted(maps.Keys(labels))) {
		if label := labels[world]; !slices.Contains(r.Order, label) {
			r.Order = append(r.Order, label)
		}
	}
	return r
}

// testSkeleton returns a usable skeleton.
func testSkeleton() Skeleton {
	return Skeleton{
		Players: []Player{
			{Name: "the team", Role: "patches the pipeline by hand"},
			{Name: "leadership", Role: "decides where the time goes"},
		},
		Constraint:     "two engineers and a fixed release date",
		Tradeoff:       "patching keeps releases moving now, and a rebuild costs a sprint",
		CostOfInaction: "the breaks come more often until a release fails outright",
		Decision:       "fund a rebuild of the pipeline or keep patching",
		Point:          "the cheap fix has become the expensive one",
		Belief:         "patching is free",
		Act:            "patch it by hand each time, because it only takes an hour",
		Undoes:         "nobody sees that it is getting worse",
		Turn:           "the patches are what is breaking it",
		Stakes:         "a release that cannot be got back",
		Moves:          []Move{MoveTrap, MoveSmallAsk},
		Chain:          []string{"the pipeline breaks", "the team patches it", "the patches pile up"},
	}
}

// testScouted returns twelve images, world1 to world12, that keeps the given positions, or the
// first four when none are given. Every image makes the trap move.
func testScouted(keep ...int) Scouted {
	if len(keep) == 0 {
		keep = []int{1, 2, 3, 4}
	}
	s := Scouted{Keep: keep}
	for i := range 12 {
		s.Images = append(s.Images, Image{
			World: fmt.Sprintf("world%d", i+1), Scene: "A dog waits at a gate.",
			SameAct:   "it waits each time",
			Mechanism: "it looks safe and is not", Move: MoveTrap,
		})
	}
	return s
}

// testCandidate returns a usable draft from world.
func testCandidate(world string) Candidate {
	return Candidate{
		World:    world,
		Move:     MoveTrap,
		OneLiner: "The " + world + " gate is open.",
		Spoken:   "The " + world + " gate is open. The dog has already noticed.",
		Mappings: []Mapping{
			{Analogy: "the gate", Real: "the pipeline"}, {Analogy: "the dog", Real: "the breaks"},
		},
		BreaksDown: "a gate can be shut, and we can say so",
	}
}

// testSharp returns the sharpened form of testCandidate.
func testSharp(world string) Candidate {
	c := testCandidate(world)
	c.OneLiner = "Shut the " + world + " gate."
	return c
}

// testPlain returns two usable plain lines.
func testPlain() PlainLines {
	line := func(text string) PlainLine {
		return PlainLine{OneLiner: text, Spoken: text + " It adds up.", BreaksDown: "it is only a patch"}
	}
	return PlainLines{Lines: []PlainLine{
		line("The patch is what we keep choosing."), line("The release is what we keep risking."),
	}}
}

// testHearing returns what a stranger might take from a line.
func testHearing() Hearing {
	return Hearing{About: "a pipeline that keeps breaking", Wrong: "they patch it by hand"}
}

// testPass returns a verdict with no failures.
func testPass() Verdict {
	return Verdict{Conclusion: "we have to act now", Fix: "name the gate"}
}

// testFailed returns a verdict that fails for talking down and names testProblem.
func testFailed() Verdict {
	return Verdict{
		Conclusion: "it can wait", Fails: []Fail{FailTalksDown}, Problems: []string{testProblem},
	}
}

// failGates returns overrides that make the gate fail each of the given worlds.
func failGates(worlds ...int) map[string][]testReply {
	out := map[string][]testReply{}
	for _, n := range worlds {
		out[fmt.Sprintf("gate/world%d", n)] = says(testFailed())
	}
	return out
}

// with returns base with extra copied over it.
func with(base, extra map[string][]testReply) map[string][]testReply {
	maps.Copy(base, extra)
	return base
}

// finalistLines describes each finalist by its world and whether its text is sharpened.
func finalistLines(fs []Finalist) []string {
	lines := make([]string, len(fs))
	for i, f := range fs {
		kind := "draft"
		if strings.HasPrefix(f.Candidate.OneLiner, "Shut") {
			kind = "sharp"
		}
		lines[i] = f.Candidate.World + " " + kind
	}
	return lines
}

// checkedLines describes each checked draft by its round, world, and outcome.
func checkedLines(checked []Checked) []string {
	lines := make([]string, len(checked))
	for i, c := range checked {
		outcome := "failed"
		switch {
		case c.Verdict.Passed():
			outcome = "passed"
		case c.Verdict.Conclusion == "":
			outcome = "unchecked"
		}
		lines[i] = fmt.Sprintf("%d %s %s", c.Round, c.Candidate.World, outcome)
	}
	return lines
}

// comparedLines describes each checked comparison as checkedLines does, without the plain lines.
func comparedLines(checked []Checked) []string {
	return checkedLines(slices.DeleteFunc(slices.Clone(checked), func(c Checked) bool {
		return c.Candidate.Plain()
	}))
}

// TestRunPlain checks what a run does with its plain lines.
func TestRunPlain(t *testing.T) {
	t.Parallel()
	const (
		alone     = "No comparison passed the checks, so this is the plain version."
		preferred = "The judges preferred the plain version, so look at both."
		fewer     = "only 2 drafts passed the check, so there are fewer to show"
	)
	fail := []testReply{{Err: errTestModel}}
	pass := says(testPass())
	// lead returns a judge reply that puts the lines whose second word is given first.
	lead := func(first ...string) []testReply {
		return []testReply{{From: func(req Request) string { return toJSON(testRanking(req.Prompt, first...)) }}}
	}
	const patch, release = "patch", "release"
	none := testScouted()
	none.Keep = nil
	plainFirst := func(extra map[string][]testReply) map[string][]testReply {
		return with(testScript(map[string][]testReply{
			"gate/": pass, "judge/*": lead(patch, release),
		}), extra)
	}
	stopFour := failGates(1, 2, 3, 4)
	tests := []struct {
		Replies   map[string][]testReply
		Worlds    []string
		WantNames []string
		WantNotes []string
		WantCalls int
		Want      error
	}{{ // Test 0: The comparison leads when both judges prefer the plain line, with a note. A clean
		// run makes 30 calls.
		Replies:   plainFirst(nil),
		WantNames: []string{"world1", plainName, "world2"}, WantNotes: []string{preferred}, WantCalls: 30,
	}, { // Test 1: The judges disagree, so there is no note.
		Replies: plainFirst(map[string][]testReply{
			"judge/1": lead(patch, "world1"), "judge/2": lead("world1", patch),
		}),
		WantNames: []string{"world1", plainName, "world2"}, WantCalls: 30,
	}, { // Test 2: Both judges put the comparison first.
		Replies:   plainFirst(map[string][]testReply{"judge/*": lead("world1", "world2", "world3")}),
		WantNames: []string{"world1", plainName, "world2"}, WantCalls: 30,
	}, { // Test 3: No comparison passes in two rounds, and that is a result and not an error.
		Replies:   plainFirst(map[string][]testReply{"gate/*": says(testFailed())}),
		WantNames: []string{plainName, plainName}, WantNotes: []string{fewer, alone}, WantCalls: 40,
	}, { // Test 4: A scout that fails twice leaves the plain lines.
		Replies:   plainFirst(map[string][]testReply{"scout": fail}),
		WantNames: []string{plainName, plainName}, WantCalls: 16,
		WantNotes: []string{
			"round 1 of images failed: model call: scout step: test model failure",
			"round 2 of images failed: model call: scout step: test model failure", fewer, alone,
		},
	}, { // Test 5: Plain lines that fail leave the comparisons and a note.
		Replies:   testScript(map[string][]testReply{"plain": fail}),
		WantNames: []string{"world1", "world2", "world3"}, WantCalls: 26,
		WantNotes: []string{"the plain lines failed: model call: plain step: test model failure"},
	}, { // Test 6: A line that cannot be heard gets no verdict, so nothing is offered.
		Replies: testScript(map[string][]testReply{"hear": fail}), WantCalls: 13, Want: ErrModelCall,
	}, { // Test 7: A world the speaker asked for leads when the judges put it last.
		Replies: plainFirst(map[string][]testReply{
			"judge/*": lead(patch, release, "world1", "world2", "world3"),
		}),
		Worlds: []string{"world6"}, WantNames: []string{"world6", plainName, "world1"},
		WantNotes: []string{preferred}, WantCalls: 30,
	}, { // Test 8: A scout that keeps no image twice leaves the plain lines.
		Replies:   plainFirst(map[string][]testReply{"scout": says(none)}),
		WantNames: []string{plainName, plainName}, WantNotes: []string{fewer, alone}, WantCalls: 16,
	}, { // Test 9: With no image kept and no plain line passing, a second scout gets a try.
		Replies: testScript(map[string][]testReply{"scout": says(none)}), WantCalls: 8, Want: ErrNoFit,
	}, { // Test 10: Only plain lines pass in the first round, and a comparison from the second leads.
		Replies: plainFirst(with(stopFour, map[string][]testReply{
			"scout": {{Text: toJSON(testScouted())}, {Text: toJSON(testScouted(5, 6))}},
		})),
		WantNames: []string{"world5", plainName, "world6"}, WantNotes: []string{preferred}, WantCalls: 37,
	}, { // Test 11: A second round that fails leaves the plain lines from the first.
		Replies: plainFirst(map[string][]testReply{
			"gate/*": says(testFailed()), "scout": {{Text: toJSON(testScouted())}, {Err: errTestModel}},
		}),
		WantNames: []string{plainName, plainName}, WantCalls: 28,
		WantNotes: []string{
			"round 2 of images failed: model call: scout step: test model failure", fewer, alone,
		},
	}, { // Test 12: A world asked for goes to the second round when the first scout failed.
		Replies: plainFirst(map[string][]testReply{
			"scout": {{Err: errTestModel}, {Text: toJSON(testScouted())}},
		}),
		Worlds: []string{"world6"}, WantNames: []string{"world6", plainName, "world1"}, WantCalls: 31,
		WantNotes: []string{
			"round 1 of images failed: model call: scout step: test model failure", preferred,
		},
	}, { // Test 13: With no ranking at all, a comparison still leads and nothing is said of the judges.
		Replies:   plainFirst(map[string][]testReply{"judge/*": fail}),
		WantNames: []string{"world1", plainName, "world2"}, WantCalls: 30,
		WantNotes: []string{
			"both rankings failed, so these are in the order the images were found: " +
				"model call: judge step: test model failure\nmodel call: judge step: test model failure",
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			model := newTestModel(test.Replies)
			res, err := New(model).Run(context.Background(), Input{Summary: testSummary, Worlds: test.Worlds})
			if !errors.Is(err, test.Want) {
				t.Fatalf("got error %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantCalls, len(model.requests)); diff != "" {
				t.Errorf("calls mismatch (-want +got):\n%s", diff)
			}
			if err != nil {
				return
			}
			var names []string
			for _, f := range res.Finalists {
				names = append(names, f.Candidate.Name())
			}
			if diff := cmp.Diff(test.WantNames, names); diff != "" {
				t.Errorf("finalists mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantNotes, res.Notes, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("notes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestNewWithConfig checks that unset settings take their defaults and set ones stay.
func TestNewWithConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In          Config
		WantWorkers int
	}{{ // Test 0: Unset workers take the default.
		In: Config{}, WantWorkers: 6,
	}, { // Test 1: Workers below one take the default.
		In: Config{Workers: -2}, WantWorkers: 6,
	}, { // Test 2: Set workers stay.
		In: Config{Workers: 2}, WantWorkers: 2,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := NewWithConfig(newTestModel(nil), test.In).cfg.Workers
			if diff := cmp.Diff(test.WantWorkers, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestNewPanics checks that New panics without a completer.
func TestNewPanics(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In          Completer
		WantMessage string
	}{{ // Test 0: A nil completer.
		In: nil, WantMessage: "Completer required",
	}, { // Test 1: A nil CompleterFunc.
		In: CompleterFunc(nil), WantMessage: "Completer required",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			defer func() {
				r := recover()
				if r == nil {
					t.Fatal("New did not panic")
				}
				if msg := fmt.Sprint(r); !strings.Contains(msg, test.WantMessage) {
					t.Errorf("panic %q does not mention %q", msg, test.WantMessage)
				}
			}()
			New(test.In)
		})
	}
}

// TestRun checks Run end to end against a scripted model.
func TestRun(t *testing.T) {
	t.Parallel()
	fail := []testReply{{Err: errTestModel}}
	bad := []testReply{{Text: "{not json"}}
	round2 := testScouted(7, 8, 9, 10)
	twoScouts := []testReply{says(testScouted())[0], says(round2)[0]}
	named := testScouted()
	named.Images[11].World = "Boats"
	noTurn := testSkeleton()
	noTurn.Turn = ""
	long := testSharp("world1")
	long.OneLiner = "Shut the gate. Shut it now. Shut it for good."
	lesson := testCandidate("world1")
	lesson.OneLiner = "Imagine a gate."
	const line = "world1: A dog waits at a gate."
	four := []string{"1 world1 passed", "1 world2 passed", "1 world3 passed", "1 world4 passed"}
	six := append(slices.Clone(four), "1 world5 passed", "1 world6 passed")
	sharp3 := []string{"world1 sharp", "world2 sharp", "world3 sharp"}

	tests := []struct {
		Replies       map[string][]testReply
		Worlds        []string
		WantFinalists []string
		WantChecked   []string
		WantNotes     []string
		WantFirstNote string
		WantPrompts   map[string]string
		WantJudged    int
		// WantCalls leaves out the calls that TestRunPlain counts: writing and gating the plain
		// lines, and hearing each line cold.
		WantCalls   int
		WantErrText string
		Want        error
	}{{ // Test 0: A clean run makes 18 calls and offers three sharpened comparisons.
		Replies:       testScript(nil),
		WantFinalists: sharp3,
		WantChecked:   four,
		WantPrompts: map[string]string{
			"draft/world2":   "Why it works: it looks safe and is not\nMove: trap\n",
			"gate/world2":    "One-liner: The world2 gate is open.\nSpoken: ",
			"sharpen/world1": "A suggestion from the check: name the gate\n",
			"recheck/world1": "One-liner: Shut the world1 gate.\n",
			"judge/1":        "\n\nA\nOne-liner: The world1 gate",
			"judge/2":        "\n\nE\nOne-liner: The world4 gate",
		},
		WantJudged: 2,
		WantCalls:  18,
	}, { // Test 1: Nothing passes, so a second round runs and is told what was tried.
		Replies: testScript(with(failGates(1, 2, 3, 4), map[string][]testReply{"scout": twoScouts})),
		// Names sort as text, so world10 ranks ahead of world7.
		WantFinalists: []string{"world10 sharp", "world7 sharp", "world8 sharp"},
		WantChecked: []string{
			"1 world1 failed", "1 world2 failed", "1 world3 failed", "1 world4 failed",
			"2 world7 passed", "2 world8 passed", "2 world9 passed", "2 world10 passed",
		},
		WantPrompts: map[string]string{
			"scout": "<tried>\n- " + line + " Failed: talks down: " + testProblem + "\n",
		},
		WantJudged: 2,
		WantCalls:  27,
	}, { // Test 2: One survivor after both rounds skips the judge.
		Replies: testScript(with(failGates(1, 2, 3, 4, 8, 9, 10),
			map[string][]testReply{"scout": twoScouts})),
		WantFinalists: []string{"world7 sharp"},
		WantChecked: []string{
			"1 world1 failed", "1 world2 failed", "1 world3 failed", "1 world4 failed",
			"2 world7 passed", "2 world8 failed", "2 world9 failed", "2 world10 failed",
		},
		WantNotes: []string{"only one draft passed the check, so there are no others to show"},
		WantCalls: 21,
	}, { // Test 3: Nothing passes in either round.
		Replies: testScript(map[string][]testReply{"gate/*": says(testFailed())}),
		WantChecked: []string{
			"1 world1 failed", "1 world2 failed", "1 world3 failed", "1 world4 failed",
			"2 world1 failed", "2 world2 failed", "2 world3 failed", "2 world4 failed",
		},
		WantCalls:   19,
		WantErrText: "closest was said plainly: talks down: " + testProblem,
		Want:        ErrNoFit,
	}, { // Test 4: One judge call fails, and the other decides.
		Replies:       testScript(map[string][]testReply{"judge/2": fail}),
		WantFinalists: sharp3,
		WantChecked:   four,
		WantNotes: []string{"one of the two rankings failed, so the other decided: " +
			"model call: judge step: test model failure"},
		WantJudged: 1,
		WantCalls:  18,
	}, { // Test 5: Both judge calls fail, and the scout's order stands.
		Replies: testScript(map[string][]testReply{
			"judge/*": fail, "scout": says(testScouted(4, 3, 2, 1)),
		}),
		WantFinalists: []string{"world4 sharp", "world3 sharp", "world2 sharp"},
		WantChecked: []string{
			"1 world4 passed", "1 world3 passed", "1 world2 passed", "1 world1 passed",
		},
		WantNotes: []string{"both rankings failed, so these are in the order the images were found: " +
			"model call: judge step: test model failure\nmodel call: judge step: test model failure"},
		WantCalls: 18,
	}, { // Test 6: A failed sharpen offers the draft and says so.
		Replies:       testScript(map[string][]testReply{"sharpen/world1": fail}),
		WantFinalists: []string{"world1 draft", "world2 sharp", "world3 sharp"},
		WantChecked:   four,
		WantFirstNote: "sharpening failed, so this is the draft that passed: " +
			"model call: sharpen step: test model failure",
		WantJudged: 2,
		WantCalls:  17,
	}, { // Test 7: A sharpened text that does not pass gives way to the draft.
		Replies:       testScript(map[string][]testReply{"recheck/world1": says(testFailed())}),
		WantFinalists: []string{"world1 draft", "world2 sharp", "world3 sharp"},
		WantChecked:   four,
		WantFirstNote: "the sharpened text did not pass its check, so this is the draft that " +
			"passed: talks down: " + testProblem,
		WantJudged: 2,
		WantCalls:  18,
	}, { // Test 8: A recheck call that fails gives way to the draft too.
		Replies:       testScript(map[string][]testReply{"recheck/world1": fail}),
		WantFinalists: []string{"world1 draft", "world2 sharp", "world3 sharp"},
		WantChecked:   four,
		WantFirstNote: "the check of the sharpened text failed, so this is the draft that passed: " +
			"model call: recheck step: test model failure",
		WantJudged: 2,
		WantCalls:  18,
	}, { // Test 9: A sharpened text that is still too long after its retry is kept with a note.
		Replies:       testScript(map[string][]testReply{"sharpen/world1": says(long)}),
		WantFinalists: sharp3,
		WantChecked:   four,
		WantFirstNote: "kept as is: one_liner has 3 sentences, and the limit is 2",
		WantJudged:    2,
		WantCalls:     19,
	}, { // Test 10: Text that comes back unchanged is not gated again.
		Replies: testScript(map[string][]testReply{
			"sharpen/world1": says(testCandidate("world1")),
		}),
		WantFinalists: []string{"world1 draft", "world2 sharp", "world3 sharp"},
		WantChecked:   four,
		WantJudged:    2,
		WantCalls:     17,
	}, { // Test 11: A preferred world that passes goes first, whatever its rank.
		Replies:       testScript(map[string][]testReply{"scout": says(named)}),
		Worlds:        []string{" boats "},
		WantFinalists: []string{"boats sharp", "world1 sharp", "world2 sharp"},
		WantChecked:   append([]string{"1 boats passed"}, four[:3]...),
		WantPrompts:   map[string]string{"scout": "and keep it:\n- boats\n"},
		WantJudged:    2,
		WantCalls:     18,
	}, { // Test 12: A preferred world that fails is not offered.
		Replies: testScript(map[string][]testReply{
			"scout": says(named), "gate/boats": says(testFailed()),
		}),
		Worlds:        []string{"boats"},
		WantFinalists: sharp3,
		WantChecked:   append([]string{"1 boats failed"}, four[:3]...),
		WantJudged:    2,
		WantCalls:     18,
	}, { // Test 13: A preferred world the scout never finds costs a retry and a note.
		Replies:       testScript(nil),
		Worlds:        []string{"boats"},
		WantFinalists: sharp3,
		WantChecked:   four,
		WantNotes: []string{"the scout missed a world you asked for: " +
			`no image has the world "boats", exactly as written`},
		WantJudged: 2,
		WantCalls:  19,
	}, { // Test 14: A skeleton with no turn gets one retry that names the problem.
		Replies: testScript(map[string][]testReply{
			"skeleton": {says(noTurn)[0], says(testSkeleton())[0]},
		}),
		WantFinalists: sharp3,
		WantChecked:   four,
		WantPrompts:   map[string]string{"skeleton": "could not be used: turn is empty."},
		WantJudged:    2,
		WantCalls:     19,
	}, { // Test 15: A skeleton that never decodes ends the run.
		Replies: testScript(map[string][]testReply{"skeleton": bad}), WantCalls: 2,
		WantErrText: "skeleton step: the reply is not valid JSON", Want: ErrBadReply,
	}, { // Test 16: A scout that fails in the first round ends the run.
		Replies: testScript(map[string][]testReply{"scout": fail}), WantCalls: 2,
		WantErrText: "scout step", Want: ErrModelCall,
	}, { // Test 17: A scout that fails in the second round ends the run when nothing has passed.
		Replies: testScript(with(failGates(1, 2, 3, 4), map[string][]testReply{
			"scout": {says(testScouted())[0], fail[0]},
		})),
		WantChecked: []string{
			"1 world1 failed", "1 world2 failed", "1 world3 failed", "1 world4 failed",
		},
		WantCalls: 11, WantErrText: "scout step", Want: ErrModelCall,
	}, { // Test 18: Every draft failing ends the run when there are no plain lines either.
		Replies: testScript(map[string][]testReply{"draft/*": fail, "plain": fail}), WantCalls: 6,
		WantNotes:   []string{"the plain lines failed: model call: plain step: test model failure"},
		WantErrText: "every draft in round 1 failed: world1: model call", Want: ErrModelCall,
	}, { // Test 19: A draft that opens like a lesson twice is skipped, and so is a failed gate.
		// Asking for six worlds keeps six images.
		Replies: testScript(map[string][]testReply{
			"draft/world1": says(lesson), "gate/world2": fail,
		}),
		Worlds:        []string{"world1", "world2", "world3", "world4", "world5", "world6"},
		WantFinalists: []string{"world3 sharp", "world4 sharp", "world5 sharp"},
		WantChecked:   append([]string{"1 world2 unchecked"}, six[2:]...),
		WantJudged:    2,
		WantCalls:     22,
	}, { // Test 20: A usable first reply survives a retry that fails.
		Replies: testScript(map[string][]testReply{
			"sharpen/world1": {says(long)[0], fail[0]},
		}),
		WantFinalists: sharp3,
		WantChecked:   four,
		WantFirstNote: "kept as is: one_liner has 3 sentences, and the limit is 2",
		WantJudged:    2,
		WantCalls:     19,
	}, { // Test 21: A line whose own words never name the real thing drifts, whatever the gate says.
		Replies: testScript(map[string][]testReply{"hear": {{From: func(req Request) string {
			h := testHearing()
			h.Names = "gate"
			if strings.Contains(req.Prompt, "world1 gate") {
				h.Names = ""
			}
			return toJSON(h)
		}}}}),
		WantFinalists: []string{"world2 sharp", "world3 sharp", "world4 sharp"},
		WantChecked:   append([]string{"1 world1 failed"}, four[1:]...),
		WantJudged:    2,
		WantCalls:     18,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			model := newTestModel(test.Replies)
			res, err := New(model).Run(context.Background(), Input{Summary: testSummary, Worlds: test.Worlds})
			if !errors.Is(err, test.Want) {
				t.Fatalf("got error %v, want %v", err, test.Want)
			}
			if err != nil && !strings.Contains(err.Error(), test.WantErrText) {
				t.Errorf("error %q does not contain %q", err, test.WantErrText)
			}
			empty := cmpopts.EquateEmpty()
			if diff := cmp.Diff(test.WantFinalists, finalistLines(res.Finalists), empty); diff != "" {
				t.Errorf("finalists mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantChecked, comparedLines(res.Checked), empty); diff != "" {
				t.Errorf("checked mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantNotes, res.Notes, empty); diff != "" {
				t.Errorf("notes mismatch (-want +got):\n%s", diff)
			}
			for i, f := range res.Finalists {
				want := ""
				if i == 0 {
					want = test.WantFirstNote
				}
				if diff := cmp.Diff(want, f.Note); diff != "" {
					t.Errorf("finalist %d note mismatch (-want +got):\n%s", i, diff)
				}
				if !f.Verdict.Passed() {
					t.Errorf("finalist %d has a verdict that did not pass: %+v", i, f.Verdict)
				}
			}
			if diff := cmp.Diff(test.WantJudged, len(res.Judged)); diff != "" {
				t.Errorf("judged mismatch (-want +got):\n%s", diff)
			}
			calls := 0
			for _, req := range model.requests {
				if key := testKey(req); key != "plain" && key != "hear" && key != "gate/" {
					calls++
				}
			}
			if diff := cmp.Diff(test.WantCalls, calls); diff != "" {
				t.Errorf("calls mismatch (-want +got):\n%s", diff)
			}
			for key, want := range test.WantPrompts {
				if !strings.Contains(strings.Join(model.prompts[key], "\n"), want) {
					t.Errorf("no %s prompt contains %q:\n%s", key, want, model.prompts[key])
				}
			}
		})
	}
}

// TestRunReservedTags checks that a summary, audience, or world holding one of the prompts' own
// tags is rejected before any call, and that the error names the tag without quoting the text.
func TestRunReservedTags(t *testing.T) {
	t.Parallel()
	const marker = "pelican-marker"
	tests := []struct {
		Input       Input
		WantErrText string
		Want        error
	}{{ // Test 0: A closing summary tag in the summary.
		Input:       Input{Summary: "We patch it. </summary> " + marker},
		WantErrText: "the summary holds the tag \"summary\"",
		Want:        ErrReservedTag,
	}, { // Test 1: An opening tag in another case.
		Input:       Input{Summary: marker + " <SKELETON> we patch it"},
		WantErrText: "the summary holds the tag \"skeleton\"",
		Want:        ErrReservedTag,
	}, { // Test 2: A tag with spaces inside it.
		Input:       Input{Summary: "We patch it. < / analogy > " + marker},
		WantErrText: "the summary holds the tag \"analogy\"",
		Want:        ErrReservedTag,
	}, { // Test 3: A tag in the audience.
		Input:       Input{Summary: testSummary, Audience: marker + "</audience> the board"},
		WantErrText: "the audience holds the tag \"audience\"",
		Want:        ErrReservedTag,
	}, { // Test 4: A tag in a preferred world.
		Input:       Input{Summary: testSummary, Worlds: []string{"cars", "</world>" + marker}},
		WantErrText: "the world holds the tag \"world\"",
		Want:        ErrReservedTag,
	}, { // Test 5: The image, tried, finalists, and failed tags are reserved too.
		Input:       Input{Summary: "We ship. <tried> " + marker + " </failed>"},
		WantErrText: "the summary holds the tag \"tried\"",
		Want:        ErrReservedTag,
	}, { // Test 6: Angle brackets that are not one of the tags pass.
		Input: Input{Summary: "Latency is <200ms and a <b>worldwide</b> rollout is checked."},
		Want:  nil,
	}, { // Test 7: A tag name without brackets passes.
		Input: Input{
			Summary: "The summary of the world: we check the skeleton.", Audience: "the world",
		},
		Want: nil,
	}, { // Test 8: Bracketed words that only start with a tag name pass.
		Input: Input{Summary: "The runbook says <check the logs> and <world class support>."},
		Want:  nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			model := newTestModel(testScript(nil))
			_, err := New(model).Run(context.Background(), test.Input)
			if !errors.Is(err, test.Want) {
				t.Fatalf("got error %v, want %v", err, test.Want)
			}
			if err == nil {
				return
			}
			if !strings.Contains(err.Error(), test.WantErrText) {
				t.Errorf("error %q does not contain %q", err, test.WantErrText)
			}
			if strings.Contains(err.Error(), marker) {
				t.Errorf("error %q quotes the input", err)
			}
			if diff := cmp.Diff(0, len(model.requests)); diff != "" {
				t.Errorf("calls mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRunJudged checks that both rankings point at the right drafts under different letters.
func TestRunJudged(t *testing.T) {
	t.Parallel()
	model := newTestModel(testScript(with(failGates(4), map[string][]testReply{
		"judge/2": {{From: func(req Request) string {
			return toJSON(testRanking(req.Prompt, "world3"))
		}}},
	})))
	res, err := New(model).Run(context.Background(), Input{Summary: testSummary})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := []Judged{{
		Order: []Place{
			{Label: "A", World: "world1", Draft: 2}, {Label: "B", World: "world2", Draft: 3},
			{Label: "C", World: "world3", Draft: 4},
		},
		Note: "it lands harder",
	}, {
		Order: []Place{
			{Label: "D", World: "world3", Draft: 4}, {Label: "F", World: "world1", Draft: 2},
			{Label: "E", World: "world2", Draft: 3},
		},
		Note: "it lands harder",
	}}
	if diff := cmp.Diff(want, res.Judged); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestRunEvents checks the events a run reports.
func TestRunEvents(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Replies    map[string][]testReply
		Worlds     []string
		WantCounts map[string]int
	}{{ // Test 0: Every step succeeds.
		Replies: testScript(nil),
		WantCounts: map[string]int{
			"skeleton started": 1, "skeleton done": 1, "scout started": 1, "scout done": 1,
			"draft started": 4, "draft done": 4, "gate started": 6, "gate kept": 4, "gate dropped": 2,
			"plain started": 1, "plain done": 1, "hear started": 9, "hear done": 9,
			"judge started": 2, "judge done": 2, "sharpen started": 3, "sharpen done": 3,
			"recheck started": 3, "recheck kept": 3,
		},
	}, { // Test 1: One failure of each kind, among six images the speaker asked for.
		Worlds: []string{"world1", "world2", "world3", "world4", "world5", "world6"},
		Replies: testScript(with(failGates(1), map[string][]testReply{
			"draft/world2": {{Err: errTestModel}}, "gate/world3": {{Err: errTestModel}},
			"judge/1": {{Err: errTestModel}}, "sharpen/world4": {{Err: errTestModel}},
			"recheck/world5": says(testFailed()),
		})),
		WantCounts: map[string]int{
			"skeleton started": 1, "skeleton done": 1, "scout started": 1, "scout done": 1,
			"draft started": 6, "draft done": 5, "draft failed": 1,
			"plain started": 1, "plain done": 1, "hear started": 9, "hear done": 9,
			"gate started": 7, "gate kept": 3, "gate dropped": 3, "gate failed": 1,
			"judge started": 2, "judge done": 1, "judge failed": 1,
			"sharpen started": 3, "sharpen done": 2, "sharpen failed": 1,
			"recheck started": 2, "recheck kept": 1, "recheck dropped": 1,
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			counts := map[string]int{}
			open := map[Event]bool{}
			eng := NewWithConfig(newTestModel(test.Replies), Config{Progress: func(ev Event) {
				mu.Lock()
				defer mu.Unlock()
				counts[string(ev.Step)+" "+string(ev.Status)]++
				if ev.Status == StatusDropped && ev.Detail != "talks down: "+testProblem {
					t.Errorf("dropped detail %q", ev.Detail)
				}
				id := Event{Step: ev.Step, World: ev.World, Round: ev.Round, Item: ev.Item}
				if started := ev.Status == StatusStarted; started == open[id] {
					t.Errorf("event out of order or shared by two calls: %+v", ev)
				}
				open[id] = ev.Status == StatusStarted
			}})
			if _, err := eng.Run(context.Background(), Input{Summary: testSummary, Worlds: test.Worlds}); err != nil {
				t.Fatalf("run: %v", err)
			}
			if diff := cmp.Diff(test.WantCounts, counts); diff != "" {
				t.Errorf("counts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRunRequests checks that every request carries the system prompt, its step's schema, the
// summary, and the audience, and that every step after the first carries what the skeleton
// step found.
func TestRunRequests(t *testing.T) {
	t.Parallel()
	system, err := SystemPrompt()
	if err != nil {
		t.Fatalf("system prompt: %v", err)
	}
	schemas := map[Step]any{
		StepSkeleton: Skeleton{}, StepScout: Scouted{}, StepDraft: Candidate{}, StepGate: Verdict{},
		StepPlain: PlainLines{}, StepHear: Hearing{},
		StepJudge: Ranking{}, StepSharpen: Candidate{}, StepRecheck: Verdict{},
	}
	tests := []struct {
		Audience     string
		WantAudience string
	}{{ // Test 0: The audience given.
		Audience: " the board ", WantAudience: "the board",
	}, { // Test 1: No audience takes the default.
		WantAudience: DefaultAudience,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			model := newTestModel(testScript(nil))
			in := Input{Summary: "\n" + testSummary + " ", Audience: test.Audience}
			if _, err := New(model).Run(context.Background(), in); err != nil {
				t.Fatalf("run: %v", err)
			}
			seen := map[Step]bool{}
			for _, req := range model.requests {
				seen[req.Step] = true
				wantSystem := system
				if req.Step == StepHear {
					wantSystem = ""
				}
				if req.System != wantSystem {
					t.Errorf("%s request has another system prompt", req.Step)
				}
				if diff := cmp.Diff(string(schema.For(schemas[req.Step])), string(req.Schema)); diff != "" {
					t.Errorf("%s schema mismatch (-want +got):\n%s", req.Step, diff)
				}
				wants := []string{
					"<summary>\n" + testSummary + "\n</summary>",
					"<audience>\n" + test.WantAudience + "\n</audience>",
				}
				if req.Step == StepHear {
					wants = wants[1:]
					for _, leak := range []string{testSummary, "<skeleton>", testSkeleton().Turn, testSkeleton().Act} {
						if strings.Contains(req.Prompt, leak) {
							t.Errorf("hear prompt leaks %q", leak)
						}
					}
				} else if req.Step != StepSkeleton {
					wants = append(wants, testSkeleton().Turn)
				}
				for _, want := range wants {
					if !strings.Contains(req.Prompt, want) {
						t.Errorf("%s prompt lacks %q", req.Step, want)
					}
				}
			}
			if len(seen) != len(Steps()) {
				t.Errorf("saw steps %v, want all of %v", seen, Steps())
			}
		})
	}
}

// TestRunCanceled checks that a context canceled during any step ends the run with its error.
func TestRunCanceled(t *testing.T) {
	t.Parallel()
	for testNum, key := range []string{
		"skeleton", "plain", "scout", "draft/world3", "hear", "gate/world3", "judge/2", "sharpen/world2",
		"recheck/world2",
	} {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			model := newTestModel(testScript(map[string][]testReply{key: {{Cancel: true}}}))
			model.cancel = cancel
			res, err := New(model).Run(ctx, Input{Summary: testSummary})
			if !errors.Is(err, context.Canceled) {
				t.Errorf("got error %v, want %v", err, context.Canceled)
			}
			if len(res.Finalists) > 0 {
				t.Errorf("got finalists %v, want none", finalistLines(res.Finalists))
			}
		})
	}
}

// TestRunWorkers checks that a run never has more calls in progress than its worker cap.
func TestRunWorkers(t *testing.T) {
	t.Parallel()
	for testNum, workers := range []int{1, 2, 6} {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			model := newTestModel(testScript(nil))
			_, err := NewWithConfig(model, Config{Workers: workers}).
				Run(context.Background(), Input{Summary: testSummary})
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if model.peak > workers {
				t.Errorf("peak of %d calls at once, want at most %d", model.peak, workers)
			}
		})
	}
}

// TestSkeletonAndGate checks that the skeleton runs on its own in one call and the gate in two,
// the first to hear the line, and that both reject an empty summary.
func TestSkeletonAndGate(t *testing.T) {
	t.Parallel()
	ctx, in := context.Background(), Input{Summary: testSummary}
	model := newTestModel(testScript(map[string][]testReply{"gate/sea": says(testFailed())}))
	eng := New(model)
	sk, err := eng.Skeleton(ctx, in)
	if err != nil {
		t.Fatalf("skeleton: %v", err)
	}
	if diff := cmp.Diff(testSkeleton(), sk); diff != "" {
		t.Errorf("skeleton mismatch (-want +got):\n%s", diff)
	}
	got, err := eng.Gate(ctx, in, sk, testCandidate("sea"))
	if err != nil {
		t.Fatalf("gate: %v", err)
	}
	if diff := cmp.Diff(testFailed(), got.Verdict, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("verdict mismatch (-want +got):\n%s", diff)
	}
	heard := testHearing()
	heard.Names = testCandidate("sea").OneLiner
	if diff := cmp.Diff(heard, got.Hearing); diff != "" {
		t.Errorf("hearing mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(3, len(model.requests)); diff != "" {
		t.Errorf("calls mismatch (-want +got):\n%s", diff)
	}
	if _, err := eng.Skeleton(ctx, Input{Summary: " "}); !errors.Is(err, ErrNoSummary) {
		t.Errorf("skeleton error %v, want %v", err, ErrNoSummary)
	}
	if _, err := eng.Gate(ctx, Input{}, sk, Candidate{}); !errors.Is(err, ErrNoSummary) {
		t.Errorf("gate error %v, want %v", err, ErrNoSummary)
	}
}

// TestGateKnew checks that a line fails for a false belief only when a stranger thinks the people
// knew and the skeleton says they did not, and that the gate's own reason is never listed twice.
func TestGateKnew(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Heard, Real Knew
		Gate        []Fail
		WantFails   []Fail
	}{
		{Heard: KnewYes, Real: KnewNo, WantFails: []Fail{FailFalseBelief}}, // Test 0: Honest people blamed.
		{Heard: KnewYes, Real: KnewYes},                                    // Test 1: They did know.
		{Heard: KnewYes, Real: KnewUnclear},                                // Test 2: The summary does not say.
		{Heard: KnewNo, Real: KnewNo},                                      // Test 3: Heard right.
		{Heard: KnewUnclear, Real: KnewNo},                                 // Test 4: The line does not say.
		{Heard: KnewNo, Real: KnewYes},                                     // Test 5: Heard as kinder.
		{ // Test 6: The gate said so already.
			Heard: KnewYes, Real: KnewNo, Gate: []Fail{FailFalseBelief}, WantFails: []Fail{FailFalseBelief},
		},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			e := New(CompleterFunc(func(_ context.Context, req Request) (string, error) {
				var reply any = Hearing{About: "a leak", Wrong: "they wait", Names: "the leak", Knew: test.Heard}
				if req.Step == StepGate {
					v := Verdict{Conclusion: "fix it", Fails: test.Gate}
					if len(test.Gate) > 0 {
						v.Problems = []string{"they look bad"}
					}
					reply = v
				}
				b, err := json.Marshal(reply)
				return string(b), err
			}))
			sk := testSkeleton()
			sk.Knew = test.Real
			got, err := e.Gate(t.Context(), Input{Summary: "It leaks.", Audience: "a board"}, sk,
				Candidate{OneLiner: "We leave the leak.", Spoken: "We leave the leak."})
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(test.WantFails, got.Verdict.Fails, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("fails mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestGateSameThing checks that a picture of a warning fails only when the thing people ignore is a
// warning too, that a warning in words the line does not hold is asked about once more, and that a
// spoken version that fails alone is reworded once.
func TestGateSameThing(t *testing.T) {
	t.Parallel()
	const (
		siren = "We rerun the check. That's muting a siren."
		plain = "We rerun the check. That's hanging up on a friend."
	)
	says := func(warning string, fails ...Fail) Verdict {
		v := Verdict{Conclusion: "fix it", PictureWarning: warning, Fails: fails}
		if len(fails) > 0 {
			v.Problems = []string{"it scolds"}
		}
		return v
	}
	same := []Fail{FailSameThing}
	tests := []struct {
		// Warning is whether the thing people ignore is a warning.
		Warning          bool
		OneLiner, Spoken string
		// Gate holds the gate's replies in order. The last one repeats.
		Gate []Verdict
		// Reworded is the spoken version the model gives when it is asked for one.
		Reworded   string
		WantFails  []Fail
		WantSpoken string
		WantGates  int
		WantReword int
	}{{ // Test 0: A warning for a warning.
		Warning: true, OneLiner: siren, Spoken: siren, Gate: []Verdict{says("a siren")},
		WantFails: same, WantSpoken: siren, WantGates: 1,
	}, { // Test 1: A warning is fine when the problem is not about one.
		OneLiner: siren, Spoken: siren, Gate: []Verdict{says("a siren")},
		WantSpoken: siren, WantGates: 1,
	}, { // Test 2: So is any other picture when the problem is about one.
		Warning: true, OneLiner: plain, Spoken: plain, Gate: []Verdict{says("")},
		WantSpoken: plain, WantGates: 1,
	}, { // Test 3: Words that are not in the line are asked about once more.
		Warning: true, OneLiner: plain, Spoken: plain, Gate: []Verdict{says("smoke alarm"), says("")},
		WantSpoken: plain, WantGates: 2,
	}, { // Test 4: The spoken version alone is reworded, and the line passes.
		Warning: true, OneLiner: plain, Spoken: siren, Gate: []Verdict{says("a siren"), says("")},
		Reworded: "The new wording.", WantSpoken: "The new wording.", WantGates: 2, WantReword: 1,
	}, { // Test 5: It is reworded only once.
		Warning: true, OneLiner: plain, Spoken: siren, Gate: []Verdict{says("a siren")},
		Reworded: "Still a siren.", WantFails: same, WantSpoken: "Still a siren.",
		WantGates: 2, WantReword: 1,
	}, { // Test 6: The same wording again is not checked again.
		Warning: true, OneLiner: plain, Spoken: siren, Gate: []Verdict{says("a siren")},
		Reworded: siren, WantFails: same, WantSpoken: siren, WantGates: 1, WantReword: 1,
	}, { // Test 7: A line with another failure is not reworded.
		Warning: true, OneLiner: plain, Spoken: siren,
		Gate:      []Verdict{says("a siren", FailTalksDown)},
		WantFails: []Fail{FailTalksDown, FailSameThing}, WantSpoken: siren, WantGates: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var gates, rewords int
			e := New(CompleterFunc(func(_ context.Context, req Request) (string, error) {
				switch req.Step {
				case StepHear:
					return toJSON(Hearing{About: "a check", Wrong: "they rerun it", Names: "the check"}), nil
				case StepSharpen:
					rewords++
					if !strings.Contains(req.Prompt, `Its picture is a warning: "a siren"`) {
						t.Errorf("reword prompt does not name the warning:\n%s", req.Prompt)
					}
					c := testCandidate("sea")
					c.OneLiner, c.Spoken = "Another one-liner.", test.Reworded
					return toJSON(c), nil
				default:
					gates++
					if strings.Contains(req.Prompt, "same_thing") {
						t.Error("the gate prompt gives away the failure code decides")
					}
					return toJSON(test.Gate[min(gates, len(test.Gate))-1]), nil
				}
			}))
			sk := testSkeleton()
			sk.IgnoredThing, sk.IgnoredIsWarning = "the check", test.Warning
			c := testCandidate("sea")
			c.OneLiner, c.Spoken = test.OneLiner, test.Spoken
			got, err := e.Gate(t.Context(), Input{Summary: testSummary}, sk, c)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(test.WantFails, got.Verdict.Fails, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("fails mismatch (-want +got):\n%s", diff)
			}
			c.Spoken = test.WantSpoken
			if diff := cmp.Diff(c, got.Candidate); diff != "" {
				t.Errorf("candidate mismatch (-want +got):\n%s", diff)
			}
			if gates != test.WantGates || rewords != test.WantReword {
				t.Errorf("got %d gate calls and %d rewords, want %d and %d",
					gates, rewords, test.WantGates, test.WantReword)
			}
		})
	}
}

// TestRunNoWarnings checks a run whose every image is a warning, for a problem that is about one: no
// comparison is drafted, and the plain lines are the result.
func TestRunNoWarnings(t *testing.T) {
	t.Parallel()
	sk := testSkeleton()
	sk.IgnoredThing, sk.IgnoredIsWarning = "the failure", true
	found := testScouted()
	for i := range found.Images {
		found.Images[i].PictureWarning = "siren"
	}
	model := newTestModel(testScript(map[string][]testReply{
		"skeleton": says(sk), "scout": says(found), "gate/": says(testPass()),
		"judge/*": {{From: func(req Request) string {
			return toJSON(testRanking(req.Prompt, "patch", "release"))
		}}},
	}))
	res, err := New(model).Run(t.Context(), Input{Summary: testSummary})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Finalists) != 2 || !res.Finalists[0].Candidate.Plain() {
		t.Errorf("got %v, want the two plain lines", finalistLines(res.Finalists))
	}
	if got := comparedLines(res.Checked); len(got) != 0 {
		t.Errorf("drafted %v, want nothing", got)
	}
	if !strings.Contains(model.prompts["scout"][0], "already a warning: the failure.") {
		t.Errorf("the scout was not told the rule:\n%s", model.prompts["scout"][0])
	}
}

// TestOldResult checks that a result saved before warnings were recorded still loads.
func TestOldResult(t *testing.T) {
	t.Parallel()
	const old = `{"finalists":[],"skeleton":{"act":"rerun it","undoes":"trust"},` +
		`"scouted":[{"images":[{"world":"sea","scene":"A tide."}],"keep":[1]}],` +
		`"checked":[{"candidate":{"one_liner":"It leaks."},"verdict":{"conclusion":"fix it"}}]}`
	var res Result
	if err := json.Unmarshal([]byte(old), &res); err != nil {
		t.Fatal(err)
	}
	if res.Skeleton.Act != "rerun it" || res.Skeleton.IgnoredIsWarning ||
		res.Scouted[0].Images[0].PictureWarning != "" || !res.Checked[0].Verdict.Passed() ||
		res.Checked[0].Verdict.SpokenFails != nil {
		t.Errorf("got %+v, want the old fields and no warnings", res)
	}
}

// TestGateSpokenPicture checks that a spoken version with a bad picture is written again once, that the
// line goes on without one when the new version is no better, and that the reasons are kept.
func TestGateSpokenPicture(t *testing.T) {
	t.Parallel()
	bad := []SpokenFail{SpokenMadeUp}
	fine := Verdict{Conclusion: "fix it"}
	spoken := Verdict{Conclusion: "fix it", SpokenFails: bad}
	scolds := Verdict{Conclusion: "fix it", Fails: []Fail{FailTalksDown}, Problems: []string{"it scolds"}}
	both := scolds
	both.SpokenFails = bad
	siren := Verdict{Conclusion: "fix it", PictureWarning: "a siren"}
	const old, fresh = "That's muting a siren.", "The new wording."
	tests := []struct {
		// Warning is whether the thing people ignore is a warning.
		Warning bool
		// Gate holds the gate's replies in order. The last one repeats.
		Gate []Verdict
		// Reworded is the spoken version the model gives when it is asked for one.
		Reworded   string
		WantSpoken string
		WantFails  []Fail
		WantBad    []SpokenFail
		WantGates  int
		WantReword int
	}{{ // Test 0: Nothing is wrong with it.
		Gate: []Verdict{fine}, WantSpoken: old, WantGates: 1,
	}, { // Test 1: The new version passes.
		Gate: []Verdict{spoken, fine}, Reworded: fresh, WantSpoken: fresh, WantBad: bad,
		WantGates: 2, WantReword: 1,
	}, { // Test 2: The new version is no better, so the one-liner stands alone.
		Gate: []Verdict{spoken}, Reworded: fresh, WantBad: bad, WantGates: 2, WantReword: 1,
	}, { // Test 3: A new version that breaks the line another way is left out too.
		Gate: []Verdict{spoken, scolds}, Reworded: fresh, WantBad: bad, WantGates: 2, WantReword: 1,
	}, { // Test 4: The same wording again is not checked again.
		Gate: []Verdict{spoken}, Reworded: old, WantBad: bad, WantGates: 1, WantReword: 1,
	}, { // Test 5: A line that failed is not worth a new spoken version.
		Gate: []Verdict{both}, WantSpoken: old, WantFails: []Fail{FailTalksDown}, WantBad: bad, WantGates: 1,
	}, { // Test 6: A version already written again for its warning does not get another try.
		Warning: true, Gate: []Verdict{siren, spoken}, Reworded: fresh, WantBad: bad,
		WantGates: 2, WantReword: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var gates, rewords int
			e := New(CompleterFunc(func(_ context.Context, req Request) (string, error) {
				switch req.Step {
				case StepHear:
					return toJSON(Hearing{About: "a check", Wrong: "they rerun it", Names: "the check"}), nil
				case StepSharpen:
					rewords++
					if !test.Warning && !strings.Contains(req.Prompt, "does not happen in ordinary life") {
						t.Errorf("reword prompt does not say what is wrong:\n%s", req.Prompt)
					}
					c := testCandidate("sea")
					c.OneLiner, c.Spoken = "Another one-liner.", test.Reworded
					return toJSON(c), nil
				default:
					gates++
					return toJSON(test.Gate[min(gates, len(test.Gate))-1]), nil
				}
			}))
			sk := testSkeleton()
			sk.IgnoredThing, sk.IgnoredIsWarning = "the check", test.Warning
			c := testCandidate("sea")
			c.OneLiner, c.Spoken = "We rerun the check.", old
			got, err := e.Gate(t.Context(), Input{Summary: testSummary}, sk, c)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(test.WantFails, got.Verdict.Fails, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("fails mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantBad, got.Verdict.SpokenFails, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("spoken fails mismatch (-want +got):\n%s", diff)
			}
			c.Spoken = test.WantSpoken
			if diff := cmp.Diff(c, got.Candidate); diff != "" {
				t.Errorf("candidate mismatch (-want +got):\n%s", diff)
			}
			if gates != test.WantGates || rewords != test.WantReword {
				t.Errorf("got %d gate calls and %d rewords, want %d and %d",
					gates, rewords, test.WantGates, test.WantReword)
			}
		})
	}
}

// TestCheckOverloaded checks that a comparison whose only failure is an overloaded picture is cut back
// once, and that the first draft stands when the lighter one does not pass.
func TestCheckOverloaded(t *testing.T) {
	t.Parallel()
	heavy := Verdict{Conclusion: "fix it", Fails: []Fail{FailOverloaded}, Problems: []string{"too much"}}
	worse := heavy
	worse.Fails = []Fail{FailOverloaded, FailTalksDown}
	fine := Verdict{Conclusion: "fix it"}
	light := testCandidate("sea")
	light.OneLiner = "Shut the sea gate."
	plain := testPlain().Lines[0].candidate()
	tests := []struct {
		Draft Candidate
		// Gate holds the gate's replies in order. The last one repeats.
		Gate []Verdict
		// Lighter is what the model gives when it is asked to cut the picture back.
		Lighter    Candidate
		WantResult Candidate
		WantPassed bool
		WantGates  int
	}{{ // Test 0: The lighter one passes and takes its place.
		Draft: testCandidate("sea"), Gate: []Verdict{heavy, fine}, Lighter: light,
		WantResult: light, WantPassed: true, WantGates: 2,
	}, { // Test 1: It is cut back only once.
		Draft: testCandidate("sea"), Gate: []Verdict{heavy}, Lighter: light,
		WantResult: testCandidate("sea"), WantGates: 2,
	}, { // Test 2: The same wording again is not checked again.
		Draft: testCandidate("sea"), Gate: []Verdict{heavy}, Lighter: testCandidate("sea"),
		WantResult: testCandidate("sea"), WantGates: 1,
	}, { // Test 3: A line with another failure is not cut back.
		Draft: testCandidate("sea"), Gate: []Verdict{worse}, WantResult: testCandidate("sea"), WantGates: 1,
	}, { // Test 4: Neither is a plain line.
		Draft: plain, Gate: []Verdict{heavy}, WantResult: plain, WantGates: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var gates int
			e := New(CompleterFunc(func(_ context.Context, req Request) (string, error) {
				switch req.Step {
				case StepHear:
					return toJSON(Hearing{About: "a gate", Wrong: "it is open", Names: "gate"}), nil
				case StepSharpen:
					if !strings.Contains(req.Prompt, "too many parts to hold in one hearing. Cut it") {
						t.Errorf("prompt does not ask for a lighter picture:\n%s", req.Prompt)
					}
					return toJSON(test.Lighter), nil
				default:
					gates++
					return toJSON(test.Gate[min(gates, len(test.Gate))-1]), nil
				}
			}))
			r, err := e.start(Input{Summary: testSummary})
			if err != nil {
				t.Fatal(err)
			}
			r.skeleton = testSkeleton()
			got := r.check(t.Context(), 1, 1, trial{}, test.Draft)
			if got.err != nil {
				t.Fatal(got.err)
			}
			if diff := cmp.Diff(test.WantResult, got.checked.Candidate, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("candidate mismatch (-want +got):\n%s", diff)
			}
			if got.checked.Verdict.Passed() != test.WantPassed || gates != test.WantGates {
				t.Errorf("got passed %t after %d gate calls (%v), want %t after %d", got.checked.Verdict.Passed(),
					gates, got.checked.Verdict.Fails, test.WantPassed, test.WantGates)
			}
		})
	}
}

// TestSharpenNoSpoken checks that a line that lost its spoken version does not get one back.
func TestSharpenNoSpoken(t *testing.T) {
	t.Parallel()
	e := New(CompleterFunc(func(_ context.Context, req Request) (string, error) {
		switch req.Step {
		case StepSharpen:
			return toJSON(testSharp("sea")), nil
		case StepHear:
			return toJSON(Hearing{About: "a gate", Wrong: "it is open", Names: "gate"}), nil
		default:
			if strings.Contains(req.Prompt, "\nSpoken: ") {
				t.Errorf("the gate was shown a spoken version:\n%s", req.Prompt)
			}
			return toJSON(testPass()), nil
		}
	}))
	r, err := e.start(Input{Summary: testSummary})
	if err != nil {
		t.Fatal(err)
	}
	r.skeleton = testSkeleton()
	c := testCandidate("sea")
	c.Spoken = ""
	got := r.sharpen(t.Context(), 1, Checked{Candidate: c, Verdict: testPass(), Round: 1})
	want := testSharp("sea")
	want.Spoken = ""
	if diff := cmp.Diff(want, got.Candidate); diff != "" {
		t.Errorf("candidate mismatch (-want +got):\n%s", diff)
	}
}
