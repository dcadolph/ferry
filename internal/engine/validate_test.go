package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestCleanSkeleton checks how a skeleton reply is tidied and judged.
func TestCleanSkeleton(t *testing.T) {
	t.Parallel()
	messy := testSkeleton()
	messy.Players = append([]Player{{Name: "  ", Role: "nobody"}}, messy.Players...)
	messy.Players[1].Name = "  " + messy.Players[1].Name + " "
	messy.Turn = " " + messy.Turn + "\n"
	messy.Chain = append([]string{" "}, messy.Chain...)
	messy.Moves = []Move{MoveTrap, "sermon", MoveTrap, MoveSmallAsk, MoveBind}
	oneLink := testSkeleton()
	oneLink.Chain = oneLink.Chain[:1]
	noThing := testSkeleton()
	noThing.IgnoredIsWarning = true
	tests := []struct {
		In          Skeleton
		WantResult  Skeleton
		WantProblem string
		WantSoft    bool
	}{{ // Test 0: A messy but usable skeleton is trimmed, and its moves are cut to two known ones.
		In: messy, WantResult: testSkeleton(),
	}, { // Test 1: An empty skeleton names every missing part.
		In: Skeleton{}, WantResult: Skeleton{},
		WantProblem: "decision is empty; point is empty; cost_of_inaction is empty; " +
			"belief is empty; act is empty; undoes is empty; turn is empty; stakes is empty; " +
			"moves needs one or two of the listed moves; " +
			"players needs at least one entry with a name; " +
			"causal_chain needs at least 2 links, got 0",
	}, { // Test 2: A one-link chain is not enough.
		In: oneLink, WantResult: oneLink,
		WantProblem: "causal_chain needs at least 2 links, got 1",
	}, { // Test 3: A warning that is not named is worth a retry.
		In: noThing, WantResult: noThing, WantSoft: true,
		WantProblem: "ignored_is_warning is true and ignored_thing is empty",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := test.In
			f := cleanSkeleton(&got)
			if diff := cmp.Diff(test.WantProblem, f.text()); diff != "" {
				t.Errorf("problem mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantSoft, len(f.soft) > 0); diff != "" {
				t.Errorf("soft flaws mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("skeleton mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCleanScouted checks how scouted images are tidied and which ones are kept.
func TestCleanScouted(t *testing.T) {
	t.Parallel()
	blankSecond := testScouted()
	blankSecond.Images[1].Mechanism = " "
	blankSecond.Keep = []int{3, 2, 4}
	badMove := testScouted()
	badMove.Images[0].Move = "sermon"
	none := testScouted()
	none.Keep = nil
	noAct := testScouted()
	noAct.Images[0].SameAct = " "
	alarms := testScouted(1, 2, 3, 4, 5, 6)
	alarms.Images[0].PictureWarning, alarms.Images[2].PictureWarning = "smoke alarm", "siren"
	alarms.Images[3].PictureWarning = "None."
	allAlarms := testScouted()
	for i := range allAlarms.Images {
		allAlarms.Images[i].PictureWarning = "siren"
	}
	short := testScouted()
	short.Images = short.Images[:5]
	tests := []struct {
		In         Scouted
		Preferred  []string
		NoWarnings bool
		WantKeep   []int
		WantImages int
		WantHard   []string
		WantSoft   []string
	}{{ // Test 0: Four good picks stay as given.
		In: testScouted(4, 3, 2, 1), WantKeep: []int{4, 3, 2, 1}, WantImages: 12,
	}, { // Test 1: Repeats and positions off the list go, and nothing fills their places.
		In: testScouted(9, 9, 0, 21, -1, 2), WantKeep: []int{9, 2}, WantImages: 12,
	}, { // Test 2: More than four picks are cut.
		In: testScouted(1, 2, 3, 4, 5, 6, 7), WantKeep: []int{1, 2, 3, 4}, WantImages: 12,
	}, { // Test 3: An incomplete image goes, and the picks after it still point at their images.
		In: blankSecond, WantKeep: []int{2, 3}, WantImages: 11,
	}, { // Test 4: An image with an unknown move goes.
		In: badMove, WantKeep: []int{1, 2, 3}, WantImages: 11,
	}, { // Test 5: Preferred worlds are kept first, even when the scout did not pick them.
		In: testScouted(1, 2, 3, 4), Preferred: []string{"WORLD12", "world3"},
		WantKeep: []int{12, 3, 1, 2}, WantImages: 12,
	}, { // Test 6: A preferred world with no image is a soft flaw.
		In: testScouted(1, 2, 3, 4), Preferred: []string{"boats"},
		WantKeep: []int{1, 2, 3, 4}, WantImages: 12,
		WantSoft: []string{`no image has the world "boats", exactly as written`},
	}, { // Test 7: Too few images is a hard flaw.
		In: short, WantKeep: []int{1, 2, 3, 4}, WantImages: 5,
		WantHard: []string{"images needs ten complete entries, got 5"},
	}, { // Test 8: Keeping no image is allowed.
		In: none, WantKeep: []int{}, WantImages: 12,
	}, { // Test 9: Every image from a preferred world is kept, past four.
		In: testScouted(1), Preferred: []string{"world7", "world8", "world9", "world10", "world11"},
		WantKeep: []int{7, 8, 9, 10, 11}, WantImages: 12,
	}, { // Test 10: An image that does not say the same act goes.
		In: noAct, WantKeep: []int{1, 2, 3}, WantImages: 11,
	}, { // Test 11: Warning pictures go before the limit is applied, and nothing takes their place.
		In: alarms, NoWarnings: true, WantKeep: []int{2, 4, 5, 6}, WantImages: 12,
	}, { // Test 12: Warning pictures stay when the real problem is not about a warning.
		In: alarms, WantKeep: []int{1, 2, 3, 4}, WantImages: 12,
	}, { // Test 13: Every picture may go.
		In: allAlarms, NoWarnings: true, WantKeep: []int{}, WantImages: 12,
	}, { // Test 14: A preferred world with only warning pictures counts as one with no image.
		In: alarms, Preferred: []string{"world3"}, NoWarnings: true,
		WantKeep: []int{2, 4, 5, 6}, WantImages: 12,
		WantSoft: []string{`no image has the world "world3", exactly as written`},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := test.In
			got.Images = slices.Clone(got.Images)
			f := cleanScouted(&got, test.Preferred, test.NoWarnings)
			empty := cmpopts.EquateEmpty()
			if diff := cmp.Diff(test.WantKeep, got.Keep); diff != "" {
				t.Errorf("keep mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantImages, len(got.Images)); diff != "" {
				t.Errorf("image count mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantHard, f.hard, empty); diff != "" {
				t.Errorf("hard mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantSoft, f.soft, empty); diff != "" {
				t.Errorf("soft mismatch (-want +got):\n%s", diff)
			}
			for i, w := range test.Preferred {
				if i < len(got.Keep) && len(test.WantSoft) == 0 && got.Images[got.Keep[i]-1].World != w {
					t.Errorf("world %q was not renamed to %q", got.Images[got.Keep[i]-1].World, w)
				}
			}
		})
	}
}

// TestCleanCandidate checks how a draft or a sharpened text is tidied and judged.
func TestCleanCandidate(t *testing.T) {
	t.Parallel()
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("word ", n)) + "." }
	edit := func(fn func(*Candidate)) Candidate {
		c := testCandidate("sea")
		c.Mappings = slices.Clone(c.Mappings)
		fn(&c)
		return c
	}
	tests := []struct {
		In       Candidate
		WantHard []string
		WantSoft []string
	}{{ // Test 0: A usable draft.
		In: testCandidate("sea"),
	}, { // Test 1: Exactly at every limit.
		In: edit(func(c *Candidate) {
			c.OneLiner, c.Spoken = words(30), words(60)
			c.Mappings = append(c.Mappings, c.Mappings...)
		}),
	}, { // Test 2: One word past each word limit.
		In: edit(func(c *Candidate) { c.OneLiner, c.Spoken = words(31), words(61) }),
		WantSoft: []string{
			"one_liner has 31 words, and the limit is 30", "spoken has 61 words, and the limit is 60",
		},
	}, { // Test 3: One sentence past each sentence limit.
		In: edit(func(c *Candidate) { c.OneLiner, c.Spoken = "One. Two. Three.", "One. Two. Three. Four." }),
		WantSoft: []string{
			"one_liner has 3 sentences, and the limit is 2",
			"spoken has 4 sentences, and the limit is 3",
		},
	}, { // Test 4: Five mappings are too many, and a half one does not count.
		In: edit(func(c *Candidate) {
			c.Mappings = append(append(c.Mappings, c.Mappings...), c.Mappings[0], Mapping{Real: "x"})
		}),
		WantSoft: []string{"mappings has 5 entries, and the limit is 4"},
	}, { // Test 5: Everything missing.
		In: Candidate{},
		WantHard: []string{
			"one_liner is empty", "spoken is empty", "breaks_down is empty",
			"mappings needs at least 2 complete entries, got 0",
		},
	}, { // Test 6: A lesson opener in either line is a hard flaw.
		In: edit(func(c *Candidate) { c.Spoken = "Imagine a boat. It sinks." }),
		WantHard: []string{
			`spoken opens with "imagine", which sounds like a lesson`,
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := test.In
			f := cleanCandidate(&got, "crime", MoveBind)
			empty := cmpopts.EquateEmpty()
			if diff := cmp.Diff(test.WantHard, f.hard, empty); diff != "" {
				t.Errorf("hard mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantSoft, f.soft, empty); diff != "" {
				t.Errorf("soft mismatch (-want +got):\n%s", diff)
			}
			if got.World != "crime" || got.Move != MoveBind {
				t.Errorf("got world %q and move %q, want the image's", got.World, got.Move)
			}
		})
	}
}

// TestHearingNamed checks when a line's own words count as naming the real situation.
func TestHearingNamed(t *testing.T) {
	t.Parallel()
	const line = "We can’t trust the  tests. That's a stopped clock."
	tests := []struct {
		Names string
		Want  bool
	}{
		{Names: "the tests", Want: true},                 // Test 0: Words from the line.
		{Names: "\"The tests.\"", Want: true},            // Test 1: Case, spacing, and outer marks do not matter.
		{Names: "can't trust", Want: true},               // Test 2: A curly apostrophe matches a straight one.
		{Names: "", Want: false},                         // Test 3: No words.
		{Names: "...", Want: false},                      // Test 4: Punctuation alone is no words.
		{Names: "the build", Want: false},                // Test 5: Words that are not in the line.
		{Names: "We can't trust; the tests", Want: true}, // Test 6: Words from two places.
		{Names: "the tests ... the build", Want: false},  // Test 7: One of two is not in the line.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := (Hearing{Names: test.Names}).named(line); got != test.Want {
				t.Errorf("named(%q) = %t, want %t", test.Names, got, test.Want)
			}
		})
	}
}

// TestTeachingOpener checks which lines open like a lesson.
func TestTeachingOpener(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
	}{{ // Test 0: Case does not matter.
		In: "IMAGINE you're a chef.", WantResult: "imagine",
	}, { // Test 1: A curly apostrophe and an opening quote do not hide it.
		In: "“Let’s say it rains.”", WantResult: "let's say",
	}, { // Test 2: Extra spacing does not hide it.
		In: "  Think\n of a dam.", WantResult: "think of",
	}, { // Test 3: A comma after the opener still counts.
		In: "Suppose, for a moment, it rains.", WantResult: "suppose",
	}, { // Test 4: A longer word that starts the same way is fine.
		In: "Pictures of the dam won't hold water.", WantResult: "",
	}, { // Test 5: The words later in the line are fine.
		In: "Nobody can imagine the dam breaking.", WantResult: "",
	}, { // Test 6: Openers of several words.
		In: "It's like when the dam breaks.", WantResult: "it's like when",
	}, { // Test 7: Another opener of several words.
		In: "Have you ever watched a dam?", WantResult: "have you ever",
	}, { // Test 8: An empty line.
		In: "", WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, teachingOpener(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCleanVerdict checks how a gate reply is tidied and judged, and whether it passes.
func TestCleanVerdict(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In          Verdict
		WantResult  Verdict
		WantProblem string
		WantPassed  bool
	}{{ // Test 0: A conclusion and no failures passes, even with a problem listed.
		In: Verdict{
			Conclusion: " act ",
			Problems:   []string{" minor ", ""}, Fix: " cut it ",
		},
		WantResult: Verdict{
			Conclusion: "act",
			Problems:   []string{"minor"}, Fix: "cut it",
		},
		WantPassed: true,
	}, { // Test 1: Repeated failures count once.
		In:         Verdict{Conclusion: "act", Fails: []Fail{FailBorrowed, FailBorrowed}},
		WantResult: Verdict{Conclusion: "act", Fails: []Fail{FailBorrowed}},
	}, { // Test 2: No conclusion is no verdict.
		In: Verdict{}, WantResult: Verdict{}, WantProblem: "conclusion is empty",
	}, { // Test 3: An unknown failure cannot be used.
		In:          Verdict{Conclusion: "act", Fails: []Fail{"dull"}},
		WantResult:  Verdict{Conclusion: "act"},
		WantProblem: `fails holds "dull", which is not a listed failure`,
		WantPassed:  true,
	}, { // Test 4: The gate may not give the failure that code decides.
		In:          Verdict{Conclusion: "act", Fails: []Fail{FailSameThing}},
		WantResult:  Verdict{Conclusion: "act"},
		WantProblem: `fails holds "same_thing", which is not a listed failure`,
		WantPassed:  true,
	}, { // Test 5: A warning quoted from both versions, in any case.
		In:         Verdict{Conclusion: "act", PictureWarning: " The Siren; bell "},
		WantResult: Verdict{Conclusion: "act", PictureWarning: "The Siren; bell"},
		WantPassed: true,
	}, { // Test 6: A warning in words the line does not hold.
		In:          Verdict{Conclusion: "act", PictureWarning: "smoke alarm"},
		WantResult:  Verdict{Conclusion: "act", PictureWarning: "smoke alarm"},
		WantProblem: `picture_warning has "smoke alarm", which is not in the line: copy its exact words`,
		WantPassed:  true,
	}, { // Test 7: A word for no warning is no warning.
		In:         Verdict{Conclusion: "act", PictureWarning: "(none)"},
		WantResult: Verdict{Conclusion: "act"},
		WantPassed: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := test.In
			f := cleanVerdict(&got, Candidate{OneLiner: "We silence the siren.", Spoken: "The bell rings."})
			if diff := cmp.Diff(test.WantProblem, f.text()); diff != "" {
				t.Errorf("problem mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("verdict mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantPassed, got.Passed()); diff != "" {
				t.Errorf("passed mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCleanRanking checks that an order has to name every label exactly once.
func TestCleanRanking(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In     []string
		WantOK bool
	}{{ // Test 0: Every label once, in any case or spacing.
		In: []string{" c", "A", "b"}, WantOK: true,
	}, { // Test 1: A label is missing.
		In: []string{"A", "B"},
	}, { // Test 2: A label repeats in place of another.
		In: []string{"A", "B", "B"},
	}, { // Test 3: A label nobody gave.
		In: []string{"A", "B", "D"},
	}, { // Test 4: Every label and one repeat.
		In: []string{"A", "B", "C", "A"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			r := Ranking{Order: slices.Clone(test.In)}
			f := cleanRanking(&r, []string{"A", "B", "C"})
			if diff := cmp.Diff(test.WantOK, f.none()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s\nflaws: %s", diff, f.text())
			}
		})
	}
}
