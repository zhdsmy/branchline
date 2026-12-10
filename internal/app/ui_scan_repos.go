package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/repoerr"
	"github.com/zhdsmy/branchline/internal/store"
)

// scanReposFn is the repository scan the dialog runs. It is a package-level
// variable so tests can substitute a scan that never touches the disk, the
// way pickLocalFolderFn substitutes the system folder panel.
var scanReposFn = git.FindRepositories

// scanReposTopLevelFn resolves one scanned repository's working tree root
// under ctx. It is a package-level variable so tests can hold or fail
// checks deterministically; callers capture it on the UI thread before
// spawning workers.
var scanReposTopLevelFn = func(ctx context.Context, r *git.Repo) (string, error) {
	return r.WithContext(ctx).TopLevel()
}

// scanReposResolvePathsFn resolves the physical spellings of the list's
// repository paths after a scan. It is a package-level variable so tests
// can fail the resolution deterministically; callers capture it on the UI
// thread before spawning workers.
var scanReposResolvePathsFn = git.ResolveRealPaths

// scanReposTimeout is how long one scan may take before the dialog calls it
// too large a folder. It is a package-level variable so tests can scan with
// a shorter deadline.
var scanReposTimeout = 60 * time.Second

// scanReposCheckWorkers bounds how many repository checks of one Add run at
// once: they are processes, and a large scan adding everything must not
// start them all.
const scanReposCheckWorkers = 4

// scanReposMaxFailureLines caps how many per-folder failure lines render in
// the scrollable failure report above the list: hundreds of failures keep
// the dialog bounded and report the rest in one trailing line.
const scanReposMaxFailureLines = 20

// The scan steps the dialog moves through: the location form, the same
// form locked while the scan runs, and the result list the checked
// repositories are added from.
const (
	scanStepChoose = iota
	scanStepScanning
	scanStepResults
)

// scanReposRow is one repository the scan found: its path as the scan
// reported it, whether it is checked for adding, and whether the list
// already holds it.
type scanReposRow struct {
	path    string
	checked bool
	inList  bool
}

// scanReposUIState is the Scan for Repositories dialog of one app instance:
// the form draft, the scan with its cancel handle, the results with their
// check state, the Add with its progress, and the generation discarding the
// answer of work the dialog no longer waits for — a scan it outlived, a
// scan Stop canceled, or checks of an Add it closed over.
type scanReposUIState struct {
	open bool
	step int

	location       int
	folder         string
	serverFolder   string
	serverIdentity string

	// conn is the connection the scan started with, captured on the UI
	// thread: the rows are added for it, no matter what the form says by
	// the time Add runs. root is the scan's logical starting folder and
	// realRoot its physical spelling, both as the scan answered them, for
	// recognizing rows the repository list holds under the other spelling.
	// listRealPaths is the physical spelling of the list's own repository
	// paths on the scanned machine, resolved after the scan, for the
	// reverse recognition: a list entry written along a symbolic link the
	// scan never took.
	conn          store.Repo
	repo          *git.Repo
	root          string
	realRoot      string
	listRealPaths map[string]string
	rows          []scanReposRow
	truncated     bool

	// busy is the scan in flight, checking is the Add in flight (with
	// checkDone of checkTotal checks answered), and cancel ends whichever
	// one is running. Neither can be re-entered.
	busy       bool
	cancel     context.CancelFunc
	checking   bool
	checkDone  int
	checkTotal int

	// err is the failure of a scan or a save; note is everything else the
	// form reports, such as a stopped scan. failures are the rows Add
	// could not add, one line each, shown above the list.
	err       string
	note      string
	failures  []string
	addedNote string

	gen  int
	list ui.ListState
	// focusFirstRow asks the first enabled row's check box to take the
	// keyboard focus when the results appear, so Space toggles it.
	focusFirstRow bool
}

func (a *app) scanReposUI() *scanReposUIState {
	return appFeatureState(a, func() *scanReposUIState { return &scanReposUIState{} })
}

// scanReposShowDialog opens the Scan for Repositories dialog with a fresh
// draft, advancing the generation so the answer of a scan or an Add started
// before the dialog was last closed cannot publish into it.
func (a *app) scanReposShowDialog() {
	st := a.scanReposUI()
	if st.cancel != nil {
		st.cancel()
	}
	gen := st.gen + 1
	*st = scanReposUIState{open: true, gen: gen}
	a.redraw()
}

