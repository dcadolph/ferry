package engine

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// testChecked returns a draft from world that makes move, says line, and passed the gate.
func testChecked(world string, move Move, line string) Checked {
	return Checked{
		Candidate: Candidate{World: world, Move: move, OneLiner: line},
		Verdict:   Verdict{Conclusion: "we have to act"},
	}
}

// testJudged returns a ranking that puts the drafts in order, best first.
func testJudged(order ...int) Judged {
	var j Judged
	for _, draft := range order {
		j.Order = append(j.Order, Place{Draft: draft})
	}
	return j
}

// TestPick checks which drafts are offered and in what order.
func TestPick(t *testing.T) {
	t.Parallel()
	four := []Checked{
		testChecked("sea", MoveTrap, "aaaa"), testChecked("crime", MoveTrap, "aaaa"),
		testChecked("farming", MoveTrap, "aaaa"), testChecked("war", MoveBind, "aaaa"),
	}
	plain := slices.Clip([]Checked{
		testChecked("", "", "aaaa"), testChecked("", "", "aaaa"), testChecked("sea", MoveTrap, "aaaa"),
	})
	failed := testChecked("sleep", MoveBind, "a")
	failed.Verdict.Fails = []Fail{FailBorrowed}
	tests := []struct {
		In         []Checked
		Judged     []Judged
		Preferred  []string
		WantResult []int
	}{{ // Test 0: Nothing checked.
		In: nil, WantResult: nil,
	}, { // Test 1: A draft that failed or got no verdict is never offered.
		In: []Checked{failed, {}, four[0]}, WantResult: []int{2},
	}, { // Test 2: The lowest sum of ranks wins.
		In: four[:3], Judged: []Judged{testJudged(2, 0, 1), testJudged(2, 1, 0)},
		WantResult: []int{2, 0, 1},
	}, { // Test 3: A tie goes to the shorter one-liner.
		In: []Checked{
			testChecked("sea", MoveTrap, "longer"), testChecked("crime", MoveTrap, "short"),
		},
		Judged:     []Judged{testJudged(0, 1), testJudged(1, 0)},
		WantResult: []int{1, 0},
	}, { // Test 4: The third place goes to a move not shown yet, past a better rank.
		In: four, Judged: []Judged{testJudged(0, 1, 2, 3), testJudged(0, 1, 2, 3)},
		WantResult: []int{0, 1, 3},
	}, { // Test 5: With no new move left, the third place goes to the next best.
		In:     append([]Checked{testChecked("sleep", MoveTrap, "aaaa")}, four[:3]...),
		Judged: []Judged{testJudged(3, 2, 1, 0)}, WantResult: []int{3, 2, 1},
	}, { // Test 6: Preferred worlds go first in the order asked, without regard to case.
		In: four, Judged: []Judged{testJudged(0, 1, 2, 3)}, Preferred: []string{"Farming", "crime"},
		WantResult: []int{2, 1, 3},
	}, { // Test 7: A preferred world keeps the third place from a new move.
		In: four, Judged: []Judged{testJudged(3, 2, 1, 0)},
		Preferred: []string{"sea", "crime", "farming"}, WantResult: []int{0, 1, 2},
	}, { // Test 8: With no ranking the scout's order stands, whatever the length.
		In: []Checked{
			testChecked("sea", MoveTrap, "longer"), testChecked("crime", MoveTrap, "short"),
		},
		WantResult: []int{0, 1},
	}, { // Test 9: The only comparison leads and the plain lines follow, even when they rank higher.
		In: plain, Judged: []Judged{testJudged(1, 0, 2), testJudged(1, 0, 2)},
		WantResult: []int{2, 1, 0},
	}, { // Test 10: The best plain line has the second place, ahead of better comparisons.
		In:         append(plain, four[1], four[2], four[3]),
		Judged:     []Judged{testJudged(5, 4, 3, 2, 1, 0), testJudged(5, 4, 3, 2, 1, 0)},
		WantResult: []int{5, 1, 4},
	}, { // Test 11: The third place goes to a move the first line does not make.
		In:         append(plain, four[1], four[3]),
		Judged:     []Judged{testJudged(0, 2, 3, 4, 1), testJudged(0, 2, 3, 4, 1)},
		WantResult: []int{2, 0, 4},
	}, { // Test 12: Plain lines come first when they are all there is.
		In: plain[:2], Judged: []Judged{testJudged(1, 0), testJudged(1, 0)}, WantResult: []int{1, 0},
	}, { // Test 13: With no ranking a comparison still leads.
		In: plain, WantResult: []int{2, 0, 1},
	}, { // Test 14: A preferred world leads and the plain line still shows.
		In: append(plain, four[3]), Judged: []Judged{testJudged(0, 1, 3, 2), testJudged(1, 0, 3, 2)},
		Preferred: []string{"sea"}, WantResult: []int{2, 0, 3},
	}, { // Test 15: Of several preferred worlds, the first two show around the plain line.
		In:         append(plain, four[1], four[3]),
		Judged:     []Judged{testJudged(4, 0, 1, 2, 3), testJudged(4, 0, 1, 2, 3)},
		Preferred:  []string{"crime", "sea", "war"},
		WantResult: []int{3, 0, 2},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := pick(test.In, test.Judged, test.Preferred)
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPlainNote checks what the speaker is told about the plain line.
func TestPlainNote(t *testing.T) {
	t.Parallel()
	const (
		alone     = "No comparison passed the checks, so this is the plain version."
		preferred = "The judges preferred the plain version, so look at both."
	)
	lines := []Checked{testChecked("", "", "aaaa"), testChecked("sea", MoveTrap, "aaaa")}
	tests := []struct {
		Judged     []Judged
		Picked     []int
		WantResult string
	}{{  // Test 0: Nothing picked.
	}, { // Test 1: No comparison passed.
		Picked: []int{0}, WantResult: alone,
	}, { // Test 2: No plain line passed.
		Picked: []int{1}, Judged: []Judged{testJudged(1)},
	}, { // Test 3: Both rankings put the plain line first.
		Picked: []int{1, 0}, Judged: []Judged{testJudged(0, 1), testJudged(0, 1)}, WantResult: preferred,
	}, { // Test 4: The rankings disagree.
		Picked: []int{1, 0}, Judged: []Judged{testJudged(0, 1), testJudged(1, 0)},
	}, { // Test 5: The only ranking that ran decides.
		Picked: []int{1, 0}, Judged: []Judged{testJudged(0, 1)}, WantResult: preferred,
	}, { // Test 6: Nothing was ranked.
		Picked: []int{1, 0},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, plainNote(lines, test.Judged, test.Picked)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestNoFit checks the ErrNoFit message.
func TestNoFit(t *testing.T) {
	t.Parallel()
	two := Verdict{
		Conclusion: "c", Fails: []Fail{FailTalksDown, FailEasyOut}, Problems: []string{"a lesson"},
	}
	one := Verdict{Conclusion: "c", Fails: []Fail{FailDrifts}}
	unchecked := Checked{Verdict: Verdict{Problems: []string{"no verdict: boom"}}}
	tests := []struct {
		In          []Checked
		WantMessage string
	}{{ // Test 0: No verdict at all.
		In: []Checked{unchecked}, WantMessage: "no line held up: no check returned a verdict",
	}, { // Test 1: The draft with the fewest failures is named.
		In: []Checked{
			unchecked, {Candidate: Candidate{World: "sea"}, Verdict: two},
			{Candidate: Candidate{World: "crime"}, Verdict: one},
		},
		WantMessage: "no line held up: closest was crime: drifts",
	}, { // Test 2: The reason carries every failure and the first problem.
		In:          []Checked{{Candidate: Candidate{World: "sea"}, Verdict: two}},
		WantMessage: "no line held up: closest was sea: talks down, easy out: a lesson",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			err := noFit(test.In)
			if !errors.Is(err, ErrNoFit) {
				t.Fatalf("got error %v, want %v", err, ErrNoFit)
			}
			if diff := cmp.Diff(test.WantMessage, err.Error()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
