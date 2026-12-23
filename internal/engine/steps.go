package engine

import (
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
	// alphabet holds the labels for judged drafts. Two calls over the most drafts a run can
	// pass, MaxWorlds in each round, use 24 of them.
	alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

// trial is what came of one kept image.
type trial struct {
	// image is the image the draft was written from.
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
	case t.checked.Verdict.Passed():
		return about + " This one is already in use, so do not repeat it."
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

// search scouts, drafts, and gates until enough drafts have passed or the rounds run out,
// adding what it finds to res. A second round that fails is only a note when the first one
// already has a draft to offer.
func (r *run) search(ctx context.Context, res *Result) error {
	var tried []string
	preferred := r.preferred
	for round := 1; round <= rounds; round++ {
		trials, err := r.runRound(ctx, round, preferred, tried, res)
		for _, t := range trials {
			if t.drafted {
				res.Checked = append(res.Checked, t.checked)
			}
			tried = append(tried, t.line())
		}
		passed := len(passing(res.Checked))
		if err != nil {
			if ctx.Err() != nil || passed == 0 {
				return err
			}
			res.Notes = append(res.Notes, "the second round of images failed: "+err.Error())
			return nil
		}
		if passed >= finalists {
			return nil
		}
		preferred = nil
	}
	return nil
}

// runRound scouts for images, then drafts from each kept one and gates the draft, all at once.
// It returns what came of each image, in the scout's keep order. It fails when the scout fails
// or when no image got as far as a verdict.
func (r *run) runRound(ctx context.Context, round int, preferred, tried []string, res *Result) ([]trial, error) {
	found, err := r.scout(ctx, round, preferred, tried, res)
	if err != nil {
		return nil, err
	}
	res.Scouted = append(res.Scouted, found)
	trials := make([]trial, len(found.Keep))
	each(ctx, len(trials), r.e.cfg.Workers, func(i int) {
		trials[i] = r.try(ctx, round, i+1, found.Images[found.Keep[i]-1])
	})
	if err := ctx.Err(); err != nil {
		return slices.DeleteFunc(trials, func(t trial) bool { return !t.drafted }),
			fmt.Errorf("draft step: %w", err)
	}
	var failed []error
	for _, t := range trials {
		if t.err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", t.image.World, t.err))
		}
	}
	if len(failed) == len(trials) {
		return trials, fmt.Errorf("every draft in round %d failed: %w", round, errors.Join(failed...))
	}
	return trials, nil
}

// scout runs the scout step. A preferred world it never found an image for becomes a note.
func (r *run) scout(ctx context.Context, round int, preferred, tried []string, res *Result) (Scouted, error) {
	ev := Event{Step: StepScout, Round: round}
	r.started(ev)
	data := r.data()
	data.Preferred, data.Tried = preferred, tried
	found, soft, err := ask(ctx, r, StepScout, data, func(s *Scouted) flaws {
		return cleanScouted(s, preferred)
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
	t.drafted = true
	t.checked, t.err = r.gate(ctx, StepGate, round, item, c)
	return t
}

// gate decides whether c is safe to say. Step is StepGate for a draft and StepRecheck for a
// sharpened comparison. A call that fails leaves the conclusion empty and names the failure as
// the only problem.
func (r *run) gate(ctx context.Context, step Step, round, item int, c Candidate) (Checked, error) {
	out := Checked{Candidate: c, Round: round}
	ev := Event{Step: step, World: c.World, Round: round, Item: item}
	r.started(ev)
	data := r.data()
	data.Candidate = c
	v, _, err := ask(ctx, r, step, data, cleanVerdict)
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
		places[labels[i]] = Place{Label: labels[i], World: c.World, Draft: draft}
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
// comes back unchanged has already passed, so it is not gated again.
func (r *run) sharpen(ctx context.Context, item int, draft Checked) Finalist {
	c := draft.Candidate
	out := Finalist{Candidate: c, Verdict: draft.Verdict}
	ev := Event{Step: StepSharpen, World: c.World, Item: item}
	r.started(ev)
	data := r.data()
	data.Candidate, data.Verdict = c, draft.Verdict
	sharp, soft, err := ask(ctx, r, StepSharpen, data, func(s *Candidate) flaws {
		return cleanCandidate(s, c.World, c.Move)
	})
	if err != nil {
		r.failed(ev, err)
		out.Note = "sharpening failed, so this is the draft that passed: " + err.Error()
		return out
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
		out.Candidate, out.Verdict, out.Note = sharp, recheck.Verdict, soft
	}
	return out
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
