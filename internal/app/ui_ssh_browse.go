package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/repoerr"
	"github.com/zhdsmy/branchline/internal/sshconfig"
	"github.com/zhdsmy/branchline/internal/store"
)

// sshBrowseTarget names the input field a folder browser or a host menu
// belongs to: the Address of Add SSH Repository, the Server Folder of Clone
// Repository, New Repository or Scan for Repositories, or the Folder of New
// Worktree. Choosing a folder or a host writes back into the input of the
// dialog the browser or the menu opened from.
type sshBrowseTarget int

const (
	sshTargetAddSSH sshBrowseTarget = iota
	sshTargetClone
	sshTargetNewRepo
	sshTargetScan
	sshTargetWorktree
)

// sshUserConfig is the OpenSSH client configuration the host menus read.
// Empty is the production behavior: the user's ~/.ssh/config, resolved
// with os.UserHomeDir at read time, and no -F on the ssh -G resolution.
// Anything else is read as the configuration instead, and given to the
// resolution with -F, so a test never touches the user's real
// configuration. TestMain points it at a file that does not exist.
var sshUserConfig string

// sshResolveTimeout optionally tightens the per-alias deadline of ssh -G
// below sshconfig.Resolve's own 5-second timeout. Zero is the production
// behavior, leaving sshconfig.Resolve's timeout in charge; tests set a
// shorter duration when exercising a slow configuration.
var sshResolveTimeout time.Duration

