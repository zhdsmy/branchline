package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// On a configured Linux SSH host (sshlab), Scan for Repositories walks its
// main path: the scan of a temporary tree finds the repositories in it —
// special names among them, hidden folders and nested repositories skipped —
// two checked rows join the list as SSH repositories without a file on the
// server changing, and one of them opens.
func TestConfiguredLinuxScanRepos(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	// srv.RootDir is a fixture Git repository on sshlab, so scanning inside
	// it could only ever report that repository: the scan tree goes into a
	// disposable sibling under the same /tmp/branchline-test-* prefix.
	root := strings.TrimSpace(srv.RunShell(t, "mktemp -d "+git.ShellQuote(srv.RootDir+"-scan.XXXXXX")))
	if !strings.HasPrefix(root, srv.RootDir+"-scan.") {
		t.Fatalf("unexpected remote scan dir %q (root %q)", root, srv.RootDir)
	}
	t.Cleanup(func() {
		srv.RunShell(t, "rm -rf -- "+git.ShellQuote(root))
	})
	// Nested inside the first repository, hidden below a dot folder, and
	// special names: only the top-level and special ones may be found.
	scanReposServerRepo(t, srv, root+"/alpha one")
	scanReposServerRepo(t, srv, root+"/alpha one/inner")
	scanReposServerRepo(t, srv, root+"/グループ/beta")
	scanReposServerRepo(t, srv, root+"/nested/deep/gamma")
	scanReposServerRepo(t, srv, root+"/.hidden/hiddenrepo")
	before := scanReposServerTree(t, srv, root)

	h := newTestApp(t)
	scanReposOpenDialog(t, h)
	if err := h.ui.Click("SSH Server"); err != nil {
		t.Fatalf("click SSH Server segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.ui.Type(srv.Address(root))
	h.ui.Frame()
	if err := h.ui.Click("Scan"); err != nil {
		t.Fatalf("click Scan: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	st := scanReposStateOf(h)
	if st.step != scanStepResults {
		t.Fatalf("the scan did not reach the results: step %d err %q; texts=%q", st.step, st.err, h.ui.Texts())
	}
	if len(st.rows) != 3 {
		t.Fatalf("the scan found %d repositories, want 3: %+v", len(st.rows), st.rows)
	}
	if h.ui.HasText("inner") || h.ui.HasText("hiddenrepo") {
		t.Fatalf("the scan listed repositories it must skip; texts=%q", h.ui.Texts())
	}

	// Uncheck gamma, add alpha and beta.
	mustClick(t, h, "nested/deep/gamma")
	h.ui.Frame()
	mustClick(t, h, "Add 2 Repositories")
	h.ui.Frame()
	h.drain()

	if scanReposStateOf(h).open {
		t.Fatalf("the dialog stayed open; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Added 2 repositories.") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	var added []store.Repo
	for _, r := range h.store.Repos() {
		if r.Kind != store.SSH {
			t.Fatalf("a scan-added repository is not SSH: %+v", r)
		}
		added = append(added, r)
	}
	if len(added) != 2 {
		t.Fatalf("added %+v, want exactly two SSH repositories", added)
	}
	alpha := root + "/alpha one"
	beta := root + "/グループ/beta"
	for _, want := range []string{alpha, beta} {
		found := false
		for _, r := range added {
			if r.Path == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("%q missing among the added %+v", want, added)
		}
	}
	for _, r := range added {
		if r.Host != srv.Host {
			t.Fatalf("the scan-added repository's host = %q, want %q", r.Host, srv.Host)
		}
	}

	// The scan and the checks only read: the server's tree is unchanged.
	if after := scanReposServerTree(t, srv, root); after != before {
		t.Fatalf("the server's files changed\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// Opening one of them through the switcher loads its history.
	if err := h.ui.Click("Repository Switcher"); err != nil {
		t.Fatalf("open Repository Switcher: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("alpha one"); err != nil {
		t.Fatalf("select alpha one in the switcher: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if !h.app.session.HasRepo() {
		t.Fatal("no repository open after selecting the scanned one")
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("the scanned repository's snapshot failed: %v", err)
	}
	snap := h.app.session.Snapshot()
	if len(snap.Commits) == 0 {
		t.Fatal("the scanned repository's history is empty")
	}
	wantHead := srv.RunGit(t, alpha, "rev-parse", "HEAD")
	if snap.Status.Head != wantHead {
		t.Fatalf("history HEAD = %q, want %q", snap.Status.Head, wantHead)
	}

	// A scan root reached through a symbolic link on the server: the rows
	// come back along the link, the list saves the physical paths TopLevel
	// answers, and scanning the same link again marks the rows In list.
	t.Run("symlink root", func(t *testing.T) {
		real := strings.TrimSpace(srv.RunShell(t, "mktemp -d "+git.ShellQuote(srv.RootDir+"-scanlink.XXXXXX")))
		if !strings.HasPrefix(real, srv.RootDir+"-scanlink.") {
			t.Fatalf("unexpected remote scan dir %q (root %q)", real, srv.RootDir)
		}
		t.Cleanup(func() {
			srv.RunShell(t, "rm -rf -- "+git.ShellQuote(real))
		})
		scanReposServerRepo(t, srv, real+"/linkalpha")
		scanReposServerRepo(t, srv, real+"/linkbeta")
		link := real + "-link"
		srv.RunShell(t, "ln -s "+git.ShellQuote(real)+" "+git.ShellQuote(link))
		t.Cleanup(func() {
			srv.RunShell(t, "rm -f -- "+git.ShellQuote(link))
		})

		scanServer := func() {
			t.Helper()
			scanReposOpenDialog(t, h)
			if err := h.ui.Click("SSH Server"); err != nil {
				t.Fatalf("click SSH Server segment: %v\ntexts=%q", err, h.ui.Texts())
			}
			h.ui.Frame()
			h.ui.Type(srv.Address(link))
			h.ui.Frame()
			if err := h.ui.Click("Scan"); err != nil {
				t.Fatalf("click Scan: %v\ntexts=%q", err, h.ui.Texts())
			}
			h.ui.Frame()
			h.drain()
			st := scanReposStateOf(h)
			if st.step != scanStepResults {
				t.Fatalf("the scan did not reach the results: step %d err %q; texts=%q", st.step, st.err, h.ui.Texts())
			}
		}

		scanServer()
		if len(scanReposStateOf(h).rows) != 2 {
			t.Fatalf("the scan found %d repositories, want 2: %+v", len(scanReposStateOf(h).rows), scanReposStateOf(h).rows)
		}
		mustClick(t, h, "Add 2 Repositories")
		h.ui.Frame()
		h.drain()
		if !h.ui.HasText("Added 2 repositories.") {
			t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
		}
		for _, r := range h.store.Repos() {
			if strings.HasSuffix(r.Path, "-link") || strings.Contains(r.Path, "-link/") {
				t.Fatalf("the repository was saved at the scan path instead of TopLevel's: %+v", r)
			}
		}

		scanServer()
		for _, rel := range []string{"linkalpha", "linkbeta"} {
			box := scanReposCheck(t, h, rel)
			if box.Checked || !box.Disabled {
				t.Fatalf("row %q = checked %v disabled %v after the rescan, want In list", rel, box.Checked, box.Disabled)
			}
		}
		if info, ok := h.ui.AccessByRole(ui.RoleButton, "Add 0 Repositories"); !ok || !info.Disabled {
			t.Fatalf("the zero-count Add button = %+v, want present and disabled", info)
		}
		closeDialog(t, h)
	})

	// The reverse direction: the list holds the repository along the
	// server's symbolic link, the scan walks the physical tree, and the row
	// is marked In list because the scan resolved the list's own path on
	// that server.
	t.Run("reverse symlink", func(t *testing.T) {
		real := strings.TrimSpace(srv.RunShell(t, "mktemp -d "+git.ShellQuote(srv.RootDir+"-scanrev.XXXXXX")))
		if !strings.HasPrefix(real, srv.RootDir+"-scanrev.") {
			t.Fatalf("unexpected remote scan dir %q (root %q)", real, srv.RootDir)
		}
		t.Cleanup(func() {
			srv.RunShell(t, "rm -rf -- "+git.ShellQuote(real))
		})
		scanReposServerRepo(t, srv, real+"/revalpha")
		link := real + "-link"
		srv.RunShell(t, "ln -s "+git.ShellQuote(real)+" "+git.ShellQuote(link))
		t.Cleanup(func() {
			srv.RunShell(t, "rm -f -- "+git.ShellQuote(link))
		})

		stored, err := store.ParseAddress(srv.Address(link + "/revalpha"))
		if err != nil {
			t.Fatalf("parse the stored address: %v", err)
		}
		stored.Name = "revalpha"
		if _, err := h.store.Add(stored); err != nil {
			t.Fatalf("seed the store with the link-spelled repository: %v", err)
		}

		scanReposOpenDialog(t, h)
		if err := h.ui.Click("SSH Server"); err != nil {
			t.Fatalf("click SSH Server segment: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.ui.Type(srv.Address(real))
		h.ui.Frame()
		if err := h.ui.Click("Scan"); err != nil {
			t.Fatalf("click Scan: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.drain()
		st := scanReposStateOf(h)
		if st.step != scanStepResults {
			t.Fatalf("the scan did not reach the results: step %d err %q; texts=%q", st.step, st.err, h.ui.Texts())
		}
		if len(st.rows) != 1 {
			t.Fatalf("the scan found %d repositories, want 1: %+v", len(st.rows), st.rows)
		}
		box := scanReposCheck(t, h, "revalpha")
		if box.Checked || !box.Disabled {
			t.Fatalf("row revalpha = checked %v disabled %v, want In list", box.Checked, box.Disabled)
		}
		if info, ok := h.ui.AccessByRole(ui.RoleButton, "Add 0 Repositories"); !ok || !info.Disabled {
			t.Fatalf("the zero-count Add button = %+v, want present and disabled", info)
		}
		closeDialog(t, h)
	})
}
