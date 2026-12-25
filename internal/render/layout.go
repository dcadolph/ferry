package render

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/dcadolph/ferry/internal/engine"
)

// Layout widths, in columns.
const (
	// DefaultWidth is the width used when the output is not a terminal.
	DefaultWidth = 80
	// MaxWidth caps the width so prose stays readable in a wide terminal.
	MaxWidth = 100
	// minWidth is the narrowest width text is wrapped to, whatever the terminal says.
	minWidth = 40
	// pad is the indent of the items under a heading.
	pad = "  "
	// subPad is the indent of the lines under a subheading.
	subPad = "    "
	// labelWidth fits the longest skeleton label, "Cost of inaction", and a two-space gap.
	labelWidth = 18
	// none is the placeholder for an empty list or field.
	none = "(none)"
)

// Width returns cols clamped to the range ferry wraps text in. A width under 1 means the width
// is unknown and gets DefaultWidth.
func Width(cols int) int {
	switch {
	case cols < 1:
		return DefaultWidth
	case cols < minWidth:
		return minWidth
	case cols > MaxWidth:
		return MaxWidth
	}
	return cols
}

// Hang wraps text to cols with prefix in front of the first line and the later lines indented
// to line up under the first line's text. An empty text returns the prefix with its trailing
// spaces cut.
func Hang(prefix, text string, cols int) string {
	if text == "" {
		return strings.TrimRight(prefix, " ")
	}
	width := utf8.RuneCountInString(prefix)
	room := max(cols-width, minWidth/2)
	lines := strings.Split(Wrap(text, room), "\n")
	indent := strings.Repeat(" ", width)
	for i := range lines {
		if i == 0 {
			lines[i] = prefix + lines[i]
			continue
		}
		if lines[i] != "" {
			lines[i] = indent + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}

// padRight returns s with spaces after it to make it n runes wide.
func padRight(s string, n int) string {
	if gap := n - utf8.RuneCountInString(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s
}

// layout lays out the plain work section in columns for one width.
type layout struct {
	// cols is the width lines are wrapped to.
	cols int
}

// field returns one skeleton field: an indented label in a fixed column and its text wrapped
// in the column beside it.
func (l layout) field(label, text string) string {
	gap := strings.Repeat(" ", labelWidth-utf8.RuneCountInString(label))
	return Hang(pad+label+gap, text, l.cols)
}

// players returns the players as two columns, names and roles. The name column fits the
// longest name that is no wider than a third of the width. A longer name gets a line of its
// own with its role on the line below, in the role column.
func (l layout) players(ps []engine.Player) string {
	if len(ps) == 0 {
		return subPad + none
	}
	limit, nameCol := l.cols/3, 0
	for _, p := range ps {
		if n := utf8.RuneCountInString(p.Name); n <= limit {
			nameCol = max(nameCol, n)
		}
	}
	width := len(subPad) + nameCol + 2
	lines := make([]string, 0, len(ps))
	for _, p := range ps {
		if utf8.RuneCountInString(p.Name) > nameCol {
			role := Hang(strings.Repeat(" ", width), p.Role, l.cols)
			lines = append(lines, subPad+p.Name, role)
			continue
		}
		lines = append(lines, Hang(subPad+padRight(p.Name, nameCol+2), p.Role, l.cols))
	}
	return strings.Join(lines, "\n")
}

// steps returns the cause and effect steps as a numbered list, each step wrapped under its own
// text.
func (l layout) steps(chain []string) string {
	if len(chain) == 0 {
		return subPad + none
	}
	digits := len(strconv.Itoa(len(chain)))
	lines := make([]string, len(chain))
	for i, step := range chain {
		num := padRight(strconv.Itoa(i+1)+".", digits+1) + " "
		lines[i] = Hang(subPad+num, step, l.cols)
	}
	return strings.Join(lines, "\n")
}

// bullets returns items as a dashed list, each item wrapped under its own text.
func (l layout) bullets(items []string) string {
	lines := make([]string, len(items))
	for i, item := range items {
		lines[i] = Hang(subPad+"- ", item, l.cols)
	}
	return strings.Join(lines, "\n")
}

// images returns every image the scouts found as one numbered list per round, with the kept
// ones marked by a star.
func (l layout) images(scouted []engine.Scouted) string {
	blocks := make([]string, len(scouted))
	for i, found := range scouted {
		lines := []string{pad + "Round " + strconv.Itoa(i+1)}
		digits := len(strconv.Itoa(len(found.Images)))
		for j, img := range found.Images {
			mark := " "
			if slices.Contains(found.Keep, j+1) {
				mark = "*"
			}
			num := strings.Repeat(" ", digits-len(strconv.Itoa(j+1))) + strconv.Itoa(j+1)
			lines = append(lines, Hang(pad+mark+" "+num+". ",
				img.World+" ("+img.Move.Label()+"): "+img.Scene, l.cols))
		}
		blocks[i] = strings.Join(lines, "\n")
	}
	return strings.Join(blocks, "\n\n")
}

// table returns one row per draft with its name, round, and verdict, under a header.
func (l layout) table(checked []engine.Checked) string {
	nameCol := len("Line")
	for _, c := range checked {
		nameCol = max(nameCol, utf8.RuneCountInString(c.Candidate.Name()))
	}
	lines := []string{pad + padRight("Line", nameCol) + "  Round  Verdict"}
	for _, c := range checked {
		lines = append(lines, pad+padRight(c.Candidate.Name(), nameCol)+"  "+
			padRight(strconv.Itoa(c.Round), len("Round"))+"  "+verdictWord(c.Verdict.Passed()))
	}
	return strings.Join(lines, "\n")
}

// rule returns a divider line that names a checked line: its world and move, or that it is plain,
// then its round and verdict, followed by a rule to the width.
func (l layout) rule(c engine.Checked) string {
	names := []string{c.Candidate.Name()}
	if !c.Candidate.Plain() {
		names = append(names, c.Candidate.Move.Label())
	}
	label := strings.Join(append(names, "round "+strconv.Itoa(c.Round),
		verdictWord(c.Verdict.Passed())), " · ")
	used := len(pad) + 3 + utf8.RuneCountInString(label) + 1
	tail := max(l.cols-used, 3)
	return pad + "── " + label + " " + strings.Repeat("─", tail)
}

// draft returns the one-liner of c above its spoken version, when it has one, indented.
func (l layout) draft(c engine.Candidate) string {
	if c.Spoken == "" {
		return Hang(subPad, c.OneLiner, l.cols)
	}
	return Hang(subPad, c.OneLiner, l.cols) + "\n\n" + Hang(subPad, c.Spoken, l.cols)
}

// check returns what a stranger heard in c, when someone heard it, and then the gate's result.
func (l layout) check(c engine.Checked) string {
	verdict := l.verdict(c.Verdict)
	if c.Hearing.About == "" {
		return verdict
	}
	return strings.Join([]string{
		Hang(subPad+"Stranger hears: ", c.Hearing.About, l.cols),
		Hang(subPad+"Doing wrong: ", c.Hearing.Wrong, l.cols),
		Hang(subPad+"Named by: ", cmp.Or(c.Hearing.Names, none), l.cols),
		verdict,
	}, "\n")
}

// verdict returns the gate's result: what a listener would conclude, then the reasons it failed
// with its problems as a dashed list, or a line that says there are none.
func (l layout) verdict(v engine.Verdict) string {
	var lines []string
	if v.Conclusion != "" {
		lines = append(lines, Hang(subPad+"Listener concludes: ", v.Conclusion, l.cols))
	}
	if len(v.Fails) == 0 && len(v.Problems) == 0 {
		return strings.Join(append(lines, subPad+"Problems: none"), "\n")
	}
	head := subPad + "Problems"
	if len(v.Fails) > 0 {
		head = Hang(head+": ", failText(v.Fails), l.cols)
	}
	lines = append(lines, head)
	if len(v.Problems) > 0 {
		lines = append(lines, l.bullets(v.Problems))
	}
	return strings.Join(lines, "\n")
}

// rankings returns each judge call's order, best first, with the letter it knew each draft by,
// and its note.
func (l layout) rankings(judged []engine.Judged) string {
	blocks := make([]string, len(judged))
	for i, j := range judged {
		lines := []string{pad + "Ranking " + strconv.Itoa(i+1)}
		for rank, place := range j.Order {
			num := padRight(strconv.Itoa(rank+1)+".", len(strconv.Itoa(len(j.Order)))+1)
			lines = append(lines, Hang(subPad+num+" ", place.World+" ("+place.Label+")", l.cols))
		}
		if j.Note != "" {
			lines = append(lines, Hang(subPad, j.Note, l.cols))
		}
		blocks[i] = strings.Join(lines, "\n")
	}
	return strings.Join(blocks, "\n\n")
}

// other returns a finalist that is not the winner: its world or that it is the plain version, its
// lines, and where it breaks.
func (l layout) other(c engine.Candidate) string {
	return Hang(pad, otherName(c), l.cols) + "\n" + l.draft(c) + "\n\n" +
		Hang(subPad+breaksLabel(c), c.BreaksDown, l.cols)
}

// otherName returns the name c is listed under among the finalists.
func otherName(c engine.Candidate) string {
	if c.Plain() {
		return "The plain version"
	}
	return c.World
}

// breaksLabel returns the label in front of where c breaks. A plain line has no picture to break,
// so its label is about what a listener would say back.
func breaksLabel(c engine.Candidate) string {
	if c.Plain() {
		return "Pushback: "
	}
	return "Breaks: "
}

// winner returns the first finalist, the one to say, or an empty one when there are none.
func winner(fs []engine.Finalist) engine.Finalist {
	if len(fs) == 0 {
		return engine.Finalist{}
	}
	return fs[0]
}

// others returns the finalists after the winner, last one first, so the second one prints
// closest to the winner's lines.
func others(fs []engine.Finalist) []engine.Finalist {
	if len(fs) < 2 {
		return nil
	}
	out := slices.Clone(fs[1:])
	slices.Reverse(out)
	return out
}

// moreTitle returns the heading for n finalists after the winner.
func moreTitle(n int) string {
	switch n {
	case 1:
		return "One more"
	case 2:
		return "Two more"
	}
	return strconv.Itoa(n) + " more"
}

// sharpened returns the check of each finalist's sharpened text, in the order shown. A finalist
// whose sharpening failed or changed nothing has none.
func sharpened(fs []engine.Finalist) []engine.Checked {
	var out []engine.Checked
	for _, f := range fs {
		if f.Sharpened != nil {
			out = append(out, *f.Sharpened)
		}
	}
	return out
}

// moveText returns moves in words, e.g. "trap, small ask".
func moveText(moves []engine.Move) string {
	words := make([]string, len(moves))
	for i, m := range moves {
		words[i] = m.Label()
	}
	return strings.Join(words, ", ")
}

// failText returns the reasons a comparison failed in words, e.g. "easy out, talks down".
func failText(fails []engine.Fail) string {
	words := make([]string, len(fails))
	for i, f := range fails {
		words[i] = f.Label()
	}
	return strings.Join(words, ", ")
}

// verdictWord returns "passed" or "dropped".
func verdictWord(passed bool) string {
	if passed {
		return "passed"
	}
	return "dropped"
}