// sshUserConfigPath is the configuration file the host menus read now.
func sshUserConfigPath() string {
	if sshUserConfig != "" {
		return sshUserConfig
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home + "/.ssh/config"
}

// sshHostsState is the host menu state of one app instance, shared by the
// three dialogs since only one of them is ever open: the aliases of the
// configuration as they were last read, the read's failure, the resolved
// connection details of the aliases, and the generations discarding reads
// and resolutions a newer configuration no longer waits for.
type sshHostsState struct {
	// open records which target's dialog is showing, so a dialog opening
	// reads the configuration once. openOf is the target last seen open;
	// the row's unmount clears it, so closing and reopening a dialog
	// reads the configuration again.
	open   map[sshBrowseTarget]bool
	openOf sshBrowseTarget
	seen   bool

	reading bool
	loaded  bool
	aliases []string
	err     string
	gen     int

	res           map[string]sshconfig.Host
	resErr        map[string]bool
	started       map[string]int
	resolveCtx    context.Context
	resolveCancel context.CancelFunc
}

func (st *sshHostsState) cancelResolve() {
	if st.resolveCancel != nil {
		st.resolveCancel()
		st.resolveCancel = nil
	}
	st.resolveCtx = nil
}

func (a *app) sshHostsUI() *sshHostsState {
	return appFeatureState(a, func() *sshHostsState {
		return &sshHostsState{
			open:    map[sshBrowseTarget]bool{},
			res:     map[string]sshconfig.Host{},
			resErr:  map[string]bool{},
			started: map[string]int{},
		}
	})
}

// sshHostsNoteOpen records that target's dialog shows its input row, or
// — through the row's unmount — no longer does. The first sight of an
// open dialog starts the background read of the configuration; nothing
// here runs off the UI thread.
func (a *app) sshHostsNoteOpen(target sshBrowseTarget) {
	st := a.sshHostsUI()
	if st.seen && st.openOf != target {
		st.open[st.openOf] = false
	}
	st.seen, st.openOf = true, target
	if st.open[target] {
		return
	}
	st.open[target] = true
	a.sshHostsRead()
}

// sshHostsNoteClosed forgets the open sight of target's row and cancels any
// in-flight ssh -G resolutions, so the next dialog showing one reads the
// configuration again.
func (a *app) sshHostsNoteClosed(target sshBrowseTarget) {
	st := a.sshHostsUI()
	if st.seen && st.openOf == target {
		st.open[target] = false
		st.seen = false
		st.cancelResolve()
	}
}

// sshHostsRead loads the aliases of the configuration in the background.
// The read runs once per opening of a dialog: re-reading while one is in
// flight would only repeat the same file, so an in-flight read is left to
// publish into the dialog now open. A newer read advancing the generation
// discards both an older read and the resolutions started for it.
func (a *app) sshHostsRead() {
	st := a.sshHostsUI()
	if st.reading {
		return
	}
	st.cancelResolve()
	configFile := sshUserConfigPath()
	st.reading, st.loaded, st.err = true, false, ""
	st.gen++
	gen := st.gen
	a.spawn(func() {
		aliases, err := sshconfig.Hosts(configFile)
		errText := ""
		if err != nil {
			errText = git.RedactText(err.Error())
		}
		a.post(func() {
			if gen != st.gen {
				return
			}
			st.reading, st.loaded = false, true
			st.aliases, st.err = aliases, errText
			// The aliases may be new ones, and a resolution in flight for
			// the previous list answers a menu that no longer shows it:
			// drop everything resolved or started and let the menu start
			// again.
			st.res = map[string]sshconfig.Host{}
			st.resErr = map[string]bool{}
			st.started = map[string]int{}
		})
	})
}

// sshResolveWorkers bounds how many ssh -G resolutions run at once: they
// are processes, and a long host list opening must not start them all.
const sshResolveWorkers = 4

// sshHostsResolveStart starts the background resolution of the aliases
// not yet resolved or started. It runs in the menu's build, which runs
// when the menu opens: the menu's items show their connection details as
// the answers come in, and an alias ssh -G cannot read keeps its bare
// name. At most sshResolveWorkers run at once, each resolving every
// sshResolveWorkers-th alias in turn.
func (a *app) sshHostsResolveStart() {
	st := a.sshHostsUI()
	if !st.loaded || st.err != "" || len(st.aliases) == 0 {
		return
	}
	gen := st.gen
	configFile := sshUserConfig
	timeout := sshResolveTimeout
	if st.resolveCtx == nil {
		st.resolveCtx, st.resolveCancel = context.WithCancel(context.Background())
	}
	parentCtx := st.resolveCtx
	groups := make([][]string, sshResolveWorkers)
	for i, alias := range st.aliases {
		if _, done := st.res[alias]; done {
			continue
		}
		if st.resErr[alias] {
			continue
		}
		if st.started[alias] == gen {
			continue
		}
		st.started[alias] = gen
		groups[i%sshResolveWorkers] = append(groups[i%sshResolveWorkers], alias)
	}
	for _, group := range groups {
		if len(group) == 0 {
			continue
		}
		a.spawn(func() {
			for _, alias := range group {
				if parentCtx.Err() != nil {
					return
				}
				callCtx := parentCtx
				var callCancel context.CancelFunc
				if timeout > 0 {
					callCtx, callCancel = context.WithTimeout(parentCtx, timeout)
				}
				host, err := sshconfig.Resolve(callCtx, "", configFile, alias)
				if callCancel != nil {
					callCancel()
				}
				if parentCtx.Err() != nil {
					return
				}
				failed := err != nil
				a.post(func() {
					if gen != st.gen {
						return
					}
					if failed {
						st.resErr[alias] = true
						return
					}
					st.res[alias] = host
				})
			}
		})
	}
}

// sshHostLine is the connection detail an alias's menu item shows once
// resolved: user@hostname:port, or hostname:port when the configuration
// names no user.
func sshHostLine(h sshconfig.Host) string {
	line := h.HostName + ":" + fmt.Sprint(h.Port)
	if h.User != "" {
		line = h.User + "@" + line
	}
	return line
}

// sshHostsMenuButton is the Hosts menu button beside an SSH address input:
// it opens the aliases of the SSH configuration, each with its resolved
// connection details once they are in. Choosing an alias writes it into
// the input as the start of an address and opens the folder browser at
// the host's home folder. The button is no tab stop: the dialogs' Tab
// order stays among their inputs.
func (a *app) sshHostsMenuButton(c *ui.Context, target sshBrowseTarget, suffix string, disabled bool) {
	b := ui.Button(c.Key("ssh-hosts-"+suffix), "Hosts").TabStop(false).Disabled(disabled)
	b.PopoverMenuButton(func(m *ui.Menu) {
		a.sshHostsResolveStart()
		st := a.sshHostsUI()
		m.MaxWidth(420)
		switch {
		case st.err != "":
			m.Item("Cannot read ~/.ssh/config: " + st.err).Disabled(true)
		case !st.loaded:
			m.Item("Reading ~/.ssh/config…").Disabled(true)
		case len(st.aliases) == 0:
			m.Item("No hosts in ~/.ssh/config").Disabled(true)
		default:
			for _, alias := range st.aliases {
				it := m.Item(alias).ID("host-" + alias)
				if host, ok := st.res[alias]; ok && host.HostName != "" {
					it.Trailing(sshHostLine(host))
				}
				if it.Chosen() {
					a.sshHostsPick(target, alias)
				}
			}
		}
	})
}

// sshHostsPick chooses an alias of the host menu: the input becomes the
// start of an address on the host, and the folder browser opens at its
// home folder.
func (a *app) sshHostsPick(target sshBrowseTarget, alias string) {
	a.sshWriteAddress(target, alias+":")
	input, identity := a.sshAddressOf(target)
	a.sshBrowseOpen(target, input, identity)
}

// sshBrowseButton is the Browse… button beside an SSH address input: it
// opens the folder browser at the path the address in the input names.
// The button is no tab stop, as the Hosts button is not, and keeps the
// ordinary button role (Hosts is the menu button).
func (a *app) sshBrowseButton(c *ui.Context, target sshBrowseTarget, suffix string, disabled bool) {
	b := ui.Button(c.Key("ssh-browse-btn-"+suffix), "Browse…").
		TabStop(false).
		Disabled(disabled)
	if b.Clicked() && !disabled {
		input, identity := a.sshAddressOf(target)
		a.sshBrowseOpen(target, input, identity)
	}
}

// sshHostInputRow is an SSH address input with its Hosts and Browse…
// buttons, shared by the Address of Add SSH Repository and the Server
// Folder of Clone Repository and New Repository. The input keeps the key
// it always had so its editing state survives across frames. The row's
// unmount tells the host menu state the dialog closed, so the next
// dialog reads the configuration again.
func (a *app) sshHostInputRow(c *ui.Context, target sshBrowseTarget, suffix, key string, input *string, placeholder string, inputLocked, dialogBusy, autoFocus bool, onSubmit func()) {
	a.sshHostsNoteOpen(target)
	row := ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center)
	row.OnUnmount(func() { a.sshHostsNoteClosed(target) })
	row.Children(func() {
		in := ui.TextInput(c.Key(key), input).Placeholder(placeholder).FillWidth().Disabled(inputLocked)
		if autoFocus {
			in = in.AutoFocus()
		}
		if browse := a.sshBrowseUI(); browse.returnFocus && !browse.open && browse.returnTarget == target {
			browse.returnFocus = false
			in.Focus()
		}
		if onSubmit != nil && in.Submitted() {
			onSubmit()
		}
		a.sshHostsMenuButton(c, target, suffix, dialogBusy)
		// The Browse button goes down while the dialog works or the input
		// has nothing to read: the browser would open on an address the
		// dialog is already acting on, or on nothing at all.
		a.sshBrowseButton(c, target, suffix, dialogBusy || strings.TrimSpace(*input) == "")
	})
}

