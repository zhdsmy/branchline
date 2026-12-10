package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
	"github.com/zhdsmy/branchline/internal/store"
)

// defaultMaxDiffBytes caps the raw unified diff size parsed into editor.DiffView
// so multi-megabyte generated or lock files show an explicit placeholder instead
// of blocking the UI thread.
const defaultMaxDiffBytes = 2 << 20

// diffKind identifies which Git diff source a diffRequest loads.
type diffKind uint8

// diffNavEditorBindings unbinds the change navigation's keys on the editors
// of every diff the panels show. In steady frames where the navigation
// header renders, its window shortcuts already claim ⌘↑ and ⌘↓ ahead of
// HandleInput; on a frame where the diff editor regains focus before those
// window shortcuts are registered again — notably right after dismissing a
// modal opened from the diff — the focused editor does receive the key, and
// binding it to editor.NoCommand makes the editor decline it so it falls
// through to the window shortcut instead of moving the caret to the start or
// the end of the document. The one slice serves every diff state: the
// editors read bindings, never write them.
var diffNavEditorBindings = []editor.Binding{
	{Mods: ui.Cmd, Key: ui.KeyUp, Command: editor.NoCommand},
	{Mods: ui.Cmd, Key: ui.KeyDown, Command: editor.NoCommand},
}

const (
	diffNone diffKind = iota
	// diffCommitFile compares one file in a commit against its first parent
	// (or against the empty tree for a root commit).
	diffCommitFile
	// diffUnstaged compares one unstaged working-tree file against the index
	// (or against /dev/null for untracked and ignored files).
	diffUnstaged
	// diffStaged compares one staged file in the index against HEAD.
	diffStaged
	// diffRangeFile compares one file between two arbitrary commits: Commit
	// is the newer side of the range (the target of git diff <base> <target>)
	// and Base the older one.
	diffRangeFile
	// diffWorktreeFile compares one file in Commit against the working tree,
	// as git diff <commit> -- <file>, with untracked files read as new.
	diffWorktreeFile
	// diffLineHistory is no comparison at all: the patch text is already
	// known — git log -L printed it when the line history was read — and the
	// load only parses Patch without running git.
	diffLineHistory
)

// diffRequest describes one file diff to load asynchronously via session.Read.
// Callers build it on the UI thread with plain value types so background
// workers never read live UI state.
type diffRequest struct {
	Kind   diffKind
	Commit git.Commit
	File   git.FileChange
	// Base is the hash of the older commit of a range comparison, read only
	// for diffRangeFile: the patch runs git diff <Base> <Commit.Hash>.
	Base string
	// Revision optionally disambiguates reloads (for example, a status or
	// snapshot version) so Load refreshes even when the same file path remains
	// selected after a working-tree or index mutation.
	Revision string
	// IgnoreSpace asks for a diff that ignores whitespace changes, as git
	// diff -w. Load copies the session's current choice into every request on
	// the UI thread so the background worker reads no live state.
	IgnoreSpace bool
	// EntireFile asks for a diff covering the whole file rather than only the
	// changes and their context, copied from the session's choice as
	// IgnoreSpace is.
	EntireFile bool
	// ContextLines is how many unchanged lines show around a change, as git
	// diff -U; it applies where EntireFile does not cover them all. Load
	// copies it from the session's choice as IgnoreSpace.
	ContextLines int
	// Patch is the patch text of a diffLineHistory request: the patch of
	// the tracked lines one commit of the line history made, read ahead of
	// time by git log -L. It is part of the request key: the same commit of
	// the same file patches differently for another range.
	Patch string
}

func commitFileDiffRequest(commit git.Commit, file git.FileChange) diffRequest {
	return diffRequest{
		Kind:   diffCommitFile,
		Commit: commit,
		File:   file,
	}
}

func unstagedDiffRequest(file git.FileChange, revision string) diffRequest {
	file.Staged = false
	return diffRequest{
		Kind:     diffUnstaged,
		File:     file,
		Revision: revision,
	}
}

func stagedDiffRequest(file git.FileChange, revision string) diffRequest {
	file.Staged = true
	return diffRequest{
		Kind:     diffStaged,
		File:     file,
		Revision: revision,
	}
}

// rangeFileDiffRequest asks for the diff of one file between the commits
// base and target, as git diff <base> <target> -- <file>. Only the commits'
// hashes are carried: range diffs never diff against the parents.
func rangeFileDiffRequest(base, target git.Commit, file git.FileChange) diffRequest {
	return diffRequest{
		Kind:   diffRangeFile,
		Commit: target,
		Base:   base.Hash,
		File:   file,
	}
}

