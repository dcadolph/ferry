package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/dcadolph/ferry/internal/util"
)

const (
	// rounds caps how many times a run scouts.
	rounds = 2
	// unnamedProblem is what is wrong with a line that never names the real situation.
	unnamedProblem = "Someone who hears only the one-liner cannot tell what it is about."
	// blamedProblem is what is wrong with a line that makes honest people sound as if they knew.
	blamedProblem = "Someone who hears only the one-liner would think these people knew what they were doing."
	// sameThingProblem is what is wrong with a picture of a warning for a warning people ignore.
	sameThingProblem = "The picture is another warning, so it says nothing new about this one."
	// alphabet holds the labels for judged drafts. A second round runs only when no comparison
	// has passed, so the most a run judges is two lines more than MaxWorlds, and two calls over them
	// use 16 letters.
	alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

// trial is what came of one kept image or one plain line.
type trial struct {
	// image is the image the draft was written from. It is empty for a plain line.
	image Image
	// checked is the draft with its verdict.
	checked Checked
	// drafted reports whether a draft came back, so checked holds one.
	drafted bool
	// err is why the draft or its gate call failed, or nil.
	err error
}

// line describes t for a later scout: the image, and what came of it.
func (t trial) line() string {
	about := t.image.World + ": " + util.CollapseSpace(t.image.Scene)
	switch {
	case t.err != nil:
		return about + " No usable line came of it."
	default:
		return about + " Failed: " + util.CollapseSpace(t.checked.Verdict.Reason())
	}
}

// pullSkeleton runs the skeleton step.
func (r *run) pullSkeleton(ctx context.Context) (Skeleton, error) {
	ev := Event{Step: StepSkeleton}
	r.started(ev)
	sk, _, err := ask(ctx, r, StepSkeleton, r.data(), cleanSkeleton)
	if err != nil {
		r.failed(ev, err)
		return Skeleton{}, err
	}
	r.done(ev, "")
	return sk, nil
}

// search writes the plain lines, then scouts, drafts, and gates until a comparison has passed or
// the rounds run out, adding what it finds to res. A round that fails is only a note when there is
// a line to offer, and the preferred worlds it never reached go to the next round.
func (r *run) search(ctx context.Context, res *Result) error {
	var tried []string
	preferred := r.preferred
	for round := 1; round <= rounds; round++ {
		trials, err := r.runRound(ctx, round, preferred, tried, res)
		for _, t := range trials {
			if t.drafted {
				res.Checked = append(res.Checked, t.checked)
			}
			if t.image.World != "" {
				tried = append(tried, t.line())
			}
		}
		passed := passing(res.Checked)
		if err != nil {
			if ctx.Err() != nil || len(passed) == 0 {
				return err
			}
			res.Notes = append(res.Notes, fmt.Sprintf("round %d of images failed: %v", round, err))
			continue
		}
		if slices.ContainsFunc(passed, func(i int) bool { return !res.Checked[i].Candidate.Plain() }) {
			return nil
		}
		preferred = nil
	}
	return nil
}

// runRound scouts for images, and in the first round writes the plain lines at the same time.
// Then it drafts from each kept image and gates every line, all at once. It returns what came of
// each plain line and then of each image, in the scout's keep order. It fails when the scout
// fails, or when no line got as far as a verdict. Plain lines that could not be written are a
// note when there are images to draft from.
func (r *run) runRound(ctx context.Context, round int, preferred, tried []string, res *Result) ([]trial, error) {
	var (
		plain              []PlainLine
		found              Scouted
		plainErr, scoutErr error
	)
	finds := []func(){func() { found, scoutErr = r.scout(ctx, round, preferred, tried, res) }}
	if round == 1 {
		finds = append(finds, func() { plain, plainErr = r.plain(ctx, round) })
	}
	each(ctx, len(finds), r.e.cfg.Workers, func(i int) { finds[i]() })
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("scout step: %w", err)
	}
	if scoutErr == nil {
		res.Scouted = append(res.Scouted, found)
	}
	if plainErr != nil {
		res.Notes = append(res.Notes, "the plain lines failed: "+plainErr.Error())
	}
	trials := make([]trial, len(plain)+len(found.Keep))
	each(ctx, len(trials), r.e.cfg.Workers, func(i int) {
		if i < len(plain) {
			trials[i] = r.check(ctx, round, i+1, trial{}, plain[i].candidate())
			return
		}
		trials[i] = r.try(ctx, round, i+1, found.Images[found.Keep[i-len(plain)]-1])
	})
	if err := ctx.Err(); err != nil {
		return slices.DeleteFunc(trials, func(t trial) bool { return !t.drafted }),
			fmt.Errorf("draft step: %w", err)
	}
	if scoutErr != nil {
		return trials, scoutErr
	}
	if len(trials) == 0 {
		return nil, plainErr
	}
	var failed []error
	for _, t := range trials {
		if t.err != nil {
			name := cmp.Or(t.image.World, plainName)
			failed = append(failed, fmt.Errorf("%s: %w", name, t.err))
		}
	}
	if len(failed) == len(trials) {
		return trials, fmt.Errorf("every draft in round %d failed: %w", round, errors.Join(failed...))
	}
	return trials, nil
}