// sshAddressOf reads the address input and the identity field of target's
// dialog. The New Worktree dialog has no address input of its own: the
// browser opens at the parent of the folder in its input — the default
// folder's parent while the input is empty or relative — written as the
// address of the repository's own connection, which is where the worktree
// must land.
func (a *app) sshAddressOf(target sshBrowseTarget) (input, identity string) {
	switch target {
	case sshTargetClone:
		st := a.cloneUI()
		return st.serverFolder, st.serverIdentity
	case sshTargetNewRepo:
		st := a.newRepoUI()
		return st.serverFolder, st.serverIdentity
	case sshTargetScan:
		st := a.scanReposUI()
		return st.serverFolder, st.serverIdentity
	case sshTargetWorktree:
		meta := a.session.Meta()
		st := worktreeNewUI(a)
		dir := worktreeServerBrowseDir(st.folder, worktreeNewMainPath(a))
		r := store.Repo{Kind: store.SSH, Host: meta.Host, User: meta.User, Port: meta.Port, Path: dir}
		return r.Address(), meta.Identity
	default:
		st := a.reposUI()
		return st.sshAddress, st.sshIdentity
	}
}

// sshWriteAddress writes the address input of target's dialog, as the
// folder browser and the host menu do. The form's own reconciliation
// discards whatever a check of the previous address was doing. The New
// Worktree dialog keeps only the chosen path: its folder input becomes the
// chosen directory joined with the input's own last segment — choosing a
// parent never renames the worktree.
func (a *app) sshWriteAddress(target sshBrowseTarget, value string) {
	switch target {
	case sshTargetClone:
		a.cloneUI().serverFolder = value
	case sshTargetNewRepo:
		a.newRepoUI().serverFolder = value
	case sshTargetScan:
		a.scanReposUI().serverFolder = value
	case sshTargetWorktree:
		st := worktreeNewUI(a)
		if !st.open {
			return
		}
		// The browser writes an address it built itself, so the parse
		// never fails in practice; a value it cannot read back writes
		// nothing rather than a mangled folder.
		r, err := store.ParseAddress(value)
		if err != nil || strings.TrimSpace(r.Path) == "" {
			return
		}
		a.worktreeNewJoinChosen(r.Path)
	default:
		a.reposUI().sshAddress = value
	}
}