// worktreeFileDiffRequest asks for the diff of one file between commit and
// the working tree, as git diff <commit> -- <file>. revision distinguishes
// the working-tree reads of successive snapshots, so a refresh reloads even
// when the same file stays selected.
func worktreeFileDiffRequest(commit git.Commit, file git.FileChange, revision string) diffRequest {
	return diffRequest{
		Kind:     diffWorktreeFile,
		Commit:   commit,
		File:     file,
		Revision: revision,
	}
}

func (r diffRequest) valid() bool {
	if r.Kind == diffNone || r.File.Path == "" {
		return false
	}
	switch r.Kind {
	case diffCommitFile, diffWorktreeFile:
		if r.Commit.Hash == "" {
			return false
		}
	case diffRangeFile:
		if r.Commit.Hash == "" || r.Base == "" {
			return false
		}
	case diffLineHistory:
		// The patch may be empty: git log -L lists a merge commit whose
		// resolution touched the tracked lines without printing a patch for
		// it, and the panel then shows its empty state.
		if r.Commit.Hash == "" {
			return false
		}
	}
	return true
}

func (r diffRequest) key() string {
	parent := ""
	if len(r.Commit.Parents) > 0 {
		parent = r.Commit.Parents[0]
	}
	return strconv.Itoa(int(r.Kind)) + "\x00" +
		r.Commit.Hash + "\x00" +
		parent + "\x00" +
		r.Base + "\x00" +
		r.File.Path + "\x00" +
		r.File.OrigPath + "\x00" +
		string([]byte{r.File.Status}) + "\x00" +
		strconv.FormatBool(r.File.Staged) + "\x00" +
		r.Revision + "\x00" +
		strconv.FormatBool(r.IgnoreSpace) + "\x00" +
		strconv.FormatBool(r.EntireFile) + "\x00" +
		strconv.Itoa(r.ContextLines) + "\x00" +
		r.Patch
}

func (r diffRequest) title() string {
	if r.File.OrigPath != "" && r.File.OrigPath != r.File.Path {
		return r.File.OrigPath + " → " + r.File.Path
	}
	return r.File.Path
}

func (r diffRequest) badge() string {
	switch r.Kind {
	case diffCommitFile, diffLineHistory:
		return r.Commit.Short()
	case diffRangeFile:
		return diffShortHash(r.Base) + "…" + r.Commit.Short()
	case diffWorktreeFile:
		return r.Commit.Short() + "…Local"
	case diffUnstaged:
		return "Unstaged"
	case diffStaged:
		return "Staged"
	default:
		return ""
	}
}

// diffShortHash shortens a full hash the way git.Commit.Short does, for the
// base commit a range request carries as a plain string.
func diffShortHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// diffLoadResult is the pure background-worker payload returned through
// session.Read before building editor.DiffState on the UI thread.
type diffLoadResult struct {
	patch    editor.FilePatch
	hasPatch bool
	binary   bool
	tooLarge bool
	rawBytes int
}

// diffPanel is the shared file-diff viewer protocol used by the History and
// Local Changes pages. All fields are owned by the UI thread.
//
// Zero value is ready to use and defaults to editor.DiffSplit.
type diffPanel struct {
	layout   editor.DiffLayout
	maxBytes int

	repoGen   uint64
	req       diffRequest
	loadedKey string
	loading   bool
	err       error
	binary    bool
	tooLarge  bool
	empty     bool
	// rawBytes is the byte count of the diff text for every result but a
	// binary one: a binary diff's text is short and identical in length for
	// most content changes, so it keeps a content token instead — the
	// unchanged comparison of a passive refresh must not read two different
	// image pairs as the same diff.
	rawBytes int
	// images is the image pair or placeholder state of a binary image
	// file's diff, tied to the patch on display by its token; nil for
	// textual diffs, non-image binary files and while nothing applies yet.
	images  *diffImages
	patch   editor.FilePatch
	state   *editor.DiffState
	added   int
	deleted int
	// discard is the discard confirmation open over the panel, nil while
	// none is. It lives beside the diff rather than in it so a reload of
	// the diff neither drops nor answers it.
	discard *diffDiscardState
	// lineHistoryHook is the panel's way into the file inspector's line
	// history, set by the page the panel renders on — or never, where no
	// inspector can open. While it is set, the diff of one file in a
	// commit or between two commits offers the history of the lines a
	// change covers on the action bar; every other diff is unaffected.
	// It is configuration, not content: reloading or clearing the diff
	// keeps it, and the owner reinstalls it when the panel itself is
	// remade. The hook carries the page it was built for, so installing
	// it costs one closure per panel rather than an allocation a frame.
	lineHistoryHook func(path, rev string, start, end int)
	// historyActionText and historyActionRender back the commit-diff line
	// history action bar without allocating a new closure or escaping the
	// palette struct on every frame. syncLineActions refreshes the color
	// from the frame's palette and initializes the closure once per panel.
	historyActionText   ui.Color
	historyActionRender func(c *ui.Context, bar ui.Element, a *editor.DiffHunkActions)
	// diffNavPrevKey and diffNavNextKey are the window shortcut handlers of
	// the change navigation, built once per panel so the registration in
	// diffNavGroup allocates nothing per frame. They read the diff state
	// fresh when a key fires (diffNavJump), so they never capture a frame's
	// navigation position.
	diffNavPrevKey func()
	diffNavNextKey func()
}

