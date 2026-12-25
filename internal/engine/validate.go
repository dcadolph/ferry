package engine

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dcadolph/ferry/internal/util"
)

// Bounds on what a usable reply holds.
const (
	// MaxWorlds is the most preferred worlds one run takes.
	MaxWorlds = 6
	// mostKept is how many images a round drafts from, unless the speaker asked for more worlds.
	mostKept = 4
	// fewestImages is the shortest usable list of scouted images.
	fewestImages = 6
	// mostMoves is the most moves a skeleton names.
	mostMoves = 2
	// fewestMappings and mostMappings bound the mapping list.
	fewestMappings, mostMappings = 2, 4
	// fewestLinks is the shortest usable causal chain.
	fewestLinks = 2
	// plainLines is how many plain lines a run writes.
	plainLines = 2
	// lineSentences and lineWords cap the one-liner.
	lineSentences, lineWords = 2, 30
	// spokenSentences and spokenWords cap the spoken version.
	spokenSentences, spokenWords = 3, 60
)

// flaws holds what is wrong with a reply. A reply with a hard flaw cannot be used. One with
// only soft flaws is worth a retry, and is used anyway when the retry is no better.
type flaws struct {
	// hard lists missing parts and broken rules.
	hard []string
	// soft lists limits the reply runs past.
	soft []string
}

// none reports whether nothing is wrong.
func (f flaws) none() bool {
	return len(f.hard) == 0 && len(f.soft) == 0
}

// text returns every flaw in words the model can act on.
func (f flaws) text() string {
	return strings.Join(slices.Concat(f.hard, f.soft), "; ")
}

// require adds a hard flaw when the field called name is empty.
func (f *flaws) require(name, value string) {
	if value == "" {
		f.hard = append(f.hard, name+" is empty")
	}
}

// cleanSkeleton trims s, drops blank entries and unknown moves, and returns what is wrong with
// it.
func cleanSkeleton(s *Skeleton) flaws {
	trimEach(&s.Constraint, &s.Tradeoff, &s.CostOfInaction, &s.Decision, &s.Point,
		&s.Belief, &s.Act, &s.IgnoredThing, &s.Undoes, &s.Turn, &s.Stakes)
	s.Chain = trimAll(s.Chain)
	players := make([]Player, 0, len(s.Players))
	for _, p := range s.Players {
		trimEach(&p.Name, &p.Role)
		if p.Name != "" {
			players = append(players, p)
		}
	}
	s.Players = players
	moves := make([]Move, 0, mostMoves)
	for _, m := range s.Moves {
		if m.known() && !slices.Contains(moves, m) && len(moves) < mostMoves {
			moves = append(moves, m)
		}
	}
	s.Moves = moves

	var f flaws
	f.require("decision", s.Decision)
	f.require("point", s.Point)
	f.require("cost_of_inaction", s.CostOfInaction)
	f.require("belief", s.Belief)
	f.require("act", s.Act)
	f.require("undoes", s.Undoes)
	f.require("turn", s.Turn)
	f.require("stakes", s.Stakes)
	if s.IgnoredIsWarning && s.IgnoredThing == "" {
		f.soft = append(f.soft, "ignored_is_warning is true and ignored_thing is empty")
	}
	if len(s.Moves) == 0 {
		f.hard = append(f.hard, "moves needs one or two of the listed moves")
	}
	if len(s.Players) == 0 {
		f.hard = append(f.hard, "players needs at least one entry with a name")
	}
	if len(s.Chain) < fewestLinks {
		f.hard = append(f.hard,
			fmt.Sprintf("causal_chain needs at least %d links, got %d", fewestLinks, len(s.Chain)))
	}
	return f
}

// cleanScouted trims s, drops incomplete images, and settles Keep: an image for each preferred
// world first, whether or not the scout picked it, and then the scout's own picks, up to mostKept
// different positions or one for each preferred world, whichever is more. Keep ends up empty when
// the scout picked nothing. With noWarnings set, an image built on a warning is never kept, and
// nothing takes its place. It returns what is wrong with s. A preferred world with no image to keep
// is a soft flaw.
func cleanScouted(s *Scouted, preferred []string, noWarnings bool) flaws {
	moved := make(map[int]int, len(s.Images))
	images := make([]Image, 0, len(s.Images))
	for i, img := range s.Images {
		img.World = util.CollapseSpace(img.World)
		trimEach(&img.Scene, &img.SameAct, &img.Mechanism)
		img.PictureWarning = warningName(img.PictureWarning)
		if slices.Contains([]string{img.World, img.Scene, img.SameAct, img.Mechanism}, "") ||
			!img.Move.known() {
			continue
		}
		images = append(images, img)
		moved[i+1] = len(images)
	}
	s.Images = images

	barred := func(pos int) bool { return noWarnings && images[pos-1].PictureWarning != "" }
	picks := make([]int, 0, len(images))
	for _, pos := range s.Keep {
		if to, ok := moved[pos]; ok {
			picks = append(picks, to)
		}
	}
	picks = slices.DeleteFunc(picks, barred)
	all := slices.Clone(picks)
	for i := range images {
		if !barred(i + 1) {
			all = append(all, i+1)
		}
	}
	var f flaws
	var named []int
	for _, w := range preferred {
		at := slices.IndexFunc(all, func(pos int) bool {
			return worldKey(images[pos-1].World) == worldKey(w)
		})
		if at < 0 {
			f.soft = append(f.soft, fmt.Sprintf("no image has the world %q, exactly as written", w))
			continue
		}
		images[all[at]-1].World = w
		named = append(named, all[at])
	}
	most := max(mostKept, len(preferred))
	s.Keep = make([]int, 0, most)
	for _, pos := range slices.Concat(named, picks) {
		if len(s.Keep) < most && !slices.Contains(s.Keep, pos) {
			s.Keep = append(s.Keep, pos)
		}
	}
	if len(images) < fewestImages {
		f.hard = append(f.hard, fmt.Sprintf("images needs ten complete entries, got %d", len(images)))
	}
	return f
}