// scanReposClose closes the dialog, canceling the scan and invalidating the
// completion of every worker still in flight: nothing a closed dialog
// started may add or show anything.
func (a *app) scanReposClose(st *scanReposUIState) {
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.gen++
	st.busy, st.checking = false, false
	st.open = false
	a.redraw()
}

// scanReposScanDisabled reports the cases the Scan button stays disabled:
// a scan in flight, or no folder to scan for the chosen location.
func scanReposScanDisabled(st *scanReposUIState) bool {
	if st.busy {
		return true
	}
	if st.location == cloneSSHServer {
		return strings.TrimSpace(st.serverFolder) == ""
	}
	return strings.TrimSpace(st.folder) == ""
}

// scanReposRepoFor builds the git handle of the scan root the way the Add
// SSH form builds its checks: through the test-injected opener when one is
// set, otherwise honoring the saved toolchain settings. It runs on the UI
// thread so the workers never read the store or the injection.
func (a *app) scanReposRepoFor(conn store.Repo) *git.Repo {
	if conn.Kind == store.SSH {
		return a.sshRepoForForm(conn)
	}
	var prefs store.Settings
	if a.store != nil {
		prefs = a.store.Settings()
	}
	return git.New(conn.ExecutorFor(prefs))
}

// scanReposStartScan reads the form and starts the scan of its folder in a
// background worker. A folder whose edge is whitespace is refused rather
// than trimmed into a different path, and a local folder that does not
// expand to an absolute path is never scanned: either way the dialog shows
// the error and nothing starts.
func (a *app) scanReposStartScan(st *scanReposUIState) {
	if st.busy || st.checking {
		return
	}
	st.err, st.note = "", ""

	var conn store.Repo
	if st.location == cloneSSHServer {
		if msg := edgeSpaceError(st.serverFolder, "Server Folder"); msg != "" {
			st.err = msg
			return
		}
		r, err := store.ParseAddress(st.serverFolder)
		if err != nil {
			st.err = git.RedactText(err.Error())
			return
		}
		r.Identity = strings.TrimSpace(st.serverIdentity)
		conn = r
	} else {
		if msg := edgeSpaceError(st.folder, "Folder"); msg != "" {
			st.err = msg
			return
		}
		dir := ops.ExpandCloneHome(strings.TrimSpace(st.folder))
		if !filepath.IsAbs(dir) {
			st.err = "Enter an absolute folder path."
			return
		}
		conn = store.Repo{Kind: store.Local, Path: dir}
	}

	repo := a.scanReposRepoFor(conn)
	scanFn := scanReposFn
	resolveFn := scanReposResolvePathsFn
	// The list's repositories of this machine, read on the UI thread: the
	// scan resolves their physical spellings so a row matches a list entry
	// written along a symbolic link as well. Same with the paths blanked
	// compares exactly the machine — kind, and for a server the host, user
	// and port.
	var listPaths []string
	seenPaths := map[string]bool{}
	if a.store != nil {
		probe := conn
		probe.Path = ""
		for _, o := range a.store.Repos() {
			op := o
			op.Path = ""
			if probe.Same(op) && o.Path != "" && !seenPaths[o.Path] {
				seenPaths[o.Path] = true
				listPaths = append(listPaths, o.Path)
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), scanReposTimeout)
	st.conn, st.repo = conn, repo
	st.busy, st.cancel = true, cancel
	st.step = scanStepScanning
	st.gen++
	gen := st.gen

	a.spawn(func() {
		defer cancel()
		scan, err := scanFn(ctx, repo.Exec, git.RepoScanOptions{})
		var listRealPaths map[string]string
		if err == nil && len(listPaths) > 0 {
			// The resolution is a courtesy, never a failure of the scan: a
			// resolution that errors leaves the comparison with the
			// spellings it already had.
			if resolved, rerr := resolveFn(ctx, repo.Exec, listPaths); rerr == nil {
				listRealPaths = resolved
			}
		}
		a.post(func() {
			if !st.open || gen != st.gen {
				return
			}
			st.cancel = nil
			cancel()
			st.busy = false
			if err != nil {
				st.step = scanStepChoose
				switch {
				case errors.Is(err, context.Canceled):
					// Stop or the dialog closing canceled the scan; both
					// advanced the generation, so this is unreachable in
					// practice and silent either way.
				case errors.Is(err, context.DeadlineExceeded):
					st.err = "The scan took longer than 60 seconds. Choose a folder with fewer subfolders."
				default:
					st.err = scanReposErrorText(err, conn.Path, conn.Kind == store.SSH)
				}
				return
			}
			st.step = scanStepResults
			st.root = scan.Root
			st.realRoot = scan.RealRoot
			st.listRealPaths = listRealPaths
			st.truncated = scan.Truncated
			st.rows = nil
			for _, p := range scan.Repos {
				st.rows = append(st.rows, scanReposRow{path: p, checked: true})
			}
			st.list = ui.ListState{}
			st.failures, st.addedNote = nil, ""
			st.focusFirstRow = true
			a.scanReposMarkInList(st)
		})
	})
}

// scanReposErrorText writes a scan's failure for the dialog: a missing
// folder, a folder that cannot be read and everything else, which for a
// server scan gets the guidance Add SSH Repository explains connection
// errors with.
func scanReposErrorText(err error, display string, ssh bool) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return display + " does not exist."
	case errors.Is(err, fs.ErrPermission):
		return "Cannot read " + display + ": permission denied."
	case ssh:
		return repoerr.ExplainSSH(err)
	default:
		return git.RedactText(err.Error())
	}
}

