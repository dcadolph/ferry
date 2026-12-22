package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/dcadolph/ferry/internal/claude"
	"github.com/dcadolph/ferry/internal/engine"
	"github.com/dcadolph/ferry/internal/logutil"
	"github.com/dcadolph/ferry/internal/schema"
	"github.com/dcadolph/ferry/internal/util"
)

const (
	// opus is the model that does most of the work.
	opus = "claude-opus-5-6"
	// fable is the stronger model the bake-off tries on some steps.
	fable = "claude-fable-5-2"
	// oldModel is the default model of ferry v0.1.1.
	oldModel = "claude-opus-5-5"
	// callTimeout limits one model call, the same as ferry's own default.
	callTimeout = 5 * time.Minute
	// callHold is the most one call can cost: a full reply from Fable and a long prompt.
	callHold = 0.75
	// oldRunHold is set aside for a whole run of the old ferry, which the ledger cannot stop
	// partway. Its one measured run cost $0.42, and a run with a second round about doubles that.
	oldRunHold = 2.00
	// oldNoFit is the exit code ferry gives when no draft held up.
	oldNoFit = 3
)

// answer is what a source gave for one situation.
type answer struct {
	// Line is the comparison, or empty when NoFit is set.
	Line string
	// NoFit reports that the source ran as it should and found nothing worth saying.
	NoFit bool
	// Notes lists what did not go as planned.
	Notes []string
	// Detail is the full result behind the line, or nil when the line is all there is.
	Detail any
}

// source is one way to get a line.
type source struct {
	// Key is the letter the source goes by in the design.
	Key string
	// About says what the source is.
	About string
	// Ask gets one line for e. Its calls are charged to label.
	Ask func(ctx context.Context, label string, e entry) (answer, error)
}

// clientFactory builds a model client. Tests pass one that answers from a script.
type clientFactory func(opts claude.Options) (engine.Completer, error)

