package app

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// postSite classifies one place handing a callback to a later turn of the
// UI thread: window callbacks belong to the whole window and must not reach
// one tab's state, tab callbacks belong to the tab they started in, infra is
// the tab machinery itself. allow names the tab state a window callback
// still reaches, each with its reason.
type postSite struct {
	class, why string
	allow      map[string]string
}

// postSiteHit is one post site found in the source.
type postSiteHit struct {
	key      string
	pos      token.Position
	callback ast.Expr // nil for postInTab, whose poster is taken, not called
}

// postSiteScan holds the sites and the declarations the window check follows.
type postSiteScan struct {
	sites     []postSiteHit
	methods   map[string]*ast.FuncDecl // *app methods
	funcs     map[string]*ast.FuncDecl // package functions
	accessors map[string]bool          // functions whose body calls featureState
}

// postSiteCall reports whether call is a post site, and its callback.
func postSiteCall(call *ast.CallExpr) (bool, ast.Expr) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false, nil
	}
	var cb ast.Expr
	if len(call.Args) > 0 {
		cb = call.Args[len(call.Args)-1]
	}
	name := sel.Sel.Name
	switch {
	case isIdent(sel.X, "a") && name == "post", name == "runOnMain", name == "OpenURLThen":
		return true, cb
	case isIdent(sel.X, "a") && name == "postInTab":
		return true, nil
	}
	inner, ok := sel.X.(*ast.SelectorExpr)
	return ok && isIdent(inner.X, "mygo") && inner.Sel.Name == "App" && strings.HasPrefix(name, "On"), cb
}

func isIdent(x ast.Expr, name string) bool {
	id, ok := x.(*ast.Ident)
	return ok && id.Name == name
}

func isFeatureStateFun(fun ast.Expr) bool {
	switch f := fun.(type) {
	case *ast.IndexExpr:
		fun = f.X
	case *ast.IndexListExpr:
		fun = f.X
	}
	return isIdent(fun, "featureState")
}

// scanPostSites finds every post site, keyed by file, enclosing function and
// position within it — never by line — and indexes the declarations.
func scanPostSites(fset *token.FileSet, files []*ast.File) *postSiteScan {
	sc := &postSiteScan{methods: map[string]*ast.FuncDecl{}, funcs: map[string]*ast.FuncDecl{}, accessors: map[string]bool{}}
	for _, f := range files {
		file := filepath.Base(fset.Position(f.Pos()).Filename)
		for _, decl := range f.Decls {
			owner := "var"
			if fd, ok := decl.(*ast.FuncDecl); ok {
				owner = fd.Name.Name
				if fd.Recv == nil {
					sc.funcs[owner] = fd
				} else if star, ok := fd.Recv.List[0].Type.(*ast.StarExpr); ok && isIdent(star.X, "app") {
					sc.methods[owner] = fd
				}
				ast.Inspect(fd, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && isFeatureStateFun(call.Fun) && owner != "featureState" {
						sc.accessors[owner] = true
					}
					return true
				})
			}
			n := 0
			ast.Inspect(decl, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok {
					if hit, cb := postSiteCall(call); hit {
						n++
						sc.sites = append(sc.sites, postSiteHit{fmt.Sprintf("%s %s#%d", file, owner, n), fset.Position(call.Pos()), cb})
					}
				}
				return true
			})
		}
	}
	return sc
}