// sshBrowseState is the server folder browser of one app instance: the
// dialog it writes back to, the connection it opened with, the folder it
// shows, the listing of it, and the generation discarding the answer of a
// listing the browser no longer waits for — one superseded by a newer
// navigation or by the browser closing.
type sshBrowseState struct {
	open   bool
	target sshBrowseTarget

	// host, user and port are the connection fields of the address the
	// browser opened with, as Choose writes them back: the browser never
	// re-reads the input it opened from.
	host     string
	user     string
	port     int
	identity string

	// parseErr is the error of an address the browser could not read: it
	// shows where the listing would, and nothing connects.
	parseErr string

	// current is the folder the browser shows: the absolute logical path
	// the last successful listing reported, or the path being loaded.
	current   string
	folders   []string
	truncated bool
	loading   bool
	err       string
	retry     bool

	// highlight is the chosen row of the folder list, -1 while none is.
	// pendingHighlight names the folder the user came up out of: the
	// listing of the parent folder highlights it.
	highlight        int
	pendingHighlight string

	gen    int
	cancel context.CancelFunc
	list   ui.ListState

	// returnFocus asks the input row the browser opened from to take
	// keyboard focus back on the next frame after the browser closes,
	// because clicking Browse… or Hosts moved focus off the text field.
	returnFocus  bool
	returnTarget sshBrowseTarget
}

func (a *app) sshBrowseUI() *sshBrowseState {
	return appFeatureState(a, func() *sshBrowseState {
		return &sshBrowseState{highlight: -1}
	})
}

// sshRepoForForm builds the git handle of an SSH form's parsed address the
// way checkSSHForm does: honoring the saved toolchain settings in
// production, and the test-injected opener when one is set.
func (a *app) sshRepoForForm(r store.Repo) *git.Repo {
	if a.openRepoFn == nil && a.store != nil {
		prefs := a.store.Settings()
		return git.New(r.ExecutorFor(prefs))
	}
	return a.buildGitRepo(r)
}

// sshBrowseOpen opens the folder browser of target's input over its
// dialog. The address is read once, here: what the user typed afterwards
// in the input never reaches the open browser, and the browser writes its
// answer over it. An address that does not read as an SSH address shows
// its error inside the browser without connecting. The connection fields
// and the identity are captured on the UI thread; the listing workers
// never read the dialogs.
func (a *app) sshBrowseOpen(target sshBrowseTarget, input, identity string) {
	st := a.sshBrowseUI()
	if st.cancel != nil {
		st.cancel()
	}
	gen := st.gen + 1
	*st = sshBrowseState{
		open:      true,
		target:    target,
		identity:  strings.TrimSpace(identity),
		gen:       gen,
		highlight: -1,
	}
	r, err := store.ParseAddress(input)
	if err != nil {
		st.parseErr = git.RedactText(err.Error())
		return
	}
	st.host, st.user, st.port = r.Host, r.User, r.Port
	r.Identity = st.identity
	repo := a.sshRepoForForm(r)
	st.current = r.Path
	a.sshBrowseLoad(repo, st.current)
}

