package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/ferry/internal/engine"
	"github.com/dcadolph/ferry/internal/logutil"
	"github.com/dcadolph/ferry/internal/render"
)

// testClock is a clock tests move by hand.
type testClock struct {
	// mu guards now.
	mu sync.Mutex
	// now is the current time.
	now time.Time
}

// newTestClock returns a testClock set to a fixed time.
func newTestClock() *testClock {
	return &testClock{now: time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)}
}

// Now returns the clock's time.
func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Add moves the clock forward by d.
func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// testDisplay returns a terminal display with no color and no live line, so output is exact.
func testDisplay(width int) display {
	return display{terminal: true, style: render.NewStyle(false), width: width}
}

// testEvent is one event fed to a printer, after the clock moves by Wait.
type testEvent struct {
	// Ev is the event.
	Ev engine.Event
	// Wait is how far the clock moves before the event.
	Wait time.Duration
}

// testStarted returns the event for a call of step that started.
func testStarted(step engine.Step, world string, round, item int) testEvent {
	return testEvent{Ev: engine.Event{
		Step: step, Status: engine.StatusStarted, World: world, Round: round, Item: item,
	}}
}

// testEnded returns the event for a call of step that ended with status after wait.
func testEnded(wait time.Duration, step engine.Step, status engine.Status, world string, round, item int,
	detail string) testEvent {
	return testEvent{Wait: wait, Ev: engine.Event{
		Step: step, Status: status, World: world, Round: round, Item: item, Detail: detail,
	}}
}

// testFullRun returns the events of a run whose first round has one draft fail and one dropped.
// The second round passes two, and one of the two judge calls, one sharpen call, and one recheck
// do not work out.
func testFullRun() []testEvent {
	const sea, bees = "the sea", "keeping bees behind a small country church"
	return []testEvent{
		testStarted(engine.StepSkeleton, "", 0, 0),
		testEnded(9*time.Second, engine.StepSkeleton, engine.StatusDone, "", 0, 0, ""),
		testStarted(engine.StepScout, "", 1, 0),
		testEnded(time.Second, engine.StepScout, engine.StatusDone, "", 1, 0, ""),
		testStarted(engine.StepDraft, "theater", 1, 1),
		testStarted(engine.StepDraft, "farming", 1, 2),
		testEnded(0, engine.StepDraft, engine.StatusDone, "theater", 1, 1, ""),
		testStarted(engine.StepGate, "theater", 1, 1),
		testEnded(0, engine.StepDraft, engine.StatusFailed, "farming", 1, 2, "claude rate limited"),
		testEnded(0, engine.StepGate, engine.StatusDropped, "theater", 1, 1,
			"talks down: It scolds the committee. They would stop listening."),
		testStarted(engine.StepScout, "", 2, 0),
		testEnded(0, engine.StepScout, engine.StatusDone, "", 2, 0, ""),
		testStarted(engine.StepDraft, sea, 2, 1),
		testStarted(engine.StepDraft, bees, 2, 2),
		testEnded(0, engine.StepDraft, engine.StatusDone, sea, 2, 1, ""),
		testStarted(engine.StepGate, sea, 2, 1),
		testEnded(0, engine.StepGate, engine.StatusKept, sea, 2, 1, ""),
		testEnded(0, engine.StepDraft, engine.StatusDone, bees, 2, 2, ""),
		testStarted(engine.StepGate, bees, 2, 2),
		testEnded(0, engine.StepGate, engine.StatusKept, bees, 2, 2, ""),
		testStarted(engine.StepJudge, "", 0, 1),
		testStarted(engine.StepJudge, "", 0, 2),
		testEnded(0, engine.StepJudge, engine.StatusDone, "", 0, 1, ""),
		testEnded(0, engine.StepJudge, engine.StatusFailed, "", 0, 2, "bad reply"),
		testStarted(engine.StepSharpen, sea, 0, 1),
		testStarted(engine.StepSharpen, bees, 0, 2),
		testEnded(0, engine.StepSharpen, engine.StatusFailed, bees, 0, 2, "bad reply"),
		testEnded(0, engine.StepSharpen, engine.StatusDone, sea, 0, 1, ""),
		testStarted(engine.StepRecheck, sea, 2, 1),
		testEnded(82*time.Second, engine.StepRecheck, engine.StatusKept, sea, 2, 1, ""),
	}
}

