package render

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"

	"github.com/dcadolph/ferry/internal/engine"
)

// Sizes of the styled output, in columns.
const (
	// panelMax caps the width of the panel with the lines to say so it reads as a short block.
	panelMax = 84
	// fieldLabel is the width of the right-aligned skeleton labels.
	fieldLabel = 18
)

// fancy renders a result with borders, panels, tables, and truecolor for a terminal.
type fancy struct {
	// p holds the colors.
	p palette
	// cols is the width the output fits in.
	cols int
}

// newFancy returns a fancy renderer for the width that Width makes of cols, colored for a dark
// background when dark is true.
func newFancy(cols int, dark bool) fancy {
	return fancy{p: newPalette(dark), cols: Width(cols)}
}

// textOut returns the full styled output for res: with showWork the work first, then the
// finalists, so the output ends on the text to say.
func (f fancy) textOut(res engine.Result, showWork bool) string {
	out := f.finalists(res.Finalists)
	if showWork {
		out = f.work(res) + "\n" + out
	}
	return out
}

// finalists returns what stands for what in the winner, where it breaks, and its world, then the
// other finalists with the second one last, and at the end the winner's lines in a panel. A plain
// winner shows only where a listener would push.
func (f fancy) finalists(fs []engine.Finalist) string {
	win := winner(fs).Candidate
	var parts []string
	if win.Plain() {
		parts = append(parts,
			" "+fg(f.p.warn).Bold(true).Render("Where a sharp listener would push"),
			f.para(win.BreaksDown, 3), "")
	} else {
		parts = append(parts,
			f.title("What stands for what"),
			f.mappings(win.Mappings),
			"",
			" "+fg(f.p.warn).Bold(true).Render("Where it breaks"),
			f.para(win.BreaksDown, 3),
			"",
			"   "+fg(f.p.muted).Render("World: ")+fg(f.p.accent2).Bold(true).Render(win.World),
			"")
	}
	if rest := others(fs); len(rest) > 0 {
		parts = append(parts, f.title(moreTitle(len(rest))))
		for _, o := range rest {
			parts = append(parts, f.other(o.Candidate), "")
		}
	}
	parts = append(parts, f.title("Say it like this"), f.panel(win))
	return strings.Join(parts, "\n") + "\n"
}

// panel returns the lines to say in a panel with a blended border: the one-liner in bold, then
// the spoken version, when there is one, under a muted label.
func (f fancy) panel(c engine.Candidate) string {
	const padding = 3
	width := min(f.cols-2, panelMax)
	inner := width - 2*padding - 2
	body := fg(f.p.text).Bold(true).Width(inner).Render(c.OneLiner)
	if c.Spoken != "" {
		body += "\n\n" + fg(f.p.muted).Render("or, with a moment longer") + "\n" +
			fg(f.p.text).Width(inner).Render(c.Spoken)
	}
	return indentBlock(lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForegroundBlend(f.p.accent, f.p.accent2).
		Padding(1, padding).
		Width(width).
		Render(body), 1)
}

// other returns a finalist that is not the winner: its world or that it is the plain version,
// its one-liner, its spoken version, and where it breaks.
func (f fancy) other(c engine.Candidate) string {
	const indent = 3
	width := f.cols - indent
	label := breaksLabel(c)
	breaks := lipgloss.JoinHorizontal(lipgloss.Top, fg(f.p.warn).Render(label),
		fg(f.p.muted).Width(width-len(label)).Render(c.BreaksDown))
	parts := []string{
		fg(f.p.accent2).Bold(true).Width(width).Render(otherName(c)),
		fg(f.p.text).Bold(true).Width(width).Render(c.OneLiner),
	}
	if c.Spoken != "" {
		parts = append(parts, fg(f.p.text).Width(width).Render(c.Spoken))
	}
	return indentBlock(strings.Join(append(parts, breaks), "\n"), indent)
}

// title returns a small section title in bold muted text.
func (f fancy) title(s string) string {
	return " " + fg(f.p.muted).Bold(true).Render(s)
}

