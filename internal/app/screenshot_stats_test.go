package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// setupScreenshotStatistics captures the Statistics dialog of a fixture
// whose authors and dates are frozen: several authors, the period switched
// to Last 12 Months through the real segment, and the monthly activity rows
// under the author table. The dialog's clock is pinned to the fixture's
// present, so the period and its buckets never move with the day the test
// runs.
func setupScreenshotStatistics(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")

	// The fixture's present is 2025-05-15, the screenshot fixture time; the
	// authors' commits spread over the months before it.
	present := screenshotFixtureTime
	old := statsNow
	statsNow = func() time.Time { return present }
	t.Cleanup(func() { statsNow = old })

	at := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
	}
	type commit struct {
		name, email, file string
		when              time.Time
		message           string
	}
	commits := []commit{
		{"Ada Lovelace", "ada@branchline.test", "a.txt", at(2024, 8, 12), "Add alpha"},
		{"Grace Hopper", "grace@branchline.test", "b.txt", at(2024, 10, 5), "Add beta"},
		{"Ada Lovelace", "ada@branchline.test", "c.txt", at(2024, 12, 19), "Add gamma"},
		{"Zoë Wǔ", "zoe@branchline.test", "d.txt", at(2025, 1, 8), "Add delta"},
		{"Grace Hopper", "grace@branchline.test", "e.txt", at(2025, 2, 14), "Add epsilon"},
		{"Ada Lovelace", "ada@branchline.test", "f.txt", at(2025, 3, 3), "Add zeta"},
		{"Zoë Wǔ", "zoe@branchline.test", "g.txt", at(2025, 3, 21), "Add eta"},
		{"Ada Lovelace", "ada@branchline.test", "h.txt", at(2025, 5, 2), "Add theta"},
	}
	for i, cm := range commits {
		r.WriteFile(cm.file, cm.message+"\n")
		r.Git("add", "--", cm.file)
		stamp := cm.when.UTC().Format(time.RFC3339)
		t.Setenv("GIT_AUTHOR_NAME", cm.name)
		t.Setenv("GIT_AUTHOR_EMAIL", cm.email)
		t.Setenv("GIT_AUTHOR_DATE", stamp)
		t.Setenv("GIT_COMMITTER_DATE", stamp)
		r.Git("commit", "-q", "-m", cm.message)
		_ = i
	}

	h := newSnapshotApp(t)
	rig := installMenuBar(h)
	h.openRepo(r.StoreRepo())
	h.drain()

	clickMenuItem(t, rig, menuIDStatistics)
	h.ui.Frame()
	if !statsUI(h.app).open {
		t.Fatalf("statistics scene: the dialog did not open; texts=%q", h.ui.Texts())
	}
	h.drain()

	// Switch to Last 12 Months through the real segment.
	node, ok := h.ui.AccessByRole(ui.RoleRadio, "Last 12 Months")
	if !ok {
		t.Fatalf("statistics scene: no Last 12 Months segment; texts=%q", h.ui.Texts())
	}
	h.ui.ClickAt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2)
	h.ui.Frame()

	for _, want := range []string{
		"8 commits by 3 authors",
		"Merge commits are not counted.",
		"Ada Lovelace <ada@branchline.test>",
		"2024-12",
		"2025-05",
	} {
		if !h.ui.HasText(want) {
			t.Fatalf("statistics state missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	if _, ok := h.ui.AccessByRole(ui.RoleGroup, "2025-05: 1 commit"); !ok {
		t.Fatalf("statistics scene missing the May activity row; texts=%q", h.ui.Texts())
	}
	return h
}
