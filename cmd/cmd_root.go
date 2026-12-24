package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/spf13/cobra"
	"go.uber.org/zap"

	"github.com/dcadolph/ferry/cmd/config"
	"github.com/dcadolph/ferry/internal/claude"
	"github.com/dcadolph/ferry/internal/engine"
	"github.com/dcadolph/ferry/internal/jsonutil"
	"github.com/dcadolph/ferry/internal/logutil"
	"github.com/dcadolph/ferry/internal/render"
	"github.com/dcadolph/ferry/internal/util"
)

// longHelp is the root command's help text.
const longHelp = `ferry turns a plain summary of a messy situation into a line you can say out
loud, one that changes how your listener sees it. You get a comparison first,
with the plain version beside it. When no comparison holds up, you get the plain
version and ferry says so.

Give the summary as arguments, with --file, or on stdin. Quote it so the shell
keeps it in one piece. Every argument is summary text, so ferry has no
subcommands. ferry works out what people are doing and what that undoes. It
says so plainly in two lines, and drafts comparisons from up to four scenes of
people doing the same thing. It checks that a stranger can tell what each line
is about and that none leads to a wrong conclusion, ranks what passes, and
sharpens the best three. It prints them with the one to say last, along with
where a listener would push back.

Your summary is sent to Claude. Remove names, company names, and other specifics
from day-job material first. ferry does not scrub anything itself.

Every flag can also be set in the environment as FERRY_<FLAG>, e.g.
FERRY_AUDIENCE or FERRY_LOG_LEVEL. A flag on the command line wins over the
environment.`

// completerFactory builds the model client for one run from the client options. Tests pass a
// factory that returns a mock, so a full run needs no network.
type completerFactory func(opts claude.Options) (engine.Completer, error)

// newClaudeCompleter is the production completerFactory. It returns a Claude client.
func newClaudeCompleter(opts claude.Options) (engine.Completer, error) {
	c, err := claude.New(opts)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// terminalFunc reports whether v, one of the command's streams, is an interactive terminal.
// Tests pass their own, so a run can act as if it had one.
type terminalFunc func(v any) bool

// rootCmd builds the ferry root command. It has no subcommands, so no word of a summary can be
// read as a command, and it prints the version with --version. newCompleter builds the model
// client for each run, and terminal decides whether a stream gets prompts and progress lines.
func rootCmd(newCompleter completerFactory, terminal terminalFunc) *cobra.Command {
	if newCompleter == nil {
		panic("rootCmd: completer factory required")
	}
	if terminal == nil {
		panic("rootCmd: terminal function required")
	}
	cmd := &cobra.Command{
		Use:           "ferry [flags] [summary...]",
		Short:         "Turn a messy situation into a line you can say out loud.",
		Long:          longHelp,
		Version:       resolveVersion(),
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRoot(cmd, args, newCompleter, terminal)
		},
	}
	cmd.SetVersionTemplate("{{.Version}}\n")
	cmd.CompletionOptions.DisableDefaultCmd = true
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return fmt.Errorf("%w: %w", ErrUsage, err)
	})
	f := cmd.Flags()
	f.AddFlag(&config.FlagAudience)
	f.AddFlag(&config.FlagWorld)
	f.AddFlag(&config.FlagModel)
	f.AddFlag(&config.FlagStepModel)
	f.AddFlag(&config.FlagEffort)
	f.AddFlag(&config.FlagFile)
	f.AddFlag(&config.FlagJSON)
	f.AddFlag(&config.FlagPretty)
	f.AddFlag(&config.FlagShowWork)
	f.AddFlag(&config.FlagTimeout)
	f.AddFlag(&config.FlagLogLevel)
	return cmd
}

// runRoot does one ferry run: it checks the settings, prints the privacy reminder, reads the
// summary, runs the engine, and prints the result. The summary is never read, and so never
// sent, unless the reminder was written first.
func runRoot(cmd *cobra.Command, args []string, newCompleter completerFactory, terminal terminalFunc) error {
	ctx := cmd.Context()
	stdin, stdout, stderr := cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	s, err := loadSettings()
	if err != nil {
		return err
	}
	errTerm, inTerm := terminal(stderr), terminal(stdin)
	errStyle, outStyle := styles(stdin, stdout, stderr, streams{
		in:     inTerm,
		errOut: render.ColorWanted(errTerm),
		out:    !s.asJSON && render.ColorWanted(terminal(stdout)),
	})
	// Styled text on stderr goes through a color writer, which suits it to the terminal. The
	// logger writes to stderr directly.
	styledErr := stderr
	if errStyle.On() {
		styledErr = render.ColorWriter(stderr)
	}
	src := source{
		args:     args,
		file:     s.file,
		stdin:    stdin,
		terminal: inTerm,
		prompt:   styledErr,
		style:    errStyle,
	}
	if err := src.check(); err != nil {
		return err
	}
	logger, err := logutil.New(stderr, s.logLevel)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUsage, err)
	}
	// Syncing stderr fails on some terminals with a harmless error, so the result is dropped.
	defer func() { _ = logger.Sync() }()
	ctx = logutil.WrapLogger(ctx, logger)

	if err := printReminder(styledErr, errStyle); err != nil {
		return fmt.Errorf("%w: privacy reminder: %w", ErrWrite, err)
	}
	summary, err := src.read(ctx)
	if err != nil {
		return interrupted(ctx, err)
	}
	completer, err := newCompleter(s.clientOptions())
	if err != nil {
		return fmt.Errorf("%w: %w", ErrClient, err)
	}
	cfg := engine.DefaultConfig()
	prog := progressFunc(styledErr, display{
		terminal: errTerm,
		live:     errTerm && canRedraw(stderr),
		style:    errStyle,
		width:    streamWidth(stderr),
	}, logger)
	cfg.Progress = prog.report
	start := time.Now()
	logger.Debug("run started",
		zap.String("model", s.model),
		zap.Any("step_models", s.stepModels),
		zap.String("effort", s.effort),
		zap.Duration("timeout", s.timeout),
		zap.Bool("audience_set", s.audience != ""),
		zap.Int("worlds", len(s.worlds)),
		zap.Int("summary_bytes", len(summary)),
	)
	res, err := engine.NewWithConfig(completer, cfg).Run(ctx, s.input(summary))
	prog.finish(interrupted(ctx, err))
	out := output{style: outStyle, cols: render.Width(streamWidth(stdout))}
	if err != nil {
		return runFailed(ctx, stdout, res, s, out, err)
	}
	notes := resultNotes(res)
	logger.Debug("run finished",
		zap.Int("rounds", len(res.Scouted)),
		zap.Int("drafts", len(res.Checked)),
		zap.Int("finalists", len(res.Finalists)),
		zap.Int("notes", len(notes)),
		zap.Duration("elapsed", time.Since(start)),
	)
	printNotes(stderr, messageWidth(errTerm, stderr), notes...)
	return writeResult(stdout, res, s, out)
}