// sshBrowseExecutor returns an executor listing dir through the
// connection repo's executor uses. The copy keeps the connection — the
// host, keys and multiplexing — and retargets only the directory, so each
// folder of the browser lists in place. Executors without a directory of
// their own answer false, and their listing fails inside the browser as
// the git layer reports it.
func sshBrowseExecutor(repo *git.Repo, dir string) (git.Executor, bool) {
	if repo == nil {
		return nil, false
	}
	switch ex := repo.Exec.(type) {
	case *git.SSHExecutor:
		copy := *ex
		copy.Dir = dir
		return &copy, true
	case *git.LocalExecutor:
		copy := *ex
		copy.Dir = dir
		return &copy, true
	}
	return nil, false
}

// sshBrowseLoad starts the background listing of dir, canceling the
// listing still in flight: its answer can never be newer than the one
// starting now. The generation discards late answers, as the Add SSH
// form's does.
func (a *app) sshBrowseLoad(repo *git.Repo, dir string) {
	st := a.sshBrowseUI()
	if st.cancel != nil {
		st.cancel()
	}
	st.gen++
	gen := st.gen
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	st.loading, st.err, st.retry = true, "", false
	st.folders, st.truncated = nil, false
	st.highlight = -1

	ex, ok := sshBrowseExecutor(repo, dir)
	a.spawn(func() {
		defer cancel()
		var list git.FolderList
		var err error
		if !ok {
			err = fmt.Errorf("cannot list %s with this connection", dir)
		} else {
			list, err = git.ListFolders(ctx, ex)
		}
		a.post(func() {
			if !st.open || gen != st.gen {
				return
			}
			st.cancel = nil
			cancel()
			st.loading = false
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				st.err, st.retry = sshBrowseErrorText(err)
				return
			}
			st.current = list.Path
			st.folders = sshVisibleFolders(list.Folders)
			st.truncated = list.Truncated
			st.highlight = -1
			if st.pendingHighlight != "" {
				for i, name := range st.folders {
					if name == st.pendingHighlight {
						st.highlight = i
						break
					}
				}
				st.pendingHighlight = ""
				if st.highlight >= 0 {
					st.list.ScrollIntoView(st.highlight)
				}
			} else {
				st.list = ui.ListState{}
			}
		})
	})
}

// sshVisibleFolders drops the hidden subfolders of a listing: entering
// one is still possible by typing its path into the address, but the
// browser does not offer them.
func sshVisibleFolders(folders []string) []string {
	visible := make([]string, 0, len(folders))
	for _, name := range folders {
		if strings.HasPrefix(name, ".") {
			continue
		}
		visible = append(visible, name)
	}
	return visible
}

// sshBrowseErrorText writes a folder listing's failure for the browser
// and reports whether Retry is offered with it: the filesystem answers
// are final — retrying them lists the same folder again — while a broken
// connection is worth another attempt.
func sshBrowseErrorText(err error) (text string, retry bool) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "This folder does not exist on the server.", false
	case errors.Is(err, git.ErrNotAFolder):
		return "This path is not a folder on the server.", false
	case errors.Is(err, fs.ErrPermission):
		return "You don't have permission to open this folder.", false
	default:
		return repoerr.ExplainSSH(err), true
	}
}

// sshBrowseEnter navigates into the subfolder name of the current folder.
func (a *app) sshBrowseEnter(name string) {
	st := a.sshBrowseUI()
	if st.loading || st.err != "" || st.current == "" {
		return
	}
	st.pendingHighlight = ""
	next := st.current + "/" + name
	if st.current == "/" {
		next = "/" + name
	}
	a.sshBrowseNavigate(next)
}

