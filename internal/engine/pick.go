package engine

import (
	"cmp"
	"fmt"
	"slices"
	"unicode/utf8"
)

// finalists is the most lines a run offers.
const finalists = 3

// passing returns the indexes of the drafts in checked that passed the gate.
func passing(checked []Checked) []int {
	var out []int
	for i, c := range checked {
		if c.Verdict.Passed() {
			out = append(out, i)
		}
	}
	return out
}

// pick returns the indexes in checked of the drafts to offer, in the order to show them, out of the
// ones that passed. The best comparison comes first, then the best plain line, then the next best
// comparison. A plain line comes first only when no comparison passed.
//
// Among comparisons, one from a preferred world comes before any other, earlier preferred worlds
// first. After that the lowest sum of the judges' ranks wins, then the shorter one-liner, then the
// earlier draft. With no rankings the order is the order of the drafts, which is the scout's. The
// last place goes to the best remaining comparison whose move is not shown yet, unless a preferred
// world has earned it or every move is already shown. With no comparison left to fill it, it goes
// to the other plain line.
func pick(checked []Checked, judged []Judged, preferred []string) []int {
	order := passing(checked)
	sum := map[int]int{}
	for _, j := range judged {
		for rank, place := range j.Order {
			sum[place.Draft] += rank
		}
	}
	preference := func(i int) int {
		at := slices.IndexFunc(preferred, func(w string) bool {
			return worldKey(w) == worldKey(checked[i].Candidate.World)
		})
		if at < 0 {
			return len(preferred)
		}
		return at
	}
	length := func(i int) int {
		if len(judged) == 0 {
			return 0
		}
		return utf8.RuneCountInString(checked[i].Candidate.OneLiner)
	}
	slices.SortFunc(order, func(a, b int) int {
		return cmp.Or(
			cmp.Compare(preference(a), preference(b)),
			cmp.Compare(sum[a], sum[b]),
			cmp.Compare(length(a), length(b)),
			cmp.Compare(a, b),
		)
	})
	var plain, compared []int
	for _, i := range order {
		if checked[i].Candidate.Plain() {
			plain = append(plain, i)
		} else {
			compared = append(compared, i)
		}
	}
	if len(compared) == 0 {
		return plain[:min(len(plain), finalists)]
	}
	out, rest := []int{compared[0]}, compared[1:]
	switch {
	case len(plain) > 0:
		out, plain = append(out, plain[0]), plain[1:]
	case len(rest) > 0:
		out, rest = append(out, rest[0]), rest[1:]
	}
	if len(rest) == 0 {
		return append(out, plain[:min(len(plain), finalists-len(out))]...)
	}
	last := rest[0]
	if preference(last) == len(preferred) {
		fresh := slices.IndexFunc(rest, func(i int) bool {
			return !slices.ContainsFunc(out, func(shown int) bool {
				return checked[shown].Candidate.Move == checked[i].Candidate.Move
			})
		})
		if fresh >= 0 {
			last = rest[fresh]
		}
	}
	return append(out, last)
}

// beats reports whether every ranking puts draft a ahead of draft b. With no rankings nothing beats
// anything.
func beats(judged []Judged, a, b int) bool {
	at := func(j Judged, draft int) int {
		return slices.IndexFunc(j.Order, func(p Place) bool { return p.Draft == draft })
	}
	return len(judged) > 0 && !slices.ContainsFunc(judged, func(j Judged) bool {
		return at(j, a) >= at(j, b)
	})
}

// plainNote returns what the speaker should know about the plain line in picked, or an empty string
// when there is nothing to say: that no comparison passed, or that every ranking put the plain line
// ahead of the comparison shown first.
func plainNote(checked []Checked, judged []Judged, picked []int) string {
	at := slices.IndexFunc(picked, func(i int) bool { return checked[i].Candidate.Plain() })
	switch {
	case at == 0:
		return "No comparison passed the checks, so this is the plain version."
	case at > 0 && beats(judged, picked[at], picked[0]):
		return "The judges preferred the plain version, so look at both."
	}
	return ""
}

// noFit returns ErrNoFit naming the draft that came closest, the one with the fewest failures,
// and what held it back. Drafts that got no verdict never count.
func noFit(checked []Checked) error {
	best := -1
	for i, c := range checked {
		if c.Verdict.Conclusion == "" {
			continue
		}
		if best < 0 || len(c.Verdict.Fails) < len(checked[best].Verdict.Fails) {
			best = i
		}
	}
	if best < 0 {
		return fmt.Errorf("%w: no check returned a verdict", ErrNoFit)
	}
	c := checked[best]
	return fmt.Errorf("%w: closest was %s: %s", ErrNoFit, c.Candidate.Name(), c.Verdict.Reason())
}
