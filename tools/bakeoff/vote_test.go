package main

import (
	"bytes"
	"errors"
	"fmt"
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
	if err := runVote(first, &out, dir, situations, testKeys, testReverse); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"1. line of f", "6. line of a", "1 is there twice", "that is 2, and it takes 3",
		`"7" is not a number from 1 to 6`, `"x" is not a number`, "1 of 2 are saved",
		"You are saying it to the garden committee.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q", want)
		}
	}
	if err := runVote(strings.NewReader("4,5,6\n\n"), &out, dir, situations, testKeys, testReverse); err != nil {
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
	if err := runVote(strings.NewReader("1 2 3\n\n"), &out, dir, situations, testKeys, testReverse); err != nil {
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
	if err := runVote(strings.NewReader("2 1\n\n"), &out, dir, situations, testKeys, testReverse); err != nil {
		t.Fatal(err)
	}
	if want := "Your top 2, best first, e.g. 2 1: "; !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, out.String())
	}
	err := runVote(strings.NewReader(""), &out, t.TempDir(), situations, testKeys, testReverse)
	if !errors.Is(err, ErrUnfinished) {
		t.Errorf("no lines yet: got error %v, want %v", err, ErrUnfinished)
	}
}

// TestExample checks that a sample answer only uses numbers on the screen.
func TestExample(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{1: "1", 2: "2 1", 3: "3 2 1"} {
		t.Run(fmt.Sprintf("%d lines", n), func(t *testing.T) {
			t.Parallel()
			if got := example(n); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}
