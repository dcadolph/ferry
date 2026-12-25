package render

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/ferry/internal/engine"
)

// errTestWrite is returned by testFailWriter.
var errTestWrite = errors.New("disk full")

// testFailWriter is an io.Writer that always fails.
type testFailWriter struct{}

// Write returns errTestWrite.
func (testFailWriter) Write([]byte) (int, error) { return 0, errTestWrite }

// testCandidate returns a comparison from world whose lines name it, so a test can tell them
// apart.
func testCandidate(world string, move engine.Move) engine.Candidate {
	return engine.Candidate{
		World:      world,
		Move:       move,
		OneLiner:   "We keep feeding the " + world + ".",
		Spoken:     "We keep feeding the " + world + ". It is not getting any less hungry.",
		Mappings:   []engine.Mapping{{Analogy: "the feeding", Real: "the morning restart"}},
		BreaksDown: "A sharp listener says the " + world + " can leave.",
	}
}

// testPlain returns a line with no picture.
func testPlain() engine.Candidate {
	return engine.Candidate{
		OneLiner:   "We restart it every morning, so nobody fixes the leak.",
		Spoken:     "We restart it every morning. That is why nobody has fixed the leak.",
		BreaksDown: "They may say the restart works.",
	}
}

// testPass returns the verdict of a comparison that passed.
func testPass() engine.Verdict {
	return engine.Verdict{Conclusion: "The restarts make it worse."}
}

// testDrop returns the verdict of a comparison that was dropped for two reasons.
func testDrop() engine.Verdict {
	return engine.Verdict{
		Conclusion: "Somebody should have known better.",
		Fails:      []engine.Fail{engine.FailTalksDown, engine.FailEasyOut},
		Problems:   []string{"It scolds the listener.", "They would just shut the door."},
	}
}

// testResult returns a filled result with three finalists, one dropped draft, a second round of
// images, two rankings, and one sharpened text that did not pass.
func testResult() engine.Result {
	bear := testCandidate("bear", engine.MoveTrap)
	tide := testCandidate("tide", engine.MoveDanger)
	choir := testCandidate("choir", engine.MoveAbsurdity)
	sharp := bear
	sharp.OneLiner, sharp.Spoken = "We feed the bear.", "We feed the bear. It brought a friend."
	badTide := tide
	badTide.OneLiner, badTide.Spoken = "Silly tide.", "Silly tide. Anyone can see it."
	return engine.Result{
		Finalists: []engine.Finalist{
			{Candidate: sharp, Verdict: testPass(), Sharpened: &engine.Checked{
				Candidate: sharp, Verdict: testPass(), Round: 1,
			}},
			{Candidate: tide, Verdict: testPass(), Sharpened: &engine.Checked{
				Candidate: badTide, Verdict: testDrop(), Round: 1,
			}},
			{Candidate: choir, Verdict: testPass()},
		},
		Skeleton: engine.Skeleton{
			Players: []engine.Player{
				{Name: "the ops team", Role: "restarts the service"},
				{Name: "leadership", Role: "decides what gets fixed"},
			},
			Constraint:     "two engineers this quarter",
			Tradeoff:       "a week on the fix delays the next feature",
			CostOfInaction: "outages grow until a restart no longer helps",
			Decision:       "spend a week on the fix now",
			Point:          "the restarts cost more than the fix",
			Belief:         "the restart is free",
			Act:            "restart it each morning, because it works",
			Undoes:         "nobody has to look for the leak",
			Turn:           "the restart is what lets it grow",
			Stakes:         "a night of orders, gone for good",
			Moves:          []engine.Move{engine.MoveTrap, engine.MoveSmallAsk},
			Chain: []string{
				"A memory bug leaks memory.",
				"The service crashes overnight.",
				"Someone restarts it each morning.",
			},
		},
		Scouted: []engine.Scouted{{
			Images: []engine.Image{
				{World: "bear", Scene: "Campers feed a bear.", Move: engine.MoveTrap},
				{World: "tide", Scene: "The water comes in quietly.", Move: engine.MoveDanger},
				{World: "wasps", Scene: "A nest is painted over.", Move: engine.MoveUnmask},
			},
			Keep: []int{1, 2},
		}, {
			Images: []engine.Image{
				{World: "choir", Scene: "Nobody can sing.", Move: engine.MoveAbsurdity},
				{World: "wolf", Scene: "It waits at the door.", Move: engine.MoveSmallAsk},
			},
			Keep: []int{2, 1},
		}},
		Checked: []engine.Checked{
			{Candidate: bear, Verdict: testPass(), Round: 1, Hearing: engine.Hearing{
				About: "a campsite", Wrong: "they feed a bear", Names: "the bear",
			}},
			{Candidate: testCandidate("wolf", engine.MoveSmallAsk), Verdict: testDrop(), Round: 2},
			{Candidate: tide, Verdict: testPass(), Round: 1},
			{Candidate: choir, Verdict: testPass(), Round: 2},
		},
		Judged: []engine.Judged{{
			Order: []engine.Place{
				{Label: "A", World: "bear"}, {Label: "B", World: "tide", Draft: 2},
				{Label: "C", World: "choir", Draft: 3},
			},
			Note: "The bear bites back.",
		}, {
			Order: []engine.Place{
				{Label: "F", World: "bear"}, {Label: "D", World: "choir", Draft: 3},
				{Label: "E", World: "tide", Draft: 2},
			},
		}},
	}
}

