package app

import (
	"sort"
	"testing"
)

// managedMenuIDs is the set of menu items the dialog gate manages, sorted so
// iterations and failure messages are stable. The enabled-state table of the
// product code is the only place the set is written down: adding a managed
// item means adding a key there, and every consumer of the set reads it back
// out of the same table.
func managedMenuIDs(a *app) []string {
	states := a.menuBarEnabledStates()
	ids := make([]string, 0, len(states))
	for id := range states {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// menuExemptIDs are the custom menu items with an ID and a Click handler the
// dialog gate does not manage: Settings… and Activity open their own windows
// instead of dialogs of the main window, so they stay enabled while one is
// open. This is the only place the exemption is written down.
var menuExemptIDs = map[string]bool{
	menuIDSettings: true,
	menuIDActivity: true,
}

// exemptMenuIDs is the sorted keys of menuExemptIDs, so assertions over
// exempt items run in a stable order.
func exemptMenuIDs() []string {
	ids := make([]string, 0, len(menuExemptIDs))
	for id := range menuExemptIDs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// The managed set of the enabled-state table and the menu bar itself agree:
// every custom item with a Click handler carries a unique ID and is either
// managed or exempt, every key of the table is a real menu item, and no
// exempt item is managed. Adding a menu item without adding it to the table
// — or removing one and leaving the key behind — fails here, so the product
// table stays the single list a new menu item needs.
func TestMenuBarManagedSetMatchesMenuBar(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)

	managedList := managedMenuIDs(h.app)
	managed := map[string]bool{}
	for _, id := range managedList {
		managed[id] = true
	}

	custom := map[string]bool{}
	for _, it := range allMenuItems(rig.menu.Items()) {
		if it.Click == nil {
			continue
		}
		if it.ID == "" {
			t.Errorf("menu item %q has a Click handler without an ID; neither menuBarEnabledStates nor the layout specification can track it", it.Label)
			continue
		}
		if custom[it.ID] {
			t.Errorf("menu item ID %q appears more than once in the menu bar", it.ID)
			continue
		}
		custom[it.ID] = true
		if managed[it.ID] {
			continue
		}
		if menuExemptIDs[it.ID] {
			continue
		}
		t.Errorf("menu item %q (%q) has an ID and a Click handler but is neither in menuBarEnabledStates nor exempt: a dialog will not gate it", it.ID, it.Label)
	}
	if len(custom) == 0 {
		t.Fatal("found no custom items with an ID and a Click handler — the scan itself is broken")
	}

	for _, id := range managedList {
		if menuExemptIDs[id] {
			t.Errorf("item %q is both managed by menuBarEnabledStates and exempt; the two sets must not overlap", id)
		}
		if it := rig.menu.ItemByID(id); it == nil {
			t.Errorf("menuBarEnabledStates manages %q, which no menu item carries; the key is stale", id)
		} else if it.Click == nil {
			t.Errorf("menuBarEnabledStates manages %q, whose menu item has no Click handler", id)
		}
	}

	for _, id := range exemptMenuIDs() {
		if managed[id] {
			t.Errorf("exempt item %q is an entry of menuBarEnabledStates; exempt items must stay out of the table", id)
		}
		if it := rig.menu.ItemByID(id); it == nil {
			t.Errorf("exempt item %q does not exist in the menu bar; the exemption is stale", id)
		} else if it.Click == nil {
			t.Errorf("exempt item %q has no Click handler; nothing is exempt from anything", id)
		}
	}
}
