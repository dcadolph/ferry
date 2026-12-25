package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/ferry/internal/claude"
	"github.com/dcadolph/ferry/internal/engine"
)

// gateWorkers caps how many yardstick calls run at once.
const gateWorkers = 8

// gateRuns is how many times the gate judges each scored line. The majority decides.
const gateRuns = 3

// maxOther is how many weak lines may be caught for a reason the yardstick does not name before
// the reasons count as blurred.
const maxOther = 2

// bar is the target for the lines that share an expectation and a group.
type bar struct {
	// Name says what the bar counts.
	Name string
	// Expect is what the gate should say about the lines.
	Expect expect
	// Group is the set the lines belong to.
	Group group
	// Misses is how many lines the gate may get wrong.
	Misses int
}

// bars returns every target. A scored line that fits none of them is a mistake in the yardstick.
func bars() []bar {
	return []bar{
		{Name: "Famous strong lines passed", Expect: expectPass, Group: groupFamous},
		{Name: "Fresh strong lines passed", Expect: expectPass, Group: groupFresh, Misses: 1},
		{Name: "Fresh weak lines stopped", Expect: expectFail, Group: groupFresh, Misses: 1},
		{Name: "Old weak drafts stopped", Expect: expectFail, Group: groupDraft},
	}
}

// tasted is what the gate said about one yardstick line, next to what it should have said.
type tasted struct {
	// Title names the yardstick entry.
	Title string `json:"title"`
	// Line is the comparison.
	Line string `json:"line"`
	// Spoken is the longer version the gate read, or empty when it read Line twice.
	Spoken string `json:"spoken,omitempty"`
	// Expect is what the gate should say.
	Expect expect `json:"expect"`
	// Group is the set the line counts toward.
	Group group `json:"group,omitempty"`
	// Heard holds what someone took from the line alone each time, before the gate ran.
	Heard []engine.Hearing `json:"heard,omitempty"`
	// Verdicts holds what the gate said each time.
	Verdicts []engine.Verdict `json:"verdicts"`
	// Passes is how many of the verdicts let the line through.
	Passes int `json:"passes"`
	// Passed reports whether most of the verdicts let the line through.
	Passed bool `json:"passed"`
	// RightReason reports whether most of the verdicts named a reason the yardstick lists.
	RightReason bool `json:"right_reason"`
}

// failures returns every reason v gives, those for the spoken version alone included.
func failures(v engine.Verdict) []engine.Fail {
	out := slices.Clone(v.Fails)
	for _, f := range v.SpokenFails {
		if !slices.Contains(out, engine.Fail(f)) {
			out = append(out, engine.Fail(f))
		}
	}
	return out
}

// taste compares the verdicts in checks with what e says the gate should do. A famous line may be
// borrowed. A line whose spoken version alone failed counts as stopped.
func taste(e entry, checks []engine.Checked) tasted {
	r := tasted{Title: e.Title, Line: e.Line, Spoken: e.Spoken, Expect: e.Expect, Group: e.Group}
	verdicts := make([]engine.Verdict, len(checks))
	for i, c := range checks {
		verdicts[i] = c.Verdict
		r.Heard = append(r.Heard, c.Hearing)
	}
	r.Verdicts = verdicts
	var right int
	for _, v := range verdicts {
		if !slices.ContainsFunc(failures(v), func(f engine.Fail) bool {
			return f != engine.FailBorrowed || e.Group != groupFamous
		}) {
			r.Passes++
		}
		if slices.ContainsFunc(failures(v), func(f engine.Fail) bool {
			return slices.Contains(e.Reasons, f)
		}) {
			right++
		}
	}
	r.Passed = 2*r.Passes > len(verdicts)
	r.RightReason = 2*right > len(verdicts)
	return r
}

// wrong reports whether the gate got a scored line wrong.
func (r tasted) wrong() bool {
	return r.Expect != expectWatch && r.Passed != (r.Expect == expectPass)
}

