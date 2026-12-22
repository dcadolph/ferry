package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dcadolph/ferry/internal/claude"
)

// testSource returns a source that answers through f and counts its calls in n.
func testSource(key string, n *atomic.Int32, f func(e entry) (answer, error)) source {
	return source{Key: key, About: "source " + key,
		Ask: func(_ context.Context, _ string, e entry) (answer, error) {
			n.Add(1)
			return f(e)
		}}
}

// testCells reads the saved lines in dir.
func testCells(t *testing.T, dir string) []cell {
	t.Helper()
	var cells []cell
	if err := loadJSON(filepath.Join(dir, linesFile), &cells); err != nil {
		t.Fatal(err)
	}
	return cells
}

// TestRunBakeResumes checks that a source that breaks does not stop the others, and that the
// next run asks only for what is missing. Nothing printed may give a line or a note away.
func TestRunBakeResumes(t *testing.T) {
	t.Parallel()
	l, dir := newTestLab(t, &testClaude{}, 100)
	var good, flaky atomic.Int32
	srcs := []source{
		testSource("B", &good, func(entry) (answer, error) {
			return answer{Line: "secret line", Notes: []string{"secret note"}, Detail: "work"}, nil
		}),
		testSource("D", &flaky, func(entry) (answer, error) {
			if flaky.Load() == 1 {
				return answer{}, errors.New("overloaded")
			}
			return answer{NoFit: true}, nil
		}),
	}
	situations := testSituations(t, 2)
	var out bytes.Buffer
	if err := runBake(t.Context(), &out, l, dir, situations, srcs, 1); !errors.Is(err, ErrUnfinished) {
		t.Errorf("first run: got error %v, want %v", err, ErrUnfinished)
	}
	if got := len(testCells(t, dir)); got != 3 {
		t.Errorf("first run saved %d lines, want 3", got)
	}
	if err := runBake(t.Context(), &out, l, dir, situations, srcs, 1); err != nil {
		t.Errorf("second run: %v", err)
	}
	if got := len(testCells(t, dir)); got != 4 || good.Load() != 2 || flaky.Load() != 3 {
		t.Errorf("saved %d lines after %d and %d calls, want 4 after 2 and 3", got, good.Load(), flaky.Load())
	}
	if strings.Contains(out.String(), "secret") {
		t.Errorf("the output gives a line away:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, resultsDir, "B The pump.json")); err != nil {
		t.Errorf("the work behind a line is not saved: %v", err)
	}
}

// TestRunBakeStops checks that a spent limit or a bad credential ends the run at once.
func TestRunBakeStops(t *testing.T) {
	t.Parallel()
	for _, stop := range []error{ErrBudget, ErrLedger, claude.ErrAuth} {
		t.Run(stop.Error(), func(t *testing.T) {
			t.Parallel()
			l, dir := newTestLab(t, &testClaude{}, 100)
			var n atomic.Int32
			srcs := []source{testSource("B", &n, func(entry) (answer, error) { return answer{}, stop })}
			err := runBake(t.Context(), &bytes.Buffer{}, l, dir, testSituations(t, 5), srcs, 1)
			if !errors.Is(err, stop) || n.Load() != 1 {
				t.Errorf("got error %v after %d calls, want %v after 1", err, n.Load(), stop)
			}
		})
	}
}
