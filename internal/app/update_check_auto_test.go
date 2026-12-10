package app

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// pinUpdateClock fixes the app's update check clock at a mutable moment the
// test advances by hand.
func pinUpdateClock(h *testHarness, start time.Time) *time.Time {
	now := new(time.Time)
	*now = start
	h.app.updateNowFn = func() time.Time { return *now }
	return now
}

var updateCheckT0 = time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)

// The scheduling rule in isolation: disabled never checks, never-checked
// always does, inside twenty-four hours does not, at or past them does.
func TestUpdateCheckDueRule(t *testing.T) {
	last := updateCheckT0
	cases := []struct {
		name     string
		now      time.Time
		last     time.Time
		disabled bool
		want     bool
	}{
		{"never checked", updateCheckT0, time.Time{}, false, true},
		{"disabled never checked", updateCheckT0, time.Time{}, true, false},
		{"disabled past interval", updateCheckT0.Add(48 * time.Hour), last, true, false},
		{"one hour ago", last.Add(time.Hour), last, false, false},
		{"just under a day", last.Add(24*time.Hour - time.Minute), last, false, false},
		{"exactly a day", last.Add(24 * time.Hour), last, false, true},
		{"past a day", last.Add(25 * time.Hour), last, false, true},
		{"clock jumped back", last.Add(-time.Hour), last, false, false},
	}
	for _, tc := range cases {
		if got := updateCheckDue(tc.now, tc.last, tc.disabled); got != tc.want {
			t.Errorf("%s: updateCheckDue() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// autoUpdateFixture is the harness of the automatic check tests: the clock
// pinned, the app's fetch pointed at the fixture server.
func autoUpdateFixture(t *testing.T, status int, body string) (*testHarness, *time.Time, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := releasesFixtureServer(t, status, body, &hits)
	h := newTestApp(t)
	installUpdateFetch(h, srv.URL)
	now := pinUpdateClock(h, updateCheckT0)
	return h, now, &hits
}

// With the setting on and no check on record, one tick starts exactly one
// check: the prompt for the newer pre-release shows the version line, and
// the store records both the check time and the announced version.
func TestUpdateCheckAutoPromptsOnce(t *testing.T) {
	h, _, hits := autoUpdateFixture(t, http.StatusOK, alpha10ReleaseJSON)

	updateCheckTick(h.app)
	h.drain()
	if got := hits.Load(); got != 1 {
		t.Fatalf("the server saw %d requests after one due tick, want 1", got)
	}
	h.ui.Frame()
	for _, want := range []string{
		"Branchline 0.2.0-alpha.10 is available. You have " + releaseVersion + ".",
		"This is a pre-release.",
	} {
		if !h.ui.HasText(want) {
			t.Fatalf("automatic prompt missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	checkedAt, notified := h.store.UpdateCheck()
	if !checkedAt.Equal(updateCheckT0) {
		t.Fatalf("check time = %v, want the pinned clock %v", checkedAt, updateCheckT0)
	}
	if notified != "0.2.0-alpha.10" {
		t.Fatalf("announced version = %q, want 0.2.0-alpha.10 once the prompt showed", notified)
	}

	// Later closes the prompt; the same version never prompts again, even
	// with the next day's check finding it once more.
	mustClick(t, h, "Later")
	h.ui.Frame()
	if updateCheckStateOf(h.app).open {
		t.Fatal("the prompt stayed open after Later")
	}
}

// The same version the automatic prompt already announced never prompts a
// second time: the next day's check runs — the time moves — but silence
// answers it.
func TestUpdateCheckAutoSameVersionNeverReprompts(t *testing.T) {
	h, now, hits := autoUpdateFixture(t, http.StatusOK, alpha10ReleaseJSON)

	updateCheckTick(h.app)
	h.drain()
	h.ui.Frame()
	if !h.ui.HasText("Branchline 0.2.0-alpha.10 is available. You have " + releaseVersion + ".") {
		t.Fatalf("fixture: the first prompt did not show; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Later")
	h.ui.Frame()

	*now = now.Add(25 * time.Hour)
	updateCheckTick(h.app)
	h.drain()
	if got := hits.Load(); got != 2 {
		t.Fatalf("the server saw %d requests after the second due tick, want 2", got)
	}
	for i := 0; i < 3; i++ {
		h.ui.Frame()
	}
	st := updateCheckStateOf(h.app)
	if st.open {
		t.Fatalf("the same version prompted again; texts=%q", h.ui.Texts())
	}
}

// Within twenty-four hours of the last check no new one starts; at and past
// them one does.
func TestUpdateCheckAutoRespectsTheInterval(t *testing.T) {
	h, now, hits := autoUpdateFixture(t, http.StatusOK, alpha10ReleaseJSON)

	updateCheckTick(h.app)
	h.drain()
	h.ui.Frame()
	mustClick(t, h, "Later")
	h.ui.Frame()
	if got := hits.Load(); got != 1 {
		t.Fatalf("fixture: the first check sent %d requests, want 1", got)
	}

	*now = now.Add(23 * time.Hour)
	updateCheckTick(h.app)
	if ran := h.queue.Drain(t); ran != 0 {
		t.Fatalf("a tick inside the interval posted %d callback(s), want 0 — no check started", ran)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("a check started inside the interval: %d requests", got)
	}

	*now = now.Add(2 * time.Hour)
	updateCheckTick(h.app)
	h.drain()
	if got := hits.Load(); got != 2 {
		t.Fatalf("past the interval the tick sent %d requests total, want 2", got)
	}
}

// Automatic checking off means no request at all, whatever the schedule
// says — and the setting is re-read before every check: switching it off
// after the first check stops the next one.
func TestUpdateCheckAutoDisabledSendsNothing(t *testing.T) {
	h, now, hits := autoUpdateFixture(t, http.StatusOK, alpha10ReleaseJSON)

	prefs := h.store.Settings()
	prefs.DisableUpdateCheck = true
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("disable automatic checking: %v", err)
	}
	updateCheckTick(h.app)
	if ran := h.queue.Drain(t); ran != 0 {
		t.Fatalf("a tick with checking disabled posted %d callback(s), want 0", ran)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("disabled automatic checking sent %d requests, want none", got)
	}

	// Re-enabled, the very next tick checks at once: nothing was ever on
	// record, and the setting is read fresh each time.
	prefs = h.store.Settings()
	prefs.DisableUpdateCheck = false
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("re-enable automatic checking: %v", err)
	}
	updateCheckTick(h.app)
	h.drain()
	if got := hits.Load(); got != 1 {
		t.Fatalf("re-enabled automatic checking sent %d requests, want 1", got)
	}
	h.ui.Frame()
	mustClick(t, h, "Later")
	h.ui.Frame()

	// Switch it off again past the first check: the next due tick sends
	// nothing even though a day has passed.
	prefs = h.store.Settings()
	prefs.DisableUpdateCheck = true
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("disable automatic checking again: %v", err)
	}
	*now = now.Add(48 * time.Hour)
	updateCheckTick(h.app)
	if ran := h.queue.Drain(t); ran != 0 {
		t.Fatalf("the disabled re-check posted %d callback(s), want 0", ran)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("checking re-disabled after the first check sent %d requests total, want 1", got)
	}
}

// A prompt earned while another dialog is open waits for it to close: the
// version is pending, nothing shows on top, and the frame after the other
// dialog leaves brings the prompt.
func TestUpdateCheckAutoDefersBehindOpenDialogs(t *testing.T) {
	repo := newGitRepo(t, "update-defer")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h, _, _ := autoUpdateFixture(t, http.StatusOK, alpha10ReleaseJSON)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// The New Repository dialog stands in for any dialog of the window.
	clickMenuItem(t, rig, menuIDNewRepository)
	h.ui.Frame()
	if !h.app.dialogOpen {
		t.Fatal("fixture: the New Repository dialog does not count as an open dialog")
	}

	updateCheckTick(h.app)
	h.drain()
	for i := 0; i < 3; i++ {
		h.ui.Frame()
	}
	st := updateCheckStateOf(h.app)
	if st.open {
		t.Fatal("the automatic prompt opened on top of another dialog")
	}
	if st.pendingVersion != "0.2.0-alpha.10" {
		t.Fatalf("pending version = %q, want the newer release remembered for later", st.pendingVersion)
	}
	if h.ui.HasText("Branchline 0.2.0-alpha.10 is available. You have " + releaseVersion + ".") {
		t.Fatal("the prompt text is visible while the other dialog is open")
	}

	// The other dialog closes through its real Cancel button: the prompt takes its place.
	mustClick(t, h, "Cancel")
	h.ui.Frame()
	if !h.ui.HasText("Branchline 0.2.0-alpha.10 is available. You have " + releaseVersion + ".") {
		t.Fatalf("the deferred prompt did not show after the dialog closed; texts=%q", h.ui.Texts())
	}
	if st.pendingVersion != "" {
		t.Fatal("the pending version survived the prompt it became")
	}
}

// Up-to-date and failed automatic checks are silent: no dialog, nothing
// pending — but both record their check time, because the check did run.
func TestUpdateCheckAutoSilentWhenLatestOrFailed(t *testing.T) {
	latestJSON := `[
	 {"tag_name":"v` + releaseVersion + `","html_url":"https://github.com/zhdsmy/branchline/releases/tag/v` + releaseVersion + `","draft":false,"prerelease":true}
	]`
	for name, fixture := range map[string]struct {
		status int
		body   string
	}{
		"latest":  {http.StatusOK, latestJSON},
		"failure": {http.StatusForbidden, `{"message":"API rate limit exceeded"}`},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, hits := autoUpdateFixture(t, fixture.status, fixture.body)

			updateCheckTick(h.app)
			h.drain()
			if got := hits.Load(); got != 1 {
				t.Fatalf("the server saw %d requests, want 1", got)
			}
			for i := 0; i < 3; i++ {
				h.ui.Frame()
			}
			st := updateCheckStateOf(h.app)
			if st.open {
				t.Fatalf("a %s automatic check opened the dialog; texts=%q", name, h.ui.Texts())
			}
			if st.pendingVersion != "" {
				t.Fatalf("a %s automatic check left %q pending", name, st.pendingVersion)
			}
			checkedAt, _ := h.store.UpdateCheck()
			if !checkedAt.Equal(updateCheckT0) {
				t.Fatalf("a %s check recorded time %v, want the pinned clock %v", name, checkedAt, updateCheckT0)
			}
		})
	}
}

// The manual check shares the bookkeeping: checking by hand today makes the
// automatic one unnecessary until tomorrow, exactly as a check the app ran
// itself would.
func TestUpdateCheckManualCountsTowardTheDailyBudget(t *testing.T) {
	h, now, hits := autoUpdateFixture(t, http.StatusOK, alpha10ReleaseJSON)
	rig := installMenuBar(h)

	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.drain()
	mustClick(t, h, "Later")
	h.ui.Frame()
	if got := hits.Load(); got != 1 {
		t.Fatalf("fixture: the manual check sent %d requests, want 1", got)
	}

	// Hours later the automatic tick finds the manual check on record and
	// sends nothing; the day after, it checks.
	*now = now.Add(5 * time.Hour)
	updateCheckTick(h.app)
	if ran := h.queue.Drain(t); ran != 0 {
		t.Fatalf("the tick hours after a manual check posted %d callback(s), want 0", ran)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("the manual check did not count toward the daily budget: %d requests", got)
	}
	*now = now.Add(20 * time.Hour)
	updateCheckTick(h.app)
	h.drain()
	if got := hits.Load(); got != 2 {
		t.Fatalf("the day after, the tick sent %d requests total, want 2", got)
	}
}

// A store that predates the feature — nothing on record, the setting never
// written — checks on the first tick: automatic checking defaults on.
func TestUpdateCheckAutoDefaultsOnForOldStores(t *testing.T) {
	h, _, hits := autoUpdateFixture(t, http.StatusOK, alpha10ReleaseJSON)
	if h.store.Settings().DisableUpdateCheck {
		t.Fatal("fixture: a fresh store reads automatic checking off")
	}
	checkedAt, _ := h.store.UpdateCheck()
	if !checkedAt.IsZero() {
		t.Fatal("fixture: a fresh store carries a check time")
	}
	updateCheckTick(h.app)
	h.drain()
	if got := hits.Load(); got != 1 {
		t.Fatalf("the first tick of a fresh store sent %d requests, want 1", got)
	}
}

// Leaving a manual check's result dialog open across a day boundary does not
// let the next automatic check overwrite it: the open dialog stays intact,
// and the newer release prompts only after the user closes it.
func TestUpdateCheckAutoDoesNotOverwriteOpenManualDialog(t *testing.T) {
	var body atomic.Value
	body.Store(`[{"tag_name":"v` + releaseVersion + `","html_url":"https://github.com/zhdsmy/branchline/releases/tag/v` + releaseVersion + `","draft":false,"prerelease":true}]`)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body.Load().(string)))
	}))
	t.Cleanup(srv.Close)

	h := newTestApp(t)
	rig := installMenuBar(h)
	installUpdateFetch(h, srv.URL)
	now := pinUpdateClock(h, updateCheckT0)

	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.drain()
	if !h.ui.HasText("Branchline " + releaseVersion + " is the latest version.") {
		t.Fatalf("fixture: manual latest dialog missing; texts=%q", h.ui.Texts())
	}

	// A day passes with the manual dialog still open, and a newer release is
	// published; the automatic tick completes silently without replacing it.
	body.Store(alpha10ReleaseJSON)
	*now = now.Add(25 * time.Hour)
	updateCheckTick(h.app)
	h.drain()
	h.ui.Frame()
	if got := hits.Load(); got != 2 {
		t.Fatalf("server saw %d requests, want 2", got)
	}
	if !h.ui.HasText("Branchline " + releaseVersion + " is the latest version.") {
		t.Fatalf("automatic check overwrote open manual dialog; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Branchline 0.2.0-alpha.10 is available. You have " + releaseVersion + ".") {
		t.Fatalf("automatic prompt replaced open manual dialog; texts=%q", h.ui.Texts())
	}

	// Dismissing the manual dialog lets the pending newer release prompt.
	mustClick(t, h, "OK")
	h.ui.Frame()
	if !h.ui.HasText("Branchline 0.2.0-alpha.10 is available. You have " + releaseVersion + ".") {
		t.Fatalf("pending automatic prompt did not appear after closing manual dialog; texts=%q", h.ui.Texts())
	}
}