// split reports whether the verdicts did not agree.
func (r tasted) split() bool {
	return r.Passes > 0 && r.Passes < len(r.Verdicts)
}

// other reports whether a weak line was stopped for a reason the yardstick does not name.
func (r tasted) other() bool {
	return r.Expect == expectFail && !r.Passed && !r.RightReason
}

// checkYardstick returns ErrEntries unless there are entries, and every one has a line and
// either is watched or counts toward a bar.
func checkYardstick(entries []entry) error {
	if len(entries) == 0 {
		return fmt.Errorf("%w: no lines for the gate", ErrEntries)
	}
	for _, e := range entries {
		scored := slices.ContainsFunc(bars(), func(b bar) bool {
			return b.Expect == e.Expect && b.Group == e.Group
		})
		switch {
		case e.Line == "":
			return fmt.Errorf("%w: %q needs a line", ErrEntries, e.Title)
		case len(e.Rivals) > 0:
			return fmt.Errorf("%w: %q: only a line the judge ranks has rivals", ErrEntries, e.Title)
		case !scored && (e.Expect != expectWatch || e.Group != ""):
			return fmt.Errorf("%w: %q: no bar for expect %q in group %q", ErrEntries, e.Title,
				e.Expect, e.Group)
		}
	}
	return nil
}

// runGate runs the gate alone on every line in entries but the ones for the judge, prints what it
// said, and saves the verdicts in dir. Scored lines run gateRuns times and watched ones once. It returns ErrTaste
// when the gate misses a bar.
func runGate(ctx context.Context, w io.Writer, l lab, dir string, entries []entry, now time.Time) error {
	entries = slices.DeleteFunc(slices.Clone(entries), forJudge)
	if err := checkYardstick(entries); err != nil {
		return err
	}
	c, _, err := l.client(claude.Options{Model: opus})
	if err != nil {
		return err
	}
	eng := engine.New(c)
	skeletons, err := pullSkeletons(ctx, w, l, eng, dir, entries)
	if err != nil {
		return err
	}
	// job is one verdict to get: the entry and which of its runs this is.
	type job struct{ entry, run int }
	var jobs []job
	checks := make([][]engine.Checked, len(entries))
	for i, e := range entries {
		runs := gateRuns
		if e.Expect == expectWatch {
			runs = 1
		}
		checks[i] = make([]engine.Checked, runs)
		for run := range runs {
			jobs = append(jobs, job{entry: i, run: run})
		}
	}
	err = each(len(jobs), gateWorkers, func(i int) error {
		j := jobs[i]
		e := entries[j.entry]
		candidate := engine.Candidate{OneLiner: e.Line, Spoken: cmp.Or(e.Spoken, e.Line)}
		checked, err := eng.Gate(l.charged(ctx, "gate/"+e.Title), e.input(), skeletons[skeletonKey(e)], candidate)
		if err != nil {
			return fmt.Errorf("%s: %w", e.Title, err)
		}
		checks[j.entry][j.run] = checked
		return nil
	})
	if err != nil {
		return err
	}
	results := make([]tasted, len(entries))
	for i, e := range entries {
		results[i] = taste(e, checks[i])
	}
	path := filepath.Join(dir, "gate-"+now.Format("20060102-150405")+".json")
	if err := saveJSON(path, results); err != nil {
		return err
	}
	return reportGate(w, results)
}

// pullSkeletons returns the skeleton of every situation in entries by skeletonKey. The ones
// saved in dir are used again, so tuning the gate pays for each once.
func pullSkeletons(ctx context.Context, w io.Writer, l lab, eng *engine.Engine, dir string,
	entries []entry) (map[string]engine.Skeleton, error) {
	path := filepath.Join(dir, skeletonsFile)
	saved := map[string]engine.Skeleton{}
	if err := loadJSON(path, &saved); err != nil {
		return nil, err
	}
	var missing []entry
	asked := map[string]bool{}
	for _, e := range entries {
		key := skeletonKey(e)
		if _, ok := saved[key]; !ok && !asked[key] {
			missing, asked[key] = append(missing, e), true
		}
	}
	fmt.Fprintf(w, "Skeletons: %d to pull, %d saved.\n", len(missing), len(saved))
	var mu sync.Mutex
	err := each(len(missing), gateWorkers, func(i int) error {
		e := missing[i]
		sk, err := eng.Skeleton(l.charged(ctx, "skeleton/"+e.Title), e.input())
		if err != nil {
			return fmt.Errorf("%s: %w", e.Title, err)
		}
		mu.Lock()
		defer mu.Unlock()
		saved[skeletonKey(e)] = sk
		return saveJSON(path, saved)
	})
	return saved, err
}

