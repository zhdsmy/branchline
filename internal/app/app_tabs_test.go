package app

import (
	"reflect"
	"sort"
	"testing"
)

// appGlobalFields is the allow-list of application-wide state fields of
// app: everything the window, the store, the sessions' shared services and
// the test hooks need exactly once, however many repository tabs exist.
// app embeds repoUIState for the per-tab half of its state; a field added
// to app must land here deliberately, so an unlisted field fails the
// classification test below with the list it belongs to.
var appGlobalFields = map[string]bool{
	"activityOpen":         true,
	"activityWin":          true,
	"appFeatures":          true,
	"applyAppearanceFn":    true,
	"darkKnown":            true,
	"dialogOpen":           true,
	"dockMenuRev":          true,
	"dockMenuSink":         true,
	"githubHostURL":        true,
	"githubToken":          true,
	"githubTokenGen":       true,
	"lastDark":             true,
	"menubar":              true,
	"menubarAppFn":         true,
	"menubarEnabled":       true,
	"menubarRecentRepos":   true,
	"menubarReposRev":      true,
	"menubarRev":           true,
	"menubarSink":          true,
	"menuSetEnabledFn":     true,
	"openActivityWindowFn": true,
	"openRepoFn":           true,
	"openSettingsWindowFn": true,
	"pal":                  true,
	"postFn":               true,
	"secrets":              true,
	"session":              true,
	"settings":             true,
	"settingsOpen":         true,
	"settingsWin":          true,
	"spawnFn":              true,
	"store":                true,
	"themeGen":             true,
	"toast":                true,
	"updateFetchFn":        true,
	"updateNowFn":          true,
	"win":                  true,
}

// repoUIStateFields is the allow-list of the per-repository-tab fields of
// repoUIState: navigation, scrolling, sidebar folding, the three page
// states and the per-tab feature-state map. A field added to repoUIState
// must be listed here deliberately, so moving one back onto app fails the
// classification test either way round.
var repoUIStateFields = map[string]bool{
	"branchesCollapsed": true,
	"changesView":       true,
	"featureStates":     true,
	"forward":           true,
	"history":           true,
	"historyView":       true,
	"navScroll":         true,
	"pageScroll":        true,
	"refsView":          true,
	"remotesCollapsed":  true,
	"route":             true,
	"scrolled":          true,
	"selectedRepoID":    true,
	"tagsCollapsed":     true,
	"underTop":          true,
}

// TestAppFieldClassification walks the fields of app by reflection: every
// field must either be the embedded repoUIState — itself classified field
// by field — or be named in appGlobalFields. A new field not classified in
// either list fails here, because an application-wide field inside
// repoUIState would be switched away with its tab, and a per-tab field on
// app would leak across every tab switch.
func TestAppFieldClassification(t *testing.T) {
	appType := reflect.TypeFor[app]()
	var unclassified []string
	embedded := 0
	for i := range appType.NumField() {
		f := appType.Field(i)
		if f.Anonymous && f.Type == reflect.TypeFor[repoUIState]() {
			embedded++
			continue
		}
		if !appGlobalFields[f.Name] {
			unclassified = append(unclassified, f.Name)
		}
	}
	sort.Strings(unclassified)
	if embedded != 1 {
		t.Errorf("app embeds repoUIState %d times, want exactly 1", embedded)
	}
	if len(unclassified) > 0 {
		t.Errorf("app fields not classified as application-wide: %v; "+
			"either add the name to appGlobalFields when the state is shared by all tabs, "+
			"or move the field into repoUIState and repoUIStateFields when it belongs to one tab",
			unclassified)
	}
	// Every application-wide name must still exist: a rename drops the
	// entry's protection silently when the test is not updated with it.
	var stale []string
	for name := range appGlobalFields {
		if _, ok := appType.FieldByName(name); !ok {
			stale = append(stale, name)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("appGlobalFields names no app field: %v; keep the list in sync with the struct", stale)
	}

	repoType := reflect.TypeFor[repoUIState]()
	var repoUnclassified []string
	for i := range repoType.NumField() {
		name := repoType.Field(i).Name
		if !repoUIStateFields[name] {
			repoUnclassified = append(repoUnclassified, name)
		}
	}
	sort.Strings(repoUnclassified)
	if len(repoUnclassified) > 0 {
		t.Errorf("repoUIState fields not classified as per-tab: %v; "+
			"add the name to repoUIStateFields when the state belongs to one tab, "+
			"or move the field onto app and appGlobalFields when all tabs share it",
			repoUnclassified)
	}
	var repoStale []string
	for name := range repoUIStateFields {
		if _, ok := repoType.FieldByName(name); !ok {
			repoStale = append(repoStale, name)
		}
	}
	sort.Strings(repoStale)
	if len(repoStale) > 0 {
		t.Errorf("repoUIStateFields names no repoUIState field: %v; keep the list in sync with the struct", repoStale)
	}
}

// TestAppFeatureStateSameAppSameType checks that one app asking for one
// application-wide type twice gets the same pointer back and the
// constructor runs exactly once — the per-type memoization featureState
// gives per-tab states, at application scope.
func TestAppFeatureStateSameAppSameType(t *testing.T) {
	a := &app{}
	calls := 0
	newState := func() *featureStateTestAlpha {
		calls++
		return &featureStateTestAlpha{n: calls}
	}
	first := appFeatureState(a, newState)
	second := appFeatureState(a, newState)
	if first != second {
		t.Fatal("two appFeatureState calls for the same app and type returned different pointers")
	}
	if calls != 1 {
		t.Fatalf("constructor ran %d times, want exactly 1", calls)
	}
}

// TestAppFeatureStateSeparateApps checks that two apps each get their own
// application-wide state of one type, so writing through one app's pointer
// never reaches the other.
func TestAppFeatureStateSeparateApps(t *testing.T) {
	a := &app{}
	b := &app{}
	newState := func() *featureStateTestAlpha { return &featureStateTestAlpha{} }
	sa := appFeatureState(a, newState)
	sb := appFeatureState(b, newState)
	if sa == sb {
		t.Fatal("two apps share one application-wide state pointer")
	}
	sa.n = 42
	if sb.n != 0 {
		t.Fatalf("writing one app's state leaked into the other: got %d, want 0", sb.n)
	}
}

// TestFeatureStateSeesAppFeatureState pins the compatibility lookup: a type
// registered through appFeatureState is the same pointer when read through
// featureState, so callers written before the application-wide split keep
// observing the state production writes. Creating a state through
// featureState still stores it in the per-tab map only.
func TestFeatureStateSeesAppFeatureState(t *testing.T) {
	a := &app{}
	global := appFeatureState(a, func() *featureStateTestAlpha { return &featureStateTestAlpha{n: 9} })
	if got := featureState(a, func() *featureStateTestAlpha { return &featureStateTestAlpha{} }); got != global {
		t.Fatal("featureState did not resolve the application-wide state of the same type")
	}
	b := &app{}
	mine := featureState(b, func() *featureStateTestBeta { return &featureStateTestBeta{s: "tab"} })
	if got := appFeatureState(b, func() *featureStateTestBeta { return &featureStateTestBeta{} }); got == mine {
		t.Fatal("appFeatureState returned the per-tab state: the two scopes must stay distinct")
	}
	if got := featureState(b, func() *featureStateTestBeta { return &featureStateTestBeta{} }); got != mine {
		t.Fatal("featureState lost a state it created itself")
	}
}
