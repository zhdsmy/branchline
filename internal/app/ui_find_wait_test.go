package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Waiting for the UI and finding its rows.
//
// A virtual list renders only the rows in view, so a test that needs a row
// far down scrolls a step at a time until it shows. Such a loop must fail
// when it runs out of steps: one that silently stops leaves the rest of the
// test asserting on a list that never reached the state it claims to test.
// stepUntil is that loop with the failure built in.
//
// Text lookups (Tester.Find, HasText) match any text on screen, so a row
// label that also appears in the sidebar, a toolbar or the page behind a
// dialog matches there too. accessNamed and countAccessNamed match the
// accessibility name exactly, optionally limited to roles, so a test can
// tell a menu item or a row from the same words elsewhere.

// stepUntil calls step, at most max times, until done reports true, and
// fails the test naming what it waited for if done never does. done is
// checked before every step, so a state already reached takes no step.
func stepUntil(t *testing.T, h *testHarness, max int, done func() bool, step func(), what string) {
	t.Helper()
	for range max {
		if done() {
			return
		}
		step()
	}
	t.Fatalf("%s did not happen within %d steps; texts=%q", what, max, lastTexts(h.ui, 30))
}

// menuItemRoles are the roles of a menu's items, plain or checkable.
var menuItemRoles = []ui.Role{ui.RoleMenuItem, ui.RoleMenuItemCheckBox}

// accessNamed returns the first accessibility node named exactly name whose
// role is one of roles, or of any role when roles is empty.
func accessNamed(tt *ui.Tester, name string, roles ...ui.Role) (ui.AccessInfo, bool) {
	for _, a := range tt.AccessAll() {
		if a.Name == name && (len(roles) == 0 || slices.Contains(roles, a.Role)) {
			return a, true
		}
	}
	return ui.AccessInfo{}, false
}

// countAccessNamed counts the accessibility nodes named exactly name whose
// role is one of roles, or of any role when roles is empty.
func countAccessNamed(tt *ui.Tester, name string, roles ...ui.Role) int {
	n := 0
	for _, a := range tt.AccessAll() {
		if a.Name == name && (len(roles) == 0 || slices.Contains(roles, a.Role)) {
			n++
		}
	}
	return n
}