// output holds how text on stdout is styled and how wide it is laid out.
type output struct {
	// style colors the text.
	style render.Style
	// cols is the width the text is wrapped to.
	cols int
}

// streams holds which standard streams are terminals or get color.
type streams struct {
	// in reports whether stdin is a terminal.
	in bool
	// errOut reports whether stderr gets color.
	errOut bool
	// out reports whether stdout gets color.
	out bool
}

// styles returns the styles for stderr and stdout. When either gets color and stdin is a
// terminal, it asks the terminal for its background once, through the colored stream, and
// shades both styles for it. Otherwise both assume a dark background.
func styles(stdin, stdout, stderr any, on streams) (render.Style, render.Style) {
	errStyle, outStyle := render.NewStyle(on.errOut), render.NewStyle(on.out)
	if !on.in || (!on.errOut && !on.out) {
		return errStyle, outStyle
	}
	probe := stdout
	if on.errOut {
		probe = stderr
	}
	light := !darkBackground(stdin, probe)
	return errStyle.OnLight(light), outStyle.OnLight(light)
}

// darkBackground reports whether the terminal behind in and out has a dark background. The
// caller checks that in is a terminal. It asks the terminal only when both are real files, and
// assumes dark otherwise or when the terminal does not answer.
func darkBackground(in, out any) bool {
	inFile, ok := in.(*os.File)
	if !ok {
		return true
	}
	outFile, ok := out.(*os.File)
	if !ok {
		return true
	}
	return lipgloss.HasDarkBackground(inFile, outFile)
}

// resultNotes returns every note about a finished run: the ones about the run, then each
// finalist's own with its name in front, in the order shown.
func resultNotes(res engine.Result) []string {
	notes := slices.Clone(res.Notes)
	for _, f := range res.Finalists {
		if f.Note != "" {
			notes = append(notes, f.Candidate.Name()+": "+f.Note)
		}
	}
	return notes
}

// printNotes writes each note to w as a "ferry: note:" message, wrapped to cols when cols is
// above 0. They go to stderr on every run, terminal or not, so a result that is not a clean one
// never passes without a word.
func printNotes(w io.Writer, cols int, notes ...string) {
	for _, note := range notes {
		fmt.Fprintln(w, message("ferry: note: ", util.CollapseSpace(note), cols))
	}
}

// message returns text after prefix, wrapped to cols under its own first line when cols is
// above 0, and on one line otherwise.
func message(prefix, text string, cols int) string {
	if cols < 1 {
		return prefix + text
	}
	return render.Hang(prefix, text, cols)
}

// messageWidth returns the width a message on w is wrapped to: the clamped terminal width when
// w is a terminal, and 0, meaning one line, when it is not.
func messageWidth(isTerm bool, w any) int {
	if !isTerm {
		return 0
	}
	return render.Width(streamWidth(w))
}

// interrupted turns err into a quiet exit when ctx ended because the user pressed Ctrl-C.
func interrupted(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return &QuietExitError{Code: codeInterrupted}
	}
	return err
}

// runFailed returns the error for an engine run that ended in err. When nothing held up, it
// first prints the work that was paid for to w, with or without --show-work: the skeleton and
// every draft as text, or the partial result as JSON. The user sees why each draft was
// dropped without running again.
func runFailed(ctx context.Context, w io.Writer, res engine.Result, s settings, out output, err error) error {
	err = interrupted(ctx, err)
	if !errors.Is(err, engine.ErrNoFit) {
		return err
	}
	var werr error
	if s.asJSON {
		werr = writeJSON(w, res, s.pretty)
	} else {
		werr = render.Work(w, res, out.style, out.cols)
	}
	if werr != nil {
		return errors.Join(err, werr)
	}
	return err
}

// writeResult prints res to w as JSON or as text, as the settings ask. Text is laid out as out
// says.
func writeResult(w io.Writer, res engine.Result, s settings, out output) error {
	if s.asJSON {
		return writeJSON(w, res, s.pretty)
	}
	return render.Text(w, res, s.showWork, out.style, out.cols)
}

// writeJSON prints res to w as one JSON value and a newline, indented when pretty is set.
func writeJSON(w io.Writer, res engine.Result, pretty bool) error {
	b, err := jsonutil.Marshal(res, pretty)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(w, string(b)); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}
