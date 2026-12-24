// Package engine turns a situation summary into a checked analogy that can be said out loud.
package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// DefaultAudience is the audience assumed when the input names none.
const DefaultAudience = "smart listeners who do not know the details"

// reservedTag matches the opening or closing form of a tag the prompts use to mark where the
// speaker's text and the work of earlier steps begin and end.
var reservedTag = regexp.MustCompile(
	`(?i)<\s*/?\s*(summary|audience|world|skeleton|analogy|image|tried|finalists|failed|said|heard)\s*>`)

// Engine finds comparisons for a situation, gates them, ranks them, and sharpens the best.
type Engine struct {
	// completer sends each step's request to the model.
	completer Completer
	// cfg holds the engine's settings.
	cfg Config
}

// DefaultConfig returns the engine's default settings.
func DefaultConfig() Config {
	return Config{Workers: 6}
}

// New returns an Engine with the default settings. It panics when c is nil.
func New(c Completer) *Engine {
	return NewWithConfig(c, DefaultConfig())
}

// NewWithConfig returns an Engine with the given settings. Workers below one takes its value
// from DefaultConfig. It panics when c is nil.
func NewWithConfig(c Completer, cfg Config) *Engine {
	if f, ok := c.(CompleterFunc); c == nil || (ok && f == nil) {
		panic("engine.NewWithConfig: Completer required")
	}
	if cfg.Workers < 1 {
		cfg.Workers = DefaultConfig().Workers
	}
	return &Engine{completer: c, cfg: cfg}
}

// Run turns in into up to three lines to say out loud: the best comparison, then the plain version,
// then another comparison. It pulls the skeleton out of the summary, says the situation straight,
// scouts for images from very different parts of life, drafts a comparison from each image it
// keeps, and gates each line on its own. When no comparison passes it scouts once more. Two judge
// calls rank what passed, code picks the finalists, and each one is sharpened and gated again. A
// plain line comes first only when no comparison passed.
//
// Every line Run returns has passed the gate: when sharpening fails, or the sharpened text
// does not pass, the finalist is the draft that did, and its note says so. Once the skeleton
// step has passed, Run returns the work done so far along with any error, so a caller can still
// show the drafts behind ErrNoFit.
func (e *Engine) Run(ctx context.Context, in Input) (Result, error) {
	r, err := e.start(in)
	if err != nil {
		return Result{}, err
	}
	if r.skeleton, err = r.pullSkeleton(ctx); err != nil {
		return Result{}, err
	}
	res := Result{Skeleton: r.skeleton}
	if err = r.search(ctx, &res); err != nil {
		return res, err
	}
	survivors := passing(res.Checked)
	switch len(survivors) {
	case 0:
		return res, noFit(res.Checked)
	case 1:
		res.Notes = append(res.Notes, "only one draft passed the check, so there are no others to show")
	default:
		if len(survivors) < finalists {
			res.Notes = append(res.Notes,
				fmt.Sprintf("only %d drafts passed the check, so there are fewer to show", len(survivors)))
		}
		if err = r.judgeAll(ctx, survivors, &res); err != nil {
			return res, err
		}
	}
	picked := pick(res.Checked, res.Judged, r.preferred)
	if note := plainNote(res.Checked, res.Judged, picked); note != "" {
		res.Notes = append(res.Notes, note)
	}
	err = r.finish(ctx, picked, &res)
	return res, err
}

// Skeleton runs only the skeleton step on in.
func (e *Engine) Skeleton(ctx context.Context, in Input) (Skeleton, error) {
	r, err := e.start(in)
	if err != nil {
		return Skeleton{}, err
	}
	return r.pullSkeleton(ctx)
}

// Gate has c heard cold and then gated, for the situation that in describes and sk was pulled
// from. It runs no other step.
func (e *Engine) Gate(ctx context.Context, in Input, sk Skeleton, c Candidate) (Checked, error) {
	r, err := e.start(in)
	if err != nil {
		return Checked{}, err
	}
	r.skeleton = sk
	return r.gate(ctx, StepGate, 1, 1, c)
}

// Judge runs only the judge on candidates, for the situation that in describes and sk was pulled
// from. It returns two rankings. The first call sees the candidates in the order given and the
// second in the opposite order, as in a full run. Place.Draft is an index in candidates. It
// fails when either call does.
func (e *Engine) Judge(ctx context.Context, in Input, sk Skeleton, candidates []Candidate) ([]Judged, error) {
	r, err := e.start(in)
	if err != nil {
		return nil, err
	}
	r.skeleton = sk
	checked := make([]Checked, len(candidates))
	order := make([]int, len(candidates))
	for i, c := range candidates {
		checked[i], order[i] = Checked{Candidate: c}, i
	}
	judged, errs := r.judgeBoth(ctx, order, checked)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return judged, ctx.Err()
}

// SystemPrompt returns the standing instructions every request carries.
func SystemPrompt() (string, error) {
	return render(systemTemplate, promptData{})
}

// start validates in and returns the state for one run. It rejects a summary, audience, or
// world that holds one of the prompts' own tags, because that text could close its tag early
// and sit where the model reads instructions. The text is rejected, never rewritten.
func (e *Engine) start(in Input) (*run, error) {
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		return nil, ErrNoSummary
	}
	audience := strings.TrimSpace(in.Audience)
	if err := checkReserved("summary", summary); err != nil {
		return nil, err
	}
	if err := checkReserved("audience", audience); err != nil {
		return nil, err
	}
	for _, w := range in.Worlds {
		if err := checkReserved("world", w); err != nil {
			return nil, err
		}
	}
	if audience == "" {
		audience = DefaultAudience
	}
	system, err := SystemPrompt()
	if err != nil {
		return nil, err
	}
	return &run{
		e:         e,
		system:    system,
		summary:   summary,
		audience:  audience,
		preferred: DistinctWorlds(in.Worlds),
	}, nil
}

// checkReserved returns ErrReservedTag when text holds a tag the prompts use. Part names the
// input for the message: summary, audience, or world. The message names the tag and never
// quotes text.
func checkReserved(part, text string) error {
	m := reservedTag.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	return fmt.Errorf("%w: the %s holds the tag %q, which ferry uses to mark its own text: "+
		"remove it and run again", ErrReservedTag, part, strings.ToLower(m[1]))
}

// run holds the state of one call to Run.
type run struct {
	// e is the engine doing the run.
	e *Engine
	// system is the rendered system prompt that every request carries.
	system string
	// summary is the trimmed situation summary.
	summary string
	// audience describes who will hear the analogy.
	audience string
	// preferred lists the speaker's preferred worlds, cleaned, in the order given.
	preferred []string
	// skeleton is the structure pulled from the summary, set once the skeleton step passes.
	skeleton Skeleton
}

// emit sends ev to the progress function, when there is one.
func (r *run) emit(ev Event) {
	if r.e.cfg.Progress != nil {
		r.e.cfg.Progress(ev)
	}
}

// data returns the prompt data that every step shares.
func (r *run) data() promptData {
	return promptData{Summary: r.summary, Audience: r.audience, Skeleton: r.skeleton}
}
