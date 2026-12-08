package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// historyBranchShortName is the display name of a full branch reference:
// refs/heads/feat reads feat and refs/remotes/origin/feat reads origin/feat.
// A reference carrying neither prefix shows as written.
func historyBranchShortName(ref string) string {
	if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return name
	}
	if name, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
		return name
	}
	return ref
}

// branchHistoryMenuItem adds the local branch row's Show Only in History
// entry as its own group: filtering the history to the commits this branch
// reaches and switching to the History page.
func (a *app) branchHistoryMenuItem(m *ui.Menu, br git.Branch) {
	m.Separator()
	if m.Item("Show Only '" + br.Name + "' in History").Chosen() {
		a.showOnlyBranchInHistory("refs/heads/" + br.Name)
	}
}

// remoteBranchHistoryMenuItem adds the remote branch row's Show Only in
// History entry as its own group, exactly as the local branch row's. A
// remote branch literally named HEAD never offers it: the short name HEAD
// names the remote's default branch, not this one.
func (a *app) remoteBranchHistoryMenuItem(m *ui.Menu, rb git.Branch) {
	if remoteBranchNamedHEAD(rb) {
		return
	}
	m.Separator()
	if m.Item("Show Only '" + rb.Name + "' in History").Chosen() {
		a.showOnlyBranchInHistory("refs/remotes/" + rb.Name)
	}
}

// showOnlyBranchInHistory applies the single-branch filter for this
// opening, writes it to the repository's settings, and switches to the
// History page. The session reloads only when the reference changes, so
// choosing the entry of the branch the history already shows just navigates.
// A failed write surfaces as the settings toast while the opening keeps the
// choice, exactly as the drop-down's choices do.
func (a *app) showOnlyBranchInHistory(ref string) {
	a.session.SetHistoryBranch(ref)
	if a.store != nil {
		if id := a.session.Meta().ID; id != "" {
			if meta, ok := a.store.Get(id); ok {
				local := meta.Local
				local.HistoryBranch = ref
				if err := a.store.UpdateLocal(id, local); err != nil {
					a.toast = "Cannot save settings: " + err.Error()
				}
			}
		}
	}
	a.open(route{page: pageHistory})
}