// testTextWinner is the text output for the winner's parts of testResult.
const testTextWinner = `What stands for what:
- the feeding -> the morning restart

Where it breaks:
A sharp listener says the bear can leave.

World: bear

`

// testTextSay is the end of the text output for testResult.
const testTextSay = `Say it like this:
We feed the bear.

or, with a moment longer:
We feed the bear. It brought a friend.
`

// testTextOther returns the text output for a finalist from world that is not the winner.
func testTextOther(world string) string {
	return "  " + world + "\n    We keep feeding the " + world + ".\n\n" +
		"    We keep feeding the " + world + ". It is not getting any less hungry.\n\n" +
		"    Breaks: A sharp listener says the " + world + " can leave.\n\n"
}

// testTextPlain returns the text output for testResult without the work.
func testTextPlain() string {
	return testTextWinner + "Two more:\n\n" + testTextOther("choir") + testTextOther("tide") +
		testTextSay
}

// testTextSkeleton is the work output for testResult through the drafts heading.
const testTextSkeleton = `Skeleton:

  Players
    the ops team  restarts the service
    leadership    decides what gets fixed

  Constraint        two engineers this quarter
  Tradeoff          a week on the fix delays the next feature
  Cost of inaction  outages grow until a restart no longer helps
  Decision          spend a week on the fix now
  Point             the restarts cost more than the fix
  Belief            the restart is free
  Act               restart it each morning, because it works
  Undoes            nobody has to look for the leak
  Turn              the restart is what lets it grow
  Stakes            a night of orders, gone for good
  Moves             trap, small ask

  Cause and effect
    1. A memory bug leaks memory.
    2. The service crashes overnight.
    3. Someone restarts it each morning.

Images, with * on the ones kept:

  Round 1
  * 1. bear (trap): Campers feed a bear.
  * 2. tide (danger): The water comes in quietly.
    3. wasps (unmask): A nest is painted over.

  Round 2
  * 1. choir (absurdity): Nobody can sing.
  * 2. wolf (small ask): It waits at the door.

Drafts:

`

// testRule returns the divider line for a comparison titled title, at a width of 80.
func testRule(title string) string {
	return "  ── " + title + " " + strings.Repeat("─", 80-6-utf8.RuneCountInString(title)) + "\n"
}

// Verdicts of testPass and testDrop as text.
const (
	testTextPass = "    Listener concludes: The restarts make it worse.\n    Problems: none\n"
	testTextDrop = `    Listener concludes: Somebody should have known better.
    Problems: talks down, easy out
    - It scolds the listener.
    - They would just shut the door.
`
)

// testTextHeard is what a stranger heard in the first draft of testResult, as text.
const testTextHeard = `    Stranger hears: a campsite
    Doing wrong: they feed a bear
    Named by: the bear
`

// testTextDraft returns the text output for one draft from world.
func testTextDraft(world, title, verdict string) string {
	return "\n" + testRule(world+" · "+title) + "    We keep feeding the " + world + ".\n\n" +
		"    We keep feeding the " + world + ". It is not getting any less hungry.\n\n" + verdict
}

