package engine

import (
	"errors"
	"fmt"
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

// TestNoFit checks the ErrNoFit message.
func TestNoFit(t *testing.T) {
	t.Parallel()
	two := Verdict{
		Conclusion: "c", Fails: []Fail{FailTalksDown, FailEasyOut}, Problems: []string{"a lesson"},
	}
	one := Verdict{Conclusion: "c", Fails: []Fail{FailSameProblem}}
	unchecked := Checked{Verdict: Verdict{Problems: []string{"no verdict: boom"}}}
	tests := []struct {
		In          []Checked
		WantMessage string
	}{{ // Test 0: No verdict at all.
		In: []Checked{unchecked}, WantMessage: "no analogy fit: no check returned a verdict",
	}, { // Test 1: The draft with the fewest failures is named.
		In: []Checked{
			unchecked, {Candidate: Candidate{World: "sea"}, Verdict: two},
			{Candidate: Candidate{World: "crime"}, Verdict: one},
		},
		WantMessage: "no analogy fit: closest was crime: same problem",
	}, { // Test 2: The reason carries every failure and the first problem.
		In:          []Checked{{Candidate: Candidate{World: "sea"}, Verdict: two}},
		WantMessage: "no analogy fit: closest was sea: talks down, easy out: a lesson",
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