// scanReposStop cancels the running scan and returns the dialog to the
// location form: the scan's completion is discarded by the generation, and
// the form says what happened.
func (a *app) scanReposStop(st *scanReposUIState) {
	if !st.busy {
		return
	}
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.gen++
	st.busy = false
	st.step = scanStepChoose
	st.note = "Scan stopped."
}

// scanReposBack returns from the results to the location form with the
// inputs as they were, dropping the scan's rows.
func (a *app) scanReposBack(st *scanReposUIState) {
	if st.checking {
		return
	}
	st.step = scanStepChoose
	st.rows = nil
	st.failures, st.addedNote = nil, ""
	st.err, st.note = "", ""
}

// scanReposRealRowPath is the row's physical spelling: the scan never
// follows links below its root, so the row's part below the logical root
// is its part below the physical root as well. It is empty when the scan
// answered no real root or the root itself needs no resolving, when only
// the logical spelling can compare.
func scanReposRealRowPath(realRoot, root, rowPath string) string {
	if realRoot == "" || realRoot == root {
		return ""
	}
	if rowPath == root {
		return realRoot
	}
	prefix := strings.TrimSuffix(root, "/") + "/"
	if !strings.HasPrefix(rowPath, prefix) {
		// The row is not under the root, which a scan never answers;
		// nothing sensible can be spelled for it.
		return ""
	}
	return strings.TrimSuffix(realRoot, "/") + "/" + strings.TrimPrefix(rowPath, prefix)
}

// scanReposMarkInList disables the rows the repository list already holds:
// same kind, same host, user and port, same path — where the path compares
// in every spelling both sides know. The rows carry the logical one the
// scan reported and the physical one it re-roots them at; the list's paths
// compare as written and as the physical spellings the scan resolved them
// to, so an entry written along a symbolic link is recognized however the
// scan was pointed at the tree. A local row the spellings cannot place is
// still recognized as the store recognizes a re-add: Dedupe reads the
// folders themselves, catching a spelling that differs only in case and a
// scan whose resolution never answered. They cannot be checked.
func (a *app) scanReposMarkInList(st *scanReposUIState) {
	dedupe := &store.Dedupe{}
	for i := range st.rows {
		row := &st.rows[i]
		row.inList = false
		if a.store == nil {
			continue
		}
		rowPaths := []string{row.path}
		if realPath := scanReposRealRowPath(st.realRoot, st.root, row.path); realPath != "" && realPath != row.path {
			rowPaths = append(rowPaths, realPath)
		}
	outer:
		for _, o := range a.store.Repos() {
			listPaths := []string{o.Path}
			if resolved := st.listRealPaths[o.Path]; resolved != "" && resolved != o.Path {
				listPaths = append(listPaths, resolved)
			}
			for _, lp := range listPaths {
				listed := o
				listed.Path = lp
				for _, rp := range rowPaths {
					candidate := st.conn
					candidate.Path = rp
					if dedupe.Same(listed, candidate) {
						row.inList = true
						row.checked = false
						break outer
					}
				}
			}
		}
	}
}

// scanReposCheckedCount is how many rows Add would check: the checked ones
// the list does not already hold.
func scanReposCheckedCount(st *scanReposUIState) int {
	n := 0
	for i := range st.rows {
		if st.rows[i].checked && !st.rows[i].inList {
			n++
		}
	}
	return n
}

