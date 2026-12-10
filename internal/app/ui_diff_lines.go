package app

import (
	"errors"
	"reflect"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/zhdsmy/branchline/internal/diffview"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// diffLineActionsEligible reports whether the diff of req may act on its
// changes hunk by hunk and line by line. Every case is a working-tree file
// of Local Changes read without ignoring whitespace — an ignore-whitespace
// diff is not the patch git can apply — and one the partial patches here
// can rewrite: a modification in place on either page, an untracked file
// to stage, an addition to unstage, and a deletion on either page. A
// change of kind the apply cannot split stays whole-file only: a rename or
// copy carries the old path, a conflicted file is not a plain diff, and a
// symlink or gitlink is one indivisible line even though git renders it as
// a text change.
func diffLineActionsEligible(req diffview.Request, patch editor.FilePatch) bool {
	if req.IgnoreSpace {
		return false
	}
	switch req.Kind {
	case diffview.KindUnstaged:
		switch req.File.Status {
		case 'M', '?', 'D':
		default:
			return false
		}
	case diffview.KindStaged:
		switch req.File.Status {
		case 'M', 'A', 'D':
		default:
			return false
		}
	default:
		return false
	}
	if diffPatchIsModeChange(patch) || diffPatchIsLinkOrGitlink(patch) {
		return false
	}
	// The patch shape must agree with the file's status: a modification
	// keeps both names, an addition the new one, a deletion the old one.
	// Anything else — a rename or copy pair, a mismatch between the row
	// clicked and the diff read — is not the patch these actions mean.
	switch req.File.Status {
	case '?', 'A':
		return patch.OldName == "" && patch.NewName == req.File.Path
	case 'D':
		return patch.NewName == "" && patch.OldName == req.File.Path
	default:
		return patch.OldName != "" && patch.OldName == patch.NewName
	}
}

// diffPatchIsModeChange reports whether the diff changes the file's mode:
// a change of permissions only, or of the file's type. The patches here
// rewrite content and git apply takes no mode line from them, so the mode
// change would either be left out or applied whole, neither of which the
// line actions mean.
func diffPatchIsModeChange(patch editor.FilePatch) bool {
	return patch.OldMode != "" && patch.NewMode != "" && patch.OldMode != patch.NewMode
}

// diffPatchIsLinkOrGitlink reports whether the diff is of a symlink or a
// gitlink, neither of which a partial patch may act on. The diff of one
// added or deleted names the mode; the diff of a symlink target change or
// a moved submodule does not, but both are one indivisible line and git
// renders that line in one shape: a single hunk replacing exactly the
// first line, one for one. Anything larger is ordinary text, however it
// reads — a file of several lines whose only change is its newline-less
// last line diffs to the same pair of lines with no context, and it is
// text the actions may split. Within the shape, a gitlink's line names
// the subproject commit, and a link target or a one-line text file ends
// without a newline; the one-line text file reading the same as a link is
// refused with it, acting on its only change whole being what the line
// actions would do anyway.
func diffPatchIsLinkOrGitlink(patch editor.FilePatch) bool {
	for _, m := range []string{patch.OldMode, patch.NewMode} {
		if m == "120000" || m == "160000" {
			return true
		}
	}
	if len(patch.Hunks) != 1 {
		return false
	}
	h := patch.Hunks[0]
	if h.OldStart != 1 || h.OldLines != 1 || h.NewStart != 1 || h.NewLines != 1 {
		return false
	}
	allNoNewline := true
	changed := 0
	for j, l := range h.Lines {
		if l == "" || l[0] == '\\' {
			continue
		}
		if l[0] != '-' && l[0] != '+' {
			continue
		}
		changed++
		if strings.HasPrefix(l[1:], "Subproject commit ") {
			return true
		}
		// Every line of a link target ends the file without a newline; a
		// line of ordinary text with the newline it ends in does not.
		if j+1 >= len(h.Lines) || !strings.HasPrefix(h.Lines[j+1], "\\") {
			allNoNewline = false
		}
	}
	return changed == 2 && allNoNewline
}

// syncLineActions wires the diff viewer's line actions for the frame, or
// unwires them: the action bar on the change under the pointer or cursor,
// and line selection by the line numbers. Two kinds of diff offer them,
// never both at once: the working-tree diffs of Local Changes act on the
// lines with the partial patches of staging and discarding, and the commit
// diffs of a page whose panel carries a line history hook — the History
// page's and the inspector's — offer the history of the lines a change
// covers. Everything else keeps the viewer as it is: the search page's
// commit diffs, which no inspector can open from, the comparison against
// the working tree, whose new side is not a commit, and the line history's
// own patches.
func (d *diffPanel) syncLineActions(s *session.Session, scope string, p palette) {
	st := d.state
	if st == nil {
		return
	}
	switch {
	case s != nil && diffLineActionsEligible(d.req, d.patch):
		st.HunkActions = true
		st.RenderHunkActions = d.renderLineActions(s, scope, p)
		st.LineSelection = true
		st.OnLineSelection = nil
	case diffLineHistoryEntryEligible(d):
		d.historyActionText = p.text
		if d.historyActionRender == nil {
			d.historyActionRender = d.renderHistoryLineActions()
		}
		st.HunkActions = true
		st.RenderHunkActions = d.historyActionRender
		st.LineSelection = true
		st.OnLineSelection = nil
	default:
		st.HunkActions = false
		st.RenderHunkActions = nil
		st.LineSelection = false
		st.OnLineSelection = nil
	}
}

// diffLineHistoryEntryEligible reports whether the diff may offer the
// history of the lines a change covers: it compares one file between two
// commits — one commit against its first parent or the empty tree, or the
// two ends of a comparison — the panel's page opened a way into the line
// history, and the file is text the lines of the patch answer for. A mode
// change's lines do not number a file's lines a walk can follow, and a
// symlink or gitlink is one indivisible line, exactly as the partial
// patches of the working tree refuse them.
func diffLineHistoryEntryEligible(d *diffPanel) bool {
	if d.lineHistoryHook == nil {
		return false
	}
	switch d.req.Kind {
	case diffview.KindCommitFile, diffview.KindRangeFile:
	default:
		return false
	}
	return !diffPatchIsModeChange(d.patch) && !diffPatchIsLinkOrGitlink(d.patch)
}

// diffHistoryTarget is the file the history of one range of lines is read
// from: its path at the revision the walk starts at, the revision, and the
// lines in the file's own numbering.
type diffHistoryTarget struct {
	path, rev  string
	start, end int
	contiguous bool
	ok         bool
}

// diffHistoryTarget is what the history entry of one change acts on. Lines
// selected on a side overlapping the change act in its place, in the file
// lines of their own side; otherwise the change itself is the range, on
// its new side while it has lines there and on its old side when it is a
// pure deletion. The new side reads at the newer commit under the file's
// name in it, the old side at the commit the diff reads it against — the
// first parent of the commit, or the comparison's base — under the name
// the file carried there, which a rename changes. Nothing answers when the
// revision the side needs is missing, as the old side of a root commit is,
// or when the lines do not map back into the file.
func (d *diffPanel) diffHistoryTarget(hk editor.DiffHunk) diffHistoryTarget {
	side := editor.DiffNew
	start, end := hk.NewStart, hk.NewEnd-1
	overlaps := false
	if sel, ok := d.state.SelectedLines(); ok {
		lo, hi := hk.NewStart, hk.NewEnd
		if sel.Side == editor.DiffOld {
			lo, hi = hk.OldStart, hk.OldEnd
		}
		if lo < hi && sel.Start < hi && sel.End >= lo {
			overlaps = true
			side = sel.Side
			start, end = sel.Start, sel.End
		}
	}
	if !overlaps && hk.NewStart == hk.NewEnd {
		// A pure deletion has no new lines: the lines it removed, on the
		// old side, are the range.
		side = editor.DiffOld
		start, end = hk.OldStart, hk.OldEnd-1
	}
	fileStart, fileEnd, contiguous, ok := diffSideFileRange(d.patch, side, start, end)
	if !ok {
		return diffHistoryTarget{}
	}
	req := d.req
	t := diffHistoryTarget{
		path:       req.File.Path,
		rev:        req.Commit.Hash,
		start:      fileStart,
		end:        fileEnd,
		contiguous: contiguous,
		ok:         true,
	}
	if side == editor.DiffOld {
		t.rev = ""
		if req.Kind == diffview.KindRangeFile {
			t.rev = req.Base
		} else if len(req.Commit.Parents) > 0 {
			t.rev = req.Commit.Parents[0]
		}
		t.path = req.File.OrigPath
		if t.path == "" {
			t.path = req.File.Path
		}
		if t.rev == "" {
			return diffHistoryTarget{}
		}
	}
	return t
}

// renderHistoryLineActions renders the history entry on one change of a
// commit diff: the single button whose text is the range it acts on, as
// the blame's menu item words it, disabled when the lines cannot walk —
// a selection spanning separate changes of the diff. The render runs every
// frame, so it only compares and maps ranges; nothing of git runs before
// the button is clicked, and the click captures its target before opening
// the inspector, which may close the panel rendering it.
func (d *diffPanel) renderHistoryLineActions() func(c *ui.Context, bar ui.Element, a *editor.DiffHunkActions) {
	return func(c *ui.Context, bar ui.Element, a *editor.DiffHunkActions) {
		target := d.diffHistoryTarget(a.Hunk)
		if !target.ok {
			return
		}
		hook := d.lineHistoryHook
		textColor := d.historyActionText
		label := lineHistoryItemLabel(target.start, target.end)
		t := c.Theme()
		bar.Row().Gap(t.Space(1))
		bar.Children(func() {
			btn := ui.ButtonBase(c.Key("line-history")).
				Padding(0, t.Space(2)).
				Height(18).
				Radius(t.Radius-2).
				Background(t.Surface).
				Border(1, t.Border).
				Label(label)
			btn.Children(func() {
				ui.Text(c, label).FontSize(max(11, t.FontSize-2)).TextColor(textColor)
			})
			if btn.Disabled(!target.contiguous).Clicked() {
				hook(target.path, target.rev, target.start, target.end)
			}
		})
	}
}

// renderLineActions renders the action bar on one change of the diff: the
// buttons its file's page offers. A modified file unstaged stages or
// discards the change, a staged one unstages it; untracked files and
// deletions stage, additions and staged deletions unstage. Untracked
// files and deletions have no lines to discard: discarding them is the
// whole-file Discard of the file list, unchanged. While lines are selected
// and the selection overlaps the change, the buttons act on the selection
// instead. The render runs every frame, so it only compares ranges;
// mapping the viewer's lines back to the patch and building the patch text
// happens when a button is clicked.
func (d *diffPanel) renderLineActions(s *session.Session, scope string, p palette) func(c *ui.Context, bar ui.Element, a *editor.DiffHunkActions) {
	return func(c *ui.Context, bar ui.Element, a *editor.DiffHunkActions) {
		stageVerb := "Stage"
		if d.req.Kind == diffview.KindStaged {
			stageVerb = "Unstage"
		}
		hk := a.Hunk
		overlaps := false
		if sel, ok := d.state.SelectedLines(); ok {
			lo, hi := hk.NewStart, hk.NewEnd
			if sel.Side == editor.DiffOld {
				lo, hi = hk.OldStart, hk.OldEnd
			}
			overlaps = lo < hi && sel.Start < hi && sel.End >= lo
		}
		unit := "Hunk"
		if overlaps {
			unit = "Lines"
		}
		t := c.Theme()
		bar.Row().Gap(t.Space(1))
		bar.Children(func() {
			d.lineActionButton(c, s, p, unit, stageVerb, func() {
				d.applyDiffLines(s, scope, a.Hunk, overlaps)
			})
			if d.req.Kind == diffview.KindUnstaged && d.req.File.Status == 'M' {
				d.lineActionButton(c, s, p, unit, "Discard", func() {
					d.askDiscardDiffLines(s, a.Hunk, overlaps)
				})
			}
		})
	}
}

// lineActionButton renders one button of the diff's action bar: label the
// verb and the unit it acts on, the accessibility label the same so the
// button reads as it shows.
func (d *diffPanel) lineActionButton(c *ui.Context, s *session.Session, p palette, unit, verb string, act func()) {
	label := verb + " " + unit
	t := c.Theme()
	btn := ui.ButtonBase(c.Key(unit+"-"+verb)).
		Padding(0, t.Space(2)).
		Height(18).
		Radius(t.Radius-2).
		Background(t.Surface).
		Border(1, t.Border).
		Label(label)
	btn.Children(func() {
		ui.Text(c, label).FontSize(max(11, t.FontSize-2)).TextColor(p.text)
	})
	if btn.Disabled(s.Busy()).Clicked() {
		act()
	}
}

// diffDiscardState is the discard confirmation the diff panel has open:
// the copies made on the UI thread when the user asked — the request, the
// patch as shown and the patch applying the lines chosen — so the write
// the confirmation starts touches nothing the user did not see. open is
// the modal's own flag; fileID and repoGen are the file and repository the
// question is about, and the question is answered with cancel when either
// moves.
type diffDiscardState struct {
	open    bool
	title   string
	body    string
	key     string
	fileID  string
	repoGen uint64
	req     diffview.Request
	patch   editor.FilePatch
	text    string
	limit   int
}

// askDiscardDiffLines opens the discard confirmation for the change or the
// selected lines of hk: it captures the request, the patch shown and the
// selection on the UI thread, maps the change back to the patch's lines,
// and builds the patch whose reverse application discards them. Nothing is
// written before the confirmation answers.
func (d *diffPanel) askDiscardDiffLines(s *session.Session, hk editor.DiffHunk, lines bool) {
	if s == nil || s.Busy() || d.discard != nil {
		return
	}
	patch := d.patch
	var chosen [][]bool
	if lines {
		sel, ok := d.state.SelectedLines()
		if !ok {
			return
		}
		chosen = patchLinesSelected(patch, sel)
	} else {
		chosen = patchRunLines(patch, hk)
	}
	// Discard undoes the changes the diff shows, so the patch is built as
	// unstaging builds it and applied to the working tree in reverse.
	text, err := buildLinesPatch(patch, chosen, true)
	if err != nil {
		return
	}
	req := d.req
	req.Commit.Parents = append([]string(nil), req.Commit.Parents...)
	st := &diffDiscardState{
		open:    true,
		key:     req.Key(),
		fileID:  diffFileIdentity(req),
		repoGen: d.repoGen,
		req:     req,
		patch:   patch,
		text:    text,
		limit:   d.limit(),
	}
	if lines {
		st.title = "Do you want to discard the changes in the selected lines?"
		st.body = "You can't undo this action."
	} else {
		st.title = "Discard this hunk of " + req.File.Path + "?"
		st.body = "The other changes in the file stay."
	}
	d.discard = st
}

// diffFileIdentity is the file a diff request shows: what switching the
// selection changes, without the revision and display choices a plain
// reload of the same file carries.
func diffFileIdentity(req diffview.Request) string {
	return strings.Join([]string{
		string([]byte{byte(req.Kind)}),
		req.File.Path,
		req.File.OrigPath,
		string([]byte{req.File.Status}),
	}, "\x00")
}

// cancelDiscardDiffLines answers the open discard confirmation with
// cancel: nothing was ever written, so there is nothing to undo.
func (d *diffPanel) cancelDiscardDiffLines() {
	d.discard = nil
}

// confirmDiscardDiffLines answers the open discard confirmation with
// Discard: the write worker re-reads the diff and applies the captured
// patch to the working tree in reverse, only while the diff still reads as
// it did when the question was asked. The index is never touched.
func (d *diffPanel) confirmDiscardDiffLines(s *session.Session, scope string) {
	st := d.discard
	if st == nil {
		return
	}
	d.discard = nil
	if s == nil || s.Busy() {
		return
	}
	key := st.key
	s.DoThen("Discard", func(repo *git.Repo) error {
		return applyDiffLinesGuarded(repo, st.req, st.patch, st.limit, st.text, false, true)
	}, func(error) {
		// Whatever the outcome — applied, refused, or failed — the working
		// tree the diff compares against may have moved, so the panel reads
		// it again when it still shows the diff this write acted on.
		if d.req.Key() == key {
			d.Reload(s, scope)
		}
	})
}

// discardDiffLinesModal renders the discard confirmation over the panel.
// The question survives a reload of the diff — the user reads it while the
// panel reads again, and the guarded write refuses a file that moved — but
// it is answered with cancel when the selection or the repository moves,
// since the question then no longer names what the user is looking at.
func (d *diffPanel) discardDiffLinesModal(c *ui.Context, s *session.Session, scope string, p palette) {
	st := d.discard
	if st == nil {
		return
	}
	if s == nil || s.Generation() != st.repoGen || diffFileIdentity(d.req) != st.fileID {
		d.cancelDiscardDiffLines()
		return
	}
	dismissed, cancelled, confirmed := dialogFrame(c, p, "discard-lines", &st.open, st.title, 430, func() {
		ui.Text(c, st.body).FontSize(13).TextColor(p.muted).MaxWidth(390)
	},
		dialogAction{key: "discard-lines-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "discard-lines-confirm", text: "Discard", label: "Confirm Discard", disabled: s.Busy(), destructive: true})
	if cancelled || dismissed {
		d.cancelDiscardDiffLines()
	}
	if confirmed {
		d.confirmDiscardDiffLines(s, scope)
	}
}

// applyDiffLines runs the write behind a hunk or line action: it captures
// the request, the patch shown and the selection on the UI thread, maps the
// change back to the patch's lines, and builds the patch applying them.
// The write worker re-reads the same diff and refuses to touch the index
// when it no longer matches what the user saw.
func (d *diffPanel) applyDiffLines(s *session.Session, scope string, hk editor.DiffHunk, lines bool) {
	if s == nil || s.Busy() {
		return
	}
	staged := d.req.Kind == diffview.KindStaged
	req := d.req
	req.Commit.Parents = append([]string(nil), req.Commit.Parents...)
	patch := d.patch
	limit := d.limit()
	key := d.req.Key()

	var chosen [][]bool
	if lines {
		if sel, ok := d.state.SelectedLines(); ok {
			chosen = patchLinesSelected(patch, sel)
		} else {
			return
		}
	} else {
		chosen = patchRunLines(patch, hk)
	}
	text, err := buildLinesPatch(patch, chosen, staged)
	if err != nil {
		// The bar only offers what the change or selection covers, so a
		// patch of nothing marks a selection that held context lines alone.
		// Nothing is applied and nothing has to reload.
		return
	}

	label := "Stage"
	if staged {
		label = "Unstage"
	}
	s.DoThen(label, func(repo *git.Repo) error {
		return applyDiffLinesGuarded(repo, req, patch, limit, text, true, staged)
	}, func(error) {
		// Whatever the outcome — applied, refused, or failed — the index the
		// diff compares against may have moved, so the panel reads it again
		// when it still shows the diff this write acted on. The reload also
		// clears the selection, which a fresh diff state never carries.
		if d.req.Key() == key {
			d.Reload(s, scope)
		}
	})
}

// errDiffChanged is the refusal the guarded write returns when the file
// moved between showing the diff and applying part of it. The message ends
// with a full stop, as a sentence facing the user does, so it is built out
// of staticcheck's constant folding.
var errDiffChanged = errors.New(strings.Join([]string{
	"The diff changed after it was shown.",
	"Review it and try again.",
}, " "))

// applyDiffLinesGuarded applies text — forward to the index to stage,
// reversed to the index to unstage, reversed to the working tree to
// discard — after re-reading the diff req asks for and proving it is still
// the patch the user acted on. When it is not, nothing is touched; a stale
// read or a diff gone empty counts as changed.
func applyDiffLinesGuarded(repo *git.Repo, req diffview.Request, want editor.FilePatch, limit int, text string, cached, reverse bool) error {
	fresh, err := readDiffPatch(repo, req, limit)
	if err != nil {
		return err
	}
	if !fresh.hasPatch || fresh.binary || fresh.tooLarge || !reflect.DeepEqual(fresh.patch, want) {
		return errDiffChanged
	}
	return repo.ApplyLines(text, cached, reverse)
}
