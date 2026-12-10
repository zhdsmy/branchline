package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/update"
)

// installUpdateFetch points the app's update check at the httptest server:
// the real network request code runs end to end against it.
func installUpdateFetch(h *testHarness, base string) {
	h.app.updateFetchFn = func(ctx context.Context) (*update.Release, error) {
		return update.Latest(ctx, base, releaseVersion)
	}
}

// blockingUpdateFetch replaces the app's update fetch with one that waits
// for release or cancellation, so a test controls exactly when the request
// ends. The returned cancelObserved reports whether the fetch's context was
// canceled underneath it. Tests close the release channel in their cleanup
// so a worker never outlives the test, and never close it manually: the
// cancellation assertions are deterministic only while release stays shut.
func blockingUpdateFetch(h *testHarness) (release chan struct{}, cancelObserved *atomic.Bool) {
	release = make(chan struct{})
	observed := &atomic.Bool{}
	h.app.updateFetchFn = func(ctx context.Context) (*update.Release, error) {
		select {
		case <-release:
			return nil, nil
		case <-ctx.Done():
			observed.Store(true)
			return nil, ctx.Err()
		}
	}
	h.t.Cleanup(func() { close(release) })
	return release, observed
}

func releasesFixtureServer(t *testing.T, status int, body string, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

const alpha10ReleaseJSON = `[
 {"tag_name":"v0.2.0-alpha.10","html_url":"https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.10","draft":false,"prerelease":true},
 {"tag_name":"v0.2.0-alpha.3","html_url":"https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.3","draft":false,"prerelease":true}
]`

// Choosing Check for Updates… from the application menu opens the dialog in
// its checking state and sends exactly one request; when the answer names a
// newer pre-release the same dialog shows the version line, the pre-release
// note and the two buttons, and Open Download Page opens the release's page
// and closes the dialog. The completed check records its time.
func TestUpdateCheckManualAvailablePrerelease(t *testing.T) {
	var hits atomic.Int32
	srv := releasesFixtureServer(t, http.StatusOK, alpha10ReleaseJSON, &hits)

	h := newTestApp(t)
	rig := installMenuBar(h)
	installUpdateFetch(h, srv.URL)
	var opened []string
	setRemoteWebOpener(h.app, func(url string) error {
		opened = append(opened, url)
		return nil
	})

	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.ui.Frame()
	for _, want := range []string{"Check for Updates", "Checking for updates…", "Cancel"} {
		if !h.ui.HasText(want) {
			t.Fatalf("checking dialog missing %q; texts=%q", want, h.ui.Texts())
		}
	}

	h.drain()
	for _, want := range []string{
		"Branchline 0.2.0-alpha.10 is available. You have " + releaseVersion + ".",
		"This is a pre-release.",
		"Later",
		"Open Download Page",
	} {
		if !h.ui.HasText(want) {
			t.Fatalf("available dialog missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("the server saw %d requests, want exactly 1", got)
	}
	if h.ui.HasText("v0.2.0-alpha.10") {
		t.Fatal("the dialog spells the version with a leading v; it must not")
	}
	checkedAt, _ := h.store.UpdateCheck()
	if checkedAt.IsZero() {
		t.Fatal("the completed check recorded no check time")
	}

	mustClick(t, h, "Open Download Page")
	h.ui.Frame()
	if len(opened) != 1 || opened[0] != "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.10" {
		t.Fatalf("Open Download Page opened %v, want the release's page once", opened)
	}
	st := updateCheckStateOf(h.app)
	if st.open {
		t.Fatal("the dialog stayed open after Open Download Page")
	}
}

// A newer finished release shows no pre-release line, and Later closes the
// dialog without opening anything.
func TestUpdateCheckManualStableReleaseLater(t *testing.T) {
	var hits atomic.Int32
	srv := releasesFixtureServer(t, http.StatusOK, `[
	 {"tag_name":"v0.3.0","html_url":"https://github.com/zhdsmy/branchline/releases/tag/v0.3.0","draft":false,"prerelease":false}
	]`, &hits)

	h := newTestApp(t)
	rig := installMenuBar(h)
	installUpdateFetch(h, srv.URL)
	var opened []string
	setRemoteWebOpener(h.app, func(url string) error {
		opened = append(opened, url)
		return nil
	})

	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.drain()
	if !h.ui.HasText("Branchline 0.3.0 is available. You have " + releaseVersion + ".") {
		t.Fatalf("available dialog missing the stable version line; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("This is a pre-release.") {
		t.Fatalf("a finished release shows the pre-release line; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Later")
	h.ui.Frame()
	if updateCheckStateOf(h.app).open {
		t.Fatal("the dialog stayed open after Later")
	}
	if len(opened) != 0 {
		t.Fatalf("Later opened %v, want nothing", opened)
	}
}

// Nothing newer published answers the user is current: the version line
// without a leading v and a single OK button.
func TestUpdateCheckManualAlreadyLatest(t *testing.T) {
	var hits atomic.Int32
	srv := releasesFixtureServer(t, http.StatusOK, `[
	 {"tag_name":"v`+releaseVersion+`","html_url":"https://github.com/zhdsmy/branchline/releases/tag/v`+releaseVersion+`","draft":false,"prerelease":true},
	 {"tag_name":"v0.2.0-alpha.2","html_url":"https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.2","draft":false,"prerelease":true}
	]`, &hits)

	h := newTestApp(t)
	rig := installMenuBar(h)
	installUpdateFetch(h, srv.URL)

	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.drain()
	if !h.ui.HasText("Branchline " + releaseVersion + " is the latest version.") {
		t.Fatalf("latest dialog missing its line; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("This is a pre-release.") {
		t.Fatal("the latest dialog shows the pre-release line")
	}
	mustClick(t, h, "OK")
	h.ui.Frame()
	if updateCheckStateOf(h.app).open {
		t.Fatal("the dialog stayed open after OK")
	}
}

// A failed check answers in the same dialog: the failure line, the error's
// own text below it, one OK button — and the check time still records,
// because the check did run.
func TestUpdateCheckManualFailure(t *testing.T) {
	var hits atomic.Int32
	srv := releasesFixtureServer(t, http.StatusForbidden, `{"message":"API rate limit exceeded"}`, &hits)

	h := newTestApp(t)
	rig := installMenuBar(h)
	installUpdateFetch(h, srv.URL)

	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.drain()
	if !h.ui.HasText("Could not check for updates.") {
		t.Fatalf("failure dialog missing its line; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("GitHub returned 403 Forbidden") {
		t.Fatalf("failure dialog missing the error text; texts=%q", h.ui.Texts())
	}
	checkedAt, _ := h.store.UpdateCheck()
	if checkedAt.IsZero() {
		t.Fatal("a failed check recorded no check time; completed means completed")
	}
	mustClick(t, h, "OK")
	h.ui.Frame()
	if updateCheckStateOf(h.app).open {
		t.Fatal("the dialog stayed open after OK")
	}
}

// Cancel while the request is in flight closes the dialog and cancels the
// request: the late completion applies nothing — no result fills the closed
// dialog and no check time records, because the check never completed.
func TestUpdateCheckCancelStopsTheRequest(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)
	_, cancelObserved := blockingUpdateFetch(h)

	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.ui.Frame()
	if !h.ui.HasText("Checking for updates…") {
		t.Fatalf("checking dialog missing; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Cancel")
	h.ui.Frame()
	st := updateCheckStateOf(h.app)
	if st.open {
		t.Fatal("the dialog stayed open after Cancel")
	}
	if st.checking {
		t.Fatal("the check still reads as in flight after Cancel")
	}

	// The late completion — the worker answering after the cancellation —
	// must not reopen anything or record a check time.
	h.drain()
	if !cancelObserved.Load() {
		t.Fatal("the request's context was never canceled")
	}
	if updateCheckStateOf(h.app).open {
		t.Fatal("the late completion reopened the dialog")
	}
	checkedAt, _ := h.store.UpdateCheck()
	if !checkedAt.IsZero() {
		t.Fatalf("the cancelled check recorded check time %v; it never completed", checkedAt)
	}
}

// Escape over the checking dialog is the same cancellation as the Cancel
// button: the dialog closes and the request's context dies.
func TestUpdateCheckEscapeCancelsTheRequest(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)
	_, cancelObserved := blockingUpdateFetch(h)

	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.ui.Frame()
	if !h.ui.HasText("Checking for updates…") {
		t.Fatalf("checking dialog missing; texts=%q", h.ui.Texts())
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	st := updateCheckStateOf(h.app)
	if st.open {
		t.Fatal("the dialog stayed open after Escape")
	}

	h.drain()
	if !cancelObserved.Load() {
		t.Fatal("the request's context was never canceled")
	}
	checkedAt, _ := h.store.UpdateCheck()
	if !checkedAt.IsZero() {
		t.Fatalf("the cancelled check recorded check time %v", checkedAt)
	}
}

// While a check is in flight without a dialog — the automatic one — the menu
// item is disabled and choosing it starts nothing and opens nothing.
func TestUpdateCheckMenuDisabledWhileChecking(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)
	blockingUpdateFetch(h)

	updateCheckTick(h.app)
	h.ui.Frame()
	h.ui.Frame()
	if it := menuItem(t, rig, menuIDCheckForUpdates); it.IsEnabled() {
		t.Fatal("Check for Updates… is enabled while a check is in flight")
	}
	st := updateCheckStateOf(h.app)
	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.ui.Frame()
	if st.open {
		t.Fatal("clicking the disabled item opened the dialog")
	}
	if !st.checking {
		t.Fatal("the in-flight check disappeared under the disabled click")
	}
}

// The menu item is managed by the dialog gate, not exempt: with a dialog of
// the window open it is disabled and its click is refused exactly as the
// other managed items.
func TestUpdateCheckMenuGatedByDialogs(t *testing.T) {
	repo := newGitRepo(t, "update-gate")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	blockingUpdateFetch(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// The New Repository dialog is one of the window's own dialogs.
	clickMenuItem(t, rig, menuIDNewRepository)
	h.ui.Frame()
	if !h.app.dialogOpen {
		t.Fatal("fixture: the New Repository dialog does not count as an open dialog")
	}
	if it := menuItem(t, rig, menuIDCheckForUpdates); it.IsEnabled() {
		t.Fatal("Check for Updates… is still enabled while another dialog is open")
	}
	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.ui.Frame()
	st := updateCheckStateOf(h.app)
	if st.open {
		t.Fatal("Check for Updates… opened its dialog on top of another dialog")
	}
	if st.checking {
		t.Fatal("the gated click started a check")
	}
	mustClick(t, h, "Cancel")
	h.ui.Frame()
}
