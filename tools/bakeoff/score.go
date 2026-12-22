package main

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
)

// duel counts how often one source beat another.
type duel struct {
	// Wins is how many situations the first source won.
	Wins int
	// Losses is how many the second source won.
	Losses int
}

// fight counts the situations where a beat b and the other way around. A line the owner ranked
// beats one they did not. Two lines they did not rank count for neither.
func fight(ballots []ballot, a, b string) duel {
	var d duel
	for _, v := range ballots {
		switch ra, rb := rank(v, a), rank(v, b); {
		case ra < rb:
			d.Wins++
		case rb < ra:
			d.Losses++
		}
	}
	return d
}

// rank returns the place of source key on v, counting from 0. Every line the owner left out
// shares the place after the last.
func rank(v ballot, key string) int {
	if i := slices.Index(v.Top, key); i >= 0 {
		return i
	}
	return podium
}

// runScore prints how the sources did and what the design's rules make of it. It refuses until
// every situation is answered, because the result would tell the owner which source is which.
func runScore(w io.Writer, dir string, l *ledger, situations []entry, srcs []source) error {
	var (
		cells   []cell
		ballots []ballot
	)
	if err := loadJSON(filepath.Join(dir, linesFile), &cells); err != nil {
		return err
	}
	if err := loadJSON(filepath.Join(dir, votesFile), &ballots); err != nil {
		return err
	}
	if len(ballots) < len(situations) {
		return fmt.Errorf("%w: %d of %d situations are answered", ErrUnfinished,
			len(ballots), len(situations))
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Source\tFirst\tTop 3\tEmbarrassing\tNo line\tCost a line\tWhat it is")
	bad := map[string]int{}
	for _, s := range srcs {
		var first, top, none int
		for _, v := range ballots {
			switch r := rank(v, s.Key); {
			case r == 0:
				first++
				top++
			case r < podium:
				top++
			}
			if slices.Contains(v.Embarrassing, s.Key) {
				bad[s.Key]++
			}
			if c, ok := find(cells, v.Situation, s.Key); ok && c.NoFit {
				none++
			}
		}
		dollars, _ := l.total("run/" + s.Key + "/")
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t$%.2f\t%s\n", s.Key, first, top, bad[s.Key], none,
			dollars/float64(len(ballots)), s.About)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w)
	for _, pair := range [][2]string{{"B", "F"}, {"C", "F"}, {"C", "B"}} {
		d := fight(ballots, pair[0], pair[1])
		fmt.Fprintf(w, "%s against %s: %d won, %d lost, %d with neither ranked.\n",
			pair[0], pair[1], d.Wins, d.Losses, len(ballots)-d.Wins-d.Losses)
	}
	fmt.Fprintln(w, "Source A is a reference only: its length gives it away.")
	fmt.Fprintln(w)
	for _, line := range decide(ballots, srcs, bad) {
		fmt.Fprintln(w, line)
	}
	return nil
}

// atLeast returns the smallest whole count that is no less than num/den of n.
func atLeast(n, num, den int) int {
	return (n*num + den - 1) / den
}

// decide applies the design's rules. A win means eight of twelve, and the same share of any
// other count. Anything closer goes to the cheaper choice. Source A is left out, since its length
// tells the owner which line it is.
func decide(ballots []ballot, srcs []source, bad map[string]int) []string {
	need := atLeast(len(ballots), 2, 3)
	var out []string
	b, c := fight(ballots, "B", "F").Wins, fight(ballots, "C", "F").Wins
	if b >= need || c >= need {
		out = append(out, fmt.Sprintf(
			"Keep the steps: new ferry beat the single call in %d of %d, and it needed %d.",
			max(b, c), len(ballots), need))
	} else {
		out = append(out, fmt.Sprintf(
			"Drop the steps: new ferry beat the single call in only %d of %d, and it needed %d. "+
				"Ship the single call followed by the gate.", max(b, c), len(ballots), need))
	}
	if wins := fight(ballots, "C", "B").Wins; wins >= need {
		out = append(out, fmt.Sprintf("Make the Fable mix the default: it beat all Opus in %d of %d.",
			wins, len(ballots)))
	} else {
		out = append(out, fmt.Sprintf("Keep all Opus as the default: the Fable mix beat it in only %d of %d.",
			wins, len(ballots)))
	}
	var unready []string
	for _, s := range srcs {
		if s.Key != "A" && bad[s.Key] > 1 {
			unready = append(unready, s.Key)
		}
	}
	if len(unready) > 0 {
		out = append(out, "Not ready, with more than one embarrassing line: "+strings.Join(unready, ", ")+".")
	}
	return out
}