// cleanCandidate trims c, sets its world and move to those of the image it was drawn from, and
// returns what is wrong with it.
func cleanCandidate(c *Candidate, world string, move Move) flaws {
	c.World, c.Move = world, move
	trimEach(&c.OneLiner, &c.Spoken, &c.BreaksDown)
	c.Mappings = cleanMappings(c.Mappings)

	var f flaws
	f.checkText(c.OneLiner, c.Spoken, c.BreaksDown)
	switch n := len(c.Mappings); {
	case n < fewestMappings:
		f.hard = append(f.hard,
			fmt.Sprintf("mappings needs at least %d complete entries, got %d", fewestMappings, n))
	case n > mostMappings:
		f.soft = append(f.soft,
			fmt.Sprintf("mappings has %d entries, and the limit is %d", n, mostMappings))
	}
	return f
}

// cleanPlainLine trims p and returns what is wrong with it.
func cleanPlainLine(p *PlainLine) flaws {
	trimEach(&p.OneLiner, &p.Spoken, &p.BreaksDown)
	var f flaws
	f.checkText(p.OneLiner, p.Spoken, p.BreaksDown)
	return f
}

// cleanPlainLines trims p, drops any line past plainLines, and returns what is wrong with it.
func cleanPlainLines(p *PlainLines) flaws {
	var f flaws
	if len(p.Lines) < plainLines {
		f.hard = append(f.hard, fmt.Sprintf("lines needs %d entries, got %d", plainLines, len(p.Lines)))
		return f
	}
	p.Lines = p.Lines[:plainLines]
	for i := range p.Lines {
		line := cleanPlainLine(&p.Lines[i])
		f.hard = append(f.hard, line.hard...)
		f.soft = append(f.soft, line.soft...)
	}
	if strings.EqualFold(p.Lines[0].OneLiner, p.Lines[1].OneLiner) {
		f.hard = append(f.hard, "both lines have the same one_liner")
	}
	return f
}

// cleanHearing trims h and returns what is wrong with it.
func cleanHearing(h *Hearing) flaws {
	trimEach(&h.About, &h.Wrong, &h.Names)
	var f flaws
	f.require("about", h.About)
	f.require("wrong", h.Wrong)
	return f
}

// named reports whether h holds words from line that name the real situation. Words taken from
// several places each have to be in line.
func (h Hearing) named(line string) bool {
	parts := quotes(h.Names)
	return len(parts) > 0 && !slices.ContainsFunc(parts, func(words string) bool {
		return !holds(line, words)
	})
}

