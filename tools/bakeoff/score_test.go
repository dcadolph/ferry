package main

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// testBallots returns twelve ballots. The first n rank top and the rest rank other.
func testBallots(n int, top, other string) []ballot {
	var out []ballot
	for i := range 12 {
		order := top
		if i >= n {
			order = other
		}
		out = append(out, ballot{Situation: fmt.Sprint(i), Top: strings.Split(order, "")})
	}
	return out
}

// TestFight checks who wins when one line, both, or neither is ranked.
func TestFight(t *testing.T) {
	t.Parallel()
	ballots := []ballot{
		{Top: []string{"B", "F", "A"}}, // B wins, both ranked.
		{Top: []string{"F", "A", "D"}}, // F wins, B is not ranked.
		{Top: []string{"D", "A", "B"}}, // B wins, F is not ranked.
		{Top: []string{"A", "D", "E"}}, // Neither.
	}
	if diff := cmp.Diff(duel{Wins: 2, Losses: 1}, fight(ballots, "B", "F")); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestDecide checks the design's rules on both sides of the line, eight of twelve.
func TestDecide(t *testing.T) {
	t.Parallel()
	const (
		keep = "Keep the steps"
		drop = "Drop the steps"
		mix  = "Make the Fable mix the default"
		all  = "Keep all Opus as the default"
	)
	tests := []struct {
		Ballots []ballot
		Bad     map[string]int
		Want    []string
	}{
		{Ballots: testBallots(8, "BFA", "FAD"), Want: []string{keep, all}}, // Test 0: B just makes it.
		{Ballots: testBallots(7, "BFA", "FAD"), Want: []string{drop, all}}, // Test 1: B just misses.
		{Ballots: testBallots(8, "CFB", "FAD"), Want: []string{keep, mix}}, // Test 2: Only C makes it.
		{Ballots: testBallots(7, "CBF", "BCF"), Want: []string{keep, all}}, // Test 3: The mix is close.
		{ // Test 4: One embarrassing line is allowed and two are not.
			Ballots: testBallots(8, "BFA", "FAD"), Bad: map[string]int{"A": 2, "B": 1, "D": 2, "E": 3},
			Want: []string{keep, all, "Not ready, with more than one embarrassing line: D, E."},
		},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := decide(test.Ballots, lab{}.sources(), test.Bad)
			if len(got) != len(test.Want) {
				t.Fatalf("got %q, want %q", got, test.Want)
			}
			for i, want := range test.Want {
				if !strings.HasPrefix(got[i], want) {
					t.Errorf("got %q, want it to start with %q", got[i], want)
				}
			}
		})
	}
}

// TestRunScore checks the table, and that no result shows before every situation is judged.
func TestRunScore(t *testing.T) {
	t.Parallel()
	dir, situations := t.TempDir(), testSituations(t, 2)
	saveTestLines(t, dir, situations, "A")
	ballots := []ballot{
		{Situation: situations[0].Title, Top: []string{"B", "F", "C"}, Embarrassing: []string{"D"}},
		{Situation: situations[1].Title, Top: []string{"F", "B", "E"}},
	}
	path := filepath.Join(dir, votesFile)
	book := newTestLedger(t, dir, 0)
	book.add(charge{Label: "run/B/The pump", Model: opus, Output: 100_000})
	if err := saveJSON(path, ballots[:1]); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runScore(&out, dir, book, situations, lab{}.sources())
	if !errors.Is(err, ErrUnfinished) || out.Len() > 0 {
		t.Errorf("half judged: got error %v and output %q", err, out.String())
	}
	if err := saveJSON(path, ballots); err != nil {
		t.Fatal(err)
	}
	if err := runScore(&out, dir, book, situations, lab{}.sources()); err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	for line := range strings.Lines(out.String()) {
		if f := strings.Fields(line); len(f) > 5 && f[1] != "against" {
			rows[f[0]] = strings.Join(f[1:6], " ")
		}
	}
	for key, want := range map[string]string{
		"A": "0 0 0 2 $0.00", "B": "1 2 0 0 $1.00", "D": "0 0 1 0 $0.00", "F": "1 2 0 0 $0.00",
	} {
		if rows[key] != want {
			t.Errorf("row %s is %q, want %q:\n%s", key, rows[key], want, out.String())
		}
	}
	if want := "B against F: 1 won, 1 lost, 0 with neither ranked."; !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q", want)
	}
	if strings.Contains(out.String(), "against A:") {
		t.Errorf("source A was scored:\n%s", out.String())
	}
}