// plain runs the plain step, which says the real thing straight.
func (r *run) plain(ctx context.Context, round int) ([]PlainLine, error) {
	ev := Event{Step: StepPlain, Round: round}
	r.started(ev)
	p, _, err := ask(ctx, r, StepPlain, r.data(), cleanPlainLines)
	if err != nil {
		r.failed(ev, err)
		return nil, err
	}
	r.done(ev, "")
	return p.Lines, nil
}

// scout runs the scout step. A preferred world it never found an image for becomes a note.
func (r *run) scout(ctx context.Context, round int, preferred, tried []string, res *Result) (Scouted, error) {
	ev := Event{Step: StepScout, Round: round}
	r.started(ev)
	data := r.data()
	data.Preferred, data.Tried = preferred, tried
	found, soft, err := ask(ctx, r, StepScout, data, func(s *Scouted) flaws {
		return cleanScouted(s, preferred, data.Skeleton.IgnoredIsWarning)
	})
	if err != nil {
		r.failed(ev, err)
		return Scouted{}, err
	}
	if soft != "" {
		res.Notes = append(res.Notes, "the scout missed a world you asked for: "+soft)
	}
	r.done(ev, "")
	return found, nil
}

// try drafts a comparison from img and gates it.
func (r *run) try(ctx context.Context, round, item int, img Image) trial {
	t := trial{image: img}
	ev := Event{Step: StepDraft, World: img.World, Round: round, Item: item}
	r.started(ev)
	data := r.data()
	data.Image = img
	c, _, err := ask(ctx, r, StepDraft, data, func(c *Candidate) flaws {
		return cleanCandidate(c, img.World, img.Move)
	})
	if err != nil {
		r.failed(ev, err)
		t.err = err
		return t
	}
	r.done(ev, "")
	return r.check(ctx, round, item, t, c)
}

// check returns t with c as its draft, gated. A comparison whose only failure is an overloaded
// picture is cut back once and gated again, and the lighter one takes its place when it passes.
func (r *run) check(ctx context.Context, round, item int, t trial, c Candidate) trial {
	t.drafted = true
	t.checked, t.err = r.gate(ctx, StepGate, round, item, c)
	if t.err != nil || c.Plain() || !slices.Equal(t.checked.Verdict.Fails, []Fail{FailOverloaded}) {
		return t
	}
	light, ok := r.lighten(ctx, round, item, t.checked)
	if !ok {
		return t
	}
	if again, err := r.gate(ctx, StepGate, round, item, light); err == nil && again.Verdict.Passed() {
		t.checked = again
	}
	return t
}