// sshBrowseUp navigates to the parent of the current folder. The folder
// the user came out of is highlighted once the parent's listing arrives.
// Going up while a listing is in flight is exactly how a user abandons a
// slow folder: the navigation cancels it.
func (a *app) sshBrowseUp() {
	st := a.sshBrowseUI()
	if st.current == "" || st.current == "/" || st.current == "~" {
		return
	}
	child := path.Base(st.current)
	st.pendingHighlight = child
	a.sshBrowseNavigate(path.Dir(st.current))
}

// sshBrowseNavigate points the browser at dir and starts its listing.
// The current path moves before the answer: the listing's failure keeps
// it, so Back from a folder that could not be listed still goes to its
// parent.
func (a *app) sshBrowseNavigate(dir string) {
	st := a.sshBrowseUI()
	r := store.Repo{
		Kind:     store.SSH,
		Host:     st.host,
		User:     st.user,
		Port:     st.port,
		Identity: st.identity,
		Path:     dir,
	}
	repo := a.sshRepoForForm(r)
	st.current = dir
	a.sshBrowseLoad(repo, dir)
}

// sshBrowseRetry lists the current folder again after a connection
// failure.
func (a *app) sshBrowseRetry() {
	st := a.sshBrowseUI()
	a.sshBrowseNavigate(st.current)
}

// sshBrowseMove moves the highlight by delta rows, choosing the first row
// from none, and keeps it in view. The list's own keys do the same while
// it has the focus; this is the overlay shortcut's share for every other
// focus position.
func (a *app) sshBrowseMove(delta int) {
	st := a.sshBrowseUI()
	if st.loading || len(st.folders) == 0 {
		return
	}
	next := st.highlight + delta
	if next < 0 {
		next = 0
	}
	if next >= len(st.folders) {
		next = len(st.folders) - 1
	}
	st.highlight = next
	st.list.Choose(next)
	st.list.ScrollIntoView(next)
}

// sshBrowseChoose answers the browser: the input of the dialog it opened
// from becomes the address of the current folder with the connection
// fields the browser opened with, written as store.Repo.Address reads
// back, and the browser closes.
func (a *app) sshBrowseChoose() {
	st := a.sshBrowseUI()
	if st.loading || st.err != "" || st.parseErr != "" || st.current == "" {
		return
	}
	r := store.Repo{
		Kind: store.SSH,
		Host: st.host,
		User: st.user,
		Port: st.port,
		Path: st.current,
	}
	a.sshWriteAddress(st.target, r.Address())
	a.sshBrowseClose()
}

// sshBrowseClose closes the browser without touching the input it opened
// from, canceling the listing in flight, invalidating its answer, and
// scheduling focus back onto the input field on the next frame.
func (a *app) sshBrowseClose() {
	st := a.sshBrowseUI()
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.gen++
	st.open = false
	st.returnFocus = true
	st.returnTarget = st.target
	a.redraw()
}

