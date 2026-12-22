package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/zap"
)

// TestCost checks the price of a call on each model, a million tokens of each kind at a time.
func TestCost(t *testing.T) {
	t.Parallel()
	const m = 1_000_000
	tests := []struct {
		In         charge
		WantResult float64
	}{{ // Test 0: Opus, every kind of token.
		In: charge{Model: opus, Input: m, CacheWrite: m, CacheRead: m, Output: m}, WantResult: 29.20,
	}, { // Test 1: Fable costs twice as much outside the cache reads.
		In: charge{Model: fable, Input: m, CacheWrite: m, CacheRead: m, Output: m}, WantResult: 58.20,
	}, { // Test 2: The old ferry's one measured run, which was put at 42 cents.
		In: charge{Model: oldModel, Input: 17759, Output: 17478}, WantResult: 0.420596,
	}, { // Test 3: An unknown model is never priced below a known one.
		In: charge{Model: "claude-next", Input: m, CacheWrite: m, CacheRead: m, Output: m}, WantResult: 73.50,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := test.In.cost(); math.Abs(got-test.WantResult) > 1e-9 {
				t.Errorf("got $%f, want $%f", got, test.WantResult)
			}
		})
	}
}

// TestLedgerKeeps checks that spending carries over to the next command on the folder and still
// counts against the limit there.
func TestLedgerKeeps(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first := newTestLedger(t, dir, 10)
	first.add(charge{Label: "run/B/x", Model: opus, Output: 100_000})
	first.add(charge{Label: "gate/x", Model: opus, Output: 50_000})
	second := newTestLedger(t, dir, 3.5)
	if dollars, calls := second.total(""); math.Abs(dollars-3) > 1e-9 || calls != 2 {
		t.Errorf("got $%f in %d calls, want $3 in 2", dollars, calls)
	}
	if dollars, calls := second.total("run/B/"); math.Abs(dollars-2) > 1e-9 || calls != 1 {
		t.Errorf("got $%f in %d calls for B, want $2 in 1", dollars, calls)
	}
	if _, err := second.hold(0.75); !errors.Is(err, ErrBudget) {
		t.Errorf("got error %v, want %v", err, ErrBudget)
	}
	if _, err := second.hold(0.25); err != nil {
		t.Errorf("a call that fits was refused: %v", err)
	}
}

// TestLedgerWaits checks that a call waits for money tied up in a running one, then goes ahead
// or is refused by what that one cost.
func TestLedgerWaits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Output int64
		Want   error
	}{
		{Output: 1000, Want: nil},         // Test 0: The running call was cheap.
		{Output: 40_000, Want: ErrBudget}, // Test 1: The running call took the money.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			l := newTestLedger(t, t.TempDir(), 1)
			release, err := l.hold(0.75)
			if err != nil {
				t.Fatalf("first hold: %v", err)
			}
			got := make(chan error, 1)
			go func() {
				_, err := l.hold(0.75)
				got <- err
			}()
			select {
			case err := <-got:
				t.Fatalf("the second call did not wait: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			l.add(charge{Model: opus, Output: test.Output})
			release()
			release()
			if err := <-got; !errors.Is(err, test.Want) {
				t.Errorf("got error %v, want %v", err, test.Want)
			}
		})
	}
}

// TestLedgerCannotWrite checks that spending ends when it can no longer be recorded.
func TestLedgerCannotWrite(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	l := newTestLedger(t, dir, 10)
	if err := os.Mkdir(filepath.Join(dir, ledgerFile), 0o750); err != nil {
		t.Fatal(err)
	}
	l.add(charge{Model: opus, Output: 1})
	if _, err := l.hold(0.01); !errors.Is(err, ErrLedger) {
		t.Errorf("got error %v, want %v", err, ErrLedger)
	}
}

// TestLedgerCore checks which of the client's log lines cost money.
func TestLedgerCore(t *testing.T) {
	t.Parallel()
	l := newTestLedger(t, t.TempDir(), 10)
	log := zap.New(ledgerCore{ledger: l, label: "gate/x"})
	log.Debug("model call", zap.String("step", "gate"), zap.String("model", opus),
		zap.Int64("input_tokens", 1000), zap.Int64("cache_write_tokens", 200),
		zap.Int64("cache_read_tokens", 300), zap.Int64("output_tokens", 400))
	log.Debug("model call timed out", zap.String("step", "scout"), zap.String("model", fable))
	log.Debug("model call failed", zap.String("model", opus))
	if len(l.charges) != 2 {
		t.Fatalf("got %d charges, want 2: %+v", len(l.charges), l.charges)
	}
	if got := l.charges[0]; got.Input != 1000 || got.CacheWrite != 200 || got.CacheRead != 300 ||
		got.Output != 400 || got.Label != "gate/x" || got.Step != "gate" {
		t.Errorf("wrong charge: %+v", got)
	}
	if got := l.charges[1]; !got.Guess || math.Abs(got.Dollars-0.64) > 1e-9 {
		t.Errorf("a timeout should cost a full reply, $0.64: %+v", got)
	}
}