// testTextDrafts returns the text output for the drafts of testResult.
func testTextDrafts() string {
	return `  Line   Round  Verdict
  bear   1      passed
  wolf   2      dropped
  tide   1      passed
  choir  2      passed
` + testTextDraft("bear", "trap · round 1 · passed", testTextHeard+testTextPass) +
		testTextDraft("wolf", "small ask · round 2 · dropped", testTextDrop) +
		testTextDraft("tide", "danger · round 1 · passed", testTextPass) +
		testTextDraft("choir", "absurdity · round 2 · passed", testTextPass)
}

// testTextRankings is the text output for the rankings of testResult.
const testTextRankings = `
Rankings:

  Ranking 1
    1. bear (A)
    2. tide (B)
    3. choir (C)
    The bear bites back.

  Ranking 2
    1. bear (F)
    2. choir (D)
    3. tide (E)
`

// testTextSharpened returns the text output for the sharpened texts of testResult. The one that
// did not pass is printed in full, since its finalist is the draft.
func testTextSharpened() string {
	return "\nSharpened:\n\n" + testRule("bear · trap · round 1 · passed") + testTextPass +
		"\n" + testRule("tide · danger · round 1 · dropped") +
		"    Silly tide.\n\n    Silly tide. Anyone can see it.\n\n" + testTextDrop
}

// testTextWork returns the work output for testResult.
func testTextWork() string {
	return testTextSkeleton + testTextDrafts() + testTextRankings + testTextSharpened()
}

// testTextEmptyWork is the work output for a zero result.
const testTextEmptyWork = `Skeleton:

  Players
    (none)

  Constraint
  Tradeoff
  Cost of inaction
  Decision
  Point
  Belief
  Act
  Undoes
  Turn
  Stakes
  Moves

  Cause and effect
    (none)

Images, with * on the ones kept:

  (none)

Drafts:

  (none)
`

