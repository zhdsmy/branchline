package app

// UI tests of the commit box's Options menu: the Recent Messages submenu
// filling the message box from the repository's own history, the Push
// After Commit toggle chaining the quick push behind a successful commit,
// and the one-shot Skip Hooks toggle. Every test drives the real controls —
// the Options menu button, its menu items, the Commit button and ⌘↩ — and
// asserts what git, the store and the box actually hold.

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// newCommitOptionsTestApp builds the harness with the window drawing its own
// menus, so the Options menu's items — their check marks, the expanded
// submenu's rows and their tooltip descriptions — are part of the frame
// where assertions can reach them.
func newCommitOptionsTestApp(t *testing.T, repos ...store.Repo) *testHarness {
	t.Helper()
	h := newTestApp(t, repos...)
	h.ui = ui.NewTester(func(c *ui.Context) {
		c.SetMenuPresentation(ui.PopoverMenus)
		instantView(h.app.view)(c)
	}, 1200, 800)
	h.ui.Frame()
	return h
}

// openCommitOptionsHarness opens the Changes page of the fixture in the
// in-window-menus harness and waits out both the repository load and the
// commit box's background reads, which start in the first frame after the
// load and therefore need a second drain behind it.
func openCommitOptionsHarness(t *testing.T, f *gitRepoFixture) *testHarness {
	t.Helper()
	h := newCommitOptionsTestApp(t)
	h.openRepo(f.StoreRepo())
	h.drain()
	h.drain()
	if h.app.route.page != pageChanges {
		t.Fatalf("initial page = %v, want pageChanges", h.app.route.page)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial snapshot load failed: %v", err)
	}
	return h
}

// openCommitOptionsMenu clicks the commit box's Options menu button and
// fails when its menu did not open.
func openCommitOptionsMenu(t *testing.T, h *testHarness) {
	t.Helper()
	if err := h.ui.Click("Commit Options"); err != nil {
		t.Fatalf("click Commit Options: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if len(h.ui.Menu()) == 0 {
		t.Fatalf("the Commit Options menu did not open; texts=%q", h.ui.Texts())
	}
}

// expandRecentMessagesMenu opens the Recent Messages submenu of the open
// Options menu with the keyboard, so its rows render and enter the
// accessibility tree.
func expandRecentMessagesMenu(t *testing.T, h *testHarness) {
	t.Helper()
	r, ok := h.ui.Find("Recent Messages")
	if !ok {
		t.Fatalf("Recent Messages missing from the Options menu; texts=%q", h.ui.Texts())
	}
	h.ui.Move(r.X+r.W/2, r.Y+r.H/2)
	h.ui.Key(0, ui.KeyRight)
	h.ui.Frame()
}

// recentMessageItems returns the open menu's items named exactly name, in
// the order they render top to bottom, proven to be menu items by their
// role so a stray label elsewhere in the window never counts.
func recentMessageItems(h *testHarness, name string) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, a := range h.ui.AccessAll() {
		if a.Name == name && a.Role == ui.RoleMenuItem {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(x, y ui.AccessInfo) int {
		switch {
		case x.Bounds.Y < y.Bounds.Y:
			return -1
		case x.Bounds.Y > y.Bounds.Y:
			return 1
		}
		return 0
	})
	return out
}

// chooseRecentMessage expands the Recent Messages submenu of the open
// Options menu and chooses the item labeled label from it, closing the
// menu.
func chooseRecentMessage(t *testing.T, h *testHarness, label string) {
	t.Helper()
	if err := h.ui.ChooseMenuItem("Recent Messages", label); err != nil {
		t.Fatalf("choose recent message %q: %v\ntexts=%q", label, err, h.ui.Texts())
	}
	h.ui.Frame()
}

// commitOptionsFixture builds a repository whose history exercises the
// submenu's rules: the duplicate fix typo twice, the multi-line third newest
// first, and one untracked file ready to stage for committing.
func commitOptionsFixture(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "first")
	repo.CommitFile("b.txt", "two\n", "fix typo")
	repo.CommitFile("c.txt", "three\n", "second")
	repo.CommitFile("d.txt", "four\n", "fix typo")
	repo.Git("commit", "--allow-empty", "-q", "-m", "third", "-m", "with a description")
	repo.WriteFile("work.txt", "work\n")
	return repo
}