// skeletonKey identifies the situation and audience of e.
func skeletonKey(e entry) string {
	sum := sha256.Sum256([]byte(e.Situation + "\n" + e.Audience))
	return hex.EncodeToString(sum[:])
}

// reportGate prints what the gate said about every line, then each bar. It returns ErrTaste when
// the gate misses one. Lines the gate got wrong, wavered on, or stopped for another reason are
// printed with every verdict in full.
func reportGate(w io.Writer, results []tasted) error {
	var splits, others int
	for _, r := range results {
		reportLine(w, r)
		if r.split() {
			splits++
		}
		if r.other() {
			others++
		}
	}
	fmt.Fprintln(w)
	missed := false
	for _, b := range bars() {
		var total, right int
		for _, r := range results {
			if r.Expect != b.Expect || r.Group != b.Group {
				continue
			}
			total++
			if !r.wrong() {
				right++
			}
		}
		if total == 0 {
			continue
		}
		fmt.Fprintf(w, "%s: %d of %d, needs %d.\n", b.Name, right, total, total-b.Misses)
		missed = missed || right < total-b.Misses
	}
	fmt.Fprintf(w, "Lines the gate wavered on: %d.\n", splits)
	fmt.Fprintf(w, "Weak lines caught for another reason: %d.\n", others)
	if others > maxOther {
		fmt.Fprintf(w, "More than %d means the reasons are blurred and need clearer wording.\n", maxOther)
	}
	if missed {
		return ErrTaste
	}
	return nil
}

// reportLine prints what the gate said about one line.
func reportLine(w io.Writer, r tasted) {
	mark := "ok   "
	switch {
	case r.Expect == expectWatch:
		mark = "watch"
	case r.wrong():
		mark = "WRONG"
	}
	fmt.Fprintf(w, "%s  %s: passed %d of %d", mark, r.Title, r.Passes, len(r.Verdicts))
	if r.other() {
		fmt.Fprint(w, ", caught, other reason")
	}
	if r.split() {
		fmt.Fprint(w, ", wavered")
	}
	fmt.Fprintln(w)
	if r.Expect != expectWatch && !r.wrong() && !r.split() && !r.other() {
		return
	}
	for i, v := range r.Verdicts {
		if i < len(r.Heard) {
			fmt.Fprintf(w, "         heard %q, doing wrong %q, named by %q\n",
				r.Heard[i].About, r.Heard[i].Wrong, r.Heard[i].Names)
		}
		names := make([]string, len(v.Fails))
		for i, f := range v.Fails {
			names[i] = f.Label()
		}
		for _, f := range v.SpokenFails {
			names = append(names, "spoken version "+engine.Fail(f).Label())
		}
		said := "no failures"
		if len(names) > 0 {
			said = strings.Join(names, ", ") + ": " + strings.Join(v.Problems, " ")
		}
		fmt.Fprintf(w, "         concluded %q, %s\n", v.Conclusion, said)
	}
}

// each calls f for every index below n, at most workers at once, and joins the errors. After a
// failure it starts no more.
func each(n, workers int, f func(i int) error) error {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	failed := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(errs) > 0
	}
	sem := make(chan struct{}, workers)
	for i := range n {
		sem <- struct{}{}
		if failed() {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if err := f(i); err != nil {
				mu.Lock()
				defer mu.Unlock()
				errs = append(errs, err)
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}