func (d *diffPanel) limit() int {
	if d.maxBytes > 0 {
		return d.maxBytes
	}
	return defaultMaxDiffBytes
}

// Layout returns the active diff layout (editor.DiffSplit by default).
func (d *diffPanel) Layout() editor.DiffLayout {
	return d.layout
}

// SetLayout switches between editor.DiffSplit and editor.DiffUnified.
func (d *diffPanel) SetLayout(l editor.DiffLayout) {
	d.layout = l
	if d.state != nil {
		d.state.Layout = l
	}
}

// Load requests the diff for req via session.Read under scope. The session's
// current diff choices — ignoring whitespace, the entire file, the context
// line count — are copied into the request on the UI thread, so a changed
// choice counts as a changed request and reloads.
// Calling Load repeatedly with an unchanged request on the same repository
// generation is a no-op, so callers can synchronize selection safely without
// triggering loops. When the selection changes, session.Read discards any
// superseded in-flight result for scope.
func (d *diffPanel) Load(s *session.Session, scope string, req diffRequest) bool {
	if s == nil || !s.HasRepo() || !req.valid() {
		d.Clear(s, scope)
		return false
	}
	req.IgnoreSpace = s.IgnoreSpace()
	req.EntireFile = s.DiffEntireFile()
	req.ContextLines = s.DiffContextLines()
	gen := s.Generation()
	key := req.key()
	if d.repoGen == gen && d.loadedKey == key {
		return false
	}
	return d.startLoad(s, scope, req, key, gen, false)
}

// Refresh behaves like Load, except when req updates the same file that is
// already displayed without an error: it is the passive refresh, which keeps
// the current diff visible while the replacement reads in the background,
// avoiding a loading flash on working-tree refreshes. The read applies only
// when its content differs from what the panel shows — an identical patch
// leaves the DiffState object, its scroll position and its selection
// untouched — and a failed read keeps the content on display instead of
// replacing it with the error, which only user-triggered reads (Load,
// Reload) surface. The next passive refresh retries either way.
func (d *diffPanel) Refresh(s *session.Session, scope string, req diffRequest) bool {
	if s == nil || !s.HasRepo() || !req.valid() {
		d.Clear(s, scope)
		return false
	}
	req.IgnoreSpace = s.IgnoreSpace()
	req.EntireFile = s.DiffEntireFile()
	req.ContextLines = s.DiffContextLines()
	gen := s.Generation()
	key := req.key()
	if d.repoGen == gen && d.loadedKey == key {
		return false
	}
	keep := d.repoGen == gen && d.req.Kind == req.Kind && d.req.File.Path == req.File.Path && !d.loading && d.err == nil
	return d.startLoad(s, scope, req, key, gen, keep)
}

// Reload forces a fresh background load of the current request, for example
// when the user clicks Retry after a transient error. The session's current
// diff choices are applied, as in Load.
func (d *diffPanel) Reload(s *session.Session, scope string) bool {
	if s == nil || !s.HasRepo() || !d.req.valid() {
		return false
	}
	req := d.req
	req.IgnoreSpace = s.IgnoreSpace()
	req.EntireFile = s.DiffEntireFile()
	req.ContextLines = s.DiffContextLines()
	return d.startLoad(s, scope, req, req.key(), s.Generation(), false)
}

