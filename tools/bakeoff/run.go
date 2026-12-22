package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"time"

	"github.com/dcadolph/ferry/internal/claude"
)

// cell is what one source gave for one situation.
type cell struct {
	// Situation is the title of the situation.
	Situation string `json:"situation"`
	// Source is the letter of the source.
	Source string `json:"source"`
	// Line is the comparison, or empty when NoFit is set.
	Line string `json:"line"`
	// NoFit reports that the source found nothing worth saying.
	NoFit bool `json:"no_fit,omitempty"`
	// Notes lists what did not go as planned.
	Notes []string `json:"notes,omitempty"`
	// Seconds is how long the source took.
	Seconds float64 `json:"seconds"`
}

// find returns the cell for a situation and a source.
func find(cells []cell, situation, key string) (cell, bool) {
	for _, c := range cells {
		if c.Situation == situation && c.Source == key {
			return c, true
		}
	}
	return cell{}, false
}

// runBake gets a line from every source for every situation, parallel at once, and saves each
// in dir as it arrives. Lines already saved are not bought again. What it prints never shows a
// line or a note, because the owner has yet to judge them blind. A source that breaks is
// reported and left for the next run. A spending limit or a bad credential stops the rest.
func runBake(ctx context.Context, w io.Writer, l lab, dir string, situations []entry, srcs []source,
	parallel int) error {
	path := filepath.Join(dir, linesFile)
	var cells []cell
	if err := loadJSON(path, &cells); err != nil {
		return err
	}
	type job struct {
		// entry is the situation.
		entry entry
		// source is who to ask.
		source source
	}
	var jobs []job
	for _, e := range situations {
		for _, s := range srcs {
			if _, ok := find(cells, e.Title, s.Key); !ok {
				jobs = append(jobs, job{entry: e, source: s})
			}
		}
	}
	fmt.Fprintf(w, "%d lines to get, %d already saved.\n", len(jobs), len(situations)*len(srcs)-len(jobs))
	var (
		mu     sync.Mutex
		broken []error
	)
	err := each(len(jobs), parallel, func(i int) error {
		j := jobs[i]
		label := "run/" + j.source.Key + "/" + j.entry.Title
		start := time.Now()
		a, err := j.source.Ask(ctx, label, j.entry)
		took := time.Since(start)
		dollars, calls := l.ledger.total(label)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			err = fmt.Errorf("%s, %s: %w", j.source.Key, j.entry.Title, err)
			fmt.Fprintf(w, "FAILED  %v\n", err)
			if ctx.Err() != nil || errors.Is(err, ErrBudget) || errors.Is(err, ErrLedger) ||
				errors.Is(err, claude.ErrAuth) {
				return err
			}
			broken = append(broken, err)
			return nil
		}
		c := cell{
			Situation: j.entry.Title, Source: j.source.Key, Line: a.Line, NoFit: a.NoFit,
			Notes: a.Notes, Seconds: took.Seconds(),
		}
		if a.Detail != nil {
			detail := filepath.Join(dir, resultsDir, j.source.Key+" "+j.entry.Title+".json")
			if err := saveJSON(detail, a.Detail); err != nil {
				return err
			}
		}
		cells = append(cells, c)
		if err := saveJSON(path, cells); err != nil {
			return err
		}
		said := "line saved"
		if c.NoFit {
			said = "found no line worth saying"
		}
		fmt.Fprintf(w, "%s  %s: %s, %d calls, %.0fs, $%.2f, %d notes\n",
			c.Source, c.Situation, said, calls, c.Seconds, dollars, len(c.Notes))
		return nil
	})
	spent, _ := l.ledger.total("")
	fmt.Fprintf(w, "Spent so far, every command on this folder: $%.2f of $%.2f.\n", spent, l.ledger.limit)
	if err != nil {
		return err
	}
	if len(broken) > 0 {
		return fmt.Errorf("%w: %d lines are missing: run it again to get them", ErrUnfinished, len(broken))
	}
	return nil
}