// testFullRunText is what a full run prints at 80 columns with no color, before the closing line.
const testFullRunText = `
Read the situation  9s

Round 1  finding images, then drafting from the best
  ✗ farming                 draft failed  claude rate limited
  ✗ theater                 dropped  talks down: It scolds the committee.

Round 2  too few held up, so looking somewhere else
  ✓ the sea                 passed
  ✓ keeping bees behind a…  passed

Ranking what held up
  ! ranking failed  bad reply

Sharpening the best
  ! keeping bees behind a…  sharpening failed  bad reply
  ✓ the sea                 passed
`

// TestProgressPrinter checks the lines a run prints, and the closing line for each way a run
// can end.
func TestProgressPrinter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Err        error
		WantResult string
		Width      int
	}{{ // Test 0: A clean run.
		Width: 80, WantResult: testFullRunText + "\nDone in 1m 32s · 15 calls\n\n",
	}, { // Test 1: Nothing held up.
		Width: 80, Err: fmt.Errorf("x: %w", engine.ErrNoFit),
		WantResult: testFullRunText + "\nNothing held up in 1m 32s · 15 calls\n\n",
	}, { // Test 2: Ctrl-C gets no closing line.
		Width: 80, Err: &QuietExitError{Code: codeInterrupted}, WantResult: testFullRunText,
	}, { // Test 3: Any other failure says it stopped.
		Width: 80, Err: errors.New("network down"),
		WantResult: testFullRunText + "\nStopped in 1m 32s · 15 calls\n",
	}, { // Test 4: A narrow terminal cuts the reasons with an ellipsis, or leaves one off.
		Width: 60, WantResult: strings.NewReplacer(
			"It scolds the committee.", "It scolds…",
			"claude rate limited", "claude rate limi…",
			"sharpening failed  bad reply", "sharpening failed",
		).Replace(testFullRunText) + "\nDone in 1m 32s · 15 calls\n\n",
	}, { // Test 5: A very narrow terminal leaves every long line's reason off.
		Width: 40, WantResult: strings.NewReplacer(
			"  talks down: It scolds the committee.", "",
			"  claude rate limited", "",
			"sharpening failed  bad reply", "sharpening failed",
		).Replace(testFullRunText) + "\nDone in 1m 32s · 15 calls\n\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			clock := newTestClock()
			p := newProgressPrinter(&buf, testDisplay(test.Width), clock.Now)
			for _, e := range testFullRun() {
				clock.Add(e.Wait)
				p.print(e.Ev)
			}
			p.finish(test.Err)
			p.finish(test.Err)
			p.print(engine.Event{Step: engine.StepSkeleton, Status: engine.StatusDone})
			if diff := cmp.Diff(test.WantResult, buf.String()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestProgressPrinterLines checks the line for each kind of finished event on its own.
func TestProgressPrinterLines(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult string
		In         engine.Event
	}{{ // Test 0: A failed skeleton gets its heading and the reason.
		In:         engine.Event{Step: engine.StepSkeleton, Status: engine.StatusFailed, Detail: "bad reply"},
		WantResult: "\nReading the situation\n  ✗ failed  bad reply\n",
	}, { // Test 1: A failed gate call.
		In: engine.Event{
			Step: engine.StepGate, Status: engine.StatusFailed, World: "sports", Detail: "bad reply",
		},
		WantResult: "  ! sports                  check failed  bad reply\n",
	}, { // Test 2: A failed scout.
		In: engine.Event{
			Step: engine.StepScout, Status: engine.StatusFailed, Round: 1, Detail: "incomplete",
		},
		WantResult: "  ✗ image search failed  incomplete\n",
	}, { // Test 3: A dropped recheck shows its reason.
		In: engine.Event{
			Step: engine.StepRecheck, Status: engine.StatusDropped, World: "the sea",
			Detail: "shrinks stakes: a wet shoe is nothing",
		},
		WantResult: "  ✗ the sea                 dropped  shrinks stakes: a wet shoe is nothing\n",
	}, { // Test 4: A failed recheck.
		In: engine.Event{
			Step: engine.StepRecheck, Status: engine.StatusFailed, World: "the sea",
			Detail: "rate limited",
		},
		WantResult: "  ! the sea                 recheck failed  rate limited\n",
	}, { // Test 5: A world name that just fits its column is whole, with a space after it.
		In: engine.Event{
			Step: engine.StepGate, Status: engine.StatusKept, World: "twenty three characters",
		},
		WantResult: "  ✓ twenty three characters passed\n",
	}, { // Test 6: One character more is cut to fit.
		In: engine.Event{
			Step: engine.StepGate, Status: engine.StatusKept, World: "twenty-four characters..",
		},
		WantResult: "  ✓ twenty-four characters… passed\n",
	}, { // Test 7: A world name with a line break stays on its line.
		In:         engine.Event{Step: engine.StepGate, Status: engine.StatusKept, World: "the\nsea"},
		WantResult: "  ✓ the sea                 passed\n",
	}, { // Test 8: A finished draft needs no line.
		In:         engine.Event{Step: engine.StepDraft, Status: engine.StatusDone, World: "farming"},
		WantResult: "",
	}, { // Test 9: An unknown step needs no line.
		In:         engine.Event{Step: engine.Step("other"), Status: engine.StatusFailed},
		WantResult: "",
	}, { // Test 10: A started gate call needs no line, since the live line covers it.
		In:         engine.Event{Step: engine.StepGate, Status: engine.StatusStarted, World: "farming"},
		WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			p := newProgressPrinter(&buf, testDisplay(80), newTestClock().Now)
			p.print(test.In)
			if diff := cmp.Diff(test.WantResult, buf.String()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestProgressPrinterColor checks that palette colors, pills, and emoji appear when the
// style is on.
func TestProgressPrinterColor(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	d := testDisplay(80)
	d.style = render.NewStyle(true)
	clock := newTestClock()
	p := newProgressPrinter(&buf, d, clock.Now)
	for _, e := range testFullRun() {
		clock.Add(e.Wait)
		p.print(e.Ev)
	}
	p.finish(nil)
	got := buf.String()
	for _, want := range []string{
		"🔍 ", "\x1b[38;2;34;197;94m✓\x1b[m", "\x1b[38;2;248;113;113m✗\x1b[m", "PASSED", "DROPPED",
		"\x1b[1;38;2;34;211;238mRound 1\x1b[m",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}

// TestProgressPrinterLive checks the live line: it names the calls in flight with their
// elapsed time, redraws in place, and is erased before fixed lines and at the end.
func TestProgressPrinterLive(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	d := testDisplay(80)
	d.live = true
	clock := newTestClock()
	p := newProgressPrinter(&buf, d, clock.Now)
	p.print(engine.Event{Step: engine.StepDraft, Status: engine.StatusStarted, World: "sports", Round: 1})
	p.print(engine.Event{Step: engine.StepDraft, Status: engine.StatusStarted, World: "cars", Round: 1})
	clock.Add(12 * time.Second)
	p.mu.Lock()
	p.redraw()
	p.mu.Unlock()
	p.finish(nil)
	got := buf.String()
	for _, want := range []string{
		clearLine + "  ⠋ drafting cars, sports 0s",
		clearLine + "  ⠋ drafting cars, sports 12s",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%q", want, got)
		}
	}
	if !strings.HasSuffix(got, clearLine+"\nDone in 12s · 2 calls\n\n") {
		t.Errorf("live line not erased before the closing line:\n%q", got)
	}
}

// TestProgressPrinterSameWorld checks that two calls on one world are told apart, so the live
// line keeps the one still running when the other ends.
func TestProgressPrinterSameWorld(t *testing.T) {
	t.Parallel()
	p := newProgressPrinter(&bytes.Buffer{}, testDisplay(80), newTestClock().Now)
	p.print(testStarted(engine.StepDraft, "farming", 1, 1).Ev)
	p.print(testStarted(engine.StepDraft, "farming", 1, 2).Ev)
	p.print(testEnded(0, engine.StepDraft, engine.StatusDone, "farming", 1, 1, "").Ev)
	got, _ := p.liveLabel()
	if diff := cmp.Diff("drafting farming", got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestLiveLabel checks the words for the calls in flight.
func TestLiveLabel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult string
		In         []task
	}{{ // Test 0: Nothing in flight.
		WantResult: "",
	}, { // Test 1: Reading.
		In: []task{{step: engine.StepSkeleton}}, WantResult: "reading the situation",
	}, { // Test 2: Looking for images.
		In: []task{{step: engine.StepScout, round: 1}}, WantResult: "looking for images",
	}, { // Test 3: Drafts and checks at once, in step order with worlds sorted.
		In: []task{
			{step: engine.StepGate, world: "sports"}, {step: engine.StepDraft, world: "theater"},
			{step: engine.StepDraft, world: "farming"},
		},
		WantResult: "drafting farming, theater · checking sports",
	}, { // Test 4: Two judge calls read as one.
		In:         []task{{step: engine.StepJudge, item: 1}, {step: engine.StepJudge, item: 2}},
		WantResult: "ranking",
	}, { // Test 5: Sharpening one while another is checked again.
		In: []task{
			{step: engine.StepRecheck, world: "sports"}, {step: engine.StepSharpen, world: "farming"},
		},
		WantResult: "sharpening farming · rechecking sports",
	}, { // Test 6: Two images from the same world are two calls.
		In: []task{
			{step: engine.StepDraft, world: "farming", item: 1},
			{step: engine.StepDraft, world: "farming", item: 2},
		},
		WantResult: "drafting farming, farming",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			clock := newTestClock()
			p := newProgressPrinter(&bytes.Buffer{}, testDisplay(80), clock.Now)
			for _, k := range test.In {
				p.active[k] = clock.Now()
			}
			got, _ := p.liveLabel()
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestProgressPrinterConcurrent checks that events printed from many goroutines at once each
// land as one whole line.
func TestProgressPrinterConcurrent(t *testing.T) {
	t.Parallel()
	const goroutines = 64
	var buf bytes.Buffer
	p := newProgressPrinter(&buf, testDisplay(80), newTestClock().Now)
	kept := engine.Event{Step: engine.StepGate, Status: engine.StatusKept, World: "cars"}
	quiet := engine.Event{Step: engine.StepDraft, Status: engine.StatusDone, World: "cars"}
	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.print(kept)
			p.print(quiet)
		}()
	}
	wg.Wait()
	want := strings.Repeat("  ✓ cars                    passed\n", goroutines)
	if diff := cmp.Diff(want, buf.String()); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestProgressHelpers checks the small formatting helpers.
func TestProgressHelpers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Got  string
		Want string
	}{
		{Got: firstSentence("One. Two."), Want: "One."},              // Test 0: First of two.
		{Got: firstSentence("one\n  line"), Want: "one line"},        // Test 1: One sentence.
		{Got: truncate("abcdef", 4), Want: "abc…"},                   // Test 2: Cut.
		{Got: truncate("abc", 4), Want: "abc"},                       // Test 3: Fits.
		{Got: truncate("ab, cd", 4), Want: "ab…"},                    // Test 4: Trailing comma.
		{Got: truncate("abc", 0), Want: ""},                          // Test 5: No room.
		{Got: duration(9400 * time.Millisecond), Want: "9s"},         // Test 6: Seconds.
		{Got: duration(92 * time.Second), Want: "1m 32s"},            // Test 7: Minutes.
		{Got: duration(61 * time.Second), Want: "1m 01s"},            // Test 8: Padding.
		{Got: plural(1, "call"), Want: "1 call"},                     // Test 9: One.
		{Got: plural(2, "call"), Want: "2 calls"},                    // Test 10: Many.
		{Got: fmt.Sprint(streamWidth(&bytes.Buffer{})), Want: "80"},  // Test 11: Not a file.
		{Got: fmt.Sprint(canRedraw(&bytes.Buffer{})), Want: "false"}, // Test 12: Not a file.
		{Got: fmt.Sprint(isQuiet(&QuietExitError{})), Want: "true"},  // Test 13: Quiet.
		{Got: fmt.Sprint(isQuiet(errors.New("x"))), Want: "false"},   // Test 14: Not quiet.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.Want, test.Got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestProgressFunc checks where each event goes. At a terminal every event that has a line is
// printed and nothing is logged. Anywhere else nothing is printed, and only a failed draft or
// a failed gate call is logged, at warn level, with its step, world, round, and detail on one line.
func TestProgressFunc(t *testing.T) {
	t.Parallel()
	failedDraft := engine.Event{
		Step: engine.StepDraft, Status: engine.StatusFailed, World: "cars", Round: 2,
		Detail: "claude rate\nlimited",
	}
	tests := []struct {
		In        engine.Event
		WantPrint string
		WantLog   []string
		Terminal  bool
	}{{ // Test 0: A failed draft at a terminal is printed, not logged.
		In: failedDraft, Terminal: true,
		WantPrint: "  ✗ cars                    draft failed  claude rate limited\n",
	}, { // Test 1: A failed draft off the terminal is logged.
		In: failedDraft,
		WantLog: []string{
			"warn\tstep failed\t", `"step": "draft"`, `"world": "cars"`, `"round": 2`,
			`"detail": "claude rate limited"`,
		},
	}, { // Test 2: A failed gate call off the terminal is logged.
		In: engine.Event{
			Step: engine.StepGate, Status: engine.StatusFailed, World: "sports", Round: 1,
			Detail: "bad model reply",
		},
		WantLog: []string{"warn\tstep failed\t", `"step": "gate"`, `"world": "sports"`},
	}, { // Test 3: A draft that passed off the terminal is silent.
		In: engine.Event{
			Step: engine.StepGate, Status: engine.StatusKept, World: "cars", Round: 1,
		},
	}, { // Test 4: A failed skeleton off the terminal is silent, since its error is printed.
		In: engine.Event{Step: engine.StepSkeleton, Status: engine.StatusFailed, Detail: "x"},
	}, { // Test 5: A failed sharpen call off the terminal is silent, since a note is printed.
		In: engine.Event{Step: engine.StepSharpen, Status: engine.StatusFailed, Detail: "x"},
	}, { // Test 6: A failed recheck off the terminal is silent, since a note is printed.
		In: engine.Event{Step: engine.StepRecheck, Status: engine.StatusFailed, Detail: "x"},
	}, { // Test 7: A scout at a terminal prints the round heading.
		In:       engine.Event{Step: engine.StepScout, Status: engine.StatusStarted, Round: 1},
		Terminal: true, WantPrint: "\nRound 1  finding images, then drafting from the best\n",
	}, { // Test 8: A failed judge call off the terminal is silent, since a note is printed.
		In: engine.Event{Step: engine.StepJudge, Status: engine.StatusFailed, Detail: "x"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var printed, logged bytes.Buffer
			logger, err := logutil.New(&logged, "debug")
			if err != nil {
				t.Fatalf("logutil.New: %v", err)
			}
			d := testDisplay(80)
			d.terminal = test.Terminal
			prog := progressFunc(&printed, d, logger)
			prog.report(test.In)
			if diff := cmp.Diff(test.WantPrint, printed.String()); diff != "" {
				t.Errorf("printed mismatch (-want +got):\n%s", diff)
			}
			got := logged.String()
			wantLines := 0
			if len(test.WantLog) > 0 {
				wantLines = 1
			}
			if diff := cmp.Diff(wantLines, strings.Count(got, "\n")); diff != "" {
				t.Errorf("log line count mismatch (-want +got):\n%s\n%s", diff, got)
			}
			for _, want := range test.WantLog {
				if !strings.Contains(got, want) {
					t.Errorf("log lacks %q:\n%s", want, got)
				}
			}
			if !test.Terminal {
				prog.finish(nil)
				if printed.Len() != 0 {
					t.Errorf("finish off the terminal printed %q", printed.String())
				}
			}
		})
	}
}

// TestProgressFuncPanics checks that a missing logger is a developer error.
func TestProgressFuncPanics(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Terminal bool
	}{{ // Test 0: Off the terminal.
		Terminal: false,
	}, { // Test 1: At a terminal.
		Terminal: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			defer func() {
				if recover() == nil {
					t.Error("progressFunc with no logger did not panic")
				}
			}()
			d := testDisplay(80)
			d.terminal = test.Terminal
			progressFunc(&bytes.Buffer{}, d, nil)
		})
	}
}

// TestNewProgressPrinterPanics checks that a nil writer or a nil clock is a developer error, and
// that a width below one falls back to 80 columns.
func TestNewProgressPrinterPanics(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Now  func() time.Time
		Name string
	}{{ // Test 0: No writer.
		Name: "writer", Now: time.Now,
	}, { // Test 1: No clock.
		Name: "clock",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			defer func() {
				if recover() == nil {
					t.Errorf("newProgressPrinter with no %s did not panic", test.Name)
				}
			}()
			if test.Name == "writer" {
				newProgressPrinter(nil, testDisplay(80), test.Now)
				return
			}
			newProgressPrinter(&bytes.Buffer{}, testDisplay(80), nil)
		})
	}
	if got := newProgressPrinter(&bytes.Buffer{}, testDisplay(0), time.Now).d.width; got != 80 {
		t.Errorf("width = %d, want 80", got)
	}
}
