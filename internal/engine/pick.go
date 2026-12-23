package engine

import (
	"cmp"
	"fmt"
	"slices"
	"unicode/utf8"
)

// finalists is how many comparisons a run offers, and how many drafts have to pass before it
// stops looking for more.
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

// pick returns the indexes in checked of the drafts to offer, best first, out of the ones that
// passed. Among comparisons, one from a preferred world comes before any other, earlier preferred
// worlds first. After that the lowest sum of the judges' ranks wins, then the shorter one-liner,
// then the earlier draft. With no rankings the order is the order of the drafts, which is the
// scout's. A comparison goes ahead of a plain line only when every ranking puts it ahead, so
// rankings that disagree are a tie, and a tie goes to the plain line. With at most two plain lines, a comparison
// from a preferred world always has a place. The last place goes to the best
// remaining draft whose move is not shown yet, unless a preferred world has earned it or every
// move is already shown.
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
	order = placePlain(checked, order, judged)
	if len(order) <= finalists {
		return order
	}
	top, rest := order[:finalists-1], order[finalists-1:]
	last := rest[0]
	if preference(last) == len(preferred) {
		fresh := slices.IndexFunc(rest, func(i int) bool {
			return !slices.ContainsFunc(top, func(t int) bool {
				return checked[t].Candidate.Move == checked[i].Candidate.Move
			})
		})
		if fresh >= 0 {
			last = rest[fresh]
		}
	}
	return append(slices.Clone(top), last)
}

// placePlain returns order with each comparison placed after every plain line it did not beat. The
// comparisons keep their own order, and so do the plain lines placed ahead of the same comparison.
func placePlain(checked []Checked, order []int, judged []Judged) []int {
	var plain, compared []int
	for _, i := range order {
		if checked[i].Candidate.Plain() {
			plain = append(plain, i)
		} else {
			compared = append(compared, i)
		}
	}
	out := make([]int, 0, len(order))
	for _, c := range compared {
		var beaten []int
		for _, p := range plain {
			if beats(judged, c, p) {
				beaten = append(beaten, p)
			} else {
				out = append(out, p)
			}
		}
		out, plain = append(out, c), beaten
	}
	return append(out, plain...)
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

// plainWon reports whether a plain line comes first in picked because it is stronger than every
// comparison in res. It is false when comparisons passed and no judge ranked them.
func plainWon(picked []int, res Result) bool {
	if len(picked) == 0 || !res.Checked[picked[0]].Candidate.Plain() {
		return false
	}
	return len(res.Judged) > 0 || !slices.ContainsFunc(passing(res.Checked), func(i int) bool {
		return !res.Checked[i].Candidate.Plain()
	})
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