// TestText checks the full text output with and without the work section. The other finalists
// print worst first, and the winner's lines are always last.
func TestText(t *testing.T) {
	t.Parallel()
	two, one, noted := testResult(), testResult(), testResult()
	two.Finalists = two.Finalists[:2]
	one.Finalists = one.Finalists[:1]
	noted.Notes = []string{"only 2 drafts passed the check"}
	noted.Finalists[0].Note = "kept as is"
	plain, second := testResult(), testResult()
	plain.Finalists[0] = engine.Finalist{Candidate: testPlain(), Verdict: testPass()}
	plain.Finalists = plain.Finalists[:2]
	second.Finalists[1] = engine.Finalist{Candidate: testPlain(), Verdict: testPass()}
	second.Finalists = second.Finalists[:2]
	short := testResult()
	short.Finalists = short.Finalists[:1]
	short.Finalists[0].Candidate.Spoken = ""
	saysMore := strings.Index(testTextSay, "\nor, with a moment longer")
	tests := []struct {
		In         engine.Result
		WantResult string
		ShowWork   bool
	}{{ // Test 0: The default output.
		In: testResult(), WantResult: testTextPlain(),
	}, { // Test 1: Show work puts the work first.
		In: testResult(), ShowWork: true, WantResult: testTextWork() + "\n" + testTextPlain(),
	}, { // Test 2: Two finalists.
		In: two, WantResult: testTextWinner + "One more:\n\n" + testTextOther("tide") + testTextSay,
	}, { // Test 3: One finalist has no section for others.
		In: one, WantResult: testTextWinner + testTextSay,
	}, { // Test 4: Notes are not part of the text, since the command prints them on stderr.
		In: noted, WantResult: testTextPlain(),
	}, { // Test 5: A plain winner has no world and nothing that stands for anything.
		In: plain, WantResult: `Where a sharp listener would push:
They may say the restart works.

One more:

` + testTextOther("tide") + `Say it like this:
We restart it every morning, so nobody fixes the leak.

or, with a moment longer:
We restart it every morning. That is why nobody has fixed the leak.
`,
	}, { // Test 6: A plain line that did not win says so where a world would be.
		In: second, WantResult: testTextWinner + `One more:

  The plain version
    We restart it every morning, so nobody fixes the leak.

    We restart it every morning. That is why nobody has fixed the leak.

    Pushback: They may say the restart works.

` + testTextSay,
	}, { // Test 7: A line without a spoken version ends at the one-liner.
		In: short, WantResult: testTextWinner + testTextSay[:saysMore],
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := Text(&buf, test.In, test.ShowWork, NewStyle(false), 80); err != nil {
				t.Fatalf("Text: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, buf.String()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestWork checks the work section on its own, as printed when nothing passed.
func TestWork(t *testing.T) {
	t.Parallel()
	plain := engine.Result{Checked: []engine.Checked{{
		Candidate: testPlain(), Verdict: testDrop(), Round: 1,
		Hearing: engine.Hearing{About: "can't tell", Wrong: "can't tell"},
	}}}
	noWinner := testResult()
	noWinner.Finalists, noWinner.Judged = nil, nil
	tests := []struct {
		In         engine.Result
		WantResult string
	}{{ // Test 0: With no finalists the work ends after the drafts.
		In: noWinner, WantResult: testTextSkeleton + testTextDrafts(),
	}, { // Test 1: An empty result prints placeholders.
		In: engine.Result{}, WantResult: testTextEmptyWork,
	}, { // Test 2: A full run adds the rankings and the sharpened texts.
		In: testResult(), WantResult: testTextWork(),
	}, { // Test 3: A plain draft has no move, and a stranger found nothing real in it.
		In: plain, WantResult: strings.TrimSuffix(testTextEmptyWork, "  (none)\n") + `  Line          Round  Verdict
  said plainly  1      dropped

` + testRule("said plainly · round 1 · dropped") + `    We restart it every morning, so nobody fixes the leak.

    We restart it every morning. That is why nobody has fixed the leak.

    Stranger hears: can't tell
    Doing wrong: can't tell
    Named by: (none)
` + testTextDrop,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := Work(&buf, test.In, NewStyle(false), 80); err != nil {
				t.Fatalf("Work: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, buf.String()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestWriteError checks that a failing writer surfaces ErrWrite from Text and Work.
func TestWriteError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Write func() error
		Want  error
	}{{ // Test 0: Text.
		Write: func() error { return Text(testFailWriter{}, testResult(), true, NewStyle(false), 80) }, Want: ErrWrite,
	}, { // Test 1: Work.
		Write: func() error { return Work(testFailWriter{}, testResult(), NewStyle(false), 80) }, Want: ErrWrite,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			err := test.Write()
			if !errors.Is(err, test.Want) {
				t.Errorf("error = %v, want %v", err, test.Want)
			}
			if !errors.Is(err, errTestWrite) {
				t.Errorf("error = %v, want it to wrap %v", err, errTestWrite)
			}
		})
	}
}

// TestWrap checks line filling, long words, kept line breaks, and rune counting.
func TestWrap(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
		Cols       int
	}{{ // Test 0: Empty input stays empty.
		In: "", Cols: 80, WantResult: "",
	}, { // Test 1: Short text is unchanged.
		In: "short line", Cols: 80, WantResult: "short line",
	}, { // Test 2: Text that exactly fills the width stays on one line.
		In: "aaaa bbbb", Cols: 9, WantResult: "aaaa bbbb",
	}, { // Test 3: One rune over the width moves the last word down.
		In: "aaaa bbbbb", Cols: 9, WantResult: "aaaa\nbbbbb",
	}, { // Test 4: A word longer than the width gets its own line.
		In: "a verylongword b", Cols: 5, WantResult: "a\nverylongword\nb",
	}, { // Test 5: Runs of spaces collapse to one.
		In: "a    b", Cols: 80, WantResult: "a b",
	}, { // Test 6: Existing line breaks are kept.
		In: "a b\nc d", Cols: 80, WantResult: "a b\nc d",
	}, { // Test 7: Width counts runes, not bytes.
		In: "ééé ééé", Cols: 7, WantResult: "ééé ééé",
	}, { // Test 8: Blank lines between paragraphs survive.
		In: "one\n\ntwo", Cols: 80, WantResult: "one\n\ntwo",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, Wrap(test.In, test.Cols)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
