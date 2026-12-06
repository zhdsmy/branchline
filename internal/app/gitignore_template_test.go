package app

// The Add .gitignore Template dialog: the Repository menu entry opens it,
// the built-in templates list on the left, the chosen template's rules
// preview beside them with the count of untracked files the rules would
// ignore underneath, and Add appends them without staging. The count reads
// in the background, re-reading as the choice moves, and closing the
// dialog or switching repositories cancels the read.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// gitignoreTemplateStateOf returns the app's template dialog state.
func gitignoreTemplateStateOf(h *testHarness) *gitignoreTemplateUIState {
	return gitignoreTemplateUI(h.app)
}

// openGitignoreTemplateThroughMenu opens the dialog through the real menu
// item, requiring it open.
func openGitignoreTemplateThroughMenu(t *testing.T, h *testHarness) {
	t.Helper()
	rig := installMenuBar(h)
	clickMenuItem(t, rig, menuIDGitignoreTemplate)
	h.ui.Frame()
	if !gitignoreTemplateStateOf(h).open {
		t.Fatalf("Add .gitignore Template… did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// gitignoreTemplateFixture builds a repository with one commit and the two
// untracked files the Go template's rules cover.
func gitignoreTemplateFixture(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("main.go", "package main\n", "initial commit")
	repo.WriteFile("coverage.txt", "coverage\n")
	repo.WriteFile("x.dylib", "binary\n")
	repo.WriteFile("notes.txt", "not ignored\n")
	return repo
}

// selectGitignoreTemplate clicks the row of one template in the dialog's
// list and drains the count read it starts.
func selectGitignoreTemplate(t *testing.T, h *testHarness, name string) {
	t.Helper()
	if err := h.ui.Click("Template " + name); err != nil {
		t.Fatalf("click template row %q: %v\ntexts=%q", name, err, h.ui.Texts())
	}
	h.drain()
}

// The Add .gitignore Template… menu item sits in the Repository menu right
// before Git LFS…, carries no shortcut, is disabled without a repository
// and enabled with one, and its click opens the dialog.
func TestGitignoreTemplateMenuItemPositionAndEnablement(t *testing.T) {
	repo := newGitRepo(t, "gnt-menu")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	if state, applied := rig.states[menuIDGitignoreTemplate]; !applied {
		t.Fatal("Add .gitignore Template… was never synced to the menu; the test proves nothing")
	} else if state {
		t.Error("Add .gitignore Template… is enabled without a repository")
	}
	clickMenuItem(t, rig, menuIDGitignoreTemplate)
	h.ui.Frame()
	if gitignoreTemplateStateOf(h).open {
		t.Fatal("the dialog opened without a repository")
	}

	it := menuItem(t, rig, menuIDGitignoreTemplate)
	if it.Label != "Add .gitignore Template…" {
		t.Errorf("item label = %q, want %q", it.Label, "Add .gitignore Template…")
	}
	if it.Accelerator != "" {
		t.Errorf("item accelerator = %q, want none", it.Accelerator)
	}

	var repoMenu *mygo.MenuItem
	for _, top := range rig.menu.Items() {
		if top.Label == "Repository" {
			repoMenu = top
		}
	}
	if repoMenu == nil {
		t.Fatal("no Repository menu in the menu bar")
	}
	items := repoMenu.Submenu
	for i, item := range items {
		if item.ID == menuIDLFS {
			if i == 0 || items[i-1].ID != menuIDGitignoreTemplate {
				t.Errorf("the item before Git LFS… = %q, want Add .gitignore Template…", items[i-1].ID)
			}
		}
	}

	h.openRepo(repo.StoreRepo())
	h.drain()
	h.ui.Frame()
	if !rig.states[menuIDGitignoreTemplate] {
		t.Error("Add .gitignore Template… is disabled with a repository open")
	}
	clickMenuItem(t, rig, menuIDGitignoreTemplate)
	h.ui.Frame()
	if !gitignoreTemplateStateOf(h).open {
		t.Fatalf("the menu click did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// Opening the dialog lists every built-in template in the template file's
// own order, first to last, and before any choice the Add button is
// disabled and no preview or count shows.
func TestGitignoreTemplateListsAllTemplates(t *testing.T) {
	repo := gitignoreTemplateFixture(t, "gnt-list")
	h := openChangesHarness(t, repo)
	openGitignoreTemplateThroughMenu(t, h)

	st := gitignoreTemplateStateOf(h)
	if len(st.templates) != 24 {
		t.Fatalf("the dialog holds %d templates, want 24", len(st.templates))
	}
	if st.templates[0].Name != "C" || st.templates[len(st.templates)-1].Name != "Xcode" {
		t.Fatalf("template order = %q … %q, want C … Xcode", st.templates[0].Name, st.templates[len(st.templates)-1].Name)
	}
	names := map[string]bool{}
	for _, tpl := range st.templates {
		names[tpl.Name] = true
	}
	for _, want := range []string{"Go", "macOS", "Node", "VS Code"} {
		if !names[want] {
			t.Errorf("template %q missing from the list", want)
		}
	}
	// The visible rows carry the accessible labels.
	for _, want := range []string{"Template C", "Template C++", "Template Go"} {
		if _, ok := h.ui.AccessByRole(ui.RoleListItem, want); !ok {
			t.Errorf("row %q missing from the access tree; texts=%q", want, h.ui.Texts())
		}
	}
	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Add")
	if !ok {
		t.Fatalf("no Add button; texts=%q", h.ui.Texts())
	}
	if !btn.Disabled {
		t.Error("Add is enabled before any template is chosen")
	}
	if h.ui.HasText("Ignores no untracked files.") {
		t.Error("a count shows before any template is chosen")
	}
	escapeCloses(t, h, func() bool { return !gitignoreTemplateStateOf(h).open })
}

// Choosing the Go template previews exactly its rules, and the count below
// agrees with what CheckIgnore answers for them: the two fixture files the
// rules cover.
func TestGitignoreTemplatePreviewAndCount(t *testing.T) {
	repo := gitignoreTemplateFixture(t, "gnt-preview")
	h := openChangesHarness(t, repo)
	openGitignoreTemplateThroughMenu(t, h)

	selectGitignoreTemplate(t, h, "Go")

	st := gitignoreTemplateStateOf(h)
	if st.selected < 0 || st.templates[st.selected].Name != "Go" {
		t.Fatalf("selection = %d, want the Go template", st.selected)
	}
	// The preview shows the template's own rule lines.
	for _, want := range []string{"*.exe", "*.dylib", "coverage.txt", "vendor/", "go.work"} {
		if !h.ui.HasText(want) {
			t.Errorf("preview missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	// The count agrees with the git layer's own answer for exactly these
	// rules.
	matched, err := h.app.session.Repo().CheckIgnore(st.templates[st.selected].Patterns)
	if err != nil {
		t.Fatalf("CheckIgnore: %v", err)
	}
	if len(matched) != 2 {
		t.Fatalf("fixture broken: CheckIgnore = %q, want the two files", matched)
	}
	if !h.ui.HasText("Ignores 2 untracked files.") {
		t.Fatalf("count missing or wrong; texts=%q", h.ui.Texts())
	}
	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Add")
	if !ok || btn.Disabled {
		t.Fatalf("Add not enabled after choosing a template: %+v %v", btn, ok)
	}
	escapeCloses(t, h, func() bool { return !gitignoreTemplateStateOf(h).open })
}

// A repository nothing ignores counts as none.
func TestGitignoreTemplateCountsNone(t *testing.T) {
	repo := newGitRepo(t, "gnt-none")
	repo.CommitFile("main.go", "package main\n", "initial commit")

	h := openChangesHarness(t, repo)
	openGitignoreTemplateThroughMenu(t, h)
	selectGitignoreTemplate(t, h, "Go")

	if !h.ui.HasText("Ignores no untracked files.") {
		t.Fatalf("the none count is missing; texts=%q", h.ui.Texts())
	}
	escapeCloses(t, h, func() bool { return !gitignoreTemplateStateOf(h).open })
}

// Add appends the template's rules to .gitignore — blank lines of the
// template never land — without staging the file, the toast counts the
// patterns, the dialog closes, and the ignored files leave the Unstaged
// list. Adding again writes nothing and answers the already-has toast.
func TestGitignoreTemplateAddAppliesRules(t *testing.T) {
	repo := gitignoreTemplateFixture(t, "gnt-add")
	h := openChangesHarness(t, repo)
	openGitignoreTemplateThroughMenu(t, h)
	selectGitignoreTemplate(t, h, "Go")

	mustClick(t, h, "Add")
	h.drain()

	st := gitignoreTemplateStateOf(h)
	if st.open {
		t.Fatal("the dialog stayed open after Add")
	}
	h.ui.Frame()
	if !hasToastAccessNode(h.ui, "Added 9 patterns to .gitignore") {
		t.Fatalf("the added toast is missing or miscounts; texts=%q", h.ui.Texts())
	}
	content := string(repoFileBytes(t, repo, ".gitignore"))
	if content == "" {
		t.Fatal(".gitignore was not written")
	}
	if strings.Contains(content, "\n\n") || strings.HasPrefix(content, "\n") {
		t.Errorf(".gitignore carries blank lines: %q", content)
	}
	for _, want := range []string{"*.exe", "*.dll", "*.so", "*.dylib", "*.test", "*.out", "coverage.txt", "vendor/", "go.work"} {
		if !strings.Contains(content, want+"\n") {
			t.Errorf(".gitignore misses %q: %q", want, content)
		}
	}
	// The template's section comments land with the rules; the blank lines
	// between them do not.
	if !strings.Contains(content, "# Binaries\n") {
		t.Errorf("the section comment is missing: %q", content)
	}
	if h.ui.HasText("Unstaged coverage.txt") || h.ui.HasText("Unstaged x.dylib") {
		t.Fatalf("an ignored file still lists in Unstaged; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Unstaged notes.txt") {
		t.Fatalf("the uncovered file vanished with them; texts=%q", h.ui.Texts())
	}
	assertGitignoreInWorktreeOnly(t, h)

	// The second time around nothing is written and the toast says so.
	before := repoFileBytes(t, repo, ".gitignore")
	openGitignoreTemplateThroughMenu(t, h)
	selectGitignoreTemplate(t, h, "Go")
	mustClick(t, h, "Add")
	h.drain()
	h.ui.Frame()
	if !hasToastAccessNode(h.ui, ".gitignore already has every pattern of Go") {
		t.Fatalf("the already-has toast is missing; texts=%q", h.ui.Texts())
	}
	if got := repoFileBytes(t, repo, ".gitignore"); string(got) != string(before) {
		t.Errorf("the duplicate add rewrote .gitignore: %q -> %q", before, got)
	}
}

// An unborn repository — no commits at all — takes a template exactly as a
// born one: the dialog opens, counts, and Add writes .gitignore.
func TestGitignoreTemplateUnbornRepository(t *testing.T) {
	repo := newGitRepo(t, "gnt-unborn")
	repo.WriteFile("coverage.txt", "coverage\n")

	h := openChangesHarness(t, repo)
	if head := h.app.session.Snapshot().Status.Head; head != "" {
		t.Fatalf("fixture broken: HEAD = %q in an unborn repository", head)
	}
	openGitignoreTemplateThroughMenu(t, h)
	selectGitignoreTemplate(t, h, "Go")
	if !h.ui.HasText("Ignores 1 untracked file.") {
		t.Fatalf("the unborn count is missing or wrong; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Add")
	h.drain()
	h.ui.Frame()
	content := string(repoFileBytes(t, repo, ".gitignore"))
	if !strings.Contains(content, "coverage.txt\n") {
		t.Fatalf(".gitignore of the unborn repository = %q", content)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the write in the unborn repository recorded an error: %v", err)
	}
}

// gitignoreStatusExecutor intercepts git status invocations: the first one
// after arm blocks inside entered until released or canceled, and further
// invocations run real git, recording how many ran. The count read of the
// template dialog shells out through status, so this is the read's own
// gate.
type gitignoreStatusExecutor struct {
	real git.Executor

	mu    sync.Mutex
	armed bool

	entered  chan struct{}
	canceled chan struct{}
	release  chan struct{}
	once     sync.Once
}

// isGitSubcommand reports whether the git invocation args runs subcommand
// first: the leading -c/-C pairs an invocation can carry come before it.
func isGitSubcommand(args []string, subcommand string) bool {
	i := 0
	for i+1 < len(args) && (args[i] == "-c" || args[i] == "-C") {
		i += 2
	}
	return i < len(args) && args[i] == subcommand
}

func (e *gitignoreStatusExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if isGitSubcommand(args, "status") {
		e.mu.Lock()
		armed := e.armed
		if armed {
			e.armed = false
		}
		e.mu.Unlock()
		if armed {
			e.once.Do(func() { close(e.entered) })
			select {
			case <-e.release:
				return nil, context.Canceled
			case <-ctx.Done():
				select {
				case e.canceled <- struct{}{}:
				default:
				}
				return nil, ctx.Err()
			}
		}
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *gitignoreStatusExecutor) Describe() string { return e.real.Describe() }

// installGitignoreStatusExecutor wraps the open repository's executor so
// the next status invocation — the first count read — blocks until the
// test releases or the read is canceled.
func installGitignoreStatusExecutor(t *testing.T, h *testHarness) *gitignoreStatusExecutor {
	t.Helper()
	repoGit := h.app.session.Repo()
	gate := &gitignoreStatusExecutor{
		real:     repoGit.Exec,
		entered:  make(chan struct{}),
		canceled: make(chan struct{}, 1),
		release:  make(chan struct{}),
	}
	repoGit.Exec = gate
	t.Cleanup(func() {
		select {
		case <-gate.release:
		default:
			close(gate.release)
		}
		if repoGit.Exec == gate {
			repoGit.Exec = gate.real
		}
	})
	return gate
}

// Arm the gate: the next status invocation blocks.
func (e *gitignoreStatusExecutor) arm() {
	e.mu.Lock()
	e.armed = true
	e.mu.Unlock()
}

// A count read finishing after the choice moved on never lands: choosing
// macOS while Go's count is still computing ends on macOS's count even
// when Go's stale answer arrives afterwards.
func TestGitignoreTemplateStaleCountNeverLands(t *testing.T) {
	repo := gitignoreTemplateFixture(t, "gnt-stale")
	h := openChangesHarness(t, repo)
	gate := installGitignoreStatusExecutor(t, h)
	gate.arm()

	openGitignoreTemplateThroughMenu(t, h)
	if err := h.ui.Click("Template Go"); err != nil {
		t.Fatalf("click Go: %v\ntexts=%q", err, h.ui.Texts())
	}
	select {
	case <-gate.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the count read never reached git status")
	}
	h.ui.Frame()

	// Move the choice to macOS: its count read supersedes Go's, which is
	// canceled; macOS's own read completes against the live executor. The
	// list is virtual and macOS sits past its first window, so scroll to
	// the end before clicking the row.
	h.ui.Key(0, ui.KeyEnd)
	h.ui.Frame()
	if err := h.ui.Click("Template macOS"); err != nil {
		t.Fatalf("click macOS: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	select {
	case <-gate.canceled:
	case <-time.After(10 * time.Second):
		t.Fatal("the superseded count read was never canceled")
	}
	if !gitignoreTemplateStateOf(h).open {
		t.Fatal("the dialog closed while switching templates")
	}
	st := gitignoreTemplateStateOf(h)
	if st.selected < 0 || st.templates[st.selected].Name != "macOS" {
		t.Fatalf("selection = %d, want macOS", st.selected)
	}
	// macOS ignores nothing in the fixture: its count must be the one on
	// screen, and releasing Go's stale answer must never replace it.
	if !h.ui.HasText("Ignores no untracked files.") {
		t.Fatalf("macOS's count missing after the switch; texts=%q", h.ui.Texts())
	}
	select {
	case <-gate.release:
	default:
		close(gate.release)
	}
	h.drain()
	h.ui.Frame()
	if h.ui.HasText("Ignores 2 untracked files.") {
		t.Fatalf("the stale Go count landed over macOS's; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Ignores no untracked files.") {
		t.Fatalf("macOS's count did not survive the stale completion; texts=%q", h.ui.Texts())
	}
	escapeCloses(t, h, func() bool { return !gitignoreTemplateStateOf(h).open })
}

// Closing the dialog while the count read is in flight cancels it, and the
// late completion never touches the state.
func TestGitignoreTemplateCloseCancelsCount(t *testing.T) {
	repo := gitignoreTemplateFixture(t, "gnt-close")
	h := openChangesHarness(t, repo)
	gate := installGitignoreStatusExecutor(t, h)
	gate.arm()

	openGitignoreTemplateThroughMenu(t, h)
	if err := h.ui.Click("Template Go"); err != nil {
		t.Fatalf("click Go: %v\ntexts=%q", err, h.ui.Texts())
	}
	select {
	case <-gate.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the count read never reached git status")
	}

	escapeCloses(t, h, func() bool { return !gitignoreTemplateStateOf(h).open })
	select {
	case <-gate.canceled:
	case <-time.After(10 * time.Second):
		t.Fatal("closing the dialog never canceled the count read in flight")
	}
	h.drain()
	if gitignoreTemplateStateOf(h).open {
		t.Fatal("the dialog reopened itself after the late completion")
	}
}

// Switching repositories while the count read is in flight cancels it,
// closes the dialog, and drops the late completion.
func TestGitignoreTemplateRepoSwitchCancelsCount(t *testing.T) {
	repoA := gitignoreTemplateFixture(t, "gnt-switch-a")
	repoB := newGitRepo(t, "gnt-switch-b")
	repoB.CommitFile("b.txt", "b\n", "repo b initial")

	h := newTestApp(t, repoB.StoreRepo())
	h.openRepo(repoA.StoreRepo())
	h.drain()
	gate := installGitignoreStatusExecutor(t, h)
	gate.arm()

	openGitignoreTemplateThroughMenu(t, h)
	if err := h.ui.Click("Template Go"); err != nil {
		t.Fatalf("click Go: %v\ntexts=%q", err, h.ui.Texts())
	}
	select {
	case <-gate.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the count read never reached git status")
	}

	h.openRepo(repoB.StoreRepo())
	select {
	case <-gate.canceled:
	case <-time.After(10 * time.Second):
		t.Fatal("switching repositories did not cancel the in-flight count read")
	}
	h.drain()
	if gitignoreTemplateStateOf(h).open {
		t.Fatal("the dialog remained open after switching repositories")
	}
}

// Quick Launch lists the Add .gitignore Template… command, and choosing it
// opens the dialog.
func TestGitignoreTemplateQuickLaunchFindsCommand(t *testing.T) {
	repo := gitignoreTemplateFixture(t, "gnt-quicklaunch")
	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	rig := installMenuBar(h)

	openQuickLaunchThroughMenu(t, h, rig)
	h.ui.Type("gitignore")
	rows := quickLaunchCommandRows(quickLaunchStateOf(h).items)
	found := false
	for _, it := range rows {
		if it.ID == "cmd:"+menuIDGitignoreTemplate {
			found = true
		}
	}
	if !found {
		t.Fatalf("Add .gitignore Template… is not in the palette rows: %q", quickLaunchTitles(rows))
	}
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if !gitignoreTemplateStateOf(h).open {
		t.Fatalf("choosing Add .gitignore Template… in the palette did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// Long template previews are capped at 132pt and scroll vertically so the
// last line (go.work in the Go template) reaches the visible viewport, and
// switching templates resets scroll to the top.
func TestGitignoreTemplatePreviewScrollsToLastLine(t *testing.T) {
	repo := gitignoreTemplateFixture(t, "gnt-scroll")
	h := openChangesHarness(t, repo)
	openGitignoreTemplateThroughMenu(t, h)
	selectGitignoreTemplate(t, h, "Go")

	st := gitignoreTemplateStateOf(h)
	if !strings.HasSuffix(strings.TrimSpace(st.templates[st.selected].Patterns), "go.work") {
		t.Fatalf("fixture broken: Go template does not end with go.work: %q", st.templates[st.selected].Patterns)
	}
	if st.previewScroll.Y != 0 {
		t.Fatalf("initial previewScroll.Y = %v, want 0", st.previewScroll.Y)
	}
	if st.previewScroll.MaxY <= 0 {
		t.Fatalf("expected Go preview to overflow 132pt viewport, got MaxY=%v", st.previewScroll.MaxY)
	}

	var preview ui.AccessInfo
	found := false
	for _, n := range h.ui.AccessAll() {
		if n.Role == ui.RoleText && strings.Contains(n.Name, "go.work") && strings.Contains(n.Name, "# Binaries") {
			preview = n
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("Go preview node missing from access tree; texts=%q", h.ui.Texts())
	}

	cx := preview.Bounds.X + preview.Bounds.W/2
	cy := preview.Bounds.Y + preview.Bounds.H/2
	h.ui.Move(cx, cy)
	h.ui.Scroll(cx, cy, 0, 500)
	h.ui.Frame()

	if st.previewScroll.Y <= 0 || st.previewScroll.Y < st.previewScroll.MaxY-0.5 {
		t.Fatalf("preview did not scroll to bottom (go.work): Y=%v MaxY=%v", st.previewScroll.Y, st.previewScroll.MaxY)
	}

	// Switching templates resets the preview scroll back to the top.
	selectGitignoreTemplate(t, h, "C")
	if st.previewScroll.Y != 0 {
		t.Fatalf("switching template kept previewScroll.Y = %v, want 0", st.previewScroll.Y)
	}
	escapeCloses(t, h, func() bool { return !gitignoreTemplateStateOf(h).open })
}

// Directory patterns in built-in templates (such as vendor/ in Go and build/
// in Dart) count untracked files inside those top-level directories.
func TestGitignoreTemplateCountsDirectoryRuleFiles(t *testing.T) {
	repo := newGitRepo(t, "gnt-dir-count")
	repo.CommitFile("main.go", "package main\n", "initial commit")
	repo.WriteFile("vendor/pkg/dep.go", "package pkg\n")
	repo.WriteFile("build/out.log", "log\n")

	h := openChangesHarness(t, repo)
	openGitignoreTemplateThroughMenu(t, h)

	selectGitignoreTemplate(t, h, "Go")
	if !h.ui.HasText("Ignores 1 untracked file.") {
		t.Fatalf("Go template did not count vendor/pkg/dep.go; texts=%q", h.ui.Texts())
	}
	selectGitignoreTemplate(t, h, "Dart")
	if !h.ui.HasText("Ignores 1 untracked file.") {
		t.Fatalf("Dart template did not count build/out.log; texts=%q", h.ui.Texts())
	}
	escapeCloses(t, h, func() bool { return !gitignoreTemplateStateOf(h).open })
}

// While a repository write is in flight, the template dialog's Add button
// stays disabled and cannot write .gitignore.
func TestGitignoreTemplateAddDisabledWhileBusy(t *testing.T) {
	repo := gitignoreTemplateFixture(t, "gnt-busy")
	h := openChangesHarness(t, repo)
	openGitignoreTemplateThroughMenu(t, h)
	selectGitignoreTemplate(t, h, "Go")

	h.app.session.busy = true
	h.app.session.busyLabel = "Busy for test"
	h.ui.Frame()

	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Add")
	if !ok {
		t.Fatal("Add button missing while busy")
	}
	if !btn.Disabled {
		t.Fatal("Add button is enabled while session is busy")
	}
	_ = h.ui.Click("Add")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if !gitignoreTemplateStateOf(h).open {
		t.Fatal("clicking disabled Add or pressing Enter closed the dialog while busy")
	}
	h.app.session.busy = false
	h.app.session.busyLabel = ""
	if h.queue.Drain(t) != 0 {
		t.Fatal("disabled Add queued a write while busy")
	}
	escapeCloses(t, h, func() bool { return !gitignoreTemplateStateOf(h).open })
}
