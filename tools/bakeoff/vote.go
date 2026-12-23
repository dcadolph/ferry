package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/term"

	"github.com/dcadolph/ferry/internal/render"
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

// voteHelp explains the vote once, before the first situation.
const voteHelp = "Each screen has a situation and a few lines someone could say about it. " +
	"For each one, pick the lines you would really say, then the ones you would hate to say.\n\n" +
	"Every answer is saved. Type b to go back one step, or q to stop and finish later."

// maxCols is the widest the vote prints, so long lines stay easy to read.
const maxCols = 80

// screen says how the vote prints.
type screen struct {
	// cols is the widest a line may run, in columns.
	cols int
	// clear is set to start each situation on an empty screen.
	clear bool
}

// screenOf returns the screen for w: the terminal's width up to maxCols, cleared between
// situations, or plain text at maxCols when w is not a terminal.
func screenOf(w io.Writer) screen {
	f, ok := w.(*os.File)
	if !ok {
		return screen{cols: maxCols}
	}
	cols, _, err := term.GetSize(int(f.Fd()))
	if err != nil || cols < 1 {
		return screen{cols: maxCols}
	}
	return screen{cols: min(cols, maxCols), clear: true}
}

// move is what the owner wants after a question.
type move int

const (
	// moveOn goes to the next question.
	moveOn move = iota
	// moveBack returns to the question before.
	moveBack
	// moveStop ends the sitting.
	moveStop
)

// runVote shows the owner one situation at a time with its lines in random order and no labels,
// and saves each answer in dir before the next. Situations already answered are skipped. A "b"
// goes back a step, and from a new situation it drops the last saved answer and asks again. An
// empty input or a "q" stops, and the next run picks up from there.
func runVote(in io.Reader, w io.Writer, sc screen, dir string, situations []entry, keys []string, mix shuffler) error {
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
	help := len(ballots) == 0
	for {
		i := slices.IndexFunc(situations, func(e entry) bool {
			return !slices.ContainsFunc(ballots, func(b ballot) bool { return b.Situation == e.Title })
		})
		if i < 0 {
			break
		}
		shown, err := lineup(cells, situations[i], keys)
		if err != nil {
			return err
		}
		mix(len(shown), func(a, b int) { shown[a], shown[b] = shown[b], shown[a] })
		if sc.clear {
			fmt.Fprint(w, "\033[H\033[2J")
		}
		if help {
			fmt.Fprintf(w, "\n%s\n", render.Wrap(voteHelp, sc.cols))
			help = false
		}
		show(w, sc, fmt.Sprintf("%d of %d", i+1, len(situations)), situations[i], shown)
		b, next := poll(answers, w, situations[i].Title, shown)
		switch next {
		case moveStop:
			fmt.Fprintf(w, "\nStopped. %d of %d are saved. Run the same command to go on.\n",
				len(ballots), len(situations))
			return answers.Err()
		case moveBack:
			if len(ballots) == 0 {
				continue
			}
			ballots = ballots[:len(ballots)-1]
		default:
			ballots = append(ballots, b)
		}
		if err := saveJSON(path, ballots); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "\nAll %d are answered. You are done.\n", len(situations))
	return nil
}

// show prints situation e and its numbered lines. The text of a line is indented past its number.
func show(w io.Writer, sc screen, place string, e entry, shown []cell) {
	fmt.Fprintf(w, "\n%s: %s\n\n%s\n\n%s\n\n", place, e.Title, render.Wrap(e.Situation, sc.cols),
		render.Wrap("You are talking to "+e.Audience+". You could say:", sc.cols))
	for n, c := range shown {
		text := strings.ReplaceAll(render.Wrap(c.Line, max(sc.cols-5, 1)), "\n", "\n     ")
		fmt.Fprintf(w, "  %d. %s\n\n", n+1, text)
	}
}

// poll puts both questions about the lines in shown and returns the answers as a ballot. Going
// back from the second question asks the first again.
func poll(answers *bufio.Scanner, w io.Writer, title string, shown []cell) (ballot, move) {
	want := min(podium, len(shown))
	first := fmt.Sprintf("Which %d would you say? Best first: ", want)
	if want == 1 {
		first = "Only one line here. Type 1 to go on: "
	}
	for {
		top, next := choose(answers, w, len(shown), want, first)
		if next != moveOn {
			return ballot{}, next
		}
		bad, next := choose(answers, w, len(shown), 0, "Which would you hate to say? Enter for none: ")
		if next == moveStop {
			return ballot{}, next
		}
		if next == moveBack {
			continue
		}
		b := ballot{Situation: title}
		for _, c := range shown {
			b.Shown = append(b.Shown, c.Source)
		}
		for _, n := range top {
			b.Top = append(b.Top, shown[n].Source)
		}
		for _, n := range bad {
			b.Embarrassing = append(b.Embarrassing, shown[n].Source)
		}
		return b, moveOn
	}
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

// choose asks for numbers between 1 and n until it gets an answer it can use, and returns them
// counting from 0. It wants exactly want different numbers, or any count when want is 0. The
// move says whether the owner answered, asked to go back, or stopped.
func choose(answers *bufio.Scanner, w io.Writer, n, want int, prompt string) ([]int, move) {
	for {
		fmt.Fprint(w, prompt)
		if !answers.Scan() {
			return nil, moveStop
		}
		text := strings.ToLower(strings.TrimSpace(answers.Text()))
		switch text {
		case "q":
			return nil, moveStop
		case "b":
			return nil, moveBack
		}
		picked, problem := parsePicks(text, n, want)
		if problem == "" {
			return picked, moveOn
		}
		fmt.Fprintln(w, problem)
	}
}

// parsePicks reads single digits between 1 and n and returns them counting from 0. Spaces and
// commas between them are optional. It wants exactly want of them, or any count when want is 0.
// When it cannot use the text it returns what to tell the owner instead.
func parsePicks(text string, n, want int) ([]int, string) {
	var out []int
	for _, r := range text {
		if r == ' ' || r == ',' {
			continue
		}
		v := int(r - '0')
		if v < 1 || v > n {
			return nil, fmt.Sprintf("Use only the numbers 1 to %d.", n)
		}
		if slices.Contains(out, v-1) {
			return nil, fmt.Sprintf("You typed %d twice.", v)
		}
		out = append(out, v-1)
	}
	if want > 0 && len(out) != want {
		return nil, fmt.Sprintf("Type exactly %d of the numbers, best first.", want)
	}
	return out, ""
}
