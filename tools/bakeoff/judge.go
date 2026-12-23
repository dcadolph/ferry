package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"time"

	"github.com/dcadolph/ferry/internal/claude"
	"github.com/dcadolph/ferry/internal/engine"
)

// judgeWorkers caps how many sets are judged at once. Each set takes two calls.
const judgeWorkers = 2

// ranked is what the judge said about one line and its rivals.
type ranked struct {
	// Title names the yardstick entry.
	Title string `json:"title"`
	// Lines holds the line that should win, then its rivals.
	Lines []string `json:"lines"`
	// Judged holds both rankings. Each Place.Draft is an index in Lines.
	Judged []engine.Judged `json:"judged"`
}

// won reports whether the line that should win came first in j.
func won(j engine.Judged) bool {
	return len(j.Order) > 0 && j.Order[0].Draft == 0
}

// right reports whether the line that should win came first in every ranking.
func (r ranked) right() bool {
	return len(r.Judged) > 0 && !slices.ContainsFunc(r.Judged, func(j engine.Judged) bool { return !won(j) })
}

// forJudge reports whether e is a line for the judge to rank.
func forJudge(e entry) bool {
	return e.Expect == expectFirst
}

// checkSets returns ErrEntries unless there are sets, and every one has a line, a rival, and no
// group.
func checkSets(sets []entry) error {
	if len(sets) == 0 {
		return fmt.Errorf("%w: no lines for the judge", ErrEntries)
	}
	for _, e := range sets {
		if e.Line == "" || len(e.Rivals) == 0 || e.Group != "" {
			return fmt.Errorf("%w: %q needs a line, a rival, and no group", ErrEntries, e.Title)
		}
	}
	return nil
}

// runJudge runs the judge alone on every entry that is for it, prints what it said, and saves the
// rankings in dir. The judge sees each set in both orders. It returns ErrTaste unless the line
// that should win comes first every time.
func runJudge(ctx context.Context, w io.Writer, l lab, dir string, entries []entry, now time.Time) error {
	sets := slices.DeleteFunc(slices.Clone(entries), func(e entry) bool { return !forJudge(e) })
	if err := checkSets(sets); err != nil {
		return err
	}
	c, _, err := l.client(claude.Options{Model: opus})
	if err != nil {
		return err
	}
	eng := engine.New(c)
	skeletons, err := pullSkeletons(ctx, w, l, eng, dir, sets)
	if err != nil {
		return err
	}
	results := make([]ranked, len(sets))
	err = each(len(sets), judgeWorkers, func(i int) error {
		e := sets[i]
		lines := append([]string{e.Line}, e.Rivals...)
		candidates := make([]engine.Candidate, len(lines))
		for n, line := range lines {
			candidates[n] = engine.Candidate{OneLiner: line, Spoken: line}
		}
		judged, err := eng.Judge(l.charged(ctx, "judge/"+e.Title), e.input(), skeletons[skeletonKey(e)], candidates)
		if err != nil {
			return fmt.Errorf("%s: %w", e.Title, err)
		}
		results[i] = ranked{Title: e.Title, Lines: lines, Judged: judged}
		return nil
	})
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "judge-"+now.Format("20060102-150405")+".json")
	if err := saveJSON(path, results); err != nil {
		return err
	}
	return reportJudge(w, results)
}

// reportJudge prints which line won each ranking and why. It returns ErrTaste when a line that
// should win did not.
func reportJudge(w io.Writer, results []ranked) error {
	var right int
	for _, r := range results {
		mark := "WRONG"
		if r.right() {
			mark = "ok   "
			right++
		}
		fmt.Fprintf(w, "%s  %s\n", mark, r.Title)
		for i, j := range r.Judged {
			fmt.Fprintf(w, "         order %d: %q came first. %s\n", i+1, r.Lines[j.Order[0].Draft], j.Note)
		}
	}
	fmt.Fprintf(w, "\nSets the judge got right in both orders: %d of %d, needs %d.\n",
		right, len(results), len(results))
	if right < len(results) {
		return ErrTaste
	}
	return nil
}