// scanReposAddableCount is how many rows can be added at all.
func scanReposAddableCount(st *scanReposUIState) int {
	n := 0
	for i := range st.rows {
		if !st.rows[i].inList {
			n++
		}
	}
	return n
}

// scanReposSelectAll checks every addable row, or unchecks them all: it
// checks them unless they all are checked.
func scanReposSelectAll(st *scanReposUIState) {
	check := scanReposCheckedCount(st) < scanReposAddableCount(st)
	for i := range st.rows {
		if !st.rows[i].inList {
			st.rows[i].checked = check
		}
	}
}

// scanReposAddRepositories is the toast and the result-page line reporting
// how many repositories one Add saved.
func scanReposAddedText(n int) string {
	if n == 1 {
		return "Added 1 repository."
	}
	return fmt.Sprintf("Added %d repositories.", n)
}

// scanReposCheckItem pairs a checked row's index with its path, captured on
// the UI thread before the check workers start.
type scanReposCheckItem struct {
	idx  int
	path string
}

// scanReposAdd starts the checks of the checked rows in a background
// worker, at most scanReposCheckWorkers of them at once. Each check is
// read-only — TopLevel, never a write — and answers the working tree root
// the repository is added with. When every check has answered, the
// successes join the list in one save on the UI thread: all of them, or
// none of them when the list cannot be saved. Canceling or closing the
// dialog while the checks run cancels ctx — stopping queued checks from
// starting and canceling the in-flight ones — and drops the completion, so
// nothing is added or written to state.
func (a *app) scanReposAdd(st *scanReposUIState) {
	if st.checking || st.busy {
		return
	}
	var items []scanReposCheckItem
	for i := range st.rows {
		if st.rows[i].checked && !st.rows[i].inList {
			items = append(items, scanReposCheckItem{idx: i, path: st.rows[i].path})
		}
	}
	if len(items) == 0 {
		return
	}
	// The workers read only what they captured here: the rows belong to the
	// UI thread.
	repo := st.repo
	conn := st.conn
	topLevel := scanReposTopLevelFn
	ctx, cancel := context.WithCancel(context.Background())
	st.checking = true
	st.cancel = cancel
	st.checkDone, st.checkTotal = 0, len(items)
	st.err, st.note = "", ""
	st.failures, st.addedNote = nil, ""
	st.gen++
	gen := st.gen

	a.spawn(func() {
		defer cancel()
		tops := make([]string, len(items))
		fails := make([]error, len(items))
		var wg sync.WaitGroup
		var mu sync.Mutex
		done := 0
		sem := make(chan struct{}, scanReposCheckWorkers)
	dispatch:
		for k, item := range items {
			select {
			case <-ctx.Done():
				break dispatch
			case sem <- struct{}{}:
			}
			if ctx.Err() != nil {
				<-sem
				break
			}
			wg.Add(1)
			go func(k int, p string) {
				defer wg.Done()
				defer func() { <-sem }()
				if ctx.Err() != nil {
					return
				}
				rowRepo := repo
				if ex, ok := sshBrowseExecutor(repo, p); ok {
					rowRepo = git.New(ex)
				}
				top, err := topLevel(ctx, rowRepo)
				if ctx.Err() != nil {
					return
				}
				tops[k], fails[k] = top, err
				mu.Lock()
				done++
				n := done
				mu.Unlock()
				a.post(func() {
					if !st.open || gen != st.gen {
						return
					}
					st.checkDone = n
				})
			}(k, item.path)
		}
		wg.Wait()
		if ctx.Err() != nil {
			return
		}
		a.post(func() {
			if !st.open || gen != st.gen {
				// The dialog closed or moved on while the checks ran:
				// nothing is added.
				return
			}
			st.cancel = nil
			cancel()
			st.checking = false
			var rs []store.Repo
			var failed []int
			for k := range items {
				if fails[k] != nil {
					failed = append(failed, k)
					continue
				}
				r := conn
				r.Path = tops[k]
				r.Name = store.DefaultName(tops[k])
				rs = append(rs, r)
			}
			added := 0
			if len(rs) > 0 {
				if a.store == nil {
					st.err = "Cannot save the repository list: no store."
					return
				}
				n, err := a.store.AddRepos(rs)
				if err != nil {
					st.err = "Cannot save the repository list: " + err.Error()
					return
				}
				added = n
			}
			a.scanReposMarkInList(st)
			// The rows that failed stay behind, unchecked, with their
			// reasons; everything else is in the list now.
			for _, k := range failed {
				idx := items[k].idx
				st.rows[idx].checked = false
			}
			if len(failed) == 0 {
				st.open = false
				st.gen++
				a.toast = scanReposAddedText(added)
				return
			}
			lines := make([]string, 0, len(failed))
			for _, k := range failed {
				idx := items[k].idx
				reason := git.RedactText(fails[k].Error())
				if conn.Kind == store.SSH {
					reason = repoerr.ExplainSSH(fails[k])
				}
				lines = append(lines, scanReposRelPath(st.root, st.rows[idx].path)+": "+reason)
			}
			folders := "folders"
			if len(failed) == 1 {
				folders = "folder"
			}
			st.failures = lines
			st.addedNote = fmt.Sprintf("%s %d %s could not be added:", scanReposAddedText(added), len(failed), folders)
		})
	})
}

