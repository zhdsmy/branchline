package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Bisect on a configured Linux SSH container (sshlab): the context menu of a
// commit row starts the search and marks the good boundary, the banner
// buttons mark every commit the search checks out until the first bad
// commit is known, and End Bisect returns the server's repository to main —
// every answer read back through the server's own Git CLI.
func TestConfiguredLinuxBisect(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	hashes := remoteBisectFixture(t, srv, repo.Path, 8)
	tip, oldest := hashes[7], hashes[0]
	firstBad := hashes[4]

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	// Start from the right-click menu: the newest revision is bad. The
	// waiting banner asks for the good boundary, and the oldest commit
	// marks it through the same menu.
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("starting the bisect on the Linux server failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != tip {
		t.Fatalf("server HEAD during waiting = %q, want %q", got, tip)
	}
	if !hasExactText(h.ui, "Bisect started from main. Mark a good commit to start testing.") {
		t.Fatalf("waiting banner copy missing; texts=%q", h.ui.Texts())
	}
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("marking the good boundary on the Linux server failed: %v", err)
	}

	// The banner buttons drive the search: the commit at HEAD tests bad
	// after the preset first bad commit, good at or before it.
	for step := 0; step < 16; step++ {
		log := srv.RunGit(t, repo.Path, "bisect", "log")
		if strings.Contains(log, "first bad commit") {
			break
		}
		head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
		idx := slices.Index(hashes, head)
		if idx < 0 {
			t.Fatalf("server bisect checked out %q, no fixture commit", head)
		}
		label := "Bisect Mark Bad"
		if idx <= 4 {
			label = "Bisect Mark Good"
		}
		if btn, ok := h.ui.AccessByRole(ui.RoleButton, label); !ok || btn.Disabled {
			t.Fatalf("%s on the Linux server = %+v found=%v, want enabled; texts=%q", label, btn, ok, h.ui.Texts())
		}
		if err := h.ui.Click(label); err != nil {
			t.Fatalf("click %s on the Linux server: %v\ntexts=%q", label, err, h.ui.Texts())
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("marking %q on the Linux server failed: %v", head, err)
		}
	}
	if got := srv.RunGit(t, repo.Path, "bisect", "log"); !strings.Contains(got, "first bad commit: ["+firstBad+"]") {
		t.Fatalf("server bisect log missing the first bad commit %q: %q", firstBad, got)
	}
	if !hasExactText(h.ui, "First bad commit: "+short7(firstBad)+" revision 5") {
		t.Fatalf("completed banner copy missing on the Linux server; texts=%q", h.ui.Texts())
	}

	// The completed search ends without a confirmation: main is checked out
	// again, no bisect ref survives, and the banner disappears.
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect on the Linux server: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("ending the bisect on the Linux server failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != tip {
		t.Fatalf("server HEAD after End Bisect = %q, want %q", got, tip)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "symbolic-ref", "--short", "HEAD")); got != "main" {
		t.Fatalf("server HEAD after End Bisect on %q, want main", got)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "for-each-ref", "refs/bisect/")); got != "" {
		t.Fatalf("server bisect refs survived End Bisect: %q", got)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); got != "" {
		t.Fatalf("server working tree dirty after End Bisect: %q", got)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after End Bisect = %q, want empty", got)
	}
	assertNoBisectBanner(t, h)
}
