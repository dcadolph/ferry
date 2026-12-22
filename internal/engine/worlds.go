package engine

import (
	"strings"

	"github.com/dcadolph/ferry/internal/util"
)

// worldKey returns the form of w used to compare worlds without regard to case or spacing.
func worldKey(w string) string {
	return strings.ToLower(util.CollapseSpace(w))
}

// DistinctWorlds returns worlds cleaned, in order, without blanks or repeats. Worlds that differ
// only in case or spacing count as one.
func DistinctWorlds(worlds []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range worlds {
		w = util.CollapseSpace(w)
		key := worldKey(w)
		if w == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, w)
	}
	return out
}