// Clear resets the displayed diff and invalidates any in-flight request for
// scope while preserving the user's Split/Unified layout choice.
func (d *diffPanel) Clear(s *session.Session, scope string) {
	if s != nil && scope != "" {
		s.CancelRead(scope)
		s.CancelRead(scope + "-img")
	}
	d.resetContent()
	if s != nil {
		d.repoGen = s.Generation()
	} else {
		d.repoGen = 0
	}
}

func (d *diffPanel) resetContent() {
	d.req = diffRequest{}
	d.loadedKey = ""
	d.loading = false
	d.err = nil
	d.binary = false
	d.tooLarge = false
	d.empty = false
	d.rawBytes = 0
	d.images = nil
	d.patch = editor.FilePatch{}
	d.state = nil
	d.added = 0
	d.deleted = 0
}

// startLoad begins the background read of req. keepExisting marks the
// passive refresh of a diff already on display: the panel's content is not
// reset while the read runs, and the read's completion applies only a real
// change — an identical re-read keeps the displayed diff state object, and a
// failure keeps the whole diff, errors being for the user-triggered reads
// alone. Every other load resets the panel up front and shows whatever the
// read returns.
func (d *diffPanel) startLoad(s *session.Session, scope string, req diffRequest, key string, gen uint64, keepExisting bool) bool {
	captured := req
	captured.Commit.Parents = slices.Clone(req.Commit.Parents)
	limit := d.limit()

	if !keepExisting {
		if s != nil && scope != "" {
			s.CancelRead(scope + "-img")
		}
		d.resetContent()
		d.loading = true
	}
	d.repoGen = gen
	d.req = captured
	d.loadedKey = key

	started := session.Read(s, scope, func(repo *git.Repo) (diffLoadResult, error) {
		return readDiffPatch(repo, captured, limit)
	}, func(res diffLoadResult, err error) {
		if d.repoGen != gen || d.loadedKey != key {
			return
		}
		d.loading = false
		if keepExisting {
			// The passive refresh never destroys what the user is reading:
			// its failure is silent — the next refresh retries — and a
			// re-read identical to the content on display applies nothing,
			// so the diff state object survives with its scroll position
			// and selection.
			if err != nil || diffResultUnchanged(d, res) {
				return
			}
			d.applyRefreshResult(s, res)
			d.maybeLoadDiffImages(s, scope)
			return
		}
		if err != nil {
			// The reset up front cleared the content already; only the
			// error is still to show.
			d.err = err
			return
		}
		d.applyRefreshResult(s, res)
		d.maybeLoadDiffImages(s, scope)
	})
	if !started {
		d.loading = false
	}
	return started
}

func readDiffPatch(repo *git.Repo, req diffRequest, limit int) (diffLoadResult, error) {
	var (
		raw string
		err error
	)
	opts := git.DiffOptions{IgnoreSpace: req.IgnoreSpace, Context: diffGitContext(req)}
	switch req.Kind {
	case diffCommitFile:
		raw, err = repo.CommitFileDiffOpts(req.Commit, req.File, opts)
	case diffUnstaged:
		f := req.File
		f.Staged = false
		raw, err = repo.FileDiffOpts(f, opts)
	case diffStaged:
		paths := []string{req.File.Path}
		if req.File.OrigPath != "" && req.File.OrigPath != req.File.Path {
			paths = append(paths, req.File.OrigPath)
		}
		raw, err = repo.StagedDiffOpts(paths, opts)
	case diffRangeFile:
		raw, err = repo.RangeFileDiffOpts(req.Base, req.Commit.Hash, req.File, opts)
	case diffWorktreeFile:
		raw, err = repo.WorktreeFileDiffOpts(req.Commit.Hash, req.File, opts)
	case diffLineHistory:
		// The patch was read with the line history: nothing runs here.
		raw = req.Patch
	default:
		return diffLoadResult{}, fmt.Errorf("unsupported diff kind %d", req.Kind)
	}
	if err != nil {
		return diffLoadResult{}, err
	}
	if len(raw) > limit {
		return diffLoadResult{
			tooLarge: true,
			rawBytes: len(raw),
		}, nil
	}
	files, err := editor.ParsePatch(raw)
	if err != nil {
		return diffLoadResult{}, fmt.Errorf("parse diff: %w", err)
	}
	if len(files) == 0 {
		if hasBinaryDiffMarker(raw) {
			return diffLoadResult{binary: true, rawBytes: binaryDiffToken(raw)}, nil
		}
		return diffLoadResult{rawBytes: len(raw)}, nil
	}
	var matches []editor.FilePatch
	for _, f := range files {
		if f.NewName == req.File.Path || (f.NewName == "" && f.OldName == req.File.Path) {
			matches = append(matches, f)
		}
	}
	fp := files[0]
	if len(matches) > 0 {
		fp = mergePatchSections(matches)
	}
	if fp.Binary || hasBinaryDiffMarker(raw) {
		return diffLoadResult{patch: fp, hasPatch: true, binary: true, rawBytes: binaryDiffToken(raw)}, nil
	}
	return diffLoadResult{patch: fp, hasPatch: true, rawBytes: len(raw)}, nil
}