// heading returns a section heading in bold accent2 followed by a muted rule to the width.
func (f fancy) heading(s string) string {
	rule := max(f.cols-lipgloss.Width(s)-3, 3)
	return " " + fg(f.p.accent2).Bold(true).Render(s) + " " +
		fg(f.p.muted).Render(strings.Repeat("─", rule))
}

// para returns s wrapped to the width and indented by n spaces, in body text color.
func (f fancy) para(s string, n int) string {
	if s == "" {
		return strings.Repeat(" ", n) + fg(f.p.muted).Render(none)
	}
	return indentBlock(fg(f.p.text).Width(f.cols-n).Render(s), n)
}

// mappings returns what stands for what as two columns joined by an arrow, the analogy side
// padded to the widest entry and the real side wrapped beside it.
func (f fancy) mappings(ms []engine.Mapping) string {
	if len(ms) == 0 {
		return "   " + fg(f.p.muted).Render(none)
	}
	left := 0
	for _, m := range ms {
		left = max(left, lipgloss.Width(m.Analogy))
	}
	left = min(left, f.cols/3)
	arrow := fg(f.p.muted).Render(" → ")
	right := max(f.cols-3-left-3, minWidth/2)
	lines := make([]string, len(ms))
	for i, m := range ms {
		l := fg(f.p.accent).Bold(true).Width(left).Render(m.Analogy)
		r := fg(f.p.text).Width(right).Render(m.Real)
		lines[i] = lipgloss.JoinHorizontal(lipgloss.Top, "   ", l, arrow, r)
	}
	return strings.Join(lines, "\n")
}

// work returns the skeleton, every image, the drafts as a table and a card each, the rankings,
// and a card for the check of each sharpened text.
func (f fancy) work(res engine.Result) string {
	s := res.Skeleton
	parts := []string{
		f.heading("Skeleton"),
		"",
		f.players(s.Players),
		"",
		f.field("Constraint", s.Constraint),
		f.field("Tradeoff", s.Tradeoff),
		f.field("Cost of inaction", s.CostOfInaction),
		f.field("Decision", s.Decision),
		f.field("Point", s.Point),
		f.field("Belief", s.Belief),
		f.field("Act", s.Act),
		f.field("Undoes", s.Undoes),
		f.field("Turn", s.Turn),
		f.field("Stakes", s.Stakes),
		f.field("Moves", moveText(s.Moves)),
		"",
		f.title("Cause and effect"),
		f.chain(s.Chain),
		"",
		f.heading("Images"),
	}
	if len(res.Scouted) == 0 {
		parts = append(parts, "", "   "+fg(f.p.muted).Render(none))
	}
	for i, found := range res.Scouted {
		parts = append(parts, "", f.title("Round "+strconv.Itoa(i+1)), f.images(found))
	}
	parts = append(parts, "", f.heading("Drafts"), "")
	if order := passedFirst(res.Checked); len(order) == 0 {
		parts = append(parts, "   "+fg(f.p.muted).Render(none))
	} else {
		parts = append(parts, indentBlock(f.table(order), 1))
		for i, c := range order {
			parts = append(parts, "", f.card(i+1, c))
		}
	}
	if len(res.Judged) > 0 {
		parts = append(parts, "", f.heading("Rankings"))
		for i, j := range res.Judged {
			parts = append(parts, "", f.title("Ranking "+strconv.Itoa(i+1)), f.ranking(j))
		}
	}
	if checks := sharpened(res.Finalists); len(checks) > 0 {
		parts = append(parts, "", f.heading("Sharpened"))
		for _, c := range checks {
			parts = append(parts, "", f.card(0, c))
		}
	}
	return strings.Join(parts, "\n") + "\n"
}

