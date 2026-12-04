package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

// menuBarShapeSpec pins every item of the application, File, View and
// Repository menus — type, role, ID, label and accelerator, in exact menu
// order — so the command-table refactor proves the menu bar's shape never
// moved. The application menu's role items name the running app; the lines
// build the name in exactly as the menu does. The Edit and Window menus
// hold no custom item, so they are out of this pin as they are out of the
// command table.
var menuBarShapeSpec = []struct {
	menu  string
	lines []string
}{
	{menu: "application", lines: []string{
		"0|normal|about||About " + mygo.App.Name() + "|",
		"1|separator||||",
		"2|normal||menu.settings|Settings…|CmdOrCtrl+,",
		"3|separator||||",
		"4|normal|services||Services|",
		"5|separator||||",
		"6|normal|hide||Hide " + mygo.App.Name() + "|Cmd+H",
		"7|normal|hideOthers||Hide Others|Alt+Cmd+H",
		"8|normal|unhide||Show All|",
		"9|separator||||",
		"10|normal|quit||Quit " + mygo.App.Name() + "|Cmd+Q",
	}},
	{menu: "File", lines: []string{
		"0|normal||menu.file.new-repository|New Repository…|",
		"1|normal||menu.file.clone|Clone…|Shift+CmdOrCtrl+N",
		"2|normal||menu.file.add-local-repository|Add Local Repository…|CmdOrCtrl+O",
		"3|normal||menu.file.add-ssh-repository|Add SSH Repository…|",
		"4|normal||menu.file.scan-repositories|Scan for Repositories…|",
		"5|normal||menu.file.quick-launch|Quick Launch…|CmdOrCtrl+P",
		"6|separator||||",
		"7|normal|close||Close Window|CmdOrCtrl+W",
	}},
	{menu: "View", lines: []string{
		"0|normal||menu.view.local-changes|Local Changes|CmdOrCtrl+1",
		"1|normal||menu.view.history|History|CmdOrCtrl+2",
		"2|separator||||",
		"3|normal||menu.view.refresh|Refresh|CmdOrCtrl+R",
		"4|normal||menu.view.activity|Activity|Alt+CmdOrCtrl+A",
		"5|separator||||",
		"6|normal|togglefullscreen||Toggle Full Screen|Ctrl+Cmd+F",
	}},
	{menu: "Repository", lines: []string{
		"0|normal||menu.repository.fetch|Fetch…|Shift+CmdOrCtrl+F",
		"1|normal||menu.repository.quick-fetch|Quick Fetch|Alt+Shift+CmdOrCtrl+F",
		"2|normal||menu.repository.pull|Pull…|Shift+CmdOrCtrl+L",
		"3|normal||menu.repository.quick-pull|Quick Pull|Alt+Shift+CmdOrCtrl+L",
		"4|normal||menu.repository.push|Push…|Shift+CmdOrCtrl+P",
		"5|normal||menu.repository.quick-push|Quick Push|Alt+Shift+CmdOrCtrl+P",
		"6|separator||||",
		"7|normal||menu.repository.save-stash|Save Stash…|Shift+CmdOrCtrl+H",
		"8|normal||menu.repository.quick-stash|Quick Stash|Alt+Shift+CmdOrCtrl+H",
		"9|separator||||",
		"10|normal||menu.repository.new-branch|New Branch…|Shift+CmdOrCtrl+B",
		"11|normal||menu.repository.new-tag|New Tag…|Shift+CmdOrCtrl+G",
		"12|normal||menu.repository.new-worktree|New Worktree…|",
		"13|separator||||",
		"14|normal||menu.repository.apply-patch|Apply Patch…|",
		"15|normal||menu.repository.update-submodules|Update Submodules|",
		"16|normal||menu.repository.add-submodule|Add Submodule…|",
		"17|separator||||",
		"18|normal||menu.repository.show-in-finder|Show in Finder|Ctrl+CmdOrCtrl+O",
		"19|normal||menu.repository.open-in-terminal|Open in Terminal|Ctrl+CmdOrCtrl+T",
		"20|normal||menu.repository.open-in-editor|Open in Editor|",
		"21|separator||||",
		"22|normal||menu.repository.settings|Repository Settings…|",
	}},
}

// menuShapeLines writes the items of one menu exactly as menuBarShapeSpec
// spells them: one line per item, in order, holding the item index, type,
// role, ID, label and accelerator as NewMenu expanded them.
func menuShapeLines(items []*mygo.MenuItem) []string {
	lines := make([]string, 0, len(items))
	for i, it := range items {
		lines = append(lines, fmt.Sprintf("%d|%s|%s|%s|%s|%s", i, it.Type, it.Role, it.ID, it.Label, it.Accelerator))
	}
	return lines
}

// The application, File, View and Repository menus hold exactly the items
// of the specification, in order, including every separator and role item.
func TestMenuBarShapePinned(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)

	tops := rig.menu.Items()
	if len(tops) != 6 {
		t.Fatalf("top-level menus = %d, want 6", len(tops))
	}
	// application, File, (Edit), View, Repository, (Window): the pinned
	// menus sit at indexes 0, 1, 3 and 4.
	indexes := []int{0, 1, 3, 4}
	for i, group := range menuBarShapeSpec {
		top := tops[indexes[i]]
		got := menuShapeLines(top.Submenu)
		want := group.lines
		if len(got) != len(want) {
			t.Errorf("%s menu holds %d item(s), the shape wants %d:\ngot:\n%s\nwant:\n%s",
				group.menu, len(got), len(want), strings.Join(got, "\n"), strings.Join(want, "\n"))
			continue
		}
		for j, w := range want {
			if got[j] != w {
				t.Errorf("%s menu item %d:\n got %q\nwant %q", group.menu, j, got[j], w)
			}
		}
	}
}
