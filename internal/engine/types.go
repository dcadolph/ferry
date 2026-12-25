package engine

import (
	"context"
	"encoding/json"
	"strings"
)

// Step names one stage of the engine.
type Step string

// Steps of the engine, in the order they run. StepPlain and StepScout run at the same time.
// StepRecheck is the gate step run once more, on a sharpened line, after StepHear has heard it.
const (
	StepSkeleton Step = "skeleton"
	StepPlain    Step = "plain"
	StepScout    Step = "scout"
	StepDraft    Step = "draft"
	StepHear     Step = "hear"
	StepGate     Step = "gate"
	StepJudge    Step = "judge"
	StepSharpen  Step = "sharpen"
	StepRecheck  Step = "recheck"
)

// Steps returns every step, in the order they run.
func Steps() []Step {
	return []Step{
		StepSkeleton, StepPlain, StepScout, StepDraft, StepHear, StepGate, StepJudge, StepSharpen,
		StepRecheck,
	}
}

// Status says what happened in a progress event.
type Status string

// Statuses reported in progress events.
const (
	StatusStarted Status = "started"
	StatusDone    Status = "done"
	StatusKept    Status = "kept"
	StatusDropped Status = "dropped"
	StatusFailed  Status = "failed"
)

// Input holds one request to the engine.
type Input struct {
	// Summary is the situation in the speaker's own words.
	Summary string
	// Audience describes who will hear the analogy.
	Audience string
	// Worlds lists the speaker's preferred source worlds, most preferred first.
	Worlds []string
}

// Player is one party in the situation and the part it plays.
type Player struct {
	// Name is how the summary refers to the party.
	Name string `json:"name" desc:"How the summary refers to this party, kept generic."`
	// Role is what the party wants, does, or controls in the situation.
	Role string `json:"role" desc:"What this party wants, does, or controls."`
}

// Skeleton holds the structure pulled out of the summary.
type Skeleton struct {
	// Players lists the parties that act or are acted on.
	Players []Player `json:"players" desc:"The parties that act or are acted on."`
	// Constraint is the limit that makes the situation hard.
	Constraint string `json:"constraint" desc:"The limit that makes the situation hard."`
	// Tradeoff is what is gained and what is given up by each path.
	Tradeoff string `json:"tradeoff" desc:"What each path gains and what it gives up."`
	// CostOfInaction is what happens if nobody acts.
	CostOfInaction string `json:"cost_of_inaction" desc:"What happens if nobody acts."`
	// Decision is the choice the speaker wants the listener to make or see.
	Decision string `json:"decision" desc:"The choice the listener should make or see."`
	// Point is the one idea the speaker wants to land.
	Point string `json:"point" desc:"The one idea the speaker wants to land."`
	// Belief is what the listener believes now that makes the wrong choice feel fine.
	Belief string `json:"belief" desc:"What the listener believes that makes the wrong choice feel fine."`
	// Act is what people here actually do, with the reason it feels fine.
	Act string `json:"act" desc:"What people here do and why it feels fine. A verb phrase, never a noun."`
	// IgnoredThing is what people ignore, silence, clear, or rerun. It is empty when there is none.
	IgnoredThing string `json:"ignored_thing" desc:"What people ignore, silence, or rerun, or empty."`
	// IgnoredIsWarning is whether the job of IgnoredThing is to tell people something is wrong.
	IgnoredIsWarning bool `json:"ignored_is_warning" desc:"True if its job is to say something is wrong."`
	// Undoes is what doing that quietly takes away.
	Undoes string `json:"undoes" desc:"What doing that quietly takes away. One sentence."`
	// Knew is whether the people knew, when the harm happened, that they were causing it.
	Knew Knew `json:"knew" desc:"Whether they knew, at the moment of harm, that they were causing it."`
	// Turn is the one thing that, once seen, makes the belief fall apart.
	Turn string `json:"turn" desc:"The one thing that, once seen, breaks that belief. One sentence."`
	// Stakes is what is really lost, and whether it can be got back.
	Stakes string `json:"stakes" desc:"What is really lost, and whether it can be got back."`
	// Moves lists the one or two moves that would best deliver the turn, best first.
	Moves []Move `json:"moves" desc:"One or two moves that best deliver the turn, best first."`
	// Chain lists the cause-and-effect steps of the situation, in order.
	Chain []string `json:"causal_chain" desc:"The cause-and-effect steps, in order."`
}

