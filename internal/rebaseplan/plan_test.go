package rebaseplan

import (
	"slices"
	"testing"
)

// The insertion target of a drag drop is the hash of the display row below
// the insertion line, or empty for the line past the bottom row: the dragged
// commit lands right after that row in the execution order, and the empty
// target makes it the oldest commit of the replay. Dropping next to where
// the row already sits — right after its target, or already oldest against
// the empty target — changes nothing.
func TestMoveRowAfter(t *testing.T) {
	rows := func() []*Row {
		return []*Row{
			{Hash: "aaaaaaa1", Subject: "alpha"},
			{Hash: "bbbbbbb2", Subject: "beta"},
			{Hash: "ccccccc3", Subject: "gamma"},
			{Hash: "ddddddd4", Subject: "delta"},
		}
	}
	hashes := func(rows []*Row) []string {
		out := make([]string, 0, len(rows))
		for _, row := range rows {
			out = append(out, row.Hash)
		}
		return out
	}

	for _, tc := range []struct {
		name  string
		drag  string
		after string
		want  []string
		moved bool
	}{
		// Display index 0 is the newest commit: the insertion line before it
		// drops the dragged row so it executes right after the newest one,
		// becoming the newest itself.
		{"to the top", "aaaaaaa1", "ddddddd4", []string{"bbbbbbb2", "ccccccc3", "ddddddd4", "aaaaaaa1"}, true},
		// The empty target is the line below the bottom row: the dragged row
		// becomes the oldest commit of the replay.
		{"to the bottom", "ddddddd4", "", []string{"ddddddd4", "aaaaaaa1", "bbbbbbb2", "ccccccc3"}, true},
		{"to the middle", "aaaaaaa1", "ccccccc3", []string{"bbbbbbb2", "ccccccc3", "aaaaaaa1", "ddddddd4"}, true},
		{"adjacent upward", "bbbbbbb2", "ddddddd4", []string{"aaaaaaa1", "ccccccc3", "ddddddd4", "bbbbbbb2"}, true},
		// The row already executes right after the target: nothing to do.
		{"already after the target", "bbbbbbb2", "aaaaaaa1", nil, false},
		{"already the oldest", "aaaaaaa1", "", nil, false},
		{"target missing", "bbbbbbb2", "eeeeeee5", nil, false},
		{"target is the row itself", "bbbbbbb2", "bbbbbbb2", nil, false},
		{"row missing", "eeeeeee5", "aaaaaaa1", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs := rows()
			before := hashes(rs)
			moved := MoveRowAfter(rs, tc.drag, tc.after)
			if moved != tc.moved {
				t.Fatalf("MoveRowAfter moved = %v, want %v; order %v", moved, tc.moved, hashes(rs))
			}
			want := tc.want
			if !tc.moved {
				want = before
			}
			if !slices.Equal(hashes(rs), want) {
				t.Fatalf("order after the drop = %v, want %v", hashes(rs), want)
			}
		})
	}
}
