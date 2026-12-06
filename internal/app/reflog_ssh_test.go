package app

// The Reflog dialog over a real SSH connection: the entries read off the
// server, and New Branch… recovers the commit the server's reset stranded.

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// Over a real SSH connection the full recovery works through the row menu:
// the server's reflog lists the entry of the commit a hard reset dropped,
// choosing New Branch… on it opens the New Branch dialog with the entry's
// full hash, and the branch created points at exactly the dropped commit
// on the server. Every server-side assertion reads the repository through
// a second SSH channel.
func TestReflogRecoversDroppedCommitLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	second := remoteCommitFile(t, srv, repo.Path, "b.txt", "two\n", "second commit")
	dropped := remoteCommitFile(t, srv, repo.Path, "c.txt", "drop\n", "drop me")
	srv.RunGit(t, repo.Path, "reset", "-q", "--hard", "HEAD~1")
	srv.WriteFile(t, repo.Path, "b.txt", []byte("two amended\n"))
	srv.RunGit(t, repo.Path, "add", "-A")
	srv.RunGit(t, repo.Path, "commit", "-q", "--amend", "-m", "second amended")
	_ = second

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	// The fixture's dropped commit is on no branch of the server: the test
	// would prove nothing if one still reached it.
	contained := srv.RunShell(t, "cd "+git.ShellQuote(repo.Path)+" && git branch --contains "+dropped+" 2>/dev/null | tr -d ' *\\n'")
	if contained != "" {
		t.Fatalf("fixture: the dropped commit is still contained in %q", contained)
	}

	rig := installMenuBar(h)
	clickMenuItem(t, rig, menuIDReflog)
	h.ui.Frame()
	if !reflogStateOf(h).open {
		t.Fatalf("Reflog… did not open the dialog; texts=%q", h.ui.Texts())
	}
	h.drain()

	// The entries read off the server: the amend is newest, the dropped
	// commit's entry is the one the recovery is after.
	for _, want := range []string{"HEAD@{0}", "commit (amend): second amended", "reset: moving to HEAD~1", "commit: drop me"} {
		if !h.ui.HasText(want) {
			t.Fatalf("the server's reflog is missing %q; texts=%q", want, h.ui.Texts())
		}
	}

	chooseReflogRowItem(t, h, reflogRowLabel("HEAD@{2}", "commit: drop me", "drop me"), "New Branch…")
	if reflogStateOf(h).open {
		t.Fatal("the Reflog dialog survived choosing New Branch…")
	}
	st := h.app.branchCreateUI()
	if !st.open {
		t.Fatalf("the New Branch dialog did not open; texts=%q", h.ui.Texts())
	}
	if st.sourceRef != dropped {
		t.Fatalf("sourceRef = %q, want the entry's full commit hash %q", st.sourceRef, dropped)
	}

	typeBranchCreateName(t, h, "recovered")
	if err := h.ui.Click("Confirm New Branch From"); err != nil {
		t.Fatalf("click Confirm New Branch From: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("creating the branch on the server failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "refs/heads/recovered")); got != dropped {
		t.Fatalf("server recovered = %q, want the dropped commit %q", got, dropped)
	}
}
