package app

import (
	"testing"
	"time"
)

// setupScreenshotReflogDialog captures the Reflog dialog of a fixture
// whose entries are frozen: a commit, a second one, a hard reset dropping
// it, an amend, and the round trip through a side branch — the six entries
// a recovery goes looking for, in the dialog's order. Every operation
// carries a pinned committer date, which the reflog entries adopt as their
// own time, and every date sits in 2020: historyview.RelDate reads them in the
// other-year form on whatever day the test runs, so the capture never
// moves with it.
func setupScreenshotReflogDialog(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")

	day := time.Date(2020, 3, 4, 10, 0, 0, 0, time.UTC)
	at := func(d int) time.Time { return day.Add(time.Duration(d) * 24 * time.Hour) }
	detCommitFile(t, r, at(0), "main.go", "package main\n\nfunc main() {\n\tprintln(\"hello\")\n}\n", "seed")
	dropped := detCommitFile(t, r, at(1), "greeter.go", "package main\n\nfunc greet(name string) string {\n\treturn \"hello, \" + name\n}\n", "greeting")
	r.gitAt(at(2), "reset", "-q", "--hard", "HEAD~1")
	r.WriteFile("main.go", "package main\n\nfunc main() {\n\tprintln(greet(\"branchline\"))\n}\n")
	r.Git("add", "--", "main.go")
	r.gitAt(at(3), "commit", "-q", "--amend", "-m", "wire greeting")
	r.gitAt(at(4), "checkout", "-q", "-b", "experiment", dropped)
	r.gitAt(at(5), "checkout", "-q", "main")

	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()

	rig := installMenuBar(h)
	clickMenuItem(t, rig, menuIDReflog)
	h.ui.Frame()
	if !reflogStateOf(h).open {
		t.Fatalf("reflog scene: the dialog did not open; texts=%q", h.ui.Texts())
	}
	h.drain()

	for _, want := range []string{
		"HEAD@{0}", "HEAD@{5}",
		"checkout: moving from experiment to main",
		"checkout: moving from main to experiment",
		"commit (amend): wire greeting",
		"reset: moving to HEAD~1",
		"commit: greeting",
		"commit (initial): seed",
		"Mar 4, 2020", "Mar 9, 2020",
	} {
		if !h.ui.HasText(want) {
			t.Fatalf("reflog scene missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	if len(reflogStateOf(h).entries) != 6 {
		t.Fatalf("reflog scene holds %d entries, want exactly 6", len(reflogStateOf(h).entries))
	}

	// Choose the entry of the dropped commit — the one the recovery is
	// after — so the capture shows the selection fill and the emphasized
	// row colors.
	row := reflogRowLabel("HEAD@{4}", "commit: greeting", "greeting")
	if err := h.ui.Click(row); err != nil {
		t.Fatalf("reflog scene: click the dropped commit's row %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	h.ui.Frame()
	if reflogStateOf(h).selected != 4 {
		t.Fatalf("reflog scene: selected row = %d, want 4", reflogStateOf(h).selected)
	}
	return h
}