// Mapping pairs one element of the analogy with the real thing it stands for.
type Mapping struct {
	// Analogy is the element as it appears in the analogy.
	Analogy string `json:"analogy" desc:"The element as it appears in the analogy."`
	// Real is the part of the real situation the element stands for.
	Real string `json:"real" desc:"The part of the real situation it stands for."`
}

// Image is one scene the scout found, before any line is written from it.
type Image struct {
	// World is the part of life the scene comes from.
	World string `json:"world" desc:"The part of life the scene comes from, in a few words."`
	// Scene is what happens, in one sentence.
	Scene string `json:"scene" desc:"The scene, in one sentence."`
	// SameAct is what the people in the scene do, in the real act's own verb.
	SameAct string `json:"same_act" desc:"What they do, with the real act's verb or a true synonym."`
	// Mechanism is what in the scene forces the listener to the turn.
	Mechanism string `json:"mechanism" desc:"What in the scene forces the listener to the turn."`
	// PictureWarning names the warning in the scene. It is empty when there is none.
	PictureWarning string `json:"picture_warning" desc:"The warning in the scene, in a word or two, or empty."`
	// Move is what a line from this scene would do to the listener.
	Move Move `json:"move" desc:"The move this image makes."`
}

// Scouted is the reply of the scout step: the images it found and the ones worth drafting.
type Scouted struct {
	// Images lists every image found.
	Images []Image `json:"images" desc:"Ten images of people doing the same thing."`
	// Keep lists the positions in Images of the ones worth drafting, counting from 1. It may be
	// empty.
	Keep []int `json:"keep" desc:"Positions of the images that match, counting from 1, or empty."`
}

// PlainLine is one line that says the real thing straight, with no picture.
type PlainLine struct {
	// OneLiner is the line in one or two sentences that work alone.
	OneLiner string `json:"one_liner" desc:"One or two sentences, 30 words at most, that work alone."`
	// Spoken is the version for a speaker with a moment longer.
	Spoken string `json:"spoken" desc:"One to three sentences, 60 words at most."`
	// BreaksDown is where a sharp listener would push first, and what to say back.
	BreaksDown string `json:"breaks_down" desc:"Where a sharp listener would push, and the answer."`
}

// candidate returns p as a Candidate with no world, move, or mappings.
func (p PlainLine) candidate() Candidate {
	return Candidate{OneLiner: p.OneLiner, Spoken: p.Spoken, BreaksDown: p.BreaksDown}
}

// PlainLines is the reply of the plain step.
type PlainLines struct {
	// Lines holds the lines, each leading with something different.
	Lines []PlainLine `json:"lines" desc:"Two lines that lead with different things."`
}

// plainName stands in for the world of a plain line wherever a line is named.
const plainName = "said plainly"

// Candidate is one line to say: a comparison drawn from a single image, or a plain line, which
// has no world, move, or mappings. The model writes the fields of a reply in the order they are
// declared, so the lines to say come before the parts drawn from them.
type Candidate struct {
	// World is the part of life the comparison draws from. It is empty for a plain line.
	World string `json:"world" desc:"The part of life the comparison draws from."`
	// Move is what the comparison does to the listener.
	Move Move `json:"move" desc:"The move the comparison makes."`
	// OneLiner is the comparison in one or two sentences that work alone.
	OneLiner string `json:"one_liner" desc:"One or two sentences, 30 words at most, that work alone."`
	// Spoken is the version for a speaker with a moment longer. It is empty when the gate stopped
	// it twice and the one-liner stands alone.
	Spoken string `json:"spoken" desc:"One to three sentences, 60 words at most."`
	// Mappings lists what stands for what.
	Mappings []Mapping `json:"mappings" desc:"Two to four pairs: what stands for what."`
	// BreaksDown is where a sharp listener would push first, and what to say back.
	BreaksDown string `json:"breaks_down" desc:"Where a sharp listener would push, and the answer."`
}