// quotes splits words copied from a line at each semicolon, ellipsis, and line break, and returns
// the parts without the punctuation around them. Parts with no letter or digit are left out.
func quotes(words string) []string {
	edge := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
	var out []string
	for part := range strings.SplitSeq(
		strings.NewReplacer("...", ";", "…", ";", "\n", ";").Replace(words), ";") {
		if part = strings.TrimFunc(part, edge); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// holds reports whether line contains words. Case, spacing, and curly quotes do not matter.
func holds(line, words string) bool {
	plain := func(s string) string {
		s = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`).Replace(s)
		return strings.ToLower(util.CollapseSpace(s))
	}
	return strings.Contains(plain(line), plain(words))
}

// warningName returns the name of a warning trimmed, or "" when it is only a word for there being
// none.
func warningName(s string) string {
	s = strings.TrimSpace(s)
	switch strings.ToLower(strings.Trim(s, ".\"'()")) {
	case "", "none", "empty", "n/a":
		return ""
	}
	return s
}

// blames reports whether h took the people for knowing what they did when the harm happened, and s
// says they did not. Any other pair of answers is fine.
func (h Hearing) blames(s Skeleton) bool {
	return h.Knew == KnewYes && s.Knew == KnewNo
}

// spokenWarns reports whether the only thing wrong with c is a warning that its spoken version has
// and its one-liner does not.
func (v Verdict) spokenWarns(c Candidate) bool {
	if !slices.Equal(v.Fails, []Fail{FailSameThing}) {
		return false
	}
	parts := quotes(v.PictureWarning)
	in := func(line string) bool {
		return slices.ContainsFunc(parts, func(words string) bool { return holds(line, words) })
	}
	return in(c.Spoken) && !in(c.OneLiner)
}

// checkText adds what is wrong with the three parts every line has, plain or not.
func (f *flaws) checkText(oneLiner, spoken, breaksDown string) {
	f.require("one_liner", oneLiner)
	f.require("spoken", spoken)
	f.require("breaks_down", breaksDown)
	f.checkLine("one_liner", oneLiner, lineSentences, lineWords)
	f.checkLine("spoken", spoken, spokenSentences, spokenWords)
}

// checkLine adds a hard flaw when text opens like a lesson, and a soft one for each limit it
// runs past. Name is the field that holds text.
func (f *flaws) checkLine(name, text string, sentences, words int) {
	if o := teachingOpener(text); o != "" {
		f.hard = append(f.hard, fmt.Sprintf("%s opens with %q, which sounds like a lesson", name, o))
	}
	if n := sentenceCount(text); n > sentences {
		f.soft = append(f.soft,
			fmt.Sprintf("%s has %d sentences, and the limit is %d", name, n, sentences))
	}
	if n := wordCount(text); n > words {
		f.soft = append(f.soft, fmt.Sprintf("%s has %d words, and the limit is %d", name, n, words))
	}
}

// teachingOpener returns the opener that makes text sound like a lesson, or "" when it starts
// some other way. Case, spacing, and opening quotes do not matter.
func teachingOpener(text string) string {
	text = strings.ToLower(strings.ReplaceAll(util.CollapseSpace(text), "’", "'"))
	text = strings.TrimLeft(text, openers+" ")
	for _, o := range []string{
		"imagine", "picture", "think of", "think about", "let's say", "suppose", "you know how",
		"it's like when", "have you ever",
	} {
		rest, ok := strings.CutPrefix(text, o)
		if next, _ := utf8.DecodeRuneInString(rest); ok && !unicode.IsLetter(next) {
			return o
		}
	}
	return ""
}

// wordCount returns how many words text holds. A dash standing on its own is not a word.
func wordCount(text string) int {
	n := 0
	for _, w := range strings.Fields(text) {
		if strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			n++
		}
	}
	return n
}

// cleanVerdict trims v, the verdict on c, drops repeated failures, and returns what is wrong with
// it. A verdict with no conclusion, or with a failure the gate was not offered, cannot be used. A
// warning quoted in words that c does not hold is a soft flaw.
func cleanVerdict(v *Verdict, c Candidate) flaws {
	trimEach(&v.Conclusion, &v.Fix)
	v.PictureWarning = warningName(v.PictureWarning)
	v.Problems = trimAll(v.Problems)
	var f flaws
	for _, words := range quotes(v.PictureWarning) {
		if !holds(c.OneLiner, words) && !holds(c.Spoken, words) {
			f.soft = append(f.soft, fmt.Sprintf(
				"picture_warning has %q, which is not in the line: copy its exact words", words))
		}
	}
	f.require("conclusion", v.Conclusion)
	fails := make([]Fail, 0, len(v.Fails))
	for _, x := range v.Fails {
		switch {
		case !x.known():
			f.hard = append(f.hard, fmt.Sprintf("fails holds %q, which is not a listed failure", string(x)))
		case !slices.Contains(fails, x):
			fails = append(fails, x)
		}
	}
	v.Fails = fails
	var spoken []SpokenFail
	for _, x := range v.SpokenFails {
		switch {
		case !x.known():
			f.hard = append(f.hard,
				fmt.Sprintf("spoken_fails holds %q, which is not a listed failure", string(x)))
		case c.Spoken != "" && !slices.Contains(spoken, x):
			spoken = append(spoken, x)
		}
	}
	v.SpokenFails = spoken
	return f
}

// cleanRanking trims r and returns what is wrong with it. Its order has to name every one of
// labels exactly once and nothing else.
func cleanRanking(r *Ranking, labels []string) flaws {
	r.Note = strings.TrimSpace(r.Note)
	for i := range r.Order {
		r.Order[i] = strings.ToUpper(strings.TrimSpace(r.Order[i]))
	}
	var f flaws
	if !slices.Equal(slices.Sorted(slices.Values(r.Order)), slices.Sorted(slices.Values(labels))) {
		f.hard = append(f.hard, fmt.Sprintf("order has to name each of %s exactly once, got %s",
			strings.Join(labels, ", "), strings.Join(r.Order, ", ")))
	}
	return f
}

// cleanMappings returns ms trimmed, without any entry missing either side.
func cleanMappings(ms []Mapping) []Mapping {
	out := make([]Mapping, 0, len(ms))
	for _, m := range ms {
		trimEach(&m.Analogy, &m.Real)
		if m.Analogy != "" && m.Real != "" {
			out = append(out, m)
		}
	}
	return out
}

// trimEach trims every string it is given in place.
func trimEach(fields ...*string) {
	for _, s := range fields {
		*s = strings.TrimSpace(*s)
	}
}

// trimAll returns xs trimmed, without blank entries.
func trimAll(xs []string) []string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}
