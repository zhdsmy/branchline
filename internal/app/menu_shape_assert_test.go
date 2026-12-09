package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"
)

// Menu shape assertions for feature tests.
//
// A menu is read as a list of names with "-" standing for a separator: the
// labels h.ui.Menu() returns for a context menu, or menuBarEntries for a
// menu-bar menu. Every assertion anchors on the named items themselves,
// never on an absolute index or the menu's length, so an unrelated item
// added elsewhere in the same menu leaves it passing, while moving,
// removing or renaming an asserted item still fails it. Each shared menu
// keeps one exact shape test of its own; feature tests assert only the
// items they own.

// menuBarEntries flattens menu-bar items into the names the menu
// assertions read: each item's ID, or "-" for a separator.
func menuBarEntries(items []*mygo.MenuItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		if it.Type == mygo.MenuItemSeparator {
			out[i] = "-"
		} else {
			out[i] = it.ID
		}
	}
	return out
}

// requireMenuItem fails unless name appears in menu exactly once, and
// returns its index.
func requireMenuItem(t *testing.T, menu []string, name string) int {
	t.Helper()
	i := slices.Index(menu, name)
	if i < 0 {
		t.Fatalf("menu %q has no item %q", menu, name)
	}
	if j := slices.Index(menu[i+1:], name); j >= 0 {
		t.Fatalf("menu %q holds %q twice (at %d and %d)", menu, name, i, i+1+j)
	}
	return i
}

// requireMenuAdjacent fails unless names appear in menu as one consecutive
// run, in that order. A "-" among names stands for a separator at that
// spot; the run is anchored on the first name that is not one.
func requireMenuAdjacent(t *testing.T, menu []string, names ...string) {
	t.Helper()
	anchor := slices.IndexFunc(names, func(n string) bool { return n != "-" })
	if anchor < 0 {
		t.Fatalf("requireMenuAdjacent(%q) names no item to anchor on", names)
	}
	start := requireMenuItem(t, menu, names[anchor]) - anchor
	if start < 0 || start+len(names) > len(menu) || !slices.Equal(menu[start:start+len(names)], names) {
		t.Fatalf("menu %q does not hold %q as one consecutive run", menu, names)
	}
}

// requireMenuGroupStart fails unless name opens its group: it is the
// menu's first item or follows a separator.
func requireMenuGroupStart(t *testing.T, menu []string, name string) {
	t.Helper()
	if i := requireMenuItem(t, menu, name); i > 0 && menu[i-1] != "-" {
		t.Fatalf("menu %q: %q does not open its group, %q precedes it", menu, name, menu[i-1])
	}
}

// requireMenuGroupEnd fails unless name closes its group: it is the
// menu's last item or a separator follows it.
func requireMenuGroupEnd(t *testing.T, menu []string, name string) {
	t.Helper()
	if i := requireMenuItem(t, menu, name); i < len(menu)-1 && menu[i+1] != "-" {
		t.Fatalf("menu %q: %q does not close its group, %q follows it", menu, name, menu[i+1])
	}
}

// requireMenuLast fails unless name is the menu's last item, which also
// closes its group.
func requireMenuLast(t *testing.T, menu []string, name string) {
	t.Helper()
	if i := requireMenuItem(t, menu, name); i != len(menu)-1 {
		t.Fatalf("menu %q: %q is not the last item", menu, name)
	}
}
