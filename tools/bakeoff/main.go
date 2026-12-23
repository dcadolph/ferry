// Bakeoff measures ferry against its rivals. It runs the gate and the judge alone on lines
// whose answer is known, gets one line from each of six sources for twelve situations, shows
// them to the owner blind, and scores the answers. The gate, judge, and run commands call
// Claude and cost money, so each needs a spending limit, and the limit covers every command run
// on the same folder.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"
)

// usage says how to run the tool.
const usage = `Usage: bakeoff <command> --dir <folder> [flags]

  gate   Run the gate alone on the yardstick. Needs --yardstick and --limit.
  judge  Run the judge alone on the yardstick. Needs --yardstick and --limit.
  run    Get the lines. Needs --limit, and --old-ferry for source A.
  vote   Judge the lines blind.
  score  Show who won, once every situation is judged.

The folder keeps the lines, the votes, and the spending record.
`

// options holds the command line.
type options struct {
	// dir is the folder the bake-off keeps its files in.
	dir string
	// yardstick is the file of lines whose answer is known.
	yardstick string
	// situations is a file of situations to run in place of the built-in ones, or is empty.
	situations string
	// limit is the most to spend, in dollars, over every command on the folder.
	limit float64
	// oldFerry is the path of a ferry v0.1.1 binary.
	oldFerry string
	// only lists the numbers of the situations to run, or is empty for all.
	only string
	// sources lists the letters of the sources to run, or is empty for all.
	sources string
	// parallel is how many lines to get at once.
	parallel int
}

// main runs the tool and exits with 1 on any error.
func main() {
	if err := bakeoff(context.Background(), os.Args[1:], os.Stdin, os.Stdout, newClaude); err != nil {
		fmt.Fprintln(os.Stderr, "bakeoff:", err)
		os.Exit(1)
	}
}

// bakeoff runs the command in args. A Ctrl-C lets the commands that spend money record the calls
// still running. It ends the others at once.
func bakeoff(ctx context.Context, args []string, in io.Reader, w io.Writer, newClient clientFactory) error {
	if len(args) == 0 {
		return fmt.Errorf("%w:\n%s", ErrUsage, usage)
	}
	name := args[0]
	if !slices.Contains([]string{"gate", "judge", "run", "vote", "score"}, name) {
		return fmt.Errorf("%w: unknown command %q\n%s", ErrUsage, name, usage)
	}
	o, err := parseOptions(name, args[1:], w)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	book, err := openLedger(o.dir, o.limit)
	if err != nil {
		return err
	}
	l := lab{ledger: book, newClient: newClient, oldFerry: o.oldFerry}
	if o.spends(name) {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
	}
	if name == "gate" || name == "judge" {
		text, err := os.ReadFile(o.yardstick)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrStore, err)
		}
		entries, err := parseEntries(string(text))
		if err != nil {
			return err
		}
		if name == "judge" {
			return runJudge(ctx, w, l, o.dir, entries, time.Now())
		}
		return runGate(ctx, w, l, o.dir, entries, time.Now())
	}
	text := situationsText
	if o.situations != "" {
		file, err := os.ReadFile(o.situations)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrStore, err)
		}
		text = string(file)
	}
	situations, err := parseEntries(text)
	if err != nil {
		return err
	}
	srcs := l.sources()
	switch name {
	case "run":
		if situations, srcs, err = o.narrow(situations, srcs); err != nil {
			return err
		}
		return runBake(ctx, w, l, o.dir, situations, srcs, o.parallel)
	case "vote":
		keys := make([]string, len(srcs))
		for i, s := range srcs {
			keys[i] = s.Key
		}
		return runVote(in, w, screenOf(w), o.dir, situations, keys, rand.Shuffle)
	default:
		return runScore(w, o.dir, book, situations, srcs)
	}
}

// parseOptions reads the flags of the command called name and checks the ones it needs.
func parseOptions(name string, args []string, w io.Writer) (options, error) {
	var o options
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(w)
	f.StringVar(&o.dir, "dir", "", "Folder that keeps the bake-off's files.")
	switch name {
	case "gate", "judge":
		f.StringVar(&o.yardstick, "yardstick", "", "File of lines whose answer is known.")
		f.Float64Var(&o.limit, "limit", 0, "Most to spend in dollars, over every command on the folder.")
	case "run":
		f.Float64Var(&o.limit, "limit", 0, "Most to spend in dollars, over every command on the folder.")
		f.StringVar(&o.oldFerry, "old-ferry", "", "Path of a ferry v0.1.1 binary, for source A.")
		f.StringVar(&o.situations, "situations", "", "File of situations to run in place of the built-in ones.")
		f.StringVar(&o.only, "only", "", "Numbers of the situations to run, e.g. 1,2,3. Empty runs all.")
		f.StringVar(&o.sources, "sources", "", "Letters of the sources to run, e.g. B,C. Empty runs all.")
		f.IntVar(&o.parallel, "parallel", 3, "How many lines to get at once.")
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return o, err
		}
		return o, fmt.Errorf("%w: %w", ErrUsage, err)
	}
	switch {
	case f.NArg() > 0:
		return o, fmt.Errorf("%w: unexpected %q", ErrUsage, f.Arg(0))
	case o.dir == "":
		return o, fmt.Errorf("%w: --dir is required", ErrUsage)
	case o.spends(name) && (!(o.limit > 0) || math.IsInf(o.limit, 0)):
		return o, fmt.Errorf("%w: --limit is required: this command spends money", ErrUsage)
	case (name == "gate" || name == "judge") && o.yardstick == "":
		return o, fmt.Errorf("%w: --yardstick is required", ErrUsage)
	case name == "run" && o.parallel < 1:
		return o, fmt.Errorf("%w: --parallel must be at least 1", ErrUsage)
	}
	return o, nil
}

// spends reports whether the command called name calls Claude.
func (options) spends(name string) bool {
	return name == "gate" || name == "judge" || name == "run"
}

// narrow keeps the situations and sources the flags ask for. Source A needs the old binary.
func (o options) narrow(situations []entry, srcs []source) ([]entry, []source, error) {
	if o.only != "" {
		var some []entry
		for word := range strings.SplitSeq(o.only, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(word))
			if err != nil || n < 1 || n > len(situations) {
				return nil, nil, fmt.Errorf("%w: --only takes numbers from 1 to %d, got %q",
					ErrUsage, len(situations), word)
			}
			some = append(some, situations[n-1])
		}
		situations = some
	}
	if o.sources != "" {
		var some []source
		for word := range strings.SplitSeq(o.sources, ",") {
			key := strings.ToUpper(strings.TrimSpace(word))
			i := slices.IndexFunc(srcs, func(s source) bool { return s.Key == key })
			if i < 0 {
				return nil, nil, fmt.Errorf("%w: --sources: no source %q", ErrUsage, word)
			}
			some = append(some, srcs[i])
		}
		srcs = some
	}
	if o.oldFerry == "" && slices.ContainsFunc(srcs, func(s source) bool { return s.Key == "A" }) {
		return nil, nil, fmt.Errorf("%w: source A needs --old-ferry", ErrUsage)
	}
	return situations, srcs, nil
}