// Plain reports whether c says the real thing straight, with no picture.
func (c Candidate) Plain() bool {
	return c.World == ""
}

// Name returns the words that tell c from the other lines of a run: its world, or "said plainly".
func (c Candidate) Name() string {
	if c.Plain() {
		return plainName
	}
	return c.World
}

// Hearing is what someone who was told nothing else takes from a one-liner.
type Hearing struct {
	// About is what the line is about.
	About string `json:"about" desc:"What the line is about, or: can't tell."`
	// Wrong is what the people in the real situation are doing wrong.
	Wrong string `json:"wrong" desc:"What these people are doing wrong, or: can't tell."`
	// Names holds the words of the line that name the real situation, copied exactly. It is empty
	// when the line shows only a picture.
	Names string `json:"names" desc:"Exact words from the line that name the real thing, or empty."`
	// Knew is whether the people sounded as if they knew, when the harm happened, that they were
	// causing it.
	Knew Knew `json:"knew" desc:"Whether they knew, at the moment of harm, that they were causing it."`
}

// Verdict is the gate's decision on one comparison. The model writes the fields of a reply in
// the order they are declared, so it says what a listener would conclude before it decides.
type Verdict struct {
	// Conclusion is what a listener would conclude in the first few seconds. It is empty only
	// when the gate gave no verdict.
	Conclusion string `json:"conclusion" desc:"What the listener concludes at once, in one sentence."`
	// PictureWarning holds the words of the line that name a warning in its picture, copied
	// exactly. It is empty when the picture has none.
	PictureWarning string `json:"picture_warning" desc:"Exact words naming a warning in the picture, or empty."`
	// Fails lists each reason the comparison is not safe to say.
	Fails []Fail `json:"fails" desc:"Every failure that is true. Empty when it is safe to say."`
	// Problems says what a real listener would wrongly think or feel, one sentence per failure.
	Problems []string `json:"problems" desc:"One plain sentence for each failure listed."`
	// SpokenFails lists each reason the picture in the spoken version is not safe to say. They do
	// not fail the line. The spoken version is written again once, and left out when that does not
	// help. The reasons stay here either way.
	SpokenFails []SpokenFail `json:"spoken_fails,omitempty" desc:"Failures of the spoken version's picture, or empty."`
	// Fix is the one change inside the same image that would most help.
	Fix string `json:"fix" desc:"The one change that would most help, or empty."`
}

// Passed reports whether v is a verdict with no failures.
func (v Verdict) Passed() bool {
	return v.Conclusion != "" && len(v.Fails) == 0
}

// Reason returns why v did not pass, as the names of its failures and its first problem. It
// returns "" for a verdict that passed.
func (v Verdict) Reason() string {
	if v.Passed() {
		return ""
	}
	names := make([]string, len(v.Fails))
	for i, f := range v.Fails {
		names[i] = f.Label()
	}
	why := strings.Join(names, ", ")
	switch {
	case len(v.Problems) == 0:
		return why
	case why == "":
		return v.Problems[0]
	default:
		return why + ": " + v.Problems[0]
	}
}

// Checked pairs a line with what a stranger heard in it and the gate's verdict on it.
type Checked struct {
	// Candidate is the line.
	Candidate Candidate `json:"candidate"`
	// Hearing is what someone heard in the one-liner alone, before the gate ran.
	Hearing Hearing `json:"hearing"`
	// Verdict is the gate's decision.
	Verdict Verdict `json:"verdict"`
	// Round is the round the comparison came from, starting at 1.
	Round int `json:"round"`
}