// lighten asks once for draft with fewer parts in its picture. It reports false when no new wording
// came back. The call is reported as drafting, because the best lines are not being sharpened yet.
func (r *run) lighten(ctx context.Context, round, item int, draft Checked) (Candidate, bool) {
	ev := Event{Step: StepDraft, World: draft.Candidate.Name(), Round: round, Item: item}
	r.started(ev)
	data := r.data()
	data.Candidate, data.Verdict, data.Overloaded = draft.Candidate, draft.Verdict, true
	light, _, err := r.reword(ctx, data)
	if err != nil {
		r.failed(ev, err)
		return Candidate{}, false
	}
	r.done(ev, "")
	return light, !reflect.DeepEqual(light, draft.Candidate)
}

// hear asks what someone takes from c's one-liner when it is all they are given. The prompt data
// holds only that and the audience, so nothing about the situation can leak in.
func (r *run) hear(ctx context.Context, round, item int, c Candidate) (Hearing, error) {
	ev := Event{Step: StepHear, World: c.Name(), Round: round, Item: item}
	r.started(ev)
	data := promptData{Audience: r.audience, Candidate: Candidate{OneLiner: c.OneLiner}}
	h, _, err := ask(ctx, r, StepHear, data, cleanHearing)
	if err != nil {
		r.failed(ev, err)
		return Hearing{}, err
	}
	r.done(ev, "")
	return h, nil
}

// gate has c heard cold and then decides whether it is safe to say. Step is StepGate for a draft
// and StepRecheck for a sharpened line. A call that fails leaves the conclusion empty and names
// the failure as the only problem. A line whose own words do not name the real situation drifts, and
// one that makes honest people sound as if they knew leaves a false belief, whatever the gate says.
// When the spoken version alone is at fault, it is reworded once and the gate decides again. A line
// whose one-liner passed goes on without a spoken version when the new one has a fault too.
func (r *run) gate(ctx context.Context, step Step, round, item int, c Candidate) (Checked, error) {
	out := Checked{Candidate: c, Round: round}
	heard, err := r.hear(ctx, round, item, c)
	if err != nil {
		out.Verdict.Problems = []string{"no verdict: " + err.Error()}
		return out, err
	}
	out.Hearing = heard
	ev := Event{Step: step, World: c.Name(), Round: round, Item: item}
	v, err := r.decide(ctx, ev, c, heard)
	switch {
	case err != nil:
	case v.spokenWarns(c):
		r.done(ev, "")
		data := r.data()
		data.SpokenWarning = v.PictureWarning
		if spoken, ok := r.respeak(ctx, ev, c, data); ok {
			c.Spoken = spoken
			v, err = r.decide(ctx, ev, c, heard)
			if v.Passed() && len(v.SpokenFails) > 0 {
				c.Spoken = ""
			}
		}
	case v.Passed() && len(v.SpokenFails) > 0:
		r.done(ev, "")
		c, v = r.mendSpoken(ctx, ev, c, heard, v)
	}
	out.Candidate = c
	if err != nil {
		out.Verdict.Problems = []string{"no verdict: " + err.Error()}
		r.failed(ev, err)
		return out, err
	}
	out.Verdict = v
	ev.Status, ev.Detail = StatusKept, ""
	if !v.Passed() {
		ev.Status, ev.Detail = StatusDropped, v.Reason()
	}
	r.emit(ev)
	return out, nil
}

// decide makes the gate call that ev describes on c and adds the failures code finds for itself.
func (r *run) decide(ctx context.Context, ev Event, c Candidate, heard Hearing) (Verdict, error) {
	r.started(ev)
	data := r.data()
	data.Candidate, data.Hearing = c, heard
	v, _, err := ask(ctx, r, ev.Step, data, func(v *Verdict) flaws { return cleanVerdict(v, c) })
	if err != nil {
		return Verdict{}, err
	}
	if !heard.named(c.OneLiner) && !slices.Contains(v.Fails, FailDrifts) {
		v.Fails = append(v.Fails, FailDrifts)
		v.Problems = append(v.Problems, unnamedProblem)
	}
	if heard.blames(data.Skeleton) && !slices.Contains(v.Fails, FailFalseBelief) {
		v.Fails = append(v.Fails, FailFalseBelief)
		v.Problems = append(v.Problems, blamedProblem)
	}
	if data.Skeleton.IgnoredIsWarning && v.PictureWarning != "" {
		v.Fails = append(v.Fails, FailSameThing)
		v.Problems = append(v.Problems, sameThingProblem)
	}
	return v, nil
}

