package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"go.uber.org/zap/zapcore"

	"github.com/dcadolph/ferry/internal/claude"
)

// Log messages the Claude client writes, one for each request.
const (
	// msgCall is the message of a request that got a reply, with its token counts.
	msgCall = "model call"
	// msgTimeout is the message of a request that ran out of time, with no counts.
	msgTimeout = "model call timed out"
)

// price is what a model costs, in dollars for a million tokens.
type price struct {
	// Input is the price of input tokens outside the cache.
	Input float64
	// CacheWrite is the price of input tokens written to the five minute cache.
	CacheWrite float64
	// CacheRead is the price of input tokens read from the cache.
	CacheRead float64
	// Output is the price of output tokens, thinking included.
	Output float64
}

// priceOf returns the price of model, from Anthropic's pricing page on 2026-12-22. A model it
// does not know is priced as the dearest one it does, so the record never runs low.
func priceOf(model string) price {
	switch model {
	case "claude-opus-5-6", "claude-opus-5-5":
		return price{Input: 4, CacheWrite: 5, CacheRead: 0.20, Output: 20}
	case "claude-fable-5-2":
		return price{Input: 8, CacheWrite: 10, CacheRead: 0.20, Output: 40}
	default:
		return price{Input: 10, CacheWrite: 12.50, CacheRead: 1, Output: 50}
	}
}

// charge is one model call in the spending record.
type charge struct {
	// Label says what the call was for: the command, the source, and the situation.
	Label string `json:"label"`
	// Step is the engine step, or the name of a single call.
	Step string `json:"step"`
	// Model is the model that answered.
	Model string `json:"model"`
	// Input is the count of input tokens outside the cache.
	Input int64 `json:"input_tokens"`
	// CacheWrite is the count of input tokens written to the cache.
	CacheWrite int64 `json:"cache_write_tokens"`
	// CacheRead is the count of input tokens read from the cache.
	CacheRead int64 `json:"cache_read_tokens"`
	// Output is the count of output tokens.
	Output int64 `json:"output_tokens"`
	// Guess reports that the call timed out, so the output count is the most it could be.
	Guess bool `json:"guess,omitempty"`
	// Dollars is the price of the call.
	Dollars float64 `json:"dollars"`
}

// cost returns what c costs at its model's price.
func (c charge) cost() float64 {
	const million = 1_000_000
	p := priceOf(c.Model)
	return (float64(c.Input)*p.Input + float64(c.CacheWrite)*p.CacheWrite +
		float64(c.CacheRead)*p.CacheRead + float64(c.Output)*p.Output) / million
}

// ledger records what every model call cost and refuses the call that could pass the limit. The
// record is a file, so the limit covers every command run on the same folder.
type ledger struct {
	// path is the file the charges are appended to.
	path string
	// limit is the most that may be spent, in dollars.
	limit float64
	// mu guards the fields below.
	mu sync.Mutex
	// freed wakes the calls that wait for a hold to end.
	freed *sync.Cond
	// charges lists every call so far, earlier commands included.
	charges []charge
	// spent is the sum of charges.
	spent float64
	// held is set aside for calls still running.
	held float64
	// err is the first failure to write the record, which ends all spending.
	err error
}

// openLedger reads the record in dir, when there is one, and returns a ledger that stops at
// limit dollars.
func openLedger(dir string, limit float64) (*ledger, error) {
	l := &ledger{path: filepath.Join(dir, ledgerFile), limit: limit}
	l.freed = sync.NewCond(&l.mu)
	f, err := os.Open(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrLedger, err)
		}
		return l, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLedger, err)
	}
	defer func() { _ = f.Close() }()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var c charge
		if err := json.Unmarshal(lines.Bytes(), &c); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrLedger, l.path, err)
		}
		l.charges = append(l.charges, c)
		l.spent += c.Dollars
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLedger, err)
	}
	return l, nil
}

// hold sets dollars aside for a call about to start and returns the function that gives them
// back once the call is recorded. When the money is only tied up in other calls, it waits for
// them. It returns ErrBudget when the limit leaves no room.
func (l *ledger) hold(dollars float64) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for l.err == nil && l.spent+l.held+dollars > l.limit {
		if l.held == 0 {
			return nil, fmt.Errorf("%w: $%.2f of $%.2f is spent and the next call could cost $%.2f",
				ErrBudget, l.spent, l.limit, dollars)
		}
		l.freed.Wait()
	}
	if l.err != nil {
		return nil, l.err
	}
	l.held += dollars
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.held -= dollars
			// Holds are whole amounts added and taken back, so dust left by the arithmetic must
			// not look like a call still running.
			if l.held < 0.001 {
				l.held = 0
			}
			l.freed.Broadcast()
		})
	}, nil
}

// add prices c and appends it to the record.
func (l *ledger) add(c charge) {
	c.Dollars = c.cost()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.charges = append(l.charges, c)
	l.spent += c.Dollars
	if err := appendLine(l.path, c); err != nil && l.err == nil {
		l.err = fmt.Errorf("%w: %w", ErrLedger, err)
	}
}

// total returns the dollars and the calls recorded under labels that start with prefix.
func (l *ledger) total(prefix string) (dollars float64, calls int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.charges {
		if strings.HasPrefix(c.Label, prefix) {
			dollars += c.Dollars
			calls++
		}
	}
	return dollars, calls
}

// appendLine adds v to the file at path as one line of JSON.
func appendLine(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

// chargeFrom reads the charge out of one of the Claude client's log lines. It returns false for
// a line that is not a call that cost something. A call that timed out may still be billed, so
// it is charged the most output it could have had.
func chargeFrom(label, message string, fields map[string]any) (charge, bool) {
	c := charge{Label: label}
	c.Step, _ = fields["step"].(string)
	c.Model, _ = fields["model"].(string)
	switch message {
	case msgCall:
		c.Input = count(fields["input_tokens"])
		c.CacheWrite = count(fields["cache_write_tokens"])
		c.CacheRead = count(fields["cache_read_tokens"])
		c.Output = count(fields["output_tokens"])
	case msgTimeout:
		c.Output, c.Guess = claude.DefaultMaxTokens, true
	default:
		return charge{}, false
	}
	return c, true
}

// count returns v as a token count. A count is an int64 straight from the logger and a float64
// once it has been through JSON.
func count(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case float64:
		return int64(n)
	default:
		return 0
	}
}

// ledgerCore is a log core that turns the Claude client's lines into charges. The client reports
// token counts nowhere else.
type ledgerCore struct {
	// ledger takes the charges.
	ledger *ledger
	// label is what the calls are for.
	label string
}

// Enabled reports that every level is wanted, since the client logs at debug.
func (ledgerCore) Enabled(zapcore.Level) bool { return true }

// With returns k unchanged. The client puts every field on the line itself.
func (k ledgerCore) With([]zapcore.Field) zapcore.Core { return k }

// Check adds k to the cores that write ent.
func (k ledgerCore) Check(ent zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	return ce.AddCore(ent, k)
}

// Write records the charge ent holds, when it holds one.
func (k ledgerCore) Write(ent zapcore.Entry, fields []zapcore.Field) error {
	enc := zapcore.NewMapObjectEncoder()
	for _, f := range fields {
		f.AddTo(enc)
	}
	if c, ok := chargeFrom(k.label, ent.Message, enc.Fields); ok {
		k.ledger.add(c)
	}
	return nil
}

// Sync does nothing, since every charge is written at once.
func (ledgerCore) Sync() error { return nil }