// mergePatchSections joins the sections one file takes in a patch. A file
// changing type — becoming a symlink, a symlink becoming a file again — is
// two: the deletion of the old file and the creation of the new, in that
// order. Reading only one loses half of the change: the file reads as
// simply deleted, and what it became never shows. The merged patch keeps
// both: the old side of the deletion — its name and mode — the new side of
// the creation, and the hunks of both in the order git printed them, the
// deletion first, so the split shows the content the file had against what
// it became.
func mergePatchSections(sections []editor.FilePatch) editor.FilePatch {
	if len(sections) == 1 {
		return sections[0]
	}
	merged := sections[0]
	merged.Hunks = append([]editor.PatchHunk(nil), sections[0].Hunks...)
	for _, s := range sections[1:] {
		merged.Hunks = append(merged.Hunks, s.Hunks...)
		if s.NewName != "" {
			merged.NewName = s.NewName
		}
		if s.NewMode != "" {
			merged.NewMode = s.NewMode
		}
		merged.Binary = merged.Binary || s.Binary
	}
	return merged
}

func hasBinaryDiffMarker(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "Binary files ") || line == "GIT binary patch" {
			return true
		}
	}
	return false
}

// applyDiffDisplayPrefs applies the display preferences to a diff state: the
// code font size — zero keeps the viewer's built-in default — the tab width
// the columns expand with — zero the framework default of 4 — whether
// changed lines are marked with + and - instead of bars, and whether long
// lines wrap rather than scroll sideways. The wrap choice lives on the
// session rather than in the persisted settings the other preferences read
// from, so callers pass it beside them, as they pass the repository's
// effective tab width — the repository's own choice or the global one, as
// the session answers it. The state is updated where it is built and again
// where it renders, so a changed preference shows in an already open diff
// on the next frame.
func applyDiffDisplayPrefs(st *editor.DiffState, prefs store.Settings, tabWidth int, wrap bool) {
	if sz := normalizedDiffFontSize(prefs); sz > 0 {
		st.Font = ui.Font{Family: "monospace", Size: sz}
	} else {
		st.Font = ui.Font{}
	}
	st.TabSize = tabWidth
	if prefs.ChangeMarks {
		st.Indicators = editor.DiffClassic
	} else {
		st.Indicators = editor.DiffBars
	}
	st.Wrap = wrap
}

// View renders the shared diff header (file title, change badge, stats,
// Split/Unified toggle) and the editor.DiffView or placeholder body.
func (d *diffPanel) View(c *ui.Context, s *session.Session, scope string, p palette) {
	if s != nil && d.repoGen != 0 && d.repoGen != s.Generation() {
		d.resetContent()
		d.repoGen = s.Generation()
	}
	// The session's diff choices are part of the request key, so a change of
	// one — from the header's own controls or the Settings window — reloads
	// the active diff on the frame the panel renders in.
	if s != nil && d.req.valid() && !d.loading &&
		(d.req.IgnoreSpace != s.IgnoreSpace() ||
			d.req.EntireFile != s.DiffEntireFile() ||
			d.req.ContextLines != s.DiffContextLines()) {
		d.Load(s, scope, d.req)
	}

	panelKey := "diff-panel"
	if scope != "" {
		panelKey += "-" + scope
	}
	ui.Column(c.Key(panelKey)).Grow(1).FillHeight().MinWidth(0).MinHeight(0).Background(p.bg).Children(func() {
		d.header(c, s, scope, p)
		ui.Box(c).Height(1).FillWidth().Background(p.hairline)
		d.body(c, s, scope, p)
	})
}

// The diff header's compactness levels, richest first: the change
// statistics hide before the single row gives way to two, where the toolbar
// choices move under the title so every control keeps its room. The title
// shrinks and ellipsizes on its own at every level.
const (
	diffHeaderFull = iota
	diffHeaderNoStats
	diffHeaderCompact
)

