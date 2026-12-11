package app

import (
	"context"
	"reflect"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/github"
	"github.com/zhdsmy/branchline/internal/hosted"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// fallbackPullRequest is the pull request glyph used on systems without SF
// Symbols, stroked like the other fallback icons: the base branch on the
// left, the head on the right bending back into it.
var fallbackPullRequest = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="4" cy="3.5" r="1.75"/><circle cx="4" cy="12.5" r="1.75"/><circle cx="12" cy="12.5" r="1.75"/><path d="M4 5.25v5.5M12 10.75V6a2 2 0 0 0-2-2H7.5M9 2.5 7.5 4 9 5.5"/></svg>`)

// pullRequestsService is how the window reads pull requests: the API call
// itself, replaceable in tests. A nil fetch reads nothing — the test
// harness's default, so no test ever reaches the network unasked.
type pullRequestsService struct {
	fetch func(ctx context.Context, ownerRepo, token string) ([]github.PullRequest, error)
}

// pullRequestsServiceOf returns the window's pull request service, reading
// github.com in production.
func pullRequestsServiceOf(a *app) *pullRequestsService {
	return appFeatureState(a, func() *pullRequestsService {
		return &pullRequestsService{fetch: func(ctx context.Context, ownerRepo, token string) ([]github.PullRequest, error) {
			return github.OpenPulls(ctx, github.API, ownerRepo, token)
		}}
	})
}

// pullRequestsTarget is the repository the section lists: the preferred
// hosted remote, its verified URL and the owner/repo on github.com. The
// zero value is no target — the section does not show.
type pullRequestsTarget struct {
	remote    string
	url       string
	ownerRepo string
}

// pullRequestsUIState is the Pull Requests section of one tab: the collapsed
// flag the header toggles, the target worked out of the snapshot, the read
// in flight and the list it answered, and the Check Out Pull Request
// dialog's captured values.
type pullRequestsUIState struct {
	repoGen   uint64
	collapsed bool

	// seq numbers the reads; it survives the repository reset and steps
	// with it, so a completion of a read started before either is dropped.
	seq    uint64
	cancel context.CancelFunc

	// The target is worked out again only when the snapshot's remote list
	// or URL map is another one than it was worked out of.
	targetRemotes []string
	targetURLs    map[string]string
	targetKnown   bool
	target        pullRequestsTarget

	// readFor is the target of the last read started, stale asks for
	// another one — a fetch ended or the user chose Refresh — and shownFor
	// the owner/repo the list below is of, empty while the section hides.
	readFor  pullRequestsTarget
	stale    bool
	shownFor string
	answered bool
	pulls    []github.PullRequest
	err      string
	// rev steps whenever what the section shows changed, so the cached
	// sidebar row table rebuilds exactly then.
	rev uint64

	coOpen        bool
	co            ops.PullRequestCheckout
	coTitle       string
	coName        string
	coNameChanged bool

	clipboard    string
	hasClipboard bool
}

// pullRequestsUI returns the tab's Pull Requests state, discarding the list
// and the dialog of a previous repository when the generation moved past
// them — and cancelling a read still asking for it. The collapsed flag
// survives until the repository's own setting loads, as the other
// sections' do.
func pullRequestsUI(a *app) *pullRequestsUIState {
	st := featureState(a, func() *pullRequestsUIState { return &pullRequestsUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		if st.cancel != nil {
			st.cancel()
		}
		*st = pullRequestsUIState{repoGen: gen, collapsed: st.collapsed, seq: st.seq + 1, rev: st.rev + 1}
	}
	return st
}

// sameMap reports whether x and y are the same map, not merely equal ones:
// every snapshot reload reads a new URL map.
func sameMap(x, y map[string]string) bool {
	return reflect.ValueOf(x).UnsafePointer() == reflect.ValueOf(y).UnsafePointer()
}

// pullRequestsTargetOf is the section's target for the snapshot on screen:
// the preferred hosted remote — the one the web entries open — when it is a
// repository on github.com, no target otherwise.
func (a *app) pullRequestsTargetOf(st *pullRequestsUIState) pullRequestsTarget {
	snap := a.session.Snapshot()
	if st.targetKnown && sliceid.Same(st.targetRemotes, snap.Refs.Remotes) && sameMap(st.targetURLs, snap.RemoteURLs) {
		return st.target
	}
	st.targetKnown = true
	st.targetRemotes = snap.Refs.Remotes
	st.targetURLs = snap.RemoteURLs
	st.target = pullRequestsTarget{}
	if remote, ok := hosted.PreferredRemote(hosted.Remotes(snap.Refs, snap.RemoteURLs)); ok {
		if repo, ok := hosted.Parse(remote.URL); ok {
			if ownerRepo, ok := repo.GitHubDotCom(); ok {
				st.target = pullRequestsTarget{remote: remote.Name, url: remote.URL, ownerRepo: ownerRepo}
			}
		}
	}
	return st.target
}

// pullRequestsTick keeps the section in step with the snapshot on screen,
// run every frame of the tab on screen before the row table's cache check:
// the section shows for a github.com target and hides otherwise, and a
// read starts when the expanded section has not read this target yet or a
// fetch or Refresh made the list stale. Tabs in the background draw no
// sidebar, so they never read.
func (a *app) pullRequestsTick() {
	st := pullRequestsUI(a)
	if !a.session.HasRepo() || !a.session.Loaded() {
		return
	}
	target := a.pullRequestsTargetOf(st)
	if target.ownerRepo != st.shownFor {
		// A list of another repository never shows, not even while the
		// read of this one runs.
		if st.cancel != nil {
			st.cancel()
			st.cancel = nil
		}
		st.seq++
		st.readFor = pullRequestsTarget{}
		st.shownFor = target.ownerRepo
		st.answered = false
		st.pulls = nil
		st.err = ""
		st.rev++
	}
	if target.ownerRepo == "" || st.collapsed {
		return
	}
	fetch := pullRequestsServiceOf(a).fetch
	if fetch == nil || (st.readFor == target && !st.stale) {
		return
	}
	a.startPullRequestsRead(st, target, fetch)
}

// startPullRequestsRead reads the target's open pull requests on a worker,
// superseding — and cancelling — a read still running. The token is the
// one Git settings bind to github.com, captured here on the UI thread. The
// answer lands in the tab the read started in, whichever tab is on screen
// by then, and only while no newer read or repository took its place.
func (a *app) startPullRequestsRead(st *pullRequestsUIState, target pullRequestsTarget, fetch func(context.Context, string, string) ([]github.PullRequest, error)) {
	if st.cancel != nil {
		st.cancel()
	}
	st.seq++
	seq := st.seq
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	st.readFor = target
	st.stale = false
	token := ""
	if a.githubHostURL == defaultGitHubHost {
		for _, cred := range a.tokenCredentials() {
			token = cred.Password
		}
	}
	ownerRepo := target.ownerRepo
	post := a.postInTab()
	a.spawn(func() {
		pulls, err := fetch(ctx, ownerRepo, token)
		post(func() {
			if st.seq != seq {
				return
			}
			cancel()
			st.cancel = nil
			st.answered = true
			st.pulls, st.err = pulls, ""
			if err != nil {
				st.pulls, st.err = nil, git.RedactText(err.Error())
			}
			st.rev++
		})
	})
}

// markPullRequestsStale asks the tab's section for a new read: a fetch just
// ended, so the list may have moved too.
func (a *app) markPullRequestsStale() {
	pullRequestsUI(a).stale = true
}

// pullRequestsSectionMenu is the section header's context menu: Refresh
// reads the list again.
func (a *app) pullRequestsSectionMenu(m *ui.Menu) {
	if m.Item("Refresh").Chosen() {
		a.markPullRequestsStale()
	}
}

// pullRequestFilterText is what the sidebar filter matches a pull request
// row against: its number, title, author and head branch.
func pullRequestFilterText(pr github.PullRequest) string {
	return strings.ToLower("#" + strconv.Itoa(pr.Number) + " " + pr.Title + " " + pr.Author + " " + pr.Head)
}

// pullRequestRows appends the Pull Requests section — header and rows — to
// the row table while the tab's target is a repository on github.com.
func (a *app) pullRequestRows(rows []sidebarRowEntry, filter string) []sidebarRowEntry {
	st := pullRequestsUI(a)
	if st.shownFor == "" {
		return rows
	}
	filtering := filter != ""
	var matches []*github.PullRequest
	for i := range st.pulls {
		if sidebarFilterMatch(pullRequestFilterText(st.pulls[i]), filter) {
			matches = append(matches, &st.pulls[i])
		}
	}
	rows = append(rows, sidebarRowEntry{
		kind: sidebarRowSection, key: "sec-PullRequests", title: "Pull Requests", count: len(matches),
		collapsed: &st.collapsed, menu: a.pullRequestsSectionMenu,
		toggled: func(collapsed bool) { a.sidebarSectionToggled(sidebarSectionPullRequests, collapsed) },
	})
	if st.collapsed {
		return rows
	}
	switch {
	case st.err != "":
		rows = append(rows, sidebarRowEntry{kind: sidebarRowPullRequestError, key: "pr-error", text: st.err})
	case !st.answered:
		rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-pull-requests", text: "Loading…"})
	case len(st.pulls) == 0:
		rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-pull-requests", text: "No open pull requests"})
	case filtering && len(matches) == 0:
		rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-pull-requests", text: "No matches"})
	}
	for _, pr := range matches {
		num := "#" + strconv.Itoa(pr.Number)
		tip := pr.Title + "\n" + pr.Author + " wants to merge " + pr.Head + " into " + pr.Base
		rows = append(rows, sidebarRowEntry{
			kind: sidebarRowPullRequest, key: "pr-" + strconv.Itoa(pr.Number),
			pr: pr, label: num + " " + pr.Title, prNumber: num, text: tip,
		})
	}
	if !filtering && len(st.pulls) >= github.PageSize {
		rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-pull-requests-more",
			text: "Showing the " + strconv.Itoa(github.PageSize) + " most recently updated"})
	}
	return rows
}

// pullRequestRow is one pull request of the section: the glyph, the number,
// the title and a Draft mark, the full title and the branches in the
// tooltip. Double-clicking opens Check Out Pull Request as the menu's
// Check Out… does; the menu also opens the pull request's page and copies
// its link. The entry carries every string, so drawing builds none.
func (a *app) pullRequestRow(c *ui.Context, entry sidebarRowEntry) {
	p := a.pal
	pr := *entry.pr
	row := ui.Row(c.Key(entry.key)).
		Height(26).
		Padding(0, 10, 0, 10).
		Gap(6).
		Radius(6).
		AlignItems(ui.Center).
		Focusable().
		Role(ui.RoleListItem).
		Label(entry.label).
		Tooltip(entry.text)
	if row.Hovered() {
		row.Background(p.hover)
	}
	row.Children(func() {
		symbolIcon(c, "arrow.triangle.pull", fallbackPullRequest, 13, p.faint)
		ui.Text(c, entry.prNumber).FontSize(12).TextColor(p.faint).SingleLine().Shrink(0)
		ui.Text(c, pr.Title).FontSize(12.5).TextColor(p.text).SingleLine().Shrink(1).MinWidth(0).Ellipsis("…")
		ui.Spacer(c)
		if pr.Draft {
			ui.Text(c, "Draft").FontSize(11.5).TextColor(p.faint).SingleLine().Shrink(0)
		}
	})
	if row.DoubleClicked() && a.pullRequestCheckoutEnabled() {
		a.openPullRequestCheckout(pr)
	}
	row.ContextMenu(func(m *ui.Menu) {
		if m.Item("Check Out…").Disabled(!a.pullRequestCheckoutEnabled()).Chosen() {
			a.openPullRequestCheckout(pr)
		}
		m.Separator()
		if m.Item("Open in Browser").Chosen() {
			a.openRemoteWebURL(github.PullPage(pullRequestsUI(a).shownFor, pr.Number))
		}
		if m.Item("Copy Link").Chosen() {
			st := pullRequestsUI(a)
			st.clipboard = github.PullPage(st.shownFor, pr.Number)
			st.hasClipboard = true
		}
	})
}

// pullRequestErrorRow tells why the list did not read, the whole error in
// the tooltip when the row cuts it short.
func (a *app) pullRequestErrorRow(c *ui.Context, entry sidebarRowEntry) {
	ui.Row(c).Height(24).PaddingX(18).AlignItems(ui.Center).Children(func() {
		ui.Text(c, entry.text).FontSize(12).TextColor(a.pal.danger).SingleLine().Shrink(1).MinWidth(0).Ellipsis("…").Tooltip(entry.text)
	})
}

// pullRequestCheckoutEnabled reports whether Check Out… can start: a
// repository is open, no write runs and no operation is in progress.
func (a *app) pullRequestCheckoutEnabled() bool {
	return a.session.HasRepo() && !a.session.Busy() && a.session.Snapshot().Status.State == ""
}

// openPullRequestCheckout opens Check Out Pull Request for pr, capturing on
// the UI thread everything the worker verifies later: the remote and its
// URL, the HEAD and branch, and whether the pull request's branch lives in
// the remote itself. The local name starts as that branch's name, or
// pr/<number> for a pull request from a fork.
func (a *app) openPullRequestCheckout(pr github.PullRequest) {
	st := pullRequestsUI(a)
	snap := a.session.Snapshot()
	target := a.pullRequestsTargetOf(st)
	same := pr.HeadRepo != "" && strings.EqualFold(pr.HeadRepo, target.ownerRepo)
	st.co = ops.PullRequestCheckout{
		Remote:       target.remote,
		RemoteURL:    target.url,
		Number:       pr.Number,
		SameRepo:     same,
		ExpectHead:   snap.Status.Head,
		ExpectBranch: snap.Status.Branch,
	}
	st.coName = "pr/" + strconv.Itoa(pr.Number)
	if same {
		st.co.Head = pr.Head
		st.coName = pr.Head
	}
	st.coTitle = "#" + strconv.Itoa(pr.Number) + " " + pr.Title
	st.coNameChanged = false
	st.coOpen = true
}

// pullRequestCheckoutProblem says why the typed name cannot be checked out,
// empty when it can: the rules of Checkout Remote Branch for a pull request
// of the remote's own branch — an existing branch tracking it is fine — and
// those of New Branch for one from a fork.
func (a *app) pullRequestCheckoutProblem(name string) string {
	st := pullRequestsUI(a)
	if st.co.SameRepo {
		return a.remoteCheckoutProblem(st.co.Remote+"/"+st.co.Head, name)
	}
	return a.newBranchProblem(name)
}

func (a *app) pullRequestCheckoutCanSubmit() bool {
	name := strings.TrimSpace(pullRequestsUI(a).coName)
	return name != "" && a.pullRequestCheckoutProblem(name) == "" && a.pullRequestCheckoutEnabled()
}

// pullRequestsSidebarServices mounts what the section needs a frame's
// context for: the clipboard text Copy Link recorded and the Check Out Pull
// Request dialog. Mounted from refsSidebar outside the virtual list, so
// scrolling or collapsing never drops either.
func (a *app) pullRequestsSidebarServices(c *ui.Context) {
	st := pullRequestsUI(a)
	if st.hasClipboard {
		c.WriteClipboard(st.clipboard)
		st.clipboard = ""
		st.hasClipboard = false
	}
	a.pullRequestCheckoutDialog(c)
}

// pullRequestCheckoutDialog is the modal checking a pull request out as a
// local branch, the name validated as the user types.
func (a *app) pullRequestCheckoutDialog(c *ui.Context) {
	p := a.pal
	st := pullRequestsUI(a)
	if !st.coOpen {
		return
	}
	_, cancelled, confirmed := dialogFrame(c, p, "pr-checkout", &st.coOpen, "Check Out Pull Request", 460, func() {
		ui.Field(c, "Pull Request:", func() {
			ui.Text(c, st.coTitle).FontSize(12.5).TextColor(p.text).SingleLine().Ellipsis("…")
		})
		ui.Field(c, "Local Branch Name:", func() {
			in := ui.TextInput(c, &st.coName).FillWidth().AutoFocus().Label("Local Branch Name")
			if in.Changed() {
				st.coNameChanged = true
			}
			if in.Submitted() && a.pullRequestCheckoutCanSubmit() {
				a.submitPullRequestCheckout()
			}
		})
		name := strings.TrimSpace(st.coName)
		tracking := st.co.Remote + "/" + st.co.Head
		switch problem := a.pullRequestCheckoutProblem(name); {
		case problem != "" && (st.coNameChanged || name != ""):
			ui.Text(c, problem).FontSize(12).TextColor(p.danger).MaxWidth(424)
		case st.co.SameRepo && a.remoteCheckoutSwitchesToExisting(tracking, name):
			ui.Text(c, "A local branch named "+name+" already tracks "+tracking+"; checkout switches to it.").FontSize(12).TextColor(p.muted).MaxWidth(424)
		case st.co.SameRepo:
			ui.Text(c, "The branch tracks "+tracking+".").FontSize(12).TextColor(p.muted).MaxWidth(424)
		default:
			ui.Text(c, "The pull request comes from a fork: the branch starts at its latest commit, without an upstream.").FontSize(12).TextColor(p.muted).MaxWidth(424)
		}
	},
		dialogAction{key: "pr-checkout-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "pr-checkout-confirm", text: "Check Out", label: "Confirm Check Out Pull Request", disabled: !a.pullRequestCheckoutCanSubmit()})
	if cancelled || !st.coOpen {
		a.closePullRequestCheckout()
	}
	if confirmed {
		a.submitPullRequestCheckout()
	}
}

// closePullRequestCheckout closes the dialog and drops every value captured
// for it.
func (a *app) closePullRequestCheckout() {
	st := pullRequestsUI(a)
	st.coOpen = false
	st.co = ops.PullRequestCheckout{}
	st.coTitle = ""
	st.coName = ""
	st.coNameChanged = false
}

// submitPullRequestCheckout runs the checkout the dialog describes through
// the session's write path, offering to stash local changes in the way. The
// fetch inside asks through the window's askpass with the GitHub token, as
// Fetch does; the worker counts itself in flight for the askpass teardown
// at quit — inside the run, because the stash retry runs it again.
func (a *app) submitPullRequestCheckout() {
	st := pullRequestsUI(a)
	if a.session.Busy() {
		return
	}
	co := st.co
	co.Local = strings.TrimSpace(st.coName)
	syncSt := syncStateFor(a)
	repo, _ := a.syncRepo()
	if repo == nil {
		return
	}
	a.closePullRequestCheckout()
	a.checkoutOfferingStash("Check out pull request #"+strconv.Itoa(co.Number), co.Local, func(r *git.Repo, force bool) error {
		syncSt.syncWorkerStarted()
		defer syncSt.syncWorkerDone()
		return ops.CheckoutPullRequestWithGuard(repo.WithCommandLog(r.CommandLog()), co, force)
	})
}