// The Recent Messages submenu lists the repository's deduplicated commit
// messages newest first, first lines as the rows, the multi-line message
// carrying its full text as the tooltip description, and choosing one
// replaces the message box with the whole message.
func TestCommitOptionsRecentMessagesListAndChoose(t *testing.T) {
	repo := commitOptionsFixture(t, "cb-recent")
	h := openCommitOptionsHarness(t, repo)

	openCommitOptionsMenu(t, h)
	if got := h.ui.Menu(); !slices.Contains(got, "Recent Messages") {
		t.Fatalf("the Options menu misses Recent Messages: %q", got)
	}
	expandRecentMessagesMenu(t, h)

	// Newest first, the duplicate collapsed, every first line exactly once:
	// "third" above "fix typo" above "second" above "first".
	type row struct {
		name string
		y    float32
	}
	var rows []row
	for _, name := range []string{"third", "fix typo", "second", "first"} {
		items := recentMessageItems(h, name)
		if len(items) != 1 {
			t.Fatalf("submenu item %q appears %d times, want exactly once; texts=%q", name, len(items), h.ui.Texts())
		}
		rows = append(rows, row{name, items[0].Bounds.Y})
	}
	for i := 0; i+1 < len(rows); i++ {
		if rows[i].y >= rows[i+1].y {
			t.Fatalf("submenu order wrong: %q (y %.1f) must sit above %q (y %.1f)", rows[i].name, rows[i].y, rows[i+1].name, rows[i+1].y)
		}
	}
	if got := len(recentMessageItems(h, "first")); got != 1 {
		t.Fatalf("oldest message missing or duplicated: %d rows", got)
	}

	// The multi-line message carries its full text for the pointer; the
	// one-line messages need none.
	if desc := recentMessageItems(h, "third")[0].Description; !strings.Contains(desc, "third\n\nwith a description") {
		t.Fatalf("multi-line item tooltip = %q, want the full message", desc)
	}

	// Choosing one replaces the message box with the whole message and
	// counts as the user's own edit.
	chooseRecentMessage(t, h, "third")
	if got := h.app.changesView.message; got != "third\n\nwith a description" {
		t.Fatalf("message box = %q, want the chosen message whole", got)
	}
	if !h.app.changesView.messageTouched {
		t.Fatal("choosing a recent message did not mark the draft touched")
	}
}

// Choosing a recent message replaces the draft but leaves the Amend choice
// and the signing choice exactly as they were.
func TestCommitOptionsRecentMessageKeepsAmendAndSign(t *testing.T) {
	repo := commitOptionsFixture(t, "cb-recent-amend")
	repo.Git("config", "commit.gpgsign", "true")
	h := openCommitOptionsHarness(t, repo)

	// commit.gpgsign seeds the Sign checkbox; ticking Amend prefills the
	// draft with HEAD's message.
	selectAmend(t, h)
	h.drain()
	prefill := h.app.changesView.message
	if prefill == "" {
		t.Fatal("fixture: amend prefill never arrived")
	}

	openCommitOptionsMenu(t, h)
	chooseRecentMessage(t, h, "second")
	if got := h.app.changesView.message; got != "second" {
		t.Fatalf("message box = %q, want the chosen %q", got, "second")
	}
	if !h.app.changesView.amend {
		t.Fatal("choosing a recent message unticked Amend")
	}
	if !h.app.changesView.signCommit {
		t.Fatal("choosing a recent message unticked Sign")
	}
}

// An unborn repository — no commit yet — offers one disabled No Recent
// Messages row and nothing else.
func TestCommitOptionsRecentMessagesUnborn(t *testing.T) {
	repo := newGitRepo(t, "cb-recent-unborn")
	repo.WriteFile("work.txt", "work\n")
	h := openCommitOptionsHarness(t, repo)

	openCommitOptionsMenu(t, h)
	expandRecentMessagesMenu(t, h)
	if err := h.ui.ChooseMenuItem("Recent Messages", "No Recent Messages"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("No Recent Messages is not disabled: %v", err)
	}
	// The menu is still open (choosing a disabled item never closes it):
	// none of the usual message rows exists.
	for _, name := range []string{"first", "second", "third", "fix typo"} {
		if items := recentMessageItems(h, name); len(items) != 0 {
			t.Fatalf("unborn repository shows message row %q; texts=%q", name, h.ui.Texts())
		}
	}
	items := recentMessageItems(h, "No Recent Messages")
	if len(items) != 1 || !items[0].Disabled {
		t.Fatalf("No Recent Messages row = %+v, want exactly one disabled row", items)
	}
	h.ui.CloseMenu()
}

// Committing through the commit box puts the new message at the front of
// the submenu, ahead of what used to be newest.
func TestCommitOptionsRecentMessagesAfterCommit(t *testing.T) {
	repo := commitOptionsFixture(t, "cb-recent-commit")
	h := openCommitOptionsHarness(t, repo)

	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "my fresh work")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	h.drain()

	openCommitOptionsMenu(t, h)
	expandRecentMessagesMenu(t, h)
	fresh := recentMessageItems(h, "my fresh work")
	if len(fresh) != 1 {
		t.Fatalf("the new commit's message is missing from the submenu; texts=%q", h.ui.Texts())
	}
	third := recentMessageItems(h, "third")
	if len(third) != 1 || fresh[0].Bounds.Y >= third[0].Bounds.Y {
		t.Fatalf("my fresh work (y %.1f) must head the list above third (y %.1f)", fresh[0].Bounds.Y, third[0].Bounds.Y)
	}
	h.ui.CloseMenu()
}