// images returns one round's images as a numbered list, each with its world, move, and scene.
// The kept ones have a check mark and a bright world, and the rest are muted.
func (f fancy) images(found engine.Scouted) string {
	numWidth := len(strconv.Itoa(len(found.Images))) + 1
	lines := make([]string, len(found.Images))
	for i, img := range found.Images {
		mark, world, scene := " ", fg(f.p.muted), fg(f.p.muted)
		if slices.Contains(found.Keep, i+1) {
			mark = fg(f.p.good).Bold(true).Render("✓")
			world, scene = fg(f.p.accent).Bold(true), fg(f.p.text)
		}
		num := fg(f.p.muted).Width(numWidth).Align(lipgloss.Right).Render(strconv.Itoa(i + 1))
		text := world.Render(img.World) + fg(f.p.muted).Render(" · "+img.Move.Label()) + "  " +
			scene.Render(img.Scene)
		lines[i] = lipgloss.JoinHorizontal(lipgloss.Top, "   ", mark, num, "  ",
			lipgloss.NewStyle().Width(f.cols-6-numWidth).Render(text))
	}
	return strings.Join(lines, "\n")
}

// ranking returns one judge call's order, best first, with the letter it knew each draft by, and
// its note.
func (f fancy) ranking(j engine.Judged) string {
	places := make([]string, len(j.Order))
	for i, p := range j.Order {
		places[i] = p.World + " (" + p.Label + ")"
	}
	out := f.chain(places)
	if j.Note != "" {
		out += "\n" + indentBlock(fg(f.p.muted).Width(f.cols-3).Render(j.Note), 3)
	}
	return out
}

// passedFirst returns the drafts with the ones that passed first, and each group in its
// original order.
func passedFirst(checked []engine.Checked) []engine.Checked {
	out := slices.Clone(checked)
	slices.SortStableFunc(out, func(a, b engine.Checked) int {
		switch {
		case a.Verdict.Passed() == b.Verdict.Passed():
			return 0
		case a.Verdict.Passed():
			return -1
		}
		return 1
	})
	return out
}

// players returns the players as a table with rounded borders.
func (f fancy) players(ps []engine.Player) string {
	if len(ps) == 0 {
		return "   " + fg(f.p.muted).Render("Players: "+none)
	}
	rows := make([][]string, len(ps))
	for i, p := range ps {
		rows[i] = []string{p.Name, p.Role}
	}
	t := table.New().
		Border(lipgloss.RoundedBorder()).
		BorderStyle(fg(f.p.muted)).
		Headers("Player", "Role").
		Rows(rows...).
		Width(f.cols - 2).
		Wrap(true).
		StyleFunc(func(row, col int) lipgloss.Style {
			s := lipgloss.NewStyle().Padding(0, 1)
			switch {
			case row == table.HeaderRow:
				return s.Foreground(f.p.accent2).Bold(true)
			case col == 0:
				return s.Foreground(f.p.text).Bold(true)
			}
			return s.Foreground(f.p.text)
		})
	return indentBlock(t.Render(), 1)
}

// field returns one skeleton field: a right-aligned muted label and its text wrapped beside it.
func (f fancy) field(label, text string) string {
	l := fg(f.p.muted).Width(fieldLabel).Align(lipgloss.Right).PaddingRight(2).Render(label)
	if text == "" {
		return l
	}
	r := fg(f.p.text).Width(f.cols - fieldLabel - 1).Render(text)
	return lipgloss.JoinHorizontal(lipgloss.Top, " ", l, r)
}

// chain returns the cause and effect steps, each number in accent with its text wrapped beside
// it.
func (f fancy) chain(steps []string) string {
	if len(steps) == 0 {
		return "   " + fg(f.p.muted).Render(none)
	}
	numWidth := len(strconv.Itoa(len(steps))) + 2
	lines := make([]string, len(steps))
	for i, step := range steps {
		n := fg(f.p.accent).Bold(true).Width(numWidth).Align(lipgloss.Right).
			Render(strconv.Itoa(i+1)) + " "
		r := fg(f.p.text).Width(f.cols - 3 - numWidth - 1).Render(step)
		lines[i] = lipgloss.JoinHorizontal(lipgloss.Top, "   ", n, r)
	}
	return strings.Join(lines, "\n")
}

