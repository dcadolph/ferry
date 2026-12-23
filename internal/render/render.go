// Package render formats an engine result as text for the terminal, styled when wanted.
package render

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"strings"
	"text/template"
	"unicode/utf8"

	"github.com/dcadolph/ferry/internal/engine"
)

// Names of the templates in text.tmpl.
const (
	// finalistsPart prints the winner's parts, the other finalists, and the lines to say.
	finalistsPart = "finalists"
	// workPart prints everything the run did on the way to the finalists.
	workPart = "work"
)

// textSource holds the text output templates.
//
//go:embed text.tmpl
var textSource string

// textTemplate parses the plain text output templates, wrapping text to cols.
func textTemplate(cols int) (*template.Template, error) {
	l := layout{cols: Width(cols)}
	return template.New("text").Funcs(template.FuncMap{
		"wrap":      func(s string) string { return Wrap(s, l.cols) },
		"hang":      func(prefix, s string) string { return Hang(prefix, s, l.cols) },
		"winner":    winner,
		"others":    others,
		"more":      moreTitle,
		"other":     l.other,
		"field":     l.field,
		"moves":     moveText,
		"players":   l.players,
		"steps":     l.steps,
		"images":    l.images,
		"table":     l.table,
		"rule":      l.rule,
		"draft":     l.draft,
		"check":     l.check,
		"rankings":  l.rankings,
		"sharpened": sharpened,
	}).Parse(textSource)
}

// Text writes res to w: with showWork first the work that Work prints and a blank line, then
// what stands for what in the winner, where it breaks, and its world, then the other finalists
// with the second best last, and at the end the winner's lines, so the output always ends on
// the text to say. A plain winner shows only where a listener would push before the others. When
// st is on, the output is the styled layout with panels, tables, and colors for a dark background
// unless st is set for a light one. Otherwise it is plain text. Either way it fits the width that
// Width makes of cols. Nothing is written when a template fails.
func Text(w io.Writer, res engine.Result, showWork bool, st Style, cols int) error {
	if st.On() {
		return fancyOut(w, newFancy(cols, !st.light).textOut(res, showWork))
	}
	parts := []string{finalistsPart}
	if showWork {
		parts = []string{workPart, finalistsPart}
	}
	return plainOut(w, res, cols, parts...)
}

// Work writes the work behind res to w: the skeleton, every image with the kept ones marked,
// every draft with what a stranger heard in it and its verdict, the rankings, and the check of
// each sharpened text. A sharpened text that did not pass is printed there, since its finalist is
// then the draft. Work suits a run where nothing passed, since it leaves out the missing
// finalists. It is styled or plain as Text describes, and fits the width that Width makes of
// cols. Nothing is written when the template fails.
func Work(w io.Writer, res engine.Result, st Style, cols int) error {
	if st.On() {
		return fancyOut(w, newFancy(cols, !st.light).work(res))
	}
	return plainOut(w, res, cols, workPart)
}

// plainOut writes the named templates to w in order, with a blank line between them.
func plainOut(w io.Writer, res engine.Result, cols int, parts ...string) error {
	t, err := textTemplate(cols)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRender, err)
	}
	var buf bytes.Buffer
	for i, part := range parts {
		if i > 0 {
			buf.WriteByte('\n')
		}
		if err := t.ExecuteTemplate(&buf, part, res); err != nil {
			return fmt.Errorf("%w: %w", ErrRender, err)
		}
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}

// fancyOut writes styled output to w through ColorWriter.
func fancyOut(w io.Writer, s string) error {
	if _, err := io.WriteString(ColorWriter(w), s); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}

// Wrap breaks each line of s at spaces so no line runs past cols runes. A word longer than
// cols gets a line of its own. Existing line breaks are kept and runs of spaces collapse to one.
func Wrap(s string, cols int) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = wrapLine(line, cols)
	}
	return strings.Join(lines, "\n")
}

// wrapLine wraps one line that holds no line breaks.
func wrapLine(line string, cols int) string {
	var b strings.Builder
	col := 0
	for _, word := range strings.Fields(line) {
		n := utf8.RuneCountInString(word)
		switch {
		case col == 0:
		case col+1+n > cols:
			b.WriteByte('\n')
			col = 0
		default:
			b.WriteByte(' ')
			col++
		}
		b.WriteString(word)
		col += n
	}
	return b.String()
}