// Ranking is the reply of one judge call.
type Ranking struct {
	// Order lists every label once, best first.
	Order []string `json:"order" desc:"Every label once, best first."`
	// Note says why the first beat the second.
	Note string `json:"note" desc:"One sentence on why the first beat the second."`
}

// Judged is one judge call's ranking with its labels resolved.
type Judged struct {
	// Order lists the ranked drafts, best first.
	Order []Place `json:"order"`
	// Note says why the first beat the second. It may name drafts by label.
	Note string `json:"note"`
}

// Place is one draft in a judge's ranking.
type Place struct {
	// Label is the letter this judge call knew the draft by.
	Label string `json:"label"`
	// World is the part of life the draft draws from, or "said plainly" for a plain line.
	World string `json:"world"`
	// Draft is the index of the draft in Result.Checked.
	Draft int `json:"draft"`
}

// Finalist is one line offered to the speaker.
type Finalist struct {
	// Candidate is the text to say. It is the sharpened text when that passed the gate, and the
	// draft that passed otherwise.
	Candidate Candidate `json:"candidate"`
	// Verdict is the gate's decision on Candidate.
	Verdict Verdict `json:"verdict"`
	// Note says, in words for the user, when Candidate is not a sharpened text that met every
	// rule. It is empty otherwise.
	Note string `json:"note,omitempty"`
	// Sharpened is the sharpened text with its own verdict, or nil when sharpening failed or
	// changed nothing. When it did not pass, Candidate is the draft.
	Sharpened *Checked `json:"sharpened,omitempty"`
}

// Result holds the finalists and the work behind them.
type Result struct {
	// Finalists lists the lines to offer in the order to show them, the one to say first. The plain
	// version comes second when a comparison passed, even when the judges preferred it.
	Finalists []Finalist `json:"finalists"`
	// Notes says, in words for the user, what did not go as planned in the run, e.g. that too
	// few drafts passed. It is empty for a clean run.
	Notes []string `json:"notes,omitempty"`
	// Skeleton is the structure pulled out of the summary.
	Skeleton Skeleton `json:"skeleton"`
	// Scouted holds what each round's scout found.
	Scouted []Scouted `json:"scouted"`
	// Checked lists every draft written, with its verdict.
	Checked []Checked `json:"checked"`
	// Judged holds the rankings the judge calls gave.
	Judged []Judged `json:"judged,omitempty"`
}

// Request is one structured call to the model.
type Request struct {
	// Step is the engine stage making the call.
	Step Step
	// System holds the standing instructions for the call.
	System string
	// Prompt holds the task for the call.
	Prompt string
	// Schema is the JSON schema the reply must match, with its properties in the order the
	// model should write them.
	Schema json.RawMessage
}

// Completer sends one request to a language model and returns the raw JSON text of its reply.
type Completer interface {
	// Complete sends req and returns the reply text, which must match req.Schema.
	Complete(ctx context.Context, req Request) (string, error)
}

// CompleterFunc adapts a function to the Completer interface.
type CompleterFunc func(ctx context.Context, req Request) (string, error)

// Complete calls f(ctx, req).
func (f CompleterFunc) Complete(ctx context.Context, req Request) (string, error) {
	return f(ctx, req)
}

// Event reports one unit of progress from the engine.
type Event struct {
	// Step is the engine stage the event belongs to.
	Step Step
	// Status says what happened.
	Status Status
	// World names the line a call works on, when there is one: the part of life it draws from, or
	// "said plainly" for a plain line.
	World string
	// Round is the round, starting at 1, or 0 outside the steps that find and check lines.
	Round int
	// Item tells apart the calls of one step that run at once, starting at 1. It is 0 when the
	// step makes one call.
	Item int
	// Detail carries a short note, such as the reason a draft was dropped.
	Detail string
}

// ProgressFunc receives engine events. It must be safe for concurrent use.
type ProgressFunc func(Event)

// Config holds the engine's tunable settings.
type Config struct {
	// Workers caps how many model calls run at once.
	Workers int
	// Progress receives progress events. Nil means no reporting.
	Progress ProgressFunc
}