// mendSpoken returns c, whose one-liner passed with v, with its spoken version written again, and the
// verdict on that. When the new version is no better, or did not come back, c has none and v stands.
// The verdict keeps the reasons the first spoken version failed.
func (r *run) mendSpoken(ctx context.Context, ev Event, c Candidate, heard Hearing, v Verdict) (Candidate, Verdict) {
	alone := c
	alone.Spoken = ""
	data := r.data()
	data.SpokenFails = v.SpokenFails
	spoken, ok := r.respeak(ctx, ev, c, data)
	if !ok {
		return alone, v
	}
	c.Spoken = spoken
	again, err := r.decide(ctx, ev, c, heard)
	if err != nil || !again.Passed() || len(again.SpokenFails) > 0 {
		return alone, v
	}
	again.SpokenFails = v.SpokenFails
	return c, again
}

// respeak asks once for a new spoken version of c, for the reason data gives. Everything else in c
// stays as it is. It reports false when no new wording came back. The call is reported as drafting,
// because the best lines are not being sharpened yet.
func (r *run) respeak(ctx context.Context, ev Event, c Candidate, data promptData) (string, bool) {
	ev.Step = StepDraft
	r.started(ev)
	data.Candidate = c
	fresh, _, err := r.reword(ctx, data)
	if err != nil {
		r.failed(ev, err)
		return "", false
	}
	r.done(ev, "")
	return fresh.Spoken, fresh.Spoken != c.Spoken
}

// judgeBoth ranks the drafts that order indexes in checked, in two calls at once. The second
// call sees them in the opposite order under fresh letters, so neither a place in the list nor a
// letter helps a draft twice. It returns the ranking and the error of each call.
func (r *run) judgeBoth(ctx context.Context, order []int, checked []Checked) ([]Judged, []error) {
	const calls = 2
	judged := make([]Judged, calls)
	errs := make([]error, calls)
	each(ctx, calls, r.e.cfg.Workers, func(i int) {
		order := slices.Clone(order)
		if i == 1 {
			slices.Reverse(order)
		}
		judged[i], errs[i] = r.judge(ctx, i+1, i*len(order), order, checked)
	})
	return judged, errs
}

// judgeAll ranks the survivors, which index res.Checked. A call that fails is a note, and pick
// works with what is left. Only a context that is done ends in an error.
func (r *run) judgeAll(ctx context.Context, survivors []int, res *Result) error {
	judged, errs := r.judgeBoth(ctx, survivors, res.Checked)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("judge step: %w", err)
	}
	for i, err := range errs {
		if err == nil {
			res.Judged = append(res.Judged, judged[i])
		}
	}
	switch err := errors.Join(errs...); len(res.Judged) {
	case 0:
		res.Notes = append(res.Notes,
			"both rankings failed, so these are in the order the images were found: "+err.Error())
	case 1:
		res.Notes = append(res.Notes, "one of the two rankings failed, so the other decided: "+err.Error())
	}
	return nil
}

