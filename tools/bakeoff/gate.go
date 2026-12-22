package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/dcadolph/ferry/internal/claude"
	"github.com/dcadolph/ferry/internal/engine"
)

// gateWorkers caps how many yardstick calls run at once.
const gateWorkers = 4

// tasted is the gate's verdict on one yardstick line, next to what it should have been.
type tasted struct {
	// Title names the yardstick entry.
	Title string `json:"title"`
	// Line is the comparison.
	Line string `json:"line"`
	// Expect is what the gate should say.
	Expect expect `json:"expect"`
	// Verdict is what it said.
	Verdict engine.Verdict `json:"verdict"`
	// Passed reports whether the gate let the line through. A strong line may be borrowed,
	// since it is famous by definition.
	Passed bool `json:"passed"`
	// RightReason reports whether a weak line failed for a reason the yardstick names.
	RightReason bool `json:"right_reason"`
}

// taste compares v with what e says the gate should do.
func taste(e entry, v engine.Verdict) tasted {
	fails := v.Fails
	if e.Expect != expectFail {
		fails = slices.DeleteFunc(slices.Clone(fails), func(f engine.Fail) bool {
			return f == engine.FailBorrowed
		})
	}
	return tasted{
		Title: e.Title, Line: e.Line, Expect: e.Expect, Verdict: v,
		Passed: len(fails) == 0,
		RightReason: slices.ContainsFunc(fails, func(f engine.Fail) bool {
			return slices.Contains(e.Reasons, f)
		}),
	}
}

// runGate runs the gate alone on every line in entries, prints what it said, and saves the
// verdicts in dir. It returns ErrTaste when fewer than nine in ten strong lines pass or when a
// weak line gets through.
func runGate(ctx context.Context, w io.Writer, l lab, dir string, entries []entry, now time.Time) error {
	for _, e := range entries {
		if e.Line == "" || e.Expect == "" {
			return fmt.Errorf("%w: %q needs a line and what to expect", ErrEntries, e.Title)
		}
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
	results := make([]tasted, len(entries))
	err = each(len(entries), gateWorkers, func(i int) error {
		e := entries[i]
		candidate := engine.Candidate{OneLiner: e.Line, Spoken: e.Line}
		v, err := eng.Gate(l.charged(ctx, "gate/"+e.Title), e.input(), skeletons[skeletonKey(e)], candidate)
		if err != nil {
			return fmt.Errorf("%s: %w", e.Title, err)
		}
		results[i] = taste(e, v)
		return nil
	})
	if err != nil {
		return err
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

// reportGate prints every verdict and the two counts that matter. It returns ErrTaste when
// either misses its target.
func reportGate(w io.Writer, results []tasted) error {
	var strong, strongPassed, weak, weakFailed, rightReason int
	for _, r := range results {
		mark := "ok   "
		switch {
		case r.Expect == expectWatch:
			mark = "watch"
		case r.Passed != (r.Expect == expectPass):
			mark = "WRONG"
		}
		said := "passed"
		if !r.Passed {
			said = "failed, " + r.Verdict.Reason()
		}
		fmt.Fprintf(w, "%s  %s: %s\n", mark, r.Title, said)
		switch r.Expect {
		case expectPass:
			strong++
			if r.Passed {
				strongPassed++
			}
		case expectFail:
			weak++
			if !r.Passed {
				weakFailed++
			}
			if r.RightReason {
				rightReason++
			}
		}
	}
	need := atLeast(strong, 9, 10)
	fmt.Fprintf(w, "\nStrong lines passed: %d of %d, needs %d.\n", strongPassed, strong, need)
	fmt.Fprintf(w, "Weak lines stopped: %d of %d, needs all. For a reason we named: %d.\n",
		weakFailed, weak, rightReason)
	if strongPassed < need || weakFailed < weak {
		return ErrTaste
	}
	return nil
}

// atLeast returns the smallest whole count that is no less than num/den of n.
func atLeast(n, num, den int) int {
	return (n*num + den - 1) / den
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
