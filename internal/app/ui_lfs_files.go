package app

// The files section of the Git LFS dialog: Show Files reads the checked-out
// revision's LFS files and then the locks, both in one background read, and
// the rows offer Lock and Unlock with the force-unlock escape of a lock the
// plain unlock cannot remove. The state lives on lfsUIState of ui_lfs.go;
// the read runs in its own session.Read scope so closing the dialog or
// switching repositories cancels it exactly like the status read.

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// lfsFilesScope is the session.Read scope of the files read: separate from
// the status and preview scopes, so neither supersedes it, while a second
// files read supersedes the first.
const lfsFilesScope = "lfs-files"

// lfsFilesRowCap is how many rows the listing shows; the rest counts into
// the trailing line.
const lfsFilesRowCap = 200

// lfsFileRow is one row of the files listing: the file of the checked-out
// revision with the lock merged on, when the lock server answered one for
// its path. locked stands apart from owner because a lock can carry no
// owner name and still be a lock.
type lfsFileRow struct {
	path    string
	present bool
	locked  bool
	owner   string
}

// lfsFilesResult is what one files read produces: the rows of the listing,
// and the failure of the locks when the server refused — the files are the
// answer regardless, so the locks error rides along instead of failing the
// read.
type lfsFilesResult struct {
	rows     []lfsFileRow
	locksErr error
}

// lfsForceConfirm is the in-dialog confirmation of a force unlock: the
// path, and the owner the warning names — empty when the lock server gave
// no owner, the warning then speaking of the lock.
type lfsForceConfirm struct {
	path  string
	owner string
}