// table returns the drafts as a table with rounded borders: number, name, move, round, and status
// pill. A plain line has no move. The names of dropped drafts are muted.
func (f fancy) table(order []engine.Checked) string {
	rows := make([][]string, len(order))
	for i, c := range order {
		rows[i] = []string{
			strconv.Itoa(i + 1), c.Candidate.Name(), c.Candidate.Move.Label(),
			strconv.Itoa(c.Round), f.p.pill(c.Verdict.Passed()),
		}
	}
	build := func() *table.Table {
		return table.New().
			Border(lipgloss.RoundedBorder()).
			BorderStyle(fg(f.p.muted)).
			Headers("#", "Line", "Move", "Round", "Status").
			Rows(rows...).
			StyleFunc(func(row, col int) lipgloss.Style {
				s := lipgloss.NewStyle().Padding(0, 1)
				switch {
				case row == table.HeaderRow:
					return s.Foreground(f.p.accent2).Bold(true)
				case col == 1 && order[row].Verdict.Passed():
					return s.Foreground(f.p.text).Bold(true)
				case col < 4:
					return s.Foreground(f.p.muted)
				}
				return s
			})
	}
	out := build().Render()
	if lipgloss.Width(out) > f.cols-1 {
		out = build().Width(f.cols - 1).Wrap(true).Render()
	}
	return out
}

// card returns one checked line as a card with a thick left bar, green when it passed and red when
// it was dropped: a header with its number, name, pill, move, and round, then its one-liner, its
// spoken version, what a stranger heard, what a listener would conclude, and its problems. A
// number under 1 is left out, and so is the move of a plain line.
func (f fancy) card(number int, c engine.Checked) string {
	passed := c.Verdict.Passed()
	bar := f.p.bad
	if passed {
		bar = f.p.good
	}
	inner := f.cols - 4
	head := ""
	if number > 0 {
		head = fg(f.p.muted).Render("#"+strconv.Itoa(number)) + "  "
	}
	from := "round " + strconv.Itoa(c.Round)
	if !c.Candidate.Plain() {
		from = c.Candidate.Move.Label() + " · " + from
	}
	head += fg(f.p.text).Bold(true).Render(c.Candidate.Name()) + "  " + f.p.pill(passed) + "  " +
		fg(f.p.muted).Render(from)
	body := []string{
		lipgloss.NewStyle().Width(inner).Render(head),
		"",
		fg(f.p.text).Bold(true).Width(inner).Render(c.Candidate.OneLiner),
		"",
	}
	if c.Candidate.Spoken != "" {
		body = append(body, fg(f.p.text).Italic(true).Width(inner).Render(c.Candidate.Spoken), "")
	}
	if h := c.Hearing; h.About != "" {
		for _, line := range []string{
			"Stranger hears: " + h.About, "Doing wrong: " + h.Wrong,
			"Named by: " + cmp.Or(h.Names, none),
		} {
			body = append(body, fg(f.p.muted).Width(inner).Render(line))
		}
	}
	if c.Verdict.Conclusion != "" {
		body = append(body, fg(f.p.muted).Width(inner).
			Render("Listener concludes: "+c.Verdict.Conclusion))
	}
	body = append(body, f.problems(c.Verdict, inner))
	return indentBlock(lipgloss.NewStyle().
		Border(lipgloss.ThickBorder(), false, false, false, true).
		BorderForeground(bar).
		PaddingLeft(1).
		Render(strings.Join(body, "\n")), 1)
}

// problems returns the reasons a comparison failed on one line, then each problem behind a warn
// marker with its text wrapped beside it, or a muted line that says there are none.
func (f fancy) problems(v engine.Verdict, width int) string {
	if len(v.Fails) == 0 && len(v.Problems) == 0 {
		return fg(f.p.muted).Render("No problems found.")
	}
	var lines []string
	if len(v.Fails) > 0 {
		lines = append(lines, fg(f.p.warn).Bold(true).Width(width).Render(failText(v.Fails)))
	}
	marker := fg(f.p.warn).Bold(true).Render("▸ ")
	for _, p := range v.Problems {
		text := fg(f.p.text).Width(width - 2).Render(p)
		lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, marker, text))
	}
	return strings.Join(lines, "\n")
}

// indentBlock puts n spaces before every line of s.
func indentBlock(s string, n int) string {
	lead := strings.Repeat(" ", n)
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = lead + lines[i]
	}
	return strings.Join(lines, "\n")
}