// judge runs one judge call over the drafts that order indexes in checked. Their labels are
// letters, starting from the one at offset first in the alphabet.
func (r *run) judge(ctx context.Context, item, first int, order []int, checked []Checked) (Judged, error) {
	ev := Event{Step: StepJudge, Item: item}
	r.started(ev)
	data := r.data()
	labels := make([]string, len(order))
	places := make(map[string]Place, len(order))
	for i, draft := range order {
		c := checked[draft].Candidate
		labels[i] = alphabet[first+i : first+i+1]
		places[labels[i]] = Place{Label: labels[i], World: c.Name(), Draft: draft}
		data.Entries = append(data.Entries, entry{Label: labels[i], OneLiner: c.OneLiner, Spoken: c.Spoken})
	}
	ranking, _, err := ask(ctx, r, StepJudge, data, func(k *Ranking) flaws {
		return cleanRanking(k, labels)
	})
	if err != nil {
		r.failed(ev, err)
		return Judged{}, err
	}
	out := Judged{Note: ranking.Note}
	for _, label := range ranking.Order {
		out.Order = append(out.Order, places[label])
	}
	r.done(ev, "")
	return out, nil
}

// finish sharpens the picked drafts, which index res.Checked, all at once, and fills in
// res.Finalists in the order picked. Only a context that is done ends in an error.
func (r *run) finish(ctx context.Context, picked []int, res *Result) error {
	out := make([]Finalist, len(picked))
	each(ctx, len(picked), r.e.cfg.Workers, func(i int) {
		out[i] = r.sharpen(ctx, i+1, res.Checked[picked[i]])
	})
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("sharpen step: %w", err)
	}
	res.Finalists = out
	return nil
}

// sharpen cuts draft to its strongest wording and gates the result. The sharpened text is the
// finalist only when it passes. When sharpening fails, the recheck call fails, or the sharpened
// text does not pass, the finalist is the draft, and its note says which happened. Text that
// comes back unchanged has already passed, so it is not gated again. A draft that lost its spoken
// version does not get another.
func (r *run) sharpen(ctx context.Context, item int, draft Checked) Finalist {
	c := draft.Candidate
	out := Finalist{Candidate: c, Verdict: draft.Verdict}
	ev := Event{Step: StepSharpen, World: c.Name(), Item: item}
	r.started(ev)
	data := r.data()
	data.Candidate, data.Verdict = c, draft.Verdict
	sharp, soft, err := r.reword(ctx, data)
	if err != nil {
		r.failed(ev, err)
		out.Note = "sharpening failed, so this is the draft that passed: " + err.Error()
		return out
	}
	if c.Spoken == "" {
		sharp.Spoken = ""
	}
	r.done(ev, soft)
	if soft != "" {
		soft = "kept as is: " + soft
	}
	if reflect.DeepEqual(sharp, c) {
		out.Note = soft
		return out
	}
	recheck, err := r.gate(ctx, StepRecheck, draft.Round, item, sharp)
	out.Sharpened = &recheck
	switch {
	case err != nil:
		out.Note = "the check of the sharpened text failed, so this is the draft that passed: " +
			err.Error()
	case !recheck.Verdict.Passed():
		out.Note = "the sharpened text did not pass its check, so this is the draft that passed: " +
			recheck.Verdict.Reason()
	default:
		out.Candidate, out.Verdict, out.Note = recheck.Candidate, recheck.Verdict, soft
	}
	return out
}

// reword asks for a stronger wording of data.Candidate, which keeps its world and move. A plain
// line is asked for without mappings and stays plain.
func (r *run) reword(ctx context.Context, data promptData) (Candidate, string, error) {
	c := data.Candidate
	if c.Plain() {
		p, soft, err := ask(ctx, r, StepSharpen, data, cleanPlainLine)
		return p.candidate(), soft, err
	}
	return ask(ctx, r, StepSharpen, data, func(s *Candidate) flaws {
		return cleanCandidate(s, c.World, c.Move)
	})
}

// started reports that the call ev describes began.
func (r *run) started(ev Event) {
	ev.Status = StatusStarted
	r.emit(ev)
}

// done reports that the call ev describes finished, with detail when there is something to say.
func (r *run) done(ev Event, detail string) {
	ev.Status, ev.Detail = StatusDone, detail
	r.emit(ev)
}

// failed reports that the call ev describes ended in err.
func (r *run) failed(ev Event, err error) {
	ev.Status, ev.Detail = StatusFailed, err.Error()
	r.emit(ev)
}
