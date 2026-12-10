package app

import (
	"net/http"
	"sync/atomic"
	"testing"
)

// setupScreenshotUpdateAvailable captures the Check for Updates dialog after
// a manual check found a newer pre-release: the version line with the
// pre-release note and the Later and Open Download Page buttons, driven
// through the real application menu item against a loopback server.
func setupScreenshotUpdateAvailable(t *testing.T) *testHarness {
	t.Helper()
	var hits atomic.Int32
	srv := releasesFixtureServer(t, http.StatusOK, alpha10ReleaseJSON, &hits)

	h := newSnapshotApp(t)
	rig := installMenuBar(h)
	installUpdateFetch(h, srv.URL)

	clickMenuItem(t, rig, menuIDCheckForUpdates)
	h.drain()
	if got := hits.Load(); got != 1 {
		t.Fatalf("update-available scene: the server saw %d requests, want 1", got)
	}
	for _, want := range []string{
		"Check for Updates",
		"Branchline 0.2.0-alpha.10 is available. You have " + releaseVersion + ".",
		"This is a pre-release.",
		"Later",
		"Open Download Page",
	} {
		if !h.ui.HasText(want) {
			t.Fatalf("update-available state missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	return h
}
