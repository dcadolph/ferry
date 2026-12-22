package engine

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestDistinctWorlds checks that worlds are cleaned and that repeats and blanks are dropped.
func TestDistinctWorlds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         []string
		WantResult []string
	}{{ // Test 0: No worlds gives none.
		In: nil, WantResult: nil,
	}, { // Test 1: Repeats that differ in case or spacing count once, and the first one stays.
		In:         []string{"cars", "Cars", " cars ", "home  plumbing", "Home Plumbing"},
		WantResult: []string{"cars", "home plumbing"},
	}, { // Test 2: Blank entries are skipped and order is kept.
		In: []string{"", "sports", "  ", "boats"}, WantResult: []string{"sports", "boats"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := DistinctWorlds(test.In)
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
