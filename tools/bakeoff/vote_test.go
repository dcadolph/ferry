package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// testKeys are the letters of the sources.
var testKeys = []string{"A", "B", "C", "D", "E", "F"}

// testReverse is a shuffler that turns the order around.
func testReverse(n int, swap func(i, j int)) {
	for i := range n / 2 {
		swap(i, n-1-i)
	}
}

// saveTestLines saves a line from every source for each situation. A key in noFit has none.
func saveTestLines(t *testing.T, dir string, situations []entry, noFit ...string) {
	t.Helper()
	var cells []cell
	for _, e := range situations {
		for _, key := range testKeys {
			c := cell{Situation: e.Title, Source: key, Line: "line of " + strings.ToLower(key)}
			for _, n := range noFit {
				if n == key {
					c.Line, c.NoFit = "", true
				}
			}
			cells = append(cells, c)
		}
	}
	if err := saveJSON(filepath.Join(dir, linesFile), cells); err != nil {
		t.Fatal(err)
	}
}

// TestRunVote checks a whole sitting: a wrong answer is asked again, stopping keeps what is
// done, and the next sitting goes on from there.
func TestRunVote(t *testing.T) {
	t.Parallel()
	dir, situations := t.TempDir(), testSituations(t, 2)
	saveTestLines(t, dir, situations)
	var out bytes.Buffer
	first := strings.NewReader("1 1 2\n1 2\n7 1 2\nx\n1 2 3\n6\nq\n")
	if err := runVote(first, &out, screen{cols: maxCols}, dir, situations, testKeys, testReverse); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"1. line of f", "6. line of a", "You typed 1 twice.", "Type exactly 3 of the numbers",
		"Use only the numbers 1 to 6.", "1 of 2 are saved",
		"You are talking to the garden committee.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q", want)
		}
	}
	if err := runVote(strings.NewReader("456\n\n"), &out, screen{cols: maxCols}, dir, situations, testKeys, testReverse); err != nil {
		t.Fatal(err)
	}
	var got []ballot
	if err := loadJSON(filepath.Join(dir, votesFile), &got); err != nil {
		t.Fatal(err)
	}
	shown := []string{"F", "E", "D", "C", "B", "A"}
	want := []ballot{
		{Situation: "The pump", Shown: shown, Top: []string{"F", "E", "D"}, Embarrassing: []string{"A"}},
		{Situation: "Flaky tests", Shown: shown, Top: []string{"C", "B", "A"}},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestRunVoteBlind checks that nothing on the screen names a source.
func TestRunVoteBlind(t *testing.T) {
	t.Parallel()
	dir, situations := t.TempDir(), testSituations(t, 1)
	saveTestLines(t, dir, situations)
	var out bytes.Buffer
	if err := runVote(strings.NewReader("1 2 3\n\n"), &out, screen{cols: maxCols}, dir, situations, testKeys, testReverse); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"opus", "fable", "ferry", "source", "prompt"} {
		if strings.Contains(strings.ToLower(out.String()), word) {
			t.Errorf("the screen says %q:\n%s", word, out.String())
		}
	}
}

// TestRunVoteGaps checks situations with fewer than six lines to show.
func TestRunVoteGaps(t *testing.T) {
	t.Parallel()
	situations := testSituations(t, 1)
	dir := t.TempDir()
	saveTestLines(t, dir, situations, "A", "B", "C", "D")
	var out bytes.Buffer
	if err := runVote(strings.NewReader("2 1\n\n"), &out, screen{cols: maxCols}, dir, situations, testKeys, testReverse); err != nil {
		t.Fatal(err)
	}
	if want := "Which 2 would you say? Best first: "; !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, out.String())
	}
	err := runVote(strings.NewReader(""), &out, screen{cols: maxCols}, t.TempDir(), situations, testKeys, testReverse)
	if !errors.Is(err, ErrUnfinished) {
		t.Errorf("no lines yet: got error %v, want %v", err, ErrUnfinished)
	}
}

// TestRunVoteBack checks that going back asks again: from the second question, from the next
// situation, and from the very first question, where there is nothing to go back to.
func TestRunVoteBack(t *testing.T) {
	t.Parallel()
	dir, situations := t.TempDir(), testSituations(t, 2)
	saveTestLines(t, dir, situations)
	var out bytes.Buffer
	in := strings.NewReader("b\n123\nb\n321\n\nb\n654\n1\n123\n\n")
	if err := runVote(in, &out, screen{cols: maxCols}, dir, situations, testKeys, testReverse); err != nil {
		t.Fatal(err)
	}
	var got []ballot
	if err := loadJSON(filepath.Join(dir, votesFile), &got); err != nil {
		t.Fatal(err)
	}
	shown := []string{"F", "E", "D", "C", "B", "A"}
	want := []ballot{
		{Situation: "The pump", Shown: shown, Top: []string{"A", "B", "C"}, Embarrassing: []string{"F"}},
		{Situation: "Flaky tests", Shown: shown, Top: []string{"F", "E", "D"}},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestRunVoteWidth checks that no line runs past the screen, so no word is cut at the edge.
func TestRunVoteWidth(t *testing.T) {
	t.Parallel()
	const cols = 50
	dir, situations := t.TempDir(), testSituations(t, 1)
	saveTestLines(t, dir, situations)
	var out bytes.Buffer
	if err := runVote(strings.NewReader("123\n\n"), &out, screen{cols: cols}, dir, situations, testKeys, testReverse); err != nil {
		t.Fatal(err)
	}
	text, _, _ := strings.Cut(out.String(), "Which 3")
	for line := range strings.SplitSeq(text, "\n") {
		if n := len([]rune(line)); n > cols {
			t.Errorf("line is %d columns, want %d or fewer: %q", n, cols, line)
		}
	}
}