// diffHeaderLevelFor picks the richest level whose fixed content fits
// avail DIPs of header content width. controls is the width the controls
// always take in one row; statsExtra and badgeExtra are the width the
// statistics and the badge add when they render, each including the row
// gap they bring. The level depends only on avail and the content, so a
// width that stays put keeps the same layout frame after frame.
func diffHeaderLevelFor(avail, controls, statsExtra, badgeExtra float32) int {
	if avail <= 0 {
		return diffHeaderFull
	}
	const slack = 2
	if avail >= controls+statsExtra+badgeExtra+slack {
		return diffHeaderFull
	}
	if avail >= controls+badgeExtra+slack {
		return diffHeaderNoStats
	}
	return diffHeaderCompact
}

// diffHeaderLevel measures the header's fixed content in the fonts it
// renders with and picks the level fitting avail. The controls' width is
// the toolbar's icon buttons while a diff is selected, the change
// navigation while a diff with changes is on display, the -w button and
// the Split/Unified capsule with its own padding and gap; the extras
// include the row gap each optional item adds beside its own width.
func diffHeaderLevel(c *ui.Context, avail float32, badge string, statsShown bool, added, deleted int, tools bool, navCount int) int {
	measure := func(text string, size float32, weight int) float32 {
		w, _ := c.MeasureText(0, ui.Span{Text: text, Size: size, Weight: weight})
		return w
	}
	gaps := float32(3 * 8) // row gaps of the items that always render
	controls := measure("-w", 11.5, 500) + 10 +
		measure("Split", 11.5, 500) + 16 +
		measure("Unified", 11.5, 500) + 16 +
		4 + 2 // capsule padding and inner gap
	if tools {
		controls += diffToolbarGroupWidth()
		gaps += 8
	}
	if navCount > 0 {
		controls += diffNavGroupWidth(c, navCount)
		gaps += 8
	}
	controls += gaps
	statsExtra := float32(0)
	if statsShown {
		if added > 0 {
			statsExtra += measure(fmt.Sprintf("+%d", added), 11.5, 600)
		}
		if deleted > 0 {
			statsExtra += measure(fmt.Sprintf("-%d", deleted), 11.5, 600)
		}
		if added > 0 && deleted > 0 {
			statsExtra += 6 // gap inside the statistics row
		}
		statsExtra += 8
	}
	badgeExtra := float32(0)
	if badge != "" {
		badgeExtra = measure(badge, 11, 500) + 12 + 8
	}
	return diffHeaderLevelFor(avail, controls, statsExtra, badgeExtra)
}

func (d *diffPanel) header(c *ui.Context, s *session.Session, scope string, p palette) {
	box := ui.Column(c.Key("diff-header")).
		FillWidth().
		PaddingX(12).
		Label("Diff Header")

	// The header's bounds are the previous frame's: empty on the first
	// frame, for which the level reads as full, settling once the header
	// has laid out. Its width follows the panel, not the content, so the
	// level does not feed back into itself.
	avail := float32(0)
	if b := box.Bounds(); b.W > 0 {
		avail = b.W - 24 // PaddingX(12) on both sides
	}
	badge := d.req.badge()
	statsShown := d.state != nil && (d.added > 0 || d.deleted > 0)
	// The toolbar choices edit what a diff shows, so they render only while
	// a diff is selected: the empty header stays the quiet placeholder the
	// pages without a selection have always shown.
	tools := d.req.valid()
	// The change navigation joins the controls once the diff on display is
	// a textual one with changes: it walks hunks, and there are none to
	// walk while the diff reads, after it failed, or for an image, a
	// binary file or a file without content changes. The one reading of
	// the hunks serves both the fit measurement and the group itself:
	// Hunks copies the slice on every call.
	navPos := diffNavPosition{}
	if tools && d.state != nil {
		navPos = diffNavPositionOf(d.state)
	}
	level := diffHeaderLevel(c, avail, badge, statsShown, d.added, d.deleted, tools, navPos.total)

	if level == diffHeaderCompact && tools {
		// Two rows: the title, badge and layout choice keep the first, and
		// the content choices — the change navigation, the toolbar buttons
		// and -w — move to the second. At the minimum window width one row
		// can no longer hold them all, and clipping a control is worse than
		// a taller header.
		box.Height(58).Gap(2).Children(func() {
			ui.Row(c.Key("diff-header-title")).
				Height(28).
				FillWidth().
				Gap(8).
				AlignItems(ui.Center).
				Children(func() {
					d.headerLeading(c, level, badge, statsShown, p)
					ui.Spacer(c)
					d.layoutCapsule(c, p)
				})
			ui.Row(c.Key("diff-header-options")).
				Height(26).
				FillWidth().
				Gap(8).
				AlignItems(ui.Center).
				Children(func() {
					if navPos.total > 0 {
						d.diffNavGroup(c, p, navPos)
					}
					d.diffOptionsGroup(c, s, scope, p)
					d.ignoreSpaceBtn(c, s, scope, p)
				})
		})
		return
	}

	box.Height(36).Children(func() {
		ui.Row(c.Key("diff-header-row")).
			Grow(1).
			FillWidth().
			Gap(8).
			AlignItems(ui.Center).
			Children(func() {
				d.headerLeading(c, level, badge, statsShown, p)

				ui.Spacer(c)

				if navPos.total > 0 {
					d.diffNavGroup(c, p, navPos)
				}

				if tools {
					d.diffOptionsGroup(c, s, scope, p)
				}

				d.ignoreSpaceBtn(c, s, scope, p)

				d.layoutCapsule(c, p)
			})
	})
}

