package main

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/dcadolph/ferry/internal/engine"
)

// situationsText is the bake-off's test set.
//
//go:embed situations.md
var situationsText string

// expect is what the gate should say about a yardstick line.
type expect string

// Expectations a yardstick line can carry.
const (
	// expectPass marks a strong line that the gate should let through.
	expectPass expect = "pass"
	// expectFail marks a weak line that the gate should stop.
	expectFail expect = "fail"
	// expectWatch marks a line whose verdict is shown and never scored.
	expectWatch expect = "watch"
	// expectFirst marks a line that the judge should rank above its rivals. The gate skips it.
	expectFirst expect = "first"
)

// retiredSameProblem is a reason the gate no longer gives. Older yardstick lines and saved
// results still name it.
const retiredSameProblem engine.Fail = "same_problem"

// group is the set a scored yardstick line belongs to. Each has its own bar.
type group string

// Groups a scored line can belong to.
const (
	// groupFamous holds lines known to work. Being borrowed does not count against them.
	groupFamous group = "famous"
	// groupFresh holds lines written for the yardstick.
	groupFresh group = "fresh"
	// groupDraft holds weak lines that ferry once wrote.
	groupDraft group = "draft"
)

// entry is one situation, and for the yardstick one line about it.
type entry struct {
	// Title names the entry. It is unique within its file.
	Title string
	// Audience describes who hears the line.
	Audience string
	// Situation is the summary handed to every source.
	Situation string
	// Line is the comparison to gate. It is empty in the bake-off's situations.
	Line string
	// Spoken is the longer version of Line, for the gate. When it is empty, Line serves as both.
	Spoken string
	// Rivals lists weaker lines for the same situation. Only a line the judge ranks has any.
	Rivals []string
	// Expect is what the gate or the judge should say about Line.
	Expect expect
	// Group is the set a scored line counts toward. It is empty for a watched line.
	Group group
	// Reasons lists the failures that would be right for a weak line.
	Reasons []engine.Fail
}

// input returns the engine input for e.
func (e entry) input() engine.Input {
	return engine.Input{Summary: e.Situation, Audience: e.Audience}
}

// parseEntries reads entries from text. A line that starts with "## " opens an entry and names
// it, and each line under it is "Key: value" with the key Audience, Situation, Expect, Group,
// Line, Spoken, or Rival. Rival may repeat. Text above the first entry is ignored. Every entry needs an
// audience and a situation.
func parseEntries(text string) ([]entry, error) {
	var out []entry
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if title, ok := strings.CutPrefix(line, "## "); ok {
			out = append(out, entry{Title: strings.TrimSpace(title)})
			continue
		}
		if line == "" || len(out) == 0 {
			continue
		}
		if err := out[len(out)-1].set(line); err != nil {
			return nil, fmt.Errorf("%w: line %d: %w", ErrEntries, i+1, err)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: no entries found", ErrEntries)
	}
	seen := make(map[string]bool, len(out))
	for _, e := range out {
		switch {
		case e.Title == "" || seen[e.Title]:
			return nil, fmt.Errorf("%w: title %q is empty or used twice", ErrEntries, e.Title)
		case e.Audience == "" || e.Situation == "":
			return nil, fmt.Errorf("%w: %q needs an audience and a situation", ErrEntries, e.Title)
		}
		seen[e.Title] = true
	}
	return out, nil
}

// set stores one "Key: value" line in e.
func (e *entry) set(line string) error {
	key, value, ok := strings.Cut(line, ":")
	value = strings.TrimSpace(value)
	if !ok || value == "" {
		return fmt.Errorf("want Key: value, got %q", line)
	}
	switch key {
	case "Audience":
		e.Audience = value
	case "Situation":
		e.Situation = value
	case "Line":
		e.Line = value
	case "Spoken":
		e.Spoken = value
	case "Rival":
		e.Rivals = append(e.Rivals, value)
	case "Group":
		e.Group = group(value)
		if !slices.Contains([]group{groupFamous, groupFresh, groupDraft}, e.Group) {
			return fmt.Errorf("unknown group %q", value)
		}
	case "Expect":
		return e.setExpect(value)
	default:
		return fmt.Errorf("unknown key %q", key)
	}
	return nil
}

// setExpect reads "pass", "watch", "first", or "fail" with the reasons that would be right after it,
// e.g. "fail same_problem, borrowed".
func (e *entry) setExpect(value string) error {
	word, rest, _ := strings.Cut(value, " ")
	e.Expect = expect(word)
	switch e.Expect {
	case expectPass, expectWatch, expectFirst:
		if rest != "" {
			return fmt.Errorf("%s takes no reasons, got %q", word, rest)
		}
		return nil
	case expectFail:
		for _, name := range strings.Split(rest, ",") {
			f := engine.Fail(strings.TrimSpace(name))
			if f != retiredSameProblem && f != engine.FailSameThing && !slices.Contains(f.Enum(), string(f)) {
				return fmt.Errorf("unknown reason %q", f)
			}
			e.Reasons = append(e.Reasons, f)
		}
		return nil
	default:
		return fmt.Errorf("expect must be pass, fail, watch, or first, got %q", word)
	}
}
