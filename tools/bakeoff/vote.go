package main

import (
	"bufio"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// podium is how many lines the owner puts in order.
const podium = 3

// ballot is the owner's answer for one situation.
type ballot struct {
	// Situation is the title of the situation.
	Situation string `json:"situation"`
	// Shown lists the sources in the order their lines were shown.
	Shown []string `json:"shown"`
	// Top lists the sources of the best lines, best first.
	Top []string `json:"top"`
	// Embarrassing lists the sources of the lines the owner would not want to be heard saying.
	Embarrassing []string `json:"embarrassing"`
}

// shuffler puts n things in random order through swap, like rand.Shuffle.
type shuffler func(n int, swap func(i, j int))

// runVote shows the owner one situation at a time with its lines in random order and no labels,
// and saves each answer in dir before the next. Situations already answered are skipped. An
// empty input or a "q" stops, and the next run picks up from there.
func runVote(in io.Reader, w io.Writer, dir string, situations []entry, keys []string, mix shuffler) error {
	var (
		cells   []cell
		ballots []ballot
	)
	if err := loadJSON(filepath.Join(dir, linesFile), &cells); err != nil {
		return err
	}
	path := filepath.Join(dir, votesFile)
	if err := loadJSON(path, &ballots); err != nil {
		return err
	}
	answers := bufio.NewScanner(in)
	for i, e := range situations {
		if slices.ContainsFunc(ballots, func(b ballot) bool { return b.Situation == e.Title }) {
			continue
		}
		shown, err := lineup(cells, e, keys)
		if err != nil {
			return err
		}
		mix(len(shown), func(a, b int) { shown[a], shown[b] = shown[b], shown[a] })
		fmt.Fprintf(w, "\n%d of %d: %s\n\n%s\n\nYou are saying it to %s.\n\n",
			i+1, len(situations), e.Title, e.Situation, e.Audience)
		for n, c := range shown {
			fmt.Fprintf(w, "%d. %s\n\n", n+1, c.Line)
		}
		want := min(podium, len(shown))
		top, ok := choose(answers, w, len(shown), want,
			fmt.Sprintf("Your top %d, best first, e.g. %s: ", want, example(want)))
		if !ok {
			return stopped(w, len(ballots), len(situations))
		}
		bad, ok := choose(answers, w, len(shown), 0,
			"Any you would be embarrassed to say? Numbers, or Enter for none: ")
		if !ok {
			return stopped(w, len(ballots), len(situations))
		}
		b := ballot{Situation: e.Title}
		for _, c := range shown {
			b.Shown = append(b.Shown, c.Source)
		}
		for _, n := range top {
			b.Top = append(b.Top, shown[n].Source)
		}
		for _, n := range bad {
			b.Embarrassing = append(b.Embarrassing, shown[n].Source)
		}
		ballots = append(ballots, b)
		if err := saveJSON(path, ballots); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "\nAll %d are answered.\n", len(situations))
	return answers.Err()
}

// lineup returns the lines to show for e. It leaves out a source that found nothing worth
// saying and fails when a source has not been asked yet.
func lineup(cells []cell, e entry, keys []string) ([]cell, error) {
	var out []cell
	for _, key := range keys {
		c, ok := find(cells, e.Title, key)
		if !ok {
			return nil, fmt.Errorf("%w: %s has no line from every source yet", ErrUnfinished, e.Title)
		}
		if !c.NoFit {
			out = append(out, c)
		}
	}
	return out, nil
}

// stopped tells the owner their answers are kept.
func stopped(w io.Writer, done, all int) error {
	fmt.Fprintf(w, "\nStopped. %d of %d are saved.\n", done, all)
	return nil
}

// choose asks for numbers between 1 and n until it gets an answer it can use, and returns them
// counting from 0. It wants exactly want different numbers, or any count when want is 0. It
// returns false when the input ends or the answer is "q".
func choose(answers *bufio.Scanner, w io.Writer, n, want int, prompt string) ([]int, bool) {
	for {
		fmt.Fprint(w, prompt)
		if !answers.Scan() {
			return nil, false
		}
		text := strings.TrimSpace(answers.Text())
		if strings.EqualFold(text, "q") {
			return nil, false
		}
		picked, err := parsePicks(text, n, want)
		if err == nil {
			return picked, true
		}
		fmt.Fprintf(w, "%v. Try again, or q to stop.\n", err)
	}
}

// parsePicks reads numbers between 1 and n, split by spaces or commas, and returns them counting
// from 0. It wants exactly want of them, or any count when want is 0.
func parsePicks(text string, n, want int) ([]int, error) {
	var out []int
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == ',' }) {
		v, err := strconv.Atoi(word)
		if err != nil || v < 1 || v > n {
			return nil, fmt.Errorf("%q is not a number from 1 to %d", word, n)
		}
		if slices.Contains(out, v-1) {
			return nil, fmt.Errorf("%d is there twice", v)
		}
		out = append(out, v-1)
	}
	if want > 0 && len(out) != want {
		return nil, fmt.Errorf("that is %d, and it takes %d", len(out), want)
	}
	return out, nil
}

// example returns a sample answer of n numbers.
func example(n int) string {
	return strings.Join([]string{"3", "2", "1"}[podium-n:], " ")
}