// headerLeading renders the diff header's identifying content: the file
// title, which shrinks and ellipsizes, the change badge, and the change
// statistics while the level has room for them.
func (d *diffPanel) headerLeading(c *ui.Context, level int, badge string, statsShown bool, p palette) {
	title := d.req.title()
	if title == "" {
		title = "Diff"
	}
	ui.Text(c, title).
		FontSize(12.5).
		FontWeight(600).
		TextColor(p.text).
		SingleLine().
		Ellipsis("…").
		Shrink(1).
		MinWidth(0)

	if badge != "" {
		ui.Box(c).
			Padding(2, 6).
			Radius(5).
			Background(p.hover).
			Shrink(0).
			Children(func() {
				ui.Text(c, badge).FontSize(11).FontWeight(500).TextColor(p.muted).SingleLine()
			})
	}

	if statsShown && level == diffHeaderFull {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			if d.added > 0 {
				ui.Text(c, fmt.Sprintf("+%d", d.added)).FontSize(11.5).FontWeight(600).TextColor(c.Theme().Success).SingleLine()
			}
			if d.deleted > 0 {
				ui.Text(c, fmt.Sprintf("-%d", d.deleted)).FontSize(11.5).FontWeight(600).TextColor(p.danger).SingleLine()
			}
		})
	}
}

// layoutCapsule renders the Split/Unified layout toggle the header ends with.
func (d *diffPanel) layoutCapsule(c *ui.Context, p palette) {
	ui.Row(c.Key("diff-layout-toggle")).
		Padding(2).
		Gap(2).
		Radius(7).
		Background(p.hover).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			d.layoutBtn(c, "Split", editor.DiffSplit, p)
			d.layoutBtn(c, "Unified", editor.DiffUnified, p)
		})
}

// ignoreSpaceBtn renders the header's ignore-whitespace toggle. It is global
// for every diff panel: the choice lives on the session, so every page sharing
// it reflects the same state. A failed save leaves the choice unchanged, so
// the diff is not reloaded; the error is surfaced by the save callback.
//
// The button reads "-w", the git diff flag it applies: the header's room at
// the minimum window width is nearly saturated once a file badge and the
// change stats render, and a full-length label would push the Split/Unified
// control out of the header. The tooltip names the action in full.
func (d *diffPanel) ignoreSpaceBtn(c *ui.Context, s *session.Session, scope string, p palette) {
	active := s != nil && s.IgnoreSpace()
	b := ui.ButtonBase(c.Key("diff-ignore-space")).
		Height(22).
		PaddingX(5).
		Radius(5).
		Center().
		Label("Ignore Whitespace").
		AccessSelected(active).
		FocusRing(false)
	b.Tooltip("Ignore whitespace changes")
	bg := ui.Transparent
	switch {
	case active:
		bg = p.selected
	case b.Hovered():
		bg = p.hover
	}
	b.Background(b.AnimateColor(colorAnimKey{"bg", p.gen}, bg, ui.Animation{Duration: 110 * time.Millisecond}))
	fg := p.muted
	if active {
		fg = p.text
	}
	b.Children(func() {
		ui.Text(c, "-w").FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
	})
	if b.Clicked() {
		d.toggleIgnoreSpace(s, scope)
	}
}