// newClaude is the clientFactory that calls Claude.
func newClaude(opts claude.Options) (engine.Completer, error) {
	c, err := claude.New(opts)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// lab holds what every source needs.
type lab struct {
	// ledger records and limits the spending.
	ledger *ledger
	// newClient builds the model clients.
	newClient clientFactory
	// oldFerry is the path of a ferry v0.1.1 binary.
	oldFerry string
}

// sources returns the six sources, in the design's order.
func (l lab) sources() []source {
	mix := map[engine.Step]string{
		engine.StepScout: fable, engine.StepJudge: fable, engine.StepSharpen: fable,
	}
	return []source{
		{Key: "A", About: "ferry v0.1.1", Ask: l.askOld},
		{Key: "B", About: "new ferry, all Opus 5.6", Ask: l.askNew(nil)},
		{Key: "C", About: "new ferry, the Fable mix", Ask: l.askNew(mix)},
		{Key: "D", About: "Opus 5.6, one plain prompt", Ask: l.askPlain(opus)},
		{Key: "E", About: "Fable 5.2, one plain prompt", Ask: l.askPlain(fable)},
		{Key: "F", About: "Fable 5.2, one call with the new system prompt", Ask: l.askTaught},
	}
}

// client returns a completer for opts that holds money before each call and charges label, and
// a function that reports whether the limit turned any call away. The engine carries on when a
// single draft fails, so without that check a run cut short by the limit would look whole.
func (l lab) client(opts claude.Options) (engine.Completer, func() error, error) {
	opts.Timeout = callTimeout
	inner, err := l.newClient(opts)
	if err != nil {
		return nil, nil, err
	}
	var refused atomic.Pointer[error]
	c := engine.CompleterFunc(func(ctx context.Context, req engine.Request) (string, error) {
		release, err := l.ledger.hold(callHold)
		if err != nil {
			refused.CompareAndSwap(nil, &err)
			return "", err
		}
		defer release()
		return inner.Complete(ctx, req)
	})
	return c, func() error {
		if err := refused.Load(); err != nil {
			return *err
		}
		return nil
	}, nil
}

// charged returns ctx with a logger that charges every model call to label.
func (l lab) charged(ctx context.Context, label string) context.Context {
	return logutil.WrapLogger(ctx, zap.New(ledgerCore{ledger: l.ledger, label: label}))
}

// askNew returns the Ask of the new ferry, with stepModels over Opus. It enters only the first
// pick, so three tries do not beat one unfairly.
func (l lab) askNew(stepModels map[engine.Step]string) func(context.Context, string, entry) (answer, error) {
	return func(ctx context.Context, label string, e entry) (answer, error) {
		c, refused, err := l.client(claude.Options{Model: opus, StepModels: stepModels})
		if err != nil {
			return answer{}, err
		}
		res, err := engine.New(c).Run(l.charged(ctx, label), e.input())
		if refusedErr := refused(); refusedErr != nil {
			return answer{}, refusedErr
		}
		if errors.Is(err, engine.ErrNoFit) {
			return answer{NoFit: true, Notes: res.Notes, Detail: res}, nil
		}
		if err != nil {
			return answer{}, err
		}
		first := res.Finalists[0]
		notes := res.Notes
		if first.Note != "" {
			notes = append(notes, first.Note)
		}
		return answer{Line: first.Candidate.OneLiner, Notes: notes, Detail: res}, nil
	}
}

// plainPrompt is what someone would type with no tool at all.
const plainPrompt = "Here is a situation: %s I'm explaining it to %s. Give me the best analogy " +
	"or metaphor to say out loud, in one or two sentences. Reply with only the line."

// askPlain returns the Ask that sends model the plain prompt and nothing else.
func (l lab) askPlain(model string) func(context.Context, string, entry) (answer, error) {
	return func(ctx context.Context, label string, e entry) (answer, error) {
		return l.askOnce(ctx, label, model, engine.Request{
			Step:   "plain",
			Prompt: fmt.Sprintf(plainPrompt, e.Situation, e.Audience),
		}, func(reply string) (string, error) { return reply, nil })
	}
}

// taughtPrompt is the single call that gets the new system prompt.
const taughtPrompt = `Write the single best comparison for the situation below, in one or two sentences.

<summary>
%s
</summary>

<audience>
%s
</audience>`

// taughtReply is the reply to taughtPrompt. The system prompt promises a schema.
type taughtReply struct {
	// Line is the comparison.
	Line string `json:"line" desc:"The single best line, in one or two sentences."`
}

// askTaught gets one line from Fable with the new system prompt, in one call.
func (l lab) askTaught(ctx context.Context, label string, e entry) (answer, error) {
	system, err := engine.SystemPrompt()
	if err != nil {
		return answer{}, err
	}
	return l.askOnce(ctx, label, fable, engine.Request{
		Step:   "taught",
		System: system,
		Prompt: fmt.Sprintf(taughtPrompt, e.Situation, e.Audience),
		Schema: schema.For(taughtReply{}),
	}, func(reply string) (string, error) {
		var r taughtReply
		if err := json.Unmarshal([]byte(reply), &r); err != nil {
			return "", fmt.Errorf("%w: %w", ErrSource, err)
		}
		return r.Line, nil
	})
}

// askOnce sends req to model and reads the line out of the reply with read.
func (l lab) askOnce(ctx context.Context, label, model string, req engine.Request,
	read func(string) (string, error)) (answer, error) {
	c, _, err := l.client(claude.Options{Model: model})
	if err != nil {
		return answer{}, err
	}
	reply, err := c.Complete(l.charged(ctx, label), req)
	if err != nil {
		return answer{}, err
	}
	line, err := read(reply)
	if err != nil {
		return answer{}, err
	}
	if line = bare(line); line == "" {
		return answer{}, fmt.Errorf("%w: empty line", ErrSource)
	}
	return answer{Line: line}, nil
}

// oldResult is the part of ferry v0.1.1's JSON the bake-off reads.
type oldResult struct {
	// Analogy is the comparison it picked.
	Analogy struct {
		// Spoken is the text to say.
		Spoken string `json:"spoken"`
	} `json:"analogy"`
	// Note says when the text is not a polished one.
	Note string `json:"note"`
}

// askOld runs the ferry v0.1.1 binary on e. Its debug lines give the token counts. They leave
// out the few cached tokens, so its charge runs a cent or so low.
func (l lab) askOld(ctx context.Context, label string, e entry) (answer, error) {
	release, err := l.ledger.hold(oldRunHold)
	if err != nil {
		return answer{}, err
	}
	defer release()
	//nolint:gosec // The binary's path comes from the person running the bake-off.
	cmd := exec.CommandContext(ctx, l.oldFerry, "--json", "--log-level", "debug",
		"--model", oldModel, "--effort", claude.DefaultEffort, "--audience", e.Audience, "--file", "-")
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "FERRY_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(e.Situation), &stdout, &stderr
	runErr := cmd.Run()
	l.chargeLog(label, stderr.String())
	var exit *exec.ExitError
	switch {
	case errors.As(runErr, &exit) && exit.ExitCode() == oldNoFit:
		return answer{NoFit: true}, nil
	case runErr != nil:
		return answer{}, fmt.Errorf("%w: ferry v0.1.1: %w: %s", ErrSource, runErr, lastLine(stderr.String()))
	}
	var res oldResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		return answer{}, fmt.Errorf("%w: ferry v0.1.1: %w", ErrSource, err)
	}
	out := answer{Line: bare(res.Analogy.Spoken)}
	if out.Line == "" {
		return answer{}, fmt.Errorf("%w: ferry v0.1.1: empty line", ErrSource)
	}
	if res.Note != "" {
		out.Notes = []string{res.Note}
	}
	return out, nil
}

// chargeLog records every model call in the debug lines of a ferry run. Each line holds the
// time, the level, the message, and the fields as JSON, with a tab between them.
func (l lab) chargeLog(label, log string) {
	const parts = 4
	for line := range strings.Lines(log) {
		cols := strings.SplitN(strings.TrimSpace(line), "\t", parts)
		if len(cols) != parts {
			continue
		}
		var fields map[string]any
		if json.Unmarshal([]byte(cols[3]), &fields) != nil {
			continue
		}
		if c, ok := chargeFrom(label, cols[2], fields); ok {
			l.ledger.add(c)
		}
	}
}

// lastLine returns the last line of s that holds text.
func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return s[strings.LastIndex(s, "\n")+1:]
}

// bare returns line on one row without the quotation marks or bold marks some models put around
// it, since they would give a source away.
func bare(line string) string {
	line = util.CollapseSpace(line)
	for _, pair := range [][2]string{{"**", "**"}, {"*", "*"}, {`"`, `"`}, {"“", "”"}} {
		inner, ok := strings.CutPrefix(line, pair[0])
		if !ok {
			continue
		}
		if inner, ok = strings.CutSuffix(inner, pair[1]); ok && !strings.Contains(inner, pair[0]) {
			line = strings.TrimSpace(inner)
		}
	}
	return line
}