// fallbackParentIcon is the arrow-in-circle fallback of the browser's
// Parent Folder button, defined here to keep ui_kit.go limited to shared
// components.
var fallbackParentIcon = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="5.5"/><path d="M8 11V5.5M5.8 7.7L8 5.5l2.2 2.2"/></svg>`)

// sshBrowseModalFor renders the server folder browser only when it belongs
// to target, letting a dialog mounted outside the repository switcher keep
// the browser floating above itself.
func (a *app) sshBrowseModalFor(c *ui.Context, target sshBrowseTarget) {
	st := a.sshBrowseUI()
	if !st.open || st.target != target {
		return
	}
	a.sshBrowseModal(c)
}

// sshBrowseModalExcept renders the server folder browser for every target
// other than excluded, leaving excluded to mount the browser after its own
// dialog so the browser stays topmost and framedDialogs counts it once.
func (a *app) sshBrowseModalExcept(c *ui.Context, excluded sshBrowseTarget) {
	st := a.sshBrowseUI()
	if !st.open || st.target == excluded {
		return
	}
	a.sshBrowseModal(c)
}

// sshBrowseModal is the server folder browser: a modal over the dialog it
// opened from, listing the subfolders of one folder of the server. The
// parent button and ⌫ go up, ↩ or a double click enters a folder, ⌘↩ or
// Choose answers the current folder, and Escape or a click outside closes
// only the browser — the dialog underneath keeps its keys and its clicks
// because the modal is the topmost overlay.
func (a *app) sshBrowseModal(c *ui.Context) {
	st := a.sshBrowseUI()
	if !st.open {
		return
	}
	// The browser is a dialog of the window even though it is not built
	// through dialogFrame: the menu bar's gate counts it with the rest.
	framedDialogs++
	p := a.pal
	title := "Choose Folder"
	if st.host != "" {
		title = "Choose Folder on " + st.host
	}
	chooseEnabled := !st.loading && st.err == "" && st.parseErr == "" && st.current != ""
	// Going up stays available while a listing runs — it is how a slow
	// folder is abandoned — and after a failure, where it leaves the
	// folder that could not be listed for its parent.
	canBack := st.current != "" && st.current != "/" && st.current != "~"

	panel := ui.Modal(c.Key("ssh-browse-modal"), &st.open, func() {
		ui.Column(c.Key("ssh-browse-body")).Width(520).Gap(10).Children(func() {
			ui.Text(c, title).FontSize(17).FontWeight(650).TextColor(p.text)

			ui.Row(c.Key("ssh-browse-top")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				back := iconBtn(c.Key("ssh-browse-up"), "arrow.up.circle", fallbackParentIcon, 14, p.muted, "Parent Folder", p).Disabled(!canBack)
				if back.Clicked() && canBack {
					a.sshBrowseUp()
				}
				pathText := st.current
				if pathText == "" {
					pathText = " "
				}
				ui.Text(c, pathText).Font("monospace").FontSize(12.5).TextColor(p.muted).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				ui.Text(c, "⌘↩").FontSize(11).TextColor(p.faint).SingleLine().Shrink(0)
				if ui.PrimaryButton(c.Key("ssh-browse-choose"), "Choose").Disabled(!chooseEnabled).Clicked() && chooseEnabled {
					a.sshBrowseChoose()
				}
			})

			a.sshBrowseListArea(c, st, p)

			ui.Text(c, "↑↓ Move   ↩ Open   ⌫ Back   ⌘↩ Choose   esc Close").FontSize(11).TextColor(p.faint).SingleLine()
		})
	}).Label(title)
	dismissed := panel.Dismissed()

	if panel.OverlayShortcut(0, ui.KeyUp) {
		a.sshBrowseMove(-1)
	}
	if panel.OverlayShortcut(0, ui.KeyDown) {
		a.sshBrowseMove(1)
	}
	if panel.OverlayShortcut(0, ui.KeyEnter) && !st.loading && st.highlight >= 0 && st.highlight < len(st.folders) {
		a.sshBrowseEnter(st.folders[st.highlight])
	}
	if panel.OverlayShortcut(0, ui.KeyBackspace) {
		a.sshBrowseUp()
	}
	if panel.OverlayShortcut(ui.Cmd, ui.KeyEnter) {
		a.sshBrowseChoose()
	}

	if dismissed || !st.open {
		// Escape or a click outside closes only the browser: the dialog it
		// opened from keeps its content, and the completion of a listing
		// still in flight must not publish into the next browser.
		a.sshBrowseClose()
	}
}

// sshBrowseListArea is the middle of the browser: the scrollable folder
// list, or — in its place — the loading spinner, the error with its
// Retry button, or the empty folder's note. Loading, errors and the
// truncation notice are live regions, as the Add SSH dialog's test result
// is.
func (a *app) sshBrowseListArea(c *ui.Context, st *sshBrowseState, p palette) {
	ui.Column(c.Key("ssh-browse-list-area")).FillWidth().Height(300).Clip().
		Border(1, p.border).Radius(8).Background(p.surface).
		Children(func() {
			switch {
			case st.loading:
				ui.Row(c.Key("ssh-browse-status")).
					FillWidth().Grow(1).
					Role(ui.RoleStatus).
					Label("Folder Listing Status").
					Busy(true).
					Center().
					Gap(8).
					Children(func() {
						ui.Spinner(c)
						ui.Text(c, "Loading…").FontSize(12.5).TextColor(p.muted)
					})
			case st.parseErr != "":
				a.sshBrowseErrorArea(c, "ssh-browse-error", st.parseErr, false, p)
			case st.err != "":
				a.sshBrowseErrorArea(c, "ssh-browse-error", st.err, st.retry, p)
			case len(st.folders) == 0:
				ui.Box(c.Key("ssh-browse-empty")).FillWidth().Grow(1).MinHeight(0).Center().Children(func() {
					ui.Text(c, "No folders").FontSize(12.5).TextColor(p.muted)
				})
			default:
				a.sshBrowseList(c, st, p)
			}
			if !st.loading && st.err == "" && st.parseErr == "" && st.truncated {
				ui.Row(c.Key("ssh-browse-truncated")).
					FillWidth().
					Role(ui.RoleStatus).
					Label("Folder Listing Truncation").
					Padding(4, 8).
					Shrink(0).
					Children(func() {
						ui.Text(c, "Showing the first 5,000 folders.").FontSize(11.5).TextColor(p.faint)
					})
			}
		})
}

// sshBrowseErrorArea is the alert region of the browser's error, with the
// Retry button a connection failure offers.
func (a *app) sshBrowseErrorArea(c *ui.Context, key, text string, retry bool, p palette) {
	ui.Column(c.Key(key)).
		FillWidth().Grow(1).
		Role(ui.RoleAlert).
		Label("Folder Listing Error").
		Center().
		Padding(12).
		Gap(8).
		Children(func() {
			ui.Text(c, text).FontSize(12.5).TextColor(p.danger).TextAlign(ui.Center).MaxWidth(440)
			if retry {
				if ui.Button(c.Key(key+"-retry"), "Retry").Clicked() {
					a.sshBrowseRetry()
				}
			}
		})
}

// sshBrowseList is the scrollable folder list of the browser: one row per
// visible subfolder, a folder icon and its name. The list chooses the
// rows itself while it has the focus — its keys are the browser's arrows
// and Enter, its click and double click the mouse's — and the highlight
// is the browser's own state either way, so the overlay shortcuts move
// the same rows the list does.
func (a *app) sshBrowseList(c *ui.Context, st *sshBrowseState, p palette) {
	st.list.Key = func(row int) any { return st.folders[row] }
	st.list.Selected = &st.highlight
	st.list.Label = func(row int) string { return st.folders[row] }
	// Use the palette's list-selection blue so white text and icons on an
	// emphasized row keep AA contrast in both light and dark themes.
	listTheme := *c.Theme()
	listTheme.Accent = p.listSelected
	listTheme.AccentText = p.onAccent
	ui.Themed(c.Key("ssh-browse-list-theme"), &listTheme).
		FillWidth().Grow(1).MinHeight(0).Background(ui.Transparent).
		Children(func() {
			list := ui.List(c.Key("ssh-browse-list"), &st.list, len(st.folders)).
				FillWidth().Grow(1).MinHeight(0).Gap(1).Padding(2, 4).
				// The ring follows the rounded border around the list.
				FocusRingOffset(paneListRingOffset).Radius(7).
				AutoFocus().
				Rows(func(row ui.ListRow) {
					name := st.folders[row.Index]
					fg := p.text
					icon := p.accent
					if row.Emphasized() {
						fg = p.onAccent
						icon = p.onAccent
					}
					ui.Row(row.Context.Key("ssh-browse-row-" + name)).Height(28).PaddingX(8).Gap(8).AlignItems(ui.Center).FillWidth().Children(func() {
						symbolIcon(row.Context, "folder", fallbackRepo, 13, icon)
						ui.Text(row.Context, name).FontSize(13).TextColor(fg).SingleLine()
					})
				})
			if list.Submitted() && st.highlight >= 0 && st.highlight < len(st.folders) {
				a.sshBrowseEnter(st.folders[st.highlight])
			}
		})
}
