package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// gitFlowUIState is the per-app state of the Git Flow interface: the open
// dialog with its draft, the submit flag showing the action error inside the
// dialog, and the repository generation the draft belongs to. One dialog is
// open at a time — initialize, start, finish or deinitialize; a repository
// switch discards everything.
type gitFlowUIState struct {
	repoGen uint64

	initOpen   bool
	startOpen  bool
	finishOpen bool
	deinitOpen bool

	// Initialize dialog draft.
	initMain    string
	initDevelop string
	initFeature string
	initRelease string
	initHotfix  string
	initTag     string

	// Start dialog: feature, release or hotfix, with the typed name and the
	// configuration captured when the dialog opened.
	startKind string
	startName string
	startCfg  git.FlowConfig

	// Finish dialog: the branch, its kind and the configuration captured when
	// the dialog opened, the checkbox draft, and the tag fields of a release
	// or hotfix.
	finishKind      string
	finishBranch    string
	finishCfg       git.FlowConfig
	finishRebase    bool
	finishNoFF      bool
	finishDelete    bool
	finishTag       string
	finishMessage   string
	finishBackMerge bool

	submitClicked bool
}

// gitFlowUI returns the app's Git Flow state, creating it on first use and
// discarding every open draft when the repository generation moved past it:
// a switch makes the captured branch and configuration meaningless, so
// nothing of the previous repository carries over. It runs on the UI thread.
func gitFlowUI(a *app) *gitFlowUIState {
	st := featureState(a, func() *gitFlowUIState { return &gitFlowUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		*st = gitFlowUIState{repoGen: gen}
	}
	return st
}

// flowConfigOf answers the snapshot's git-flow configuration and whether it
// is verified: an answer read from the repository, never the zero value a
// failed read leaves behind.
func flowConfigOf(a *app) (git.FlowConfig, bool) {
	snap := a.session.Snapshot()
	if snap.FlowErr != nil {
		return git.FlowConfig{}, false
	}
	return snap.Flow, true
}

// flowInitialized reports whether Git Flow is initialized in the repository:
// both the production and the development branch are configured.
func flowInitialized(c git.FlowConfig) bool {
	return c.Main != "" && c.Develop != ""
}

// flowKindOf names the flow kind a branch belongs to by its prefix, or "".
// The prefixes compare with the defaults applied, exactly as the git layer
// starts and finishes them; a branch must carry a non-empty name after the
// prefix.
func flowKindOf(branch string, c git.FlowConfig) string {
	c = c.WithDefaults()
	switch {
	case strings.HasPrefix(branch, c.Feature) && len(branch) > len(c.Feature):
		return "feature"
	case strings.HasPrefix(branch, c.Release) && len(branch) > len(c.Release):
		return "release"
	case strings.HasPrefix(branch, c.Hotfix) && len(branch) > len(c.Hotfix):
		return "hotfix"
	}
	return ""
}

// flowMenuDisabled is the shared enabled condition of every Git Flow menu
// item: no write running, a repository open with commits, and no operation
// in progress.
func flowMenuDisabled(a *app) bool {
	if !a.session.HasRepo() || a.session.Busy() {
		return true
	}
	snap := a.session.Snapshot()
	return snap.Status.Head == "" || snap.Status.State != ""
}

// branchesGitFlowMenu adds the Git Flow submenu to the context menu of the
// Branches section header, as its last group behind a separator. The menu
// mirrors the snapshot's configuration: uninitialized offers only the
// initialization entry, initialized offers the three starts, the finish of
// the current flow branch and the deinitialization, and a configuration that
// could not be read offers nothing but a disabled note — the zero value of
// a failed read is never mistaken for an uninitialized repository.
func (a *app) branchesGitFlowMenu(m *ui.Menu) {
	disabled := flowMenuDisabled(a)
	m.Separator()
	m.Submenu("Git Flow", func(sub *ui.Menu) {
		cfg, ok := flowConfigOf(a)
		if !ok {
			sub.Item("Git Flow Unavailable").Disabled(true)
			return
		}
		if !flowInitialized(cfg) {
			if sub.Item("Initialize Git Flow…").Disabled(disabled).Chosen() {
				a.openFlowInitDialog()
			}
			return
		}
		if sub.Item("Start Feature…").Disabled(disabled).Chosen() {
			a.openFlowStartDialog("feature")
		}
		if sub.Item("Start Release…").Disabled(disabled).Chosen() {
			a.openFlowStartDialog("release")
		}
		if sub.Item("Start Hotfix…").Disabled(disabled).Chosen() {
			a.openFlowStartDialog("hotfix")
		}
		current := a.session.Snapshot().Status.Branch
		if kind := flowKindOf(current, cfg); kind != "" {
			finishDisabled := disabled || quickRebaseHasTrackedLocalChanges(a.session.Snapshot().Status)
			label := "Finish " + flowKindTitle(kind) + " '" + current + "'…"
			if sub.Item(label).Disabled(finishDisabled).Chosen() {
				a.openFlowFinishDialog(kind, current)
			}
		}
		sub.Separator()
		if sub.Item("Deinitialize Git Flow…").Disabled(disabled).Chosen() {
			a.openFlowDeinitDialog()
		}
	})
}

// flowKindTitle capitalizes the kind for menu items and dialog titles.
func flowKindTitle(kind string) string {
	switch kind {
	case "feature":
		return "Feature"
	case "release":
		return "Release"
	case "hotfix":
		return "Hotfix"
	}
	return kind
}

// branchFlowFinishMenuItem adds the finish entry to the context menu of one
// local branch of the sidebar, directly behind the merge group: only a
// branch carrying one of the configured flow prefixes has one, and it
// shares the operation conditions of the submenu's — plus uncommitted
// changes of tracked files, which the finish's checkouts would entangle.
func (a *app) branchFlowFinishMenuItem(m *ui.Menu, br git.Branch) {
	if !a.session.HasRepo() {
		return
	}
	cfg, ok := flowConfigOf(a)
	if !ok || !flowInitialized(cfg) {
		return
	}
	kind := flowKindOf(br.Name, cfg)
	if kind == "" {
		return
	}
	disabled := flowMenuDisabled(a) || quickRebaseHasTrackedLocalChanges(a.session.Snapshot().Status)
	label := "Finish " + flowKindTitle(kind) + " '" + br.Name + "'…"
	if m.Item(label).Disabled(disabled).Chosen() {
		a.openFlowFinishDialog(kind, br.Name)
	}
}

// flowPrefixOf returns the configured prefix of kind with the defaults
// applied.
func flowPrefixOf(cfg git.FlowConfig, kind string) string {
	cfg = cfg.WithDefaults()
	switch kind {
	case "feature":
		return cfg.Feature
	case "release":
		return cfg.Release
	}
	return cfg.Hotfix
}

// flowBaseOf returns the branch kind starts from: the development branch
// for features and releases, the production branch for hotfixes.
func flowBaseOf(cfg git.FlowConfig, kind string) string {
	cfg = cfg.WithDefaults()
	if kind == "hotfix" {
		return cfg.Main
	}
	return cfg.Develop
}

// --- Initialize ---

// openFlowInitDialog opens the Initialize Git Flow dialog with its defaults
// from the repository as it is now: main when it exists, master otherwise,
// the current branch when neither does; develop as the development branch,
// the conventional prefixes, and an empty version tag prefix.
func (a *app) openFlowInitDialog() {
	st := gitFlowUI(a)
	snap := a.session.Snapshot()
	production := ""
	for _, candidate := range []string{"main", "master"} {
		for _, br := range snap.Refs.Branches {
			if br.Name == candidate {
				production = candidate
			}
		}
		if production != "" {
			break
		}
	}
	if production == "" {
		production = snap.Status.Branch
	}
	st.initOpen = true
	st.initMain = production
	st.initDevelop = "develop"
	st.initFeature = "feature/"
	st.initRelease = "release/"
	st.initHotfix = "hotfix/"
	st.initTag = ""
	st.submitClicked = false
}

// flowInitBranchNameProblem is the character legality of one typed branch
// name, without the collision check the new-branch dialog adds.
func flowInitBranchNameProblem(name string) string {
	switch {
	case strings.HasPrefix(name, "-"):
		return "Name cannot begin with '-'"
	case strings.ContainsAny(name, " \t\r\n"):
		return "Name cannot contain whitespace"
	case strings.HasSuffix(name, "/"):
		return "Name cannot end with '/'"
	}
	return git.RefNameProblem(name)
}

// flowLocalBranchExists reports whether the snapshot knows a local branch.
func flowLocalBranchExists(a *app, name string) bool {
	for _, br := range a.session.Snapshot().Refs.Branches {
		if br.Name == name {
			return true
		}
	}
	return false
}

// flowInitProblem says why the initialize draft cannot run, empty when it
// can.
func (a *app) flowInitProblem(st *gitFlowUIState) string {
	snap := a.session.Snapshot()
	if snap.FlowErr != nil {
		return "Cannot read the Git Flow configuration: " + snap.FlowErr.Error()
	}
	if flowInitialized(snap.Flow) {
		return "Git Flow is already initialized in this repository."
	}
	production := strings.TrimSpace(st.initMain)
	develop := strings.TrimSpace(st.initDevelop)
	if production == "" {
		return "Enter the production branch"
	}
	if develop == "" {
		return "Enter the development branch"
	}
	if p := flowInitBranchNameProblem(production); p != "" {
		return "Production branch: " + p
	}
	if p := flowInitBranchNameProblem(develop); p != "" {
		return "Development branch: " + p
	}
	if !flowLocalBranchExists(a, production) {
		return "The production branch " + production + " does not exist as a local branch."
	}
	if production == develop {
		return "The production and development branches must differ."
	}
	for _, prefix := range []struct {
		label, value string
	}{
		{"Feature prefix", st.initFeature},
		{"Release prefix", st.initRelease},
		{"Hotfix prefix", st.initHotfix},
	} {
		if strings.TrimSpace(prefix.value) == "" {
			return prefix.label + " cannot be empty."
		}
	}
	return ""
}

// flowInitDialog is the modal initializing git-flow in the repository: the
// branch names and prefixes, validated live, with the creation of a missing
// development branch announced ahead of the write. The frame's Enter submits
// like the Initialize button while it is enabled; errors of the write show
// inside the open dialog.
func (a *app) flowInitDialog(c *ui.Context) {
	p := a.pal
	st := gitFlowUI(a)
	if !st.initOpen {
		return
	}
	problem := a.flowInitProblem(st)
	develop := strings.TrimSpace(st.initDevelop)
	dismissed, cancelled, confirmed := dialogFrame(c, p, "gitflow-init-modal", &st.initOpen, "Initialize Git Flow", 480, func() {
		ui.Field(c, "Production branch:", func() {
			ui.TextInput(c.Key("gf-init-main"), &st.initMain).FillWidth().AutoFocus().Label("Production branch")
		})
		ui.Field(c, "Development branch:", func() {
			ui.TextInput(c.Key("gf-init-develop"), &st.initDevelop).FillWidth().Label("Development branch")
		})
		if problem == "" && develop != "" {
			if flowLocalBranchExists(a, develop) {
				ui.Text(c, "The existing "+develop+" branch is used as it is.").FontSize(11.5).TextColor(p.muted)
			} else {
				ui.Text(c, develop+" does not exist yet: it is created from "+strings.TrimSpace(st.initMain)+".").FontSize(11.5).TextColor(p.muted)
			}
		}
		ui.Field(c, "Feature prefix:", func() {
			ui.TextInput(c.Key("gf-init-feature"), &st.initFeature).FillWidth().Label("Feature prefix")
		})
		ui.Field(c, "Release prefix:", func() {
			ui.TextInput(c.Key("gf-init-release"), &st.initRelease).FillWidth().Label("Release prefix")
		})
		ui.Field(c, "Hotfix prefix:", func() {
			ui.TextInput(c.Key("gf-init-hotfix"), &st.initHotfix).FillWidth().Label("Hotfix prefix")
		})
		ui.Field(c, "Version tag prefix:", func() {
			ui.TextInput(c.Key("gf-init-tag"), &st.initTag).FillWidth().Label("Version tag prefix")
		})
		if problem != "" {
			ui.Text(c, problem).FontSize(12).TextColor(p.danger).MaxWidth(444)
		}
		if err := a.session.ActionErr(); st.submitClicked && err != nil {
			ui.Text(c, err.Error()).FontSize(12).TextColor(p.danger).MaxWidth(444)
		}
	},
		dialogAction{key: "gf-init-cancel", text: "Cancel", label: "Cancel", disabled: st.submitClicked && a.session.Busy()},
		dialogAction{key: "gf-init-confirm", text: "Initialize", label: "Initialize", disabled: problem != "" || a.session.Busy()})
	if cancelled || dismissed {
		a.closeGitFlowDialog()
	}
	if confirmed {
		a.submitFlowInit()
	}
}

// submitFlowInit captures the dialog values on the UI thread with the
// repository state the user answered against, and initializes through the
// session's write path. The worker re-reads the configuration and the
// repository before writing: an initialization or a checkout change that
// happened after the click refuses the write instead of writing over a
// repository the user never saw.
func (a *app) submitFlowInit() {
	st := gitFlowUI(a)
	if a.session.Busy() {
		return
	}
	st.submitClicked = true
	cfg := git.FlowConfig{
		Main:    strings.TrimSpace(st.initMain),
		Develop: strings.TrimSpace(st.initDevelop),
		Feature: strings.TrimSpace(st.initFeature),
		Release: strings.TrimSpace(st.initRelease),
		Hotfix:  strings.TrimSpace(st.initHotfix),
		Tag:     strings.TrimSpace(st.initTag),
	}
	snap := a.session.Snapshot()
	flowErr := snap.FlowErr
	expectedCfg := snap.Flow
	expectedHead := snap.Status.Head
	expectedBranch := snap.Status.Branch
	a.session.doThen("Initialize Git Flow", func(repo *git.Repo) error {
		return flowInitGuarded(repo, cfg, expectedCfg, expectedHead, expectedBranch, flowErr)
	}, func(err error) {
		if err == nil {
			a.closeGitFlowDialog()
		}
	})
}

// flowInitGuarded re-validates the repository against what the dialog
// captured before writing the configuration: the git-flow keys must still
// be exactly what the user saw — including an initialization that happened
// after the click — HEAD and the current branch must not have moved, and
// the production branch must still exist locally.
func flowInitGuarded(repo *git.Repo, cfg, expectedCfg git.FlowConfig, expectedHead, expectedBranch string, flowErr error) error {
	if flowErr != nil {
		return fmt.Errorf("cannot initialize Git Flow: reading the Git Flow configuration failed: %w", flowErr)
	}
	live, err := repo.FlowConfig()
	if err != nil {
		return fmt.Errorf("cannot initialize Git Flow: reading the configuration failed: %w", err)
	}
	if live != expectedCfg {
		return fmt.Errorf("cannot initialize Git Flow: the configuration changed after the dialog opened; review the repository and try again")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot initialize Git Flow: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot initialize Git Flow: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot initialize Git Flow: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if _, err := repo.PathHash("refs/heads/" + cfg.Main); err != nil {
		return fmt.Errorf("cannot initialize Git Flow: the production branch %s no longer exists; review the repository and try again", cfg.Main)
	}
	return repo.FlowInit(cfg)
}

// --- Start ---

// openFlowStartDialog opens the start dialog of kind with an empty name.
func (a *app) openFlowStartDialog(kind string) {
	st := gitFlowUI(a)
	cfg, _ := flowConfigOf(a)
	st.startOpen = true
	st.startKind = kind
	st.startName = ""
	st.startCfg = cfg
	st.submitClicked = false
}

// flowStartProblem says why the start draft cannot run, empty when it can:
// a verified initialized configuration, a non-empty name forming a legal
// branch name that no local branch carries yet, on a start point that exists.
func (a *app) flowStartProblem(st *gitFlowUIState, cfg git.FlowConfig) string {
	snap := a.session.Snapshot()
	if snap.FlowErr != nil {
		return "Cannot read the Git Flow configuration: " + snap.FlowErr.Error()
	}
	if !flowInitialized(snap.Flow) {
		return "Git Flow is not initialized in this repository."
	}
	base := flowBaseOf(cfg, st.startKind)
	if !flowLocalBranchExists(a, base) {
		return "The branch " + base + " does not exist as a local branch."
	}
	name := strings.TrimSpace(st.startName)
	if name == "" {
		return ""
	}
	full := flowPrefixOf(cfg, st.startKind) + name
	if p := flowInitBranchNameProblem(full); p != "" {
		return p
	}
	if flowLocalBranchExists(a, full) {
		return "A branch named " + full + " already exists"
	}
	return ""
}

// flowStartDialog is the modal starting a feature, release or hotfix: the
// prefix fixed ahead of the name field, the start point named below it. A
// failure of the start — local changes in the way — shows git's answer in
// the open dialog.
func (a *app) flowStartDialog(c *ui.Context) {
	p := a.pal
	st := gitFlowUI(a)
	if !st.startOpen {
		return
	}
	snap := a.session.Snapshot()
	rawCfg := snap.Flow
	if snap.FlowErr != nil || !flowInitialized(rawCfg) {
		rawCfg = st.startCfg
	}
	cfg := rawCfg.WithDefaults()
	kind := st.startKind
	title := "Start " + flowKindTitle(kind)
	prefix := flowPrefixOf(cfg, kind)
	base := flowBaseOf(cfg, kind)
	problem := a.flowStartProblem(st, cfg)
	dismissed, cancelled, confirmed := dialogFrame(c, p, "gitflow-start-modal", &st.startOpen, title, 440, func() {
		ui.Field(c, "Name:", func() {
			ui.Row(c.Key("gf-start-name-row")).Gap(0).AlignItems(ui.Center).Children(func() {
				ui.Text(c, prefix).Font("monospace").FontSize(12.5).TextColor(p.muted)
				ui.TextInput(c.Key("gf-start-name"), &st.startName).FillWidth().AutoFocus().Placeholder("name").Label(flowKindTitle(kind) + " name")
			})
		})
		ui.Text(c, "Starts from "+base+".").FontSize(11.5).TextColor(p.muted)
		if problem != "" {
			ui.Text(c, problem).FontSize(12).TextColor(p.danger).MaxWidth(404)
		}
		if err := a.session.ActionErr(); st.submitClicked && err != nil {
			ui.Text(c, err.Error()).FontSize(12).TextColor(p.danger).MaxWidth(404)
		}
	},
		dialogAction{key: "gf-start-cancel", text: "Cancel", label: "Cancel", disabled: st.submitClicked && a.session.Busy()},
		dialogAction{key: "gf-start-confirm", text: title, label: title, disabled: problem != "" || strings.TrimSpace(st.startName) == "" || a.session.Busy()})
	if cancelled || dismissed {
		a.closeGitFlowDialog()
	}
	if confirmed {
		a.submitFlowStart()
	}
}

// submitFlowStart captures the name on the UI thread with the configuration
// and repository state the user answered against, and starts the branch
// through the session's write path. The worker re-reads everything first.
func (a *app) submitFlowStart() {
	st := gitFlowUI(a)
	if a.session.Busy() {
		return
	}
	st.submitClicked = true
	kind := st.startKind
	name := strings.TrimSpace(st.startName)
	snap := a.session.Snapshot()
	flowErr := snap.FlowErr
	expectedCfg := snap.Flow
	expectedHead := snap.Status.Head
	expectedBranch := snap.Status.Branch
	a.session.doThen("Start "+flowKindTitle(kind), func(repo *git.Repo) error {
		return flowStartGuarded(repo, kind, name, expectedCfg, expectedHead, expectedBranch, flowErr)
	}, func(err error) {
		if err == nil {
			a.closeGitFlowDialog()
		}
	})
}

// flowStartGuarded re-validates the repository against the capture before
// creating anything: the raw configuration must still be initialized and
// identical to what the dialog saw, HEAD, the current branch and the absence
// of an operation must match, and the full branch name must still be free.
func flowStartGuarded(repo *git.Repo, kind, name string, expectedCfg git.FlowConfig, expectedHead, expectedBranch string, flowErr error) error {
	if flowErr != nil {
		return fmt.Errorf("cannot start the %s: reading the Git Flow configuration failed: %w", kind, flowErr)
	}
	if !flowInitialized(expectedCfg) {
		return fmt.Errorf("cannot start the %s: Git Flow is not initialized; review the repository and try again", kind)
	}
	live, err := repo.FlowConfig()
	if err != nil {
		return fmt.Errorf("cannot start the %s: reading the configuration failed: %w", kind, err)
	}
	if !flowInitialized(live) || live != expectedCfg {
		return fmt.Errorf("cannot start the %s: the Git Flow configuration changed after the dialog opened; review the repository and try again", kind)
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot start the %s: reading the repository state failed: %w", kind, err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot start the %s: a %s is in progress; finish or abort it first", kind, st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot start the %s: HEAD or the current branch changed after the dialog opened; review the repository and try again", kind)
	}
	_, err = repo.FlowStart(expectedCfg.WithDefaults(), kind, name)
	return err
}

// --- Finish ---

// flowBranchExpectation pairs one local branch name involved in a finish with
// the commit hash observed in the UI snapshot when the user clicked Finish.
// An empty oid means the branch was absent from the snapshot and must refuse
// before any mutating git command runs.
type flowBranchExpectation struct {
	name string
	oid  string
}

// openFlowFinishDialog opens the finish dialog of the branch: the checkboxes
// of a feature prefill from the remembered choices, the tag of a release or
// hotfix prefills with the version tag prefix ahead of the branch's bare
// name.
func (a *app) openFlowFinishDialog(kind, branch string) {
	st := gitFlowUI(a)
	rawCfg, _ := flowConfigOf(a)
	cfg := rawCfg.WithDefaults()
	st.finishOpen = true
	st.finishKind = kind
	st.finishBranch = branch
	st.finishCfg = rawCfg
	st.finishRebase = a.store.Sheet(store.FlowFinishFeatureRebase, false)
	st.finishNoFF = a.store.Sheet(store.FlowFinishFeatureNoFF, true)
	st.finishDelete = a.store.Sheet(store.FlowFinishFeatureDelete, true)
	st.finishBackMerge = true
	st.finishTag = ""
	st.finishMessage = ""
	if kind == "release" || kind == "hotfix" {
		st.finishTag = cfg.Tag + strings.TrimPrefix(branch, flowPrefixOf(cfg, kind))
	}
	st.submitClicked = false
}

// flowFinishProblem says why the finish draft cannot run, empty when it
// can: a verified initialized configuration, a legal tag no existing tag
// carries, and every branch the finish needs present as a local branch —
// the branch itself, develop for a feature, the production branch for a
// release or hotfix, and develop again for a back-merge.
func (a *app) flowFinishProblem(st *gitFlowUIState, cfg git.FlowConfig) string {
	snap := a.session.Snapshot()
	if snap.FlowErr != nil {
		return "Cannot read the Git Flow configuration: " + snap.FlowErr.Error()
	}
	if !flowInitialized(snap.Flow) {
		return "Git Flow is not initialized in this repository."
	}
	if !flowLocalBranchExists(a, st.finishBranch) {
		return "The branch " + st.finishBranch + " does not exist as a local branch."
	}
	cfg = cfg.WithDefaults()
	switch st.finishKind {
	case "feature":
		if !flowLocalBranchExists(a, cfg.Develop) {
			return "The development branch " + cfg.Develop + " does not exist as a local branch."
		}
	case "release", "hotfix":
		if !flowLocalBranchExists(a, cfg.Main) {
			return "The production branch " + cfg.Main + " does not exist as a local branch."
		}
		if st.finishBackMerge && !flowLocalBranchExists(a, cfg.Develop) {
			return "The development branch " + cfg.Develop + " does not exist as a local branch."
		}
		if tag := strings.TrimSpace(st.finishTag); tag != "" {
			if p := git.ValidateTagName(tag); p != "" {
				return p
			}
			for _, existing := range snap.Refs.Tags {
				if existing.Name == tag {
					return "A tag named " + tag + " already exists"
				}
			}
		}
	}
	return ""
}

// flowFinishDialog is the modal finishing a flow branch: it names the
// branch and lists the steps the finish performs as the checkboxes shape
// them, so the confirmation is exactly what the write runs. A conflict stop
// keeps the dialog open with the stopped error's explanation: which step
// stopped and which steps never ran.
func (a *app) flowFinishDialog(c *ui.Context) {
	p := a.pal
	st := gitFlowUI(a)
	if !st.finishOpen {
		return
	}
	snap := a.session.Snapshot()
	rawCfg := snap.Flow
	if snap.FlowErr != nil || !flowInitialized(rawCfg) {
		rawCfg = st.finishCfg
	}
	cfg := rawCfg.WithDefaults()
	kind := st.finishKind
	branch := st.finishBranch
	title := "Finish " + flowKindTitle(kind)
	problem := a.flowFinishProblem(st, cfg)

	steps := git.FlowFinishSteps(flowFinishOptionsOf(st, cfg))
	dismissed, cancelled, confirmed := dialogFrame(c, p, "gitflow-finish-modal", &st.finishOpen, title, 500, func() {
		ui.Field(c, "Branch:", func() {
			ui.Text(c, branch).Font("monospace").FontSize(12).TextColor(p.text)
		})
		if kind == "feature" {
			ui.Checkbox(c.Key("gf-finish-rebase"), &st.finishRebase, "Rebase onto "+cfg.Develop+" first").Label("Rebase onto " + cfg.Develop + " first")
			ui.Checkbox(c.Key("gf-finish-noff"), &st.finishNoFF, "Create a merge commit even when a fast-forward is possible").Label("Create a merge commit even when a fast-forward is possible")
			ui.Checkbox(c.Key("gf-finish-delete"), &st.finishDelete, "Delete "+branch+" after finishing").Label("Delete " + branch + " after finishing")
		} else {
			ui.Field(c, "Tag:", func() {
				ui.TextInput(c.Key("gf-finish-tag"), &st.finishTag).FillWidth().AutoFocus().Placeholder("No tag").Label("Tag")
			})
			ui.Text(c, "Empty creates no tag.").FontSize(11.5).TextColor(p.muted)
			ui.Field(c, "Tag message:", func() {
				ui.TextInput(c.Key("gf-finish-message"), &st.finishMessage).FillWidth().Placeholder("Optional: makes the tag annotated").Label("Tag message")
			})
			ui.Checkbox(c.Key("gf-finish-backmerge"), &st.finishBackMerge, "Merge "+cfg.Main+" back into "+cfg.Develop).Label("Merge " + cfg.Main + " back into " + cfg.Develop)
			ui.Checkbox(c.Key("gf-finish-delete"), &st.finishDelete, "Delete "+branch+" after finishing").Label("Delete " + branch + " after finishing")
		}
		ui.Text(c, "The finish performs these steps:").FontSize(11.5).TextColor(p.muted)
		for _, step := range steps {
			ui.Text(c, step).Font("monospace").FontSize(11.5).TextColor(p.muted)
		}
		if problem != "" {
			ui.Text(c, problem).FontSize(12).TextColor(p.danger).MaxWidth(464)
		}
		if err := a.session.ActionErr(); st.submitClicked && err != nil {
			ui.Text(c, err.Error()).FontSize(12).TextColor(p.danger).MaxWidth(464)
		}
	},
		dialogAction{key: "gf-finish-cancel", text: "Cancel", label: "Cancel", disabled: st.submitClicked && a.session.Busy()},
		dialogAction{key: "gf-finish-confirm", text: "Finish", label: "Finish", disabled: problem != "" || a.session.Busy()})
	if cancelled || dismissed {
		a.closeGitFlowDialog()
	}
	if confirmed {
		a.submitFlowFinish()
	}
}

// flowFinishOptionsOf builds the finish options the draft describes.
func flowFinishOptionsOf(st *gitFlowUIState, cfg git.FlowConfig) git.FlowFinishOptions {
	return git.FlowFinishOptions{
		Kind:      st.finishKind,
		Branch:    st.finishBranch,
		Main:      cfg.Main,
		Develop:   cfg.Develop,
		Tag:       strings.TrimSpace(st.finishTag),
		Message:   st.finishMessage,
		Rebase:    st.finishRebase,
		NoFF:      st.finishNoFF,
		Delete:    st.finishDelete,
		BackMerge: st.finishBackMerge,
	}
}

// submitFlowFinish captures the dialog's choices and the repository state
// on the UI thread — the exact commits the branches involved point at when
// the user clicks — remembers the feature checkboxes in the store, and
// finishes through the session's write path: the worker re-reads everything
// before touching the repository. A failed save of the choices surfaces as
// a toast and never holds the finish back.
func (a *app) submitFlowFinish() {
	st := gitFlowUI(a)
	if a.session.Busy() {
		return
	}
	st.submitClicked = true
	snap := a.session.Snapshot()
	flowErr := snap.FlowErr
	expectedCfg := snap.Flow
	cfg := expectedCfg.WithDefaults()
	o := flowFinishOptionsOf(st, cfg)
	if flowErr == nil && st.finishKind == "feature" {
		if err := a.store.SetSheets(map[string]bool{
			store.FlowFinishFeatureRebase: st.finishRebase,
			store.FlowFinishFeatureNoFF:   st.finishNoFF,
			store.FlowFinishFeatureDelete: st.finishDelete,
		}); err != nil {
			a.toast = "Cannot save settings: " + err.Error()
		}
	}
	expectedHead := snap.Status.Head
	expectedBranch := snap.Status.Branch
	// Every branch the finish touches is listed unconditionally in order, with
	// its observed commit hash (empty if absent from the snapshot): the worker
	// refuses before running any checkout, merge, tag, or delete whenever any
	// required branch is missing or moved.
	names := []string{o.Branch}
	if o.Kind == "feature" {
		names = append(names, o.Develop)
	} else {
		names = append(names, o.Main)
		if o.BackMerge {
			names = append(names, o.Develop)
		}
	}
	branchOID := func(name string) string {
		for _, br := range snap.Refs.Branches {
			if br.Name == name {
				return br.Hash
			}
		}
		return ""
	}
	branches := make([]flowBranchExpectation, 0, len(names))
	for _, name := range names {
		branches = append(branches, flowBranchExpectation{name: name, oid: branchOID(name)})
	}
	a.session.doThen("Finish "+flowKindTitle(o.Kind)+" "+o.Branch, func(repo *git.Repo) error {
		return flowFinishGuarded(repo, o, expectedCfg, expectedHead, expectedBranch, branches, flowErr)
	}, func(err error) {
		if err == nil {
			a.closeGitFlowDialog()
		}
	})
}

// flowFinishGuarded re-validates the repository against what the finish
// dialog captured before it merges, tags or deletes anything: the raw
// configuration must still be initialized and identical to what the click
// saw, HEAD and the current branch must match, no operation may be in
// progress, no uncommitted tracked changes may wait, every branch the finish
// involves must exist at its exact captured commit, and any requested tag
// must still be free.
func flowFinishGuarded(repo *git.Repo, o git.FlowFinishOptions, expectedCfg git.FlowConfig, expectedHead, expectedBranch string, branches []flowBranchExpectation, flowErr error) error {
	if flowErr != nil {
		return fmt.Errorf("cannot finish %s: reading the Git Flow configuration failed: %w", o.Branch, flowErr)
	}
	if !flowInitialized(expectedCfg) {
		return fmt.Errorf("cannot finish %s: Git Flow is not initialized; review the repository and try again", o.Branch)
	}
	live, err := repo.FlowConfig()
	if err != nil {
		return fmt.Errorf("cannot finish %s: reading the configuration failed: %w", o.Branch, err)
	}
	if !flowInitialized(live) || live != expectedCfg {
		return fmt.Errorf("cannot finish %s: the Git Flow configuration changed after the dialog opened; review the repository and try again", o.Branch)
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot finish %s: reading the repository state failed: %w", o.Branch, err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot finish %s: a %s is in progress; finish or abort it first", o.Branch, st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot finish %s: HEAD or the current branch changed after the dialog opened; review the repository and try again", o.Branch)
	}
	if quickRebaseHasTrackedLocalChanges(st) {
		return fmt.Errorf("cannot finish %s with uncommitted local changes; commit or stash them first", o.Branch)
	}
	for _, br := range branches {
		if br.oid == "" {
			return fmt.Errorf("cannot finish %s: the branch %s does not exist as a local branch; review the repository and try again", o.Branch, br.name)
		}
		liveOID, err := repo.PathHash("refs/heads/" + br.name)
		if err != nil {
			return fmt.Errorf("cannot finish %s: the branch %s no longer exists; review the repository and try again", o.Branch, br.name)
		}
		if liveOID != br.oid {
			return fmt.Errorf("cannot finish %s: the branch %s moved after the dialog opened; review the repository and try again", o.Branch, br.name)
		}
	}
	if o.Kind == "release" || o.Kind == "hotfix" {
		if tag := strings.TrimSpace(o.Tag); tag != "" {
			if _, err := repo.PathHash("refs/tags/" + tag); err == nil {
				return fmt.Errorf("cannot finish %s: a tag named %s already exists; review the repository and try again", o.Branch, tag)
			}
		}
	}
	return repo.FlowFinish(o)
}

// --- Deinitialize ---

// openFlowDeinitDialog opens the deinitialize confirmation.
func (a *app) openFlowDeinitDialog() {
	st := gitFlowUI(a)
	st.deinitOpen = true
	st.submitClicked = false
}

// flowDeinitDialog is the confirmation of Deinitialize Git Flow: it says
// exactly what goes — the configuration keys — and what stays — every
// branch. Nothing is destroyed, so the primary button is not destructive
// and Enter confirms it.
func (a *app) flowDeinitDialog(c *ui.Context) {
	p := a.pal
	st := gitFlowUI(a)
	if !st.deinitOpen {
		return
	}
	dismissed, cancelled, confirmed := dialogFrame(c, p, "gitflow-deinit-modal", &st.deinitOpen, "Deinitialize Git Flow?", 460, func() {
		ui.Text(c, "The branch names and prefixes are removed from this repository's Git config. No branches are deleted.").FontSize(13).TextColor(p.muted).MaxWidth(424)
		if err := a.session.ActionErr(); st.submitClicked && err != nil {
			ui.Text(c, err.Error()).FontSize(12).TextColor(p.danger).MaxWidth(424)
		}
	},
		dialogAction{key: "gf-deinit-cancel", text: "Cancel", label: "Cancel", disabled: st.submitClicked && a.session.Busy()},
		dialogAction{key: "gf-deinit-confirm", text: "Deinitialize", label: "Deinitialize", disabled: a.session.Busy(), autoFocus: true})
	if cancelled || dismissed {
		a.closeGitFlowDialog()
	}
	if confirmed {
		a.submitFlowDeinit()
	}
}

// submitFlowDeinit captures the configuration and repository state the user
// answered against and removes the configuration through the session's write
// path: keys or checkout state changed after the click refuse the removal.
func (a *app) submitFlowDeinit() {
	st := gitFlowUI(a)
	if a.session.Busy() {
		return
	}
	st.submitClicked = true
	snap := a.session.Snapshot()
	flowErr := snap.FlowErr
	expectedCfg := snap.Flow
	expectedHead := snap.Status.Head
	expectedBranch := snap.Status.Branch
	a.session.doThen("Deinitialize Git Flow", func(repo *git.Repo) error {
		return flowDeinitGuarded(repo, expectedCfg, expectedHead, expectedBranch, flowErr)
	}, func(err error) {
		if err == nil {
			a.closeGitFlowDialog()
		}
	})
}

// flowDeinitGuarded re-validates the repository against what the confirmation
// captured before unsetting the git-flow keys.
func flowDeinitGuarded(repo *git.Repo, expectedCfg git.FlowConfig, expectedHead, expectedBranch string, flowErr error) error {
	if flowErr != nil {
		return fmt.Errorf("cannot deinitialize Git Flow: reading the Git Flow configuration failed: %w", flowErr)
	}
	live, err := repo.FlowConfig()
	if err != nil {
		return fmt.Errorf("cannot deinitialize Git Flow: reading the configuration failed: %w", err)
	}
	if live != expectedCfg {
		return fmt.Errorf("cannot deinitialize Git Flow: the configuration changed after the dialog opened; review the repository and try again")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot deinitialize Git Flow: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot deinitialize Git Flow: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot deinitialize Git Flow: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	return repo.FlowDeinit()
}

// closeGitFlowDialog closes whichever Git Flow dialog is open and drops the
// draft with it, so a closed dialog can never submit.
func (a *app) closeGitFlowDialog() {
	st := gitFlowUI(a)
	*st = gitFlowUIState{repoGen: st.repoGen}
}

// gitFlowModals mounts the Git Flow dialogs beneath the sidebar: at most one
// of them is open at a time.
func (a *app) gitFlowModals(c *ui.Context) {
	a.flowInitDialog(c)
	a.flowStartDialog(c)
	a.flowFinishDialog(c)
	a.flowDeinitDialog(c)
}