// mergeLFSFileOwners copies the owners of the lock answers onto the files
// of the checkout. A lock on a path the checkout does not carry — a file of
// another revision, or one since deleted — has no row to hang on: the
// listing is the checkout's files, and it is no lock list of its own.
func mergeLFSFileOwners(files []git.LFSFile, locks []git.LFSLockInfo) []lfsFileRow {
	rows := make([]lfsFileRow, 0, len(files))
	for _, f := range files {
		row := lfsFileRow{path: f.Path, present: f.Present}
		for _, lock := range locks {
			if lock.Path == f.Path {
				row.locked = true
				row.owner = lock.Owner
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// startLFSFilesRead reads the files of the checkout and the locks through
// the session's read machinery: the files first, then the locks, whose
// failure degrades to a note instead of failing the read. A repository
// without any commit answers the unborn notice without running a command.
// The generation advancing on close or a repository switch drops the
// completion.
func (a *app) startLFSFilesRead(st *lfsUIState) {
	if a.session.Snapshot().Status.Head == "" {
		st.filesUnborn = true
		return
	}
	st.filesUnborn = false
	st.filesReading = true
	st.filesErr = ""
	gen := st.gen
	started := session.Read(a.session, lfsFilesScope, func(repo *git.Repo) (lfsFilesResult, error) {
		files, err := repo.LFSFiles()
		if err != nil {
			return lfsFilesResult{}, err
		}
		locks, locksErr := repo.LFSLocks()
		return lfsFilesResult{rows: mergeLFSFileOwners(files, locks), locksErr: locksErr}, nil
	}, func(res lfsFilesResult, err error) {
		cur := lfsUI(a)
		if cur.gen != gen || !cur.open {
			return
		}
		cur.filesReading = false
		if err != nil {
			cur.filesErr = session.RedactError(err).Error()
			return
		}
		cur.files = res.rows
		cur.filesErr = ""
		cur.locksErr = ""
		if res.locksErr != nil {
			line, _, _ := strings.Cut(session.RedactError(res.locksErr).Error(), "\n")
			cur.locksErr = strings.TrimRight(line, "\r")
		}
		// The re-read draws the rows again: every force-armed unlock reverts
		// to its plain button.
		cur.forceEligible = nil
	})
	if !started {
		st.filesReading = false
	}
}

// lfsRowState is the state part of a row's accessibility label: the
// presence, then the lock's owner when one is known, Locked alone when the
// lock carries no name.
func (row lfsFileRow) lfsRowState() string {
	if row.present {
		if row.locked {
			if row.owner != "" {
				return "Downloaded, Locked by " + row.owner
			}
			return "Downloaded, Locked"
		}
		return "Downloaded"
	}
	if row.locked {
		if row.owner != "" {
			return "Pointer only, Locked by " + row.owner
		}
		return "Pointer only, Locked"
	}
	return "Pointer only"
}

// lfsFilesSection renders the files section: the Show Files button alone
// until it is clicked, then the listing — the reading indicator, the unborn
// notice, the failure, or the capped rows, with the locks note under the
// list when the lock server refused.
func (a *app) lfsFilesSection(c *ui.Context, p palette, st *lfsUIState, busy bool) {
	ui.Text(c, "Files").FontSize(13).FontWeight(600).TextColor(p.text)
	if !st.filesShown {
		ui.Row(c.Key("lfs-files-show-row")).FillWidth().Justify(ui.Start).Children(func() {
			if ui.Button(c.Key("lfs-files-show"), "Show Files").Label("Show Git LFS Files").Clicked() {
				st.filesShown = true
				a.startLFSFilesRead(st)
			}
		})
		return
	}
	if st.filesReading {
		ui.Row(c.Key("lfs-files-loading")).FillWidth().Justify(ui.Start).Role(ui.RoleStatus).Label("Git LFS Files Loading").Busy(true).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c).AccessHidden(true)
			ui.Text(c, "Listing files…").FontSize(12).TextColor(p.muted).SingleLine()
		})
	}
	if st.filesUnborn {
		ui.Text(c, "No commits yet.").FontSize(12).TextColor(p.muted)
		return
	}
	if st.filesErr != "" {
		ui.Text(c, st.filesErr).FontSize(11.5).TextColor(p.danger).MaxWidth(444)
		return
	}
	if len(st.files) == 0 && !st.filesReading {
		ui.Text(c, "No Git LFS files in this checkout.").FontSize(12).TextColor(p.muted)
	} else if len(st.files) > 0 {
		ui.Scroll(c.Key("lfs-files-scroll")).FillWidth().MaxHeight(240).Shrink(0).Children(func() {
			ui.Column(c).Gap(2).FillWidth().Children(func() {
				shown := st.files
				if len(shown) > lfsFilesRowCap {
					shown = shown[:lfsFilesRowCap]
				}
				for i := range shown {
					a.lfsFileRowView(c, p, st, shown[i], busy)
				}
				if len(st.files) > lfsFilesRowCap {
					ui.Text(c, "and "+strconv.Itoa(len(st.files)-lfsFilesRowCap)+" more").FontSize(11).TextColor(p.muted)
				}
			})
		})
	}
	if st.locksErr != "" {
		ui.Text(c, "Locks are unavailable: "+st.locksErr).FontSize(11).TextColor(p.muted).MaxWidth(444)
	}
}

// lfsFileRowView renders one file of the listing: the path in monospace,
// the presence state and the lock's owner, and the row's lock button. The
// row's accessibility label is the path with its state, so a screen reader
// announces "assets/packed.bin, Pointer only, Locked by Ada".
func (a *app) lfsFileRowView(c *ui.Context, p palette, st *lfsUIState, row lfsFileRow, busy bool) {
	label := row.path + ", " + row.lfsRowState()
	ui.Row(c.Key("lfs-file-" + row.path)).FillWidth().Gap(6).AlignItems(ui.Center).Label(label).Children(func() {
		ui.Text(c, row.path).Font("monospace").FontSize(11.5).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		state := row.lfsRowState()
		ui.Text(c, state).FontSize(11).TextColor(p.muted).SingleLine().Shrink(0)
		a.lfsFileRowButton(c, st, row, busy)
	})
}

// lfsFileRowButton is the lock button of one row: Lock while nothing holds
// the path, Unlock while a lock does — Force Unlock once the plain unlock
// of the row has failed, arming the in-dialog confirmation. A write in
// flight disables every row's button.
func (a *app) lfsFileRowButton(c *ui.Context, st *lfsUIState, row lfsFileRow, busy bool) {
	switch {
	case !row.locked:
		if ui.Button(c.Key("lfs-lock-"+row.path), "Lock").Label("Lock "+row.path).FontSize(11).Padding(2, 6).Disabled(busy).Clicked() && !busy {
			a.submitLFSLock(row.path, false)
		}
	case st.forceEligible[row.path]:
		if ui.Button(c.Key("lfs-force-"+row.path), "Force Unlock…").Label("Force Unlock "+row.path).FontSize(11).Padding(2, 6).Disabled(busy).Clicked() && !busy {
			st.forceConfirm = &lfsForceConfirm{path: row.path, owner: row.owner}
		}
	default:
		if ui.Button(c.Key("lfs-unlock-"+row.path), "Unlock").Label("Unlock "+row.path).FontSize(11).Padding(2, 6).Disabled(busy).Clicked() && !busy {
			a.submitLFSLock(row.path, true)
		}
	}
}

// submitLFSLock runs git lfs lock or unlock for the row's path through the
// session's write path — the plain forms, never with --force — the toast
// naming the finish and a re-read redrawing the rows. A refused unlock
// arms the row's Force Unlock button instead: the lock is likely someone
// else's, and only the confirmed force form removes it.
func (a *app) submitLFSLock(path string, unlock bool) {
	st := lfsUI(a)
	if !st.open || a.session.Busy() {
		return
	}
	label := "Lock Git LFS File"
	if unlock {
		label = "Unlock Git LFS File"
	}
	gen := st.gen
	a.session.DoThen(label, func(repo *git.Repo) error {
		return repo.LFSLock(path, unlock, false)
	}, func(err error) {
		cur := lfsUI(a)
		if err != nil {
			// The failure shows as the ordinary write error; the arming is
			// the unlock's alone and only for the same dialog opening, a
			// failed lock having nothing to force.
			if unlock && cur.open && cur.gen == gen {
				if cur.forceEligible == nil {
					cur.forceEligible = map[string]bool{}
				}
				cur.forceEligible[path] = true
			}
			return
		}
		if unlock {
			a.toast = "Unlocked " + path
		} else {
			a.toast = "Locked " + path
		}
		a.lfsFilesReReadAfterWrite()
	})
}

// submitLFSForceUnlock runs the confirmed force unlock through the
// session's write path: git lfs unlock --force, removing even a lock the
// server holds for someone else. The toast names the finish and a re-read
// redraws the rows.
func (a *app) submitLFSForceUnlock() {
	st := lfsUI(a)
	if !st.open || st.forceConfirm == nil || a.session.Busy() {
		return
	}
	path := st.forceConfirm.path
	st.forceConfirm = nil
	a.session.DoThen("Force Unlock Git LFS File", func(repo *git.Repo) error {
		return repo.LFSLock(path, true, true)
	}, func(err error) {
		if err != nil {
			return
		}
		a.toast = "Unlocked " + path
		a.lfsFilesReReadAfterWrite()
	})
}

// lfsFilesReReadAfterWrite restarts the files read when the listing was
// asked for: a lock, unlock or pull finishing redraws the rows. Without
// the listing shown there is nothing to re-read.
func (a *app) lfsFilesReReadAfterWrite() {
	cur := lfsUI(a)
	if cur.open && cur.filesShown {
		a.startLFSFilesRead(cur)
	}
}

// lfsUnlockForceWarning is the warning the force-unlock confirmation shows:
// the owner's name when the lock server gave one, the lock otherwise.
func lfsUnlockForceWarning(path, owner string) string {
	whose := "the lock"
	if owner != "" {
		whose = owner + "'s lock"
	}
	return fmt.Sprintf("Force unlocking removes %s on %s. If they are still editing the file, their changes may conflict with yours.", whose, path)
}