// scanReposRelPath writes the repository's path relative to the scan root,
// as the rows show it: the root itself, when it is the repository, by its
// folder name.
func scanReposRelPath(root, p string) string {
	if p == root {
		return path.Base(root)
	}
	prefix := strings.TrimSuffix(root, "/") + "/"
	return strings.TrimPrefix(p, prefix)
}

// scanReposSubmit is the dialog's keyboard confirmation: Scan on the
// location form, Add on the results page. It runs for Enter and ⌘↩ alike,
// and never while the scan or the checks run — the primary button is Stop
// then, and answering the keys would cancel work the user meant to watch.
func (a *app) scanReposSubmit(st *scanReposUIState) {
	if st.busy || st.checking {
		return
	}
	if st.step == scanStepResults {
		a.scanReposAdd(st)
		return
	}
	if !scanReposScanDisabled(st) {
		a.scanReposStartScan(st)
	}
}

// fallbackScanIcon is the magnifying-glass fallback of the switcher's scan
// entry, defined here to keep ui_kit.go limited to shared components.
var fallbackScanIcon = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="7" cy="7" r="4.2"/><path d="M10.2 10.2L13.5 13.5"/></svg>`)

// scanReposModal is the Scan for Repositories dialog: the location form of
// the folder to scan — on this Mac or on a server reached over SSH — the
// scan running behind Stop, and the results with their check boxes the Add
// button checks and adds. Enter and ⌘↩ are Scan and Add; while the scan or
// the checks run the keys do nothing, so they never cancel work by
// accident, and Stop is the mouse's alone.
func (a *app) scanReposModal(c *ui.Context) {
	st := a.scanReposUI()
	if !st.open {
		return
	}
	p := a.pal
	submit := func() { a.scanReposSubmit(st) }

	primaryText := "Scan"
	primaryDisabled := scanReposScanDisabled(st)
	extra := dialogAction{}
	hasExtra := false
	switch st.step {
	case scanStepScanning:
		primaryText = "Stop"
		primaryDisabled = false
	case scanStepResults:
		n := scanReposCheckedCount(st)
		if n == 1 {
			primaryText = "Add 1 Repository"
		} else {
			primaryText = fmt.Sprintf("Add %d Repositories", n)
		}
		primaryDisabled = n == 0 || st.checking
		extra = dialogAction{key: "scan-repos-back", text: "Back", label: "Back", disabled: st.checking, onClick: func() {
			a.scanReposBack(st)
		}}
		hasExtra = true
	}

	var actions []dialogAction
	cancel := dialogAction{key: "scan-repos-cancel", text: "Cancel", label: "Cancel"}
	primary := dialogAction{key: "scan-repos-primary", text: primaryText, label: primaryText, disabled: primaryDisabled}
	if hasExtra {
		actions = []dialogAction{extra}
	}
	dismissed, cancelled, confirmed := dialogFrame(c, p, "scan-repos", &st.open, "Scan for Repositories", 560, func() {
		// While the scan or the checks run, Enter must not press the
		// primary button — it is Stop then, and a key held from typing the
		// folder would cancel the scan it started. Registering the key here
		// consumes it before the frame's own confirmation can.
		if st.busy || st.checking {
			c.Shortcut(0, ui.KeyEnter)
		} else if c.Shortcut(ui.Cmd, ui.KeyEnter) {
			submit()
		}
		switch st.step {
		case scanStepResults:
			a.scanReposResults(c, st, p)
		default:
			a.scanReposForm(c, st, p, submit)
		}
	},
		cancel,
		primary,
		actions...)
	_ = dismissed
	if cancelled {
		a.scanReposClose(st)
		return
	}
	if confirmed {
		if st.step == scanStepScanning {
			a.scanReposStop(st)
		} else {
			submit()
		}
	}
	if !st.open {
		a.scanReposClose(st)
	}
}

// scanReposForm is the location step of the dialog: where to scan, on this
// Mac or on a server, with the scan's progress or its outcome below. The
// same form shows while the scan runs, its inputs locked and the spinner
// turning.
func (a *app) scanReposForm(c *ui.Context, st *scanReposUIState, p palette, submit func()) {
	if ui.Segmented(c.Key("scan-repos-location"), &st.location, "This Mac", "SSH Server").Label("Scan Location").Disabled(st.busy).Changed() {
		// The error of one location's scan does not describe the form of
		// the other.
		st.err, st.note = "", ""
	}
	if st.location == cloneSSHServer {
		ui.Field(c, "Server Folder", func() {
			a.sshHostInputRow(c, sshTargetScan, "scan", "scan-repos-server-folder", &st.serverFolder, "user@server:/srv/repos  or  ssh://user@server:2222/srv/repos", st.busy, st.busy, true, submit)
		})
		ui.Field(c, "Identity file (optional)", func() {
			in := ui.TextInput(c.Key("scan-repos-server-identity"), &st.serverIdentity).Placeholder("~/.ssh/id_ed25519").FillWidth().Disabled(st.busy)
			if in.Submitted() {
				submit()
			}
		})
	} else {
		ui.Field(c, "Folder", func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				in := ui.TextInput(c.Key("scan-repos-folder"), &st.folder).Placeholder("~/code").FillWidth().AutoFocus().Disabled(st.busy)
				if in.Submitted() {
					submit()
				}
				if ui.Button(c.Key("scan-repos-choose"), "Choose…").Disabled(st.busy).Clicked() {
					a.scanReposPickFolder(st)
				}
			})
		})
	}
	ui.Text(c, "Finds Git repositories up to 4 levels below this folder. Hidden folders and symbolic links are skipped.").FontSize(12).TextColor(p.muted)

	if st.busy {
		// Moving focus off the clicked Scan button (which becomes Stop) onto
		// the status row prevents a subsequent Enter press from activating Stop
		// while keeping Tab navigation to Cancel and Stop intact.
		ui.Row(c.Key("scan-repos-status")).
			FillWidth().
			Role(ui.RoleStatus).
			Label("Repository Scan Status").
			Busy(true).
			Focusable().
			TabStop(false).
			FocusRing(false).
			AutoFocus().
			Gap(8).
			AlignItems(ui.Center).
			Children(func() {
				ui.Spinner(c)
				ui.Text(c, "Scanning…").FontSize(12.5).TextColor(p.muted)
			})
	} else if st.err != "" {
		ui.Box(c.Key("scan-repos-error")).
			FillWidth().
			Role(ui.RoleAlert).
			Label("Repository Scan Error").
			Children(func() {
				ui.Text(c, st.err).FontSize(12.5).TextColor(p.danger)
			})
	} else if st.note != "" {
		ui.Box(c.Key("scan-repos-note")).
			FillWidth().
			Role(ui.RoleStatus).
			Label("Repository Scan Status").
			Children(func() {
				ui.Text(c, st.note).FontSize(12.5).TextColor(p.muted)
			})
	}
}

// scanReposResults is the results step of the dialog: how many repositories
// the scan found where, the check box rows of them with the ones the list
// already holds marked, the failures of the last Add above the list, and
// the truncation notice pinned below it so a long list never pushes it out
// of view.
func (a *app) scanReposResults(c *ui.Context, st *scanReposUIState, p palette) {
	n := len(st.rows)
	title := fmt.Sprintf("Found %d repositories in %s", n, st.root)
	switch n {
	case 0:
		title = fmt.Sprintf("No repositories found in %s.", st.root)
	case 1:
		title = fmt.Sprintf("Found 1 repository in %s", st.root)
	}
	ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.text).SingleLine()

	if st.addedNote != "" {
		ui.Box(c.Key("scan-repos-add-result")).
			FillWidth().
			Role(ui.RoleAlert).
			Label("Add Repositories Result").
			Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, st.addedNote).FontSize(12.5).TextColor(p.danger)
					ui.Scroll(c.Key("scan-repos-failures-scroll")).FillWidth().MaxHeight(120).Shrink(0).Children(func() {
						ui.Column(c).FillWidth().Gap(4).Children(func() {
							shown := st.failures
							more := 0
							if len(shown) > scanReposMaxFailureLines {
								more = len(shown) - scanReposMaxFailureLines
								shown = shown[:scanReposMaxFailureLines]
							}
							for _, line := range shown {
								ui.Text(c, line).FontSize(12).TextColor(p.muted)
							}
							if more > 0 {
								ui.Text(c, fmt.Sprintf("and %d more", more)).FontSize(12).TextColor(p.faint)
							}
						})
					})
				})
			})
	}
	if st.err != "" {
		ui.Box(c.Key("scan-repos-error")).
			FillWidth().
			Role(ui.RoleAlert).
			Label("Add Repositories Error").
			Children(func() {
				ui.Text(c, st.err).FontSize(12.5).TextColor(p.danger)
			})
	}

	if n > 0 {
		addable := scanReposAddableCount(st)
		all := addable > 0 && scanReposCheckedCount(st) == addable
		selAll := ui.Checkbox(c.Key("scan-repos-select-all"), &all, "Select All").Disabled(addable == 0 || st.checking)
		if selAll.Changed() {
			scanReposSelectAll(st)
		}

		ui.Column(c.Key("scan-repos-list-area")).FillWidth().Clip().
			Border(1, p.border).Radius(8).Background(p.surface).
			Children(func() {
				st.list.Key = func(row int) any { return st.rows[row].path }
				ui.List(c.Key("scan-repos-list"), &st.list, len(st.rows)).
					FillWidth().MaxHeight(300).Gap(1).Padding(2, 4).
					Rows(func(row ui.ListRow) {
						r := &st.rows[row.Index]
						rel := scanReposRelPath(st.root, r.path)
						ui.Row(row.Context.Key("scan-repos-row-" + r.path)).Height(28).PaddingX(8).Gap(6).AlignItems(ui.Center).FillWidth().Children(func() {
							checked := r.checked
							box := ui.Checkbox(row.Context.Key("scan-repos-check-"+r.path), &checked, rel).
								Tooltip(r.path).
								Disabled(r.inList || st.checking).
								Shrink(1).MinWidth(0)
							if st.focusFirstRow && !r.inList && !st.checking {
								st.focusFirstRow = false
								box = box.Focus()
							}
							if box.Changed() {
								r.checked = checked
							}
							if r.inList {
								ui.Text(row.Context, "In list").FontSize(11.5).TextColor(p.faint).SingleLine().Shrink(0)
							}
						})
					})
				st.focusFirstRow = false
				if st.truncated {
					ui.Row(c.Key("scan-repos-truncated")).
						FillWidth().
						Role(ui.RoleStatus).
						Label("Repository Scan Truncation").
						Padding(4, 8).
						Shrink(0).
						Children(func() {
							ui.Text(c, "The scan stopped at 500 repositories or 20,000 folders. Choose a smaller folder to find the rest.").FontSize(11.5).TextColor(p.faint)
						})
				}
			})
	} else {
		st.focusFirstRow = false
	}

	if st.checking {
		ui.Row(c.Key("scan-repos-check-status")).
			FillWidth().
			Role(ui.RoleStatus).
			Label("Check Repositories Status").
			Busy(true).
			Gap(8).
			AlignItems(ui.Center).
			Children(func() {
				ui.Spinner(c)
				ui.Text(c, fmt.Sprintf("Checking %d of %d…", st.checkDone, st.checkTotal)).FontSize(12.5).TextColor(p.muted)
			})
	}
}

// scanReposPickFolder runs the system folder picker in the background and
// puts the chosen folder into the folder field, as New Repository does for
// its parent. Canceling the picker leaves the field unchanged, and a picker
// finishing after the dialog closed or reopened is dropped.
func (a *app) scanReposPickFolder(st *scanReposUIState) {
	win := a.win
	gen := st.gen
	pick := pickLocalFolderFn
	a.spawn(func() {
		dir, err := pick(win)
		if err != nil || dir == "" {
			return
		}
		a.post(func() {
			if !st.open || st.gen != gen || st.busy {
				return
			}
			st.folder = dir
		})
	})
}
