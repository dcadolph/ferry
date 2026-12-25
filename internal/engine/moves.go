package engine

import (
	"slices"
	"strings"
)

// Move is what a comparison does to the listener.
type Move string

// Moves a comparison can make.
const (
	// MoveTrap shows that the choice that feels free or safe is the one that costs.
	MoveTrap Move = "trap"
	// MoveAbsurdity moves the same reasoning somewhere it is plainly ridiculous.
	MoveAbsurdity Move = "absurdity"
	// MoveUnmask shows that a thing is not what its name or its wrapping says.
	MoveUnmask Move = "unmask"
	// MoveBind shows why the obvious fix is not available.
	MoveBind Move = "bind"
	// MoveDanger makes a quiet or far off risk felt now.
	MoveDanger Move = "danger"
	// MoveSmallAsk makes the request look as small as it is beside what it protects.
	MoveSmallAsk Move = "small_ask"
)

// Enum returns every move.
func (Move) Enum() []string {
	return []string{
		string(MoveTrap), string(MoveAbsurdity), string(MoveUnmask), string(MoveBind),
		string(MoveDanger), string(MoveSmallAsk),
	}
}

// Label returns m in words for a person, e.g. "small ask".
func (m Move) Label() string {
	return strings.ReplaceAll(string(m), "_", " ")
}

// known reports whether m is one of the moves.
func (m Move) known() bool {
	return slices.Contains(m.Enum(), string(m))
}

// Knew says whether people knew, when the harm happened, that they were causing it.
type Knew string

// Answers to whether they knew.
const (
	// KnewYes means they knew at that moment.
	KnewYes Knew = "knew"
	// KnewNo means they did not know at that moment.
	KnewNo Knew = "did_not_know"
	// KnewUnclear means the words do not say.
	KnewUnclear Knew = "cant_tell"
)

// Enum returns every answer.
func (Knew) Enum() []string {
	return []string{string(KnewYes), string(KnewNo), string(KnewUnclear)}
}

// Fail is a reason a comparison is not safe to say.
type Fail string

// Reasons the gate can give.
const (
	// FailWrongEnding means the image leads to a different choice from the real decision.
	FailWrongEnding Fail = "wrong_ending"
	// FailFalseBelief means the listener would come away believing something untrue.
	FailFalseBelief Fail = "false_belief"
	// FailEasyOut means the image has an escape that the real situation lacks.
	FailEasyOut Fail = "easy_out"
	// FailShrinksStakes means the loss in the image is smaller than the real one.
	FailShrinksStakes Fail = "shrinks_stakes"
	// FailDrifts means someone who hears only the one-liner cannot say what the problem is.
	FailDrifts Fail = "drifts"
	// FailWrongAct means the people in the picture do something else, or for another reason.
	FailWrongAct Fail = "wrong_act"
	// FailTalksDown means it sounds like a lesson or makes the listener look like a fool.
	FailTalksDown Fail = "talks_down"
	// FailNeedsSetup means the audience would not already have the scene in mind.
	FailNeedsSetup Fail = "needs_setup"
	// FailMadeUp means the picture depends on something that does not happen in ordinary life.
	FailMadeUp Fail = "made_up"
	// FailOverloaded means the picture has more parts than a listener can hold in one hearing.
	FailOverloaded Fail = "overloaded"
	// FailBorrowed means it is a famous line, a saying, or a stock comparison.
	FailBorrowed Fail = "borrowed"
	// FailWrongRoom means it could hurt someone in the audience or cost the speaker respect.
	FailWrongRoom Fail = "wrong_room"
)

// FailSameThing means the picture is a warning and so is the real thing people ignore. Code adds
// it. The gate is never offered it, so Enum leaves it out.
const FailSameThing Fail = "same_thing"

// Enum returns every reason the gate can give.
func (Fail) Enum() []string {
	return []string{
		string(FailWrongEnding), string(FailFalseBelief), string(FailEasyOut),
		string(FailShrinksStakes), string(FailDrifts), string(FailWrongAct), string(FailTalksDown),
		string(FailNeedsSetup), string(FailMadeUp), string(FailOverloaded), string(FailBorrowed),
		string(FailWrongRoom),
	}
}

// Label returns f in words for a person, e.g. "talks down".
func (f Fail) Label() string {
	return strings.ReplaceAll(string(f), "_", " ")
}

// known reports whether f is one of the reasons the gate can give.
func (f Fail) known() bool {
	return slices.Contains(f.Enum(), string(f))
}

// SpokenFail is a reason the spoken version alone is not safe to say.
type SpokenFail string

// Reasons the gate can give for the spoken version alone.
const (
	// SpokenMadeUp is FailMadeUp in the picture of the spoken version.
	SpokenMadeUp = SpokenFail(FailMadeUp)
	// SpokenOverloaded is FailOverloaded in the picture of the spoken version.
	SpokenOverloaded = SpokenFail(FailOverloaded)
)

// Enum returns every reason the gate can give for the spoken version alone.
func (SpokenFail) Enum() []string {
	return []string{string(SpokenMadeUp), string(SpokenOverloaded)}
}

// known reports whether f is one of the reasons the gate can give for the spoken version alone.
func (f SpokenFail) known() bool {
	return slices.Contains(f.Enum(), string(f))
}