// tabTouches lists the tab state a callback reaches — a.session, the
// repoUIState fields, featureState accessors — each with the chain of calls
// leading to it, following *app methods and package functions handed a
// three calls deep. A nested site's callback is left to its own row. Calls
// through an interface, a function value or a closure made outside the
// callback are invisible to it, so the tab state they reach goes unreported.
func (sc *postSiteScan) tabTouches(cb ast.Expr) []string {
	fields := map[string]bool{"session": true}
	typ := reflect.TypeFor[repoUIState]()
	for i := range typ.NumField() {
		fields[typ.Field(i).Name] = true
	}
	var out []string
	seen := map[string]bool{}
	var walk func(body ast.Node, chain string, depth int)
	walk = func(body ast.Node, chain string, depth int) {
		ast.Inspect(body, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.SelectorExpr:
				if isIdent(n.X, "a") && sc.methods[n.Sel.Name] == nil && fields[n.Sel.Name] {
					out = append(out, chain+"a."+n.Sel.Name)
				}
			case *ast.CallExpr:
				if hit, nested := postSiteCall(n); hit {
					for _, arg := range n.Args {
						if arg != nested {
							walk(arg, chain, depth)
						}
					}
					return false
				}
				if isFeatureStateFun(n.Fun) {
					out = append(out, chain+"featureState()")
					return true
				}
				var fd *ast.FuncDecl
				if f, ok := n.Fun.(*ast.SelectorExpr); ok && isIdent(f.X, "a") {
					fd = sc.methods[f.Sel.Name]
				} else if f, ok := n.Fun.(*ast.Ident); ok && slices.ContainsFunc(n.Args, func(x ast.Expr) bool { return isIdent(x, "a") }) {
					fd = sc.funcs[f.Name]
				}
				if fd == nil {
					return true
				}
				if name := fd.Name.Name; sc.accessors[name] {
					out = append(out, chain+name+"()")
				} else if depth < 3 && !seen[name] {
					seen[name] = true
					walk(fd.Body, chain+name+" → ", depth+1)
				}
			}
			return true
		})
	}
	switch f := cb.(type) {
	case *ast.FuncLit:
		walk(f.Body, "", 0)
	case *ast.SelectorExpr:
		if fd := sc.methods[f.Sel.Name]; fd != nil && isIdent(f.X, "a") {
			walk(fd.Body, f.Sel.Name+" → ", 0)
		}
	case *ast.Ident:
		if fd := sc.funcs[f.Name]; fd != nil {
			walk(fd.Body, f.Name+" → ", 0)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// checkPostSites compares the sites with the table and checks every window
// callback, returning one message per problem.
func checkPostSites(sc *postSiteScan, table map[string]postSite) []string {
	var problems []string
	found := map[string]bool{}
	for _, hit := range sc.sites {
		found[hit.key] = true
		at := fmt.Sprintf("%s:%d: %q", filepath.Base(hit.pos.Filename), hit.pos.Line, hit.key)
		row, ok := table[hit.key]
		switch {
		case !ok:
			problems = append(problems, at+": unclassified post site: in postSites write window or tab and the reason")
			continue
		case row.why == "" || !slices.Contains([]string{"window", "tab", "infra"}, row.class):
			problems = append(problems, at+": the row needs class window, tab or infra and a reason")
		}
		if row.class != "window" {
			continue
		}
		if hit.callback == nil {
			problems = append(problems, at+": a site taking the tab poster runs in its tab: the row cannot be window")
			continue
		}
		used := map[string]bool{}
		for _, touch := range sc.tabTouches(hit.callback) {
			state := touch[strings.LastIndex(touch, " ")+1:]
			if row.allow[state] != "" {
				used[state] = true
			} else {
				problems = append(problems, at+": window callback reaches tab state "+touch)
			}
		}
		for state := range row.allow {
			if !used[state] {
				problems = append(problems, at+": allow entry "+state+" matches nothing")
			}
		}
	}
	for key := range table {
		if !found[key] {
			problems = append(problems, fmt.Sprintf("postSites row %q names no post site in the code", key))
		}
	}
	slices.Sort(problems)
	return problems
}

// TestPostSitesClassified fails on any post site of the package missing
// from postSites, any row naming no site, and any window callback reaching
// tab state its row does not allow.
func TestPostSitesClassified(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		if !strings.HasSuffix(name, "_test.go") {
			f, err := parser.ParseFile(fset, name, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			files = append(files, f)
		}
	}
	for _, p := range checkPostSites(scanPostSites(fset, files), postSites) {
		t.Error(p)
	}
}

// TestPostSitesGuardSelfTest runs the same checks on a source string: an
// unclassified a.post, a window callback reading a.session, one reaching it
// two methods down, a tab poster's site classed window, and a row naming no
// site must all be reported.
func TestPostSitesGuardSelfTest(t *testing.T) {
	const src = `package app
type app struct{ session *int }
func (a *app) post(fn func()) {}
func (a *app) outer() { a.inner() }
func (a *app) inner() { _ = a.session }
func unclassified(a *app) { a.post(func() {}) }
func direct(a *app) { a.post(func() { _ = a.session }) }
func indirect(a *app) { a.post(func() { a.outer() }) }
func clean(a *app) { a.post(func() {}) }
func taken(a *app) { post := a.postInTab(); post(func() {}) }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "selftest.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	table := map[string]postSite{
		"selftest.go direct#1":   {"window", "test", nil},
		"selftest.go indirect#1": {"window", "test", nil},
		"selftest.go clean#1":    {"window", "test", nil},
		"selftest.go taken#1":    {"window", "test", nil},
		"selftest.go gone#1":     {"tab", "test", nil},
	}
	got := checkPostSites(scanPostSites(fset, []*ast.File{f}), table)
	want := []string{
		`selftest.go:6: "selftest.go unclassified#1": unclassified post site`,
		`selftest.go:7: "selftest.go direct#1": window callback reaches tab state a.session`,
		`selftest.go:8: "selftest.go indirect#1": window callback reaches tab state outer → inner → a.session`,
		`selftest.go:10: "selftest.go taken#1": a site taking the tab poster runs in its tab`,
		`postSites row "selftest.go gone#1" names no post site`,
	}
	if len(got) != len(want) {
		t.Fatalf("guard reported %d problems, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for _, w := range want {
		if !slices.ContainsFunc(got, func(p string) bool { return strings.HasPrefix(p, w) }) {
			t.Errorf("guard missed %q; reported:\n%s", w, strings.Join(got, "\n"))
		}
	}
}

// openInCurrentTab is the known problem of the repository-adding flows:
// the completion opens the repository in whichever tab is current when it
// arrives, not the tab the flow started in.
var openInCurrentTab = map[string]string{
	"a.session":        "opens the repository in the tab current at completion, not the tab the flow started in",
	"a.route":          "openRepo resets the navigation of that same current tab",
	"a.history":        "openRepo resets the navigation of that same current tab",
	"a.forward":        "openRepo resets the navigation of that same current tab",
	"a.selectedRepoID": "openRepo resets the navigation of that same current tab",
}

// foregroundEvents is the known problem of the foreground events: the
// window's foreground flag lives in the active tab's auto-refresh state.
var foregroundEvents = map[string]string{
	"autoRefresh()": "the window's foreground flag is stored per tab and only the active tab's changes",
	"a.session":     "becoming active checks the tab on screen, as intended",
	"a.changesView": "the check of the tab on screen refreshes its Changes page",
	"a.historyView": "the check of the tab on screen refreshes its History page",
}

// postSites classifies every post site of the package. Keys are file,
// enclosing function and the site's position within it.
var postSites = map[string]postSite{
	"app.go Run#1":                                     {"window", "quit closes the window's sync dialogs", nil},
	"app.go Run#2":                                     {"window", "activation shows the main window", nil},
	"app.go Run#3":                                     {"window", "a second instance shows the main window", nil},
	"app.go Run#4":                                     {"window", "closing the last window quits", nil},
	"app.go Run#5":                                     {"window", "deep links go to the window-level router", nil},
	"app.go openRepo#1":                                {"infra", "defers a cross-tab switch until the swap ends", nil},
	"app_tabs.go newRepoTab#1":                         {"infra", "the session's own poster: every completion runs in its tab", nil},
	"app_tabs.go postInTab#1":                          {"infra", "the tab poster itself", nil},
	"auto_refresh.go autoRefreshTickLoop#1":            {"tab", "the clock ticks the tab on screen only; hidden tabs refresh when shown", nil},
	"auto_refresh.go runAutoRefreshWatch#1":            {"tab", "the watch's end writes the captured tab's state", nil},
	"auto_refresh.go runAutoRefreshWatch#2":            {"tab", "a change hint marks the captured state only while it is the current tab's; a hidden tab's hint is dropped", nil},
	"auto_refresh.go startAutoRefresh#1":               {"window", "becoming active", foregroundEvents},
	"auto_refresh.go startAutoRefresh#2":               {"window", "resigning active", foregroundEvents},
	"auto_refresh.go startAutoRefresh#3":               {"window", "quit", map[string]string{"autoRefresh()": "stops only the active tab's file watch; other tabs' watches run until exit"}},
	"auto_refresh.go startAutoRefreshCheck#1":          {"tab", "the check result belongs to the tab it ran for", nil},
	"github_token.go loadGitHubToken#1":                {"window", "the token is shared by every tab", nil},
	"github_token.go removeGitHubToken#1":              {"window", "Settings window token state", nil},
	"github_token.go saveGitHubToken#1":                {"window", "Settings window token state", nil},
	"open_editor.go openInEditor#1":                    {"window", "toast only", nil},
	"open_editor.go openInEditor#2":                    {"window", "toast only", nil},
	"open_editor.go scanGeneralEditors#1":              {"window", "Settings editor list", nil},
	"open_terminal.go openInTerminal#1":                {"window", "toast only", nil},
	"open_terminal.go openInTerminal#2":                {"window", "toast only", nil},
	"open_terminal.go openInTerminal#3":                {"window", "toast only", nil},
	"ui_askpass.go wait#1":                             {"window", "wakes the UI thread for a credential prompt", nil},
	"ui_clone.go pickParentFolder#1":                   {"tab", "the picked folder fills the starting tab's worktree dialog or a window dialog", nil},
	"ui_clone.go runClone#1":                           {"window", "clone dialog state", openInCurrentTab},
	"ui_clone.go runCloneSSH#1":                        {"window", "clone dialog state", openInCurrentTab},
	"ui_external_diff.go externalDiffUI#1":             {"window", "sweeps the window's snapshot folder", nil},
	"ui_external_diff.go openExternalDiff#1":           {"window", "toast only; the repository was captured at the click", nil},
	"ui_merge_tool.go runMergeTool#1":                  {"window", "lifts the running mark of the window's merge tool state", nil},
	"ui_merge_tool.go runMergeTool#2":                  {"window", "toast only", nil},
	"ui_merge_tool.go runMergeTool#3":                  {"tab", "keeps the result in the window's state; the direct write back runs in the starting tab through inTab", nil},
	"ui_new_repo.go initNewRepoHere#1":                 {"window", "Add Repository notice", openInCurrentTab},
	"ui_new_repo.go runNewRepo#1":                      {"window", "New Repository dialog state", openInCurrentTab},
	"ui_open_file.go startOpenFile#1":                  {"window", "toast only", nil},
	"ui_open_file.go startOpenFile#2":                  {"window", "window picker state and toast", nil},
	"ui_open_file.go startOpenFile#3":                  {"window", "window picker state", nil},
	"ui_open_file.go startOpenFile#4":                  {"window", "Quick Look of a file path", nil},
	"ui_open_file.go startOpenFile#5":                  {"window", "opens a file path", nil},
	"ui_patch_apply.go startPatchCheck#1":              {"tab", "the starting tab's Apply Patch dialog", nil},
	"ui_patch_apply.go startPatchPicking#1":            {"tab", "the starting tab's Apply Patch dialog", nil},
	"ui_patch_export.go exportPatchReader#1":           {"tab", "toast of the starting tab's export", nil},
	"ui_patch_export.go startPatchExport#1":            {"tab", "exports the starting tab's selection", nil},
	"ui_remote_edit.go deleteRemoteEditCopy#1":         {"window", "window remote-edit entries", nil},
	"ui_remote_edit.go discardRemoteEdit#1":            {"window", "window remote-edit entries", nil},
	"ui_remote_edit.go discardRemoteEdit#2":            {"window", "window remote-edit entries", nil},
	"ui_remote_edit.go openRemoteEdit#1":               {"tab", "opens the copy in the starting tab; the window entry stays downloading when that tab closes first", nil},
	"ui_remote_web.go remoteWebFrame#1":                {"window", "native browser callback", map[string]string{"a.session": "a browser failure after a tab switch lands in the tab on screen"}},
	"ui_repo_drop.go repoDropTarget#1":                 {"window", "toast only", nil},
	"ui_repo_settings.go submitRepoSettings#1":         {"tab", "the starting tab's repository settings", nil},
	"ui_repos.go addLocalRepoAt#1":                     {"window", "Add Local notice", openInCurrentTab},
	"ui_repos.go checkSSHForm#1":                       {"window", "Add SSH form", openInCurrentTab},
	"ui_scan_repos.go scanReposAdd#1":                  {"window", "scan dialog progress", nil},
	"ui_scan_repos.go scanReposAdd#2":                  {"window", "scan dialog adds to the repository list", nil},
	"ui_scan_repos.go scanReposPickFolder#1":           {"window", "scan dialog folder", nil},
	"ui_scan_repos.go scanReposStartScan#1":            {"window", "scan dialog results", nil},
	"ui_settings_commit_git.go saveGitSettings#1":      {"window", "Settings validation error", nil},
	"ui_settings_commit_git.go saveGitSettings#2":      {"window", "saves and rebuilds every tab's executor", nil},
	"ui_settings_commit_git.go saveGitSettings#3":      {"window", "Settings identity write result", nil},
	"ui_settings_commit_git.go startGitSettingsLoad#1": {"window", "Settings identity read", nil},
	"ui_settings_diff.go chooseCustomToolPath#1":       {"window", "Settings diff tool path", nil},
	"ui_settings_ssh_keys.go generateSSHKey#1":         {"window", "Settings key list; saving rebuilds every tab's executor", nil},
	"ui_settings_ssh_keys.go openExistingSSHKey#1":     {"window", "Settings key list; saving rebuilds every tab's executor", nil},
	"ui_ssh_browse.go sshBrowseLoad#1":                 {"window", "SSH browser dialog", nil},
	"ui_ssh_browse.go sshHostsRead#1":                  {"window", "SSH host list", nil},
	"ui_ssh_browse.go sshHostsResolveStart#1":          {"window", "SSH host list", nil},
	"ui_stash_manage.go startStashPatchExport#1":       {"tab", "exports the starting tab's stash", nil},
	"update_check.go startUpdateCheck#1":               {"window", "update check state", nil},
	"update_check.go startUpdateChecks#1":              {"window", "quit stops the update clock", nil},
	"update_check.go startUpdateChecks#2":              {"window", "the update clock", nil},
}