// A commit made outside the app appears in the submenu once the snapshot
// refresh picks it up: the list re-reads when HEAD moves.
func TestCommitOptionsRecentMessagesAfterExternalCommit(t *testing.T) {
	repo := commitOptionsFixture(t, "cb-recent-external")
	h := openCommitOptionsHarness(t, repo)

	repo.CommitFile("external.txt", "out\n", "external work")
	h.app.session.Reload()
	h.drain()
	h.drain()

	openCommitOptionsMenu(t, h)
	expandRecentMessagesMenu(t, h)
	if got := len(recentMessageItems(h, "external work")); got != 1 {
		t.Fatalf("the external commit's message never reached the submenu; texts=%q", h.ui.Texts())
	}
	h.ui.CloseMenu()
}

// Switching repositories swaps the submenu for the new repository's own
// messages.
func TestCommitOptionsRecentMessagesRepoSwitch(t *testing.T) {
	repoA := commitOptionsFixture(t, "cb-recent-a")
	repoB := newGitRepo(t, "cb-recent-b")
	repoB.CommitFile("x.txt", "x\n", "bee initial")
	repoB.WriteFile("work.txt", "work\n")

	h := openCommitOptionsHarness(t, repoA)
	openCommitOptionsMenu(t, h)
	expandRecentMessagesMenu(t, h)
	if got := len(recentMessageItems(h, "third")); got != 1 {
		t.Fatalf("fixture: first repository's messages missing; texts=%q", h.ui.Texts())
	}
	h.ui.CloseMenu()

	h.openRepo(repoB.StoreRepo())
	h.drain()
	h.drain()

	openCommitOptionsMenu(t, h)
	expandRecentMessagesMenu(t, h)
	if got := len(recentMessageItems(h, "bee initial")); got != 1 {
		t.Fatalf("the new repository's message is missing; texts=%q", h.ui.Texts())
	}
	if got := len(recentMessageItems(h, "third")); got != 0 {
		t.Fatalf("the old repository's messages still show after the switch; texts=%q", h.ui.Texts())
	}
	h.ui.CloseMenu()
}

// At the minimum window width (372pt commit pane) the actions row keeps an
// 8pt gap between Amend and Sign while Options and Commit and Push stay whole
// inside the commit area without overlapping each other.
func TestCommitRowFitsPushAfterCommit(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "cb-rowfit-push")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	commitSignInstallLocalFakeGPG(t, repo)
	repo.WriteFile("work.txt", "work\n")
	r := repo.StoreRepo()
	r.Local.GPGKey = commitRowFingerprint40

	h := newCommitOptionsTestApp(t)
	h.openRepo(r)
	h.drain()
	h.drain()
	h.ui.SetSize(880, 580)
	h.ui.Frame()
	h.ui.Frame()

	togglePushAfterCommit(t, h)
	h.ui.Frame()

	assertFits := func(label string, checkGap bool) {
		t.Helper()
		area, ok := h.ui.AccessByRole(ui.RoleTextField, "Commit message")
		if !ok {
			t.Fatalf("%s: no Commit message field", label)
		}
		areaRight := area.Bounds.X + area.Bounds.W
		commit := changesAccessButton(t, h, "Commit and Push")
		opts, ok := h.ui.AccessByRole(ui.RoleMenuButton, "Commit Options")
		if !ok {
			t.Fatalf("%s: no Commit Options button", label)
		}
		if commit.Bounds.X < area.Bounds.X-0.5 || commit.Bounds.X+commit.Bounds.W > areaRight+0.5 {
			t.Fatalf("%s: Commit and Push %+v outside commit area [%.2f, %.2f]", label, commit.Bounds, area.Bounds.X, areaRight)
		}
		if opts.Bounds.X < area.Bounds.X-0.5 || opts.Bounds.X+opts.Bounds.W > commit.Bounds.X+0.5 {
			t.Fatalf("%s: Commit Options %+v overlaps Commit and Push %+v", label, opts.Bounds, commit.Bounds)
		}
		if checkGap {
			amend, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Amend")
			if !ok {
				t.Fatalf("%s: no Amend checkbox", label)
			}
			sign := commitSignCheckbox(t, h)
			if gap := sign.Bounds.X - (amend.Bounds.X + amend.Bounds.W); gap < 7.5 {
				t.Fatalf("%s: Amend-to-Sign gap = %.2fpt, want >= 7.5pt (amend=%+v sign=%+v)", label, gap, amend.Bounds, sign.Bounds)
			}
			if sign.Bounds.X+sign.Bounds.W > opts.Bounds.X+0.5 {
				t.Fatalf("%s: Sign %+v overlaps Commit Options %+v", label, sign.Bounds, opts.Bounds)
			}
		}
	}

	// Plain Push After Commit: 8pt gap between Amend and Sign, full Commit and Push.
	assertFits("plain", true)

	// With Sign ticked (Key button visible): Commit and Push still fits whole.
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	assertFits("signed", true)

	// With Amend and Sign both ticked: Commit and Push still stays inside the commit area.
	selectAmend(t, h)
	h.drain()
	h.ui.Frame()
	assertFits("amend+signed", false)
}