// toggleIgnoreSpace flips the session's ignore-whitespace choice and reloads
// the active diff with the new choice. When the choice fails to persist,
// SetIgnoreSpace leaves it unchanged and nothing is reloaded.
func (d *diffPanel) toggleIgnoreSpace(s *session.Session, scope string) {
	if s == nil {
		return
	}
	if err := s.SetIgnoreSpace(!s.IgnoreSpace()); err != nil {
		return
	}
	d.Load(s, scope, d.req)
}

func (d *diffPanel) layoutBtn(c *ui.Context, label string, target editor.DiffLayout, p palette) {
	active := d.layout == target
	b := ui.ButtonBase(c.Key("diff-mode-" + label)).
		Height(22).
		PaddingX(8).
		Radius(5).
		Center().
		Label(label).
		AccessSelected(active).
		FocusRing(false)
	bg := ui.Transparent
	switch {
	case active:
		bg = p.selected
	case b.Hovered():
		bg = p.hover
	}
	b.Background(b.AnimateColor(colorAnimKey{"bg", p.gen}, bg, ui.Animation{Duration: 110 * time.Millisecond}))
	fg := p.muted
	if active {
		fg = p.text
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
	})
	if b.Clicked() {
		d.SetLayout(target)
	}
}

func (d *diffPanel) body(c *ui.Context, s *session.Session, scope string, p palette) {
	switch {
	case d.req.Kind == diffNone:
		placeholderCard(c, "No File Selected", "Select a file to view its diff.", "", p)
	case d.loading:
		placeholderCard(c, "Loading diff…", d.req.title(), "", p)
	case d.err != nil:
		ui.Column(c.Key("diff-error")).Grow(1).FillWidth().Center().Padding(24).Gap(8).Children(func() {
			ui.Text(c, "Failed to load diff").FontSize(16).FontWeight(600).TextColor(p.danger).TextAlign(ui.Center)
			ui.Text(c, d.err.Error()).FontSize(12.5).TextColor(p.muted).TextAlign(ui.Center).MaxWidth(520)
			if s != nil && s.HasRepo() {
				if ui.Button(c.Key("diff-retry"), "Retry").Label("Retry Diff").Clicked() {
					d.Reload(s, scope)
				}
			}
		})
	case d.tooLarge:
		placeholderCard(
			c,
			"Diff too large to display",
			fmt.Sprintf("%s exceeds the %s inline diff limit.", formatDiffBytes(d.rawBytes), formatDiffBytes(d.limit())),
			d.req.title(),
			p,
		)
	case d.binary:
		d.imageDiffBody(c, p)
	case d.empty:
		d.emptyPlaceholder(c, p)
	case d.state != nil:
		d.state.Layout = d.layout
		// Unbind ⌘↑ and ⌘↓ on the diff sides' editors so they never run the
		// document-start/end caret commands on frames where the editor sees
		// the key ahead of the header's window shortcuts (such as the frame
		// immediately after dismissing a modal opened from the diff). In
		// steady frames the window shortcuts already claim those keys before
		// HandleInput; the editors keep all other bindings, including ⇧⌘↑
		// and ⇧⌘↓. Setting the slice at render time avoids relying on every
		// DiffState construction site.
		d.state.Bindings = diffNavEditorBindings
		if s != nil {
			applyDiffDisplayPrefs(d.state, s.Settings(), s.DiffTabWidth(), s.DiffWrap())
		}
		d.syncLineActions(s, scope, p)
		editor.DiffView(c.Key("diff-view"), d.state).Grow(1).FillWidth().MinHeight(0)
	default:
		placeholderCard(c, "No diff to display", "This file has no textual changes.", d.req.title(), p)
	}
	d.discardDiffLinesModal(c, s, scope, p)
}

func (d *diffPanel) emptyPlaceholder(c *ui.Context, p palette) {
	switch {
	case d.patch.OldName != "" && d.patch.NewName != "" && d.patch.OldName != d.patch.NewName:
		placeholderCard(c, "File renamed", d.patch.OldName+" → "+d.patch.NewName, "No content changes.", p)
	case d.patch.OldMode != "" && d.patch.NewMode != "" && d.patch.OldMode != d.patch.NewMode:
		placeholderCard(c, "File mode changed", d.patch.OldMode+" → "+d.patch.NewMode, d.req.title(), p)
	default:
		placeholderCard(c, "No diff to display", "This file has no textual changes.", d.req.title(), p)
	}
}

func formatDiffBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
