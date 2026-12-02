package app

import (
	"strings"
	"testing"
)

// Merge on a configured Linux SSH container (sshlab): through the real
// sidebar merge dialog, a fast-forwardable merge moves the server's main to
// the feature tip with no merge commit and no MERGE_HEAD, and the default
// mode on a diverged history records a two-parent merge commit whose first
// parent is the original main and whose second parent is the merged branch,
// with every file of both sides present in a clean working tree.
func TestConfiguredLinuxMerge(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	feature := remoteMergeFF(t, srv, repo.Path)

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	// Fast-forward: main is behind feature, so the default mode moves the
	// branch pointer without recording a merge commit.
	openMergeDialogFromBranch(t, h, "feature")
	confirmMerge(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("fast-forward merge on the Linux server failed: %v", err)
	}
	if head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); head != feature {
		t.Fatalf("server HEAD after fast-forward merge = %q, want feature tip %q", head, feature)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "main")); got != feature {
		t.Fatalf("server main after fast-forward merge = %q, want feature tip %q", got, feature)
	}
	fields := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "--parents", "-n", "1", "HEAD"))
	if len(fields) != 2 {
		t.Fatalf("server fast-forwarded HEAD parents = %v, want exactly one parent", fields)
	}
	if remoteRefExists(t, srv, repo.Path, "MERGE_HEAD") {
		t.Fatal("server MERGE_HEAD exists after a clean fast-forward merge")
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("server working tree dirty after fast-forward merge: %q", out)
	}
	if got := srv.ReadFile(t, repo.Path, "feat.txt"); string(got) != "feat\n" {
		t.Fatalf("server feat.txt after fast-forward merge = %q, want feat", string(got))
	}
	if got := srv.ReadFile(t, repo.Path, "a.txt"); string(got) != "one\n" {
		t.Fatalf("server a.txt after fast-forward merge = %q, want one", string(got))
	}
	if branch := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD")); branch != "main" {
		t.Fatalf("server branch after fast-forward merge = %q, want main", branch)
	}
	mergeBannerGone(t, h)

	// Diverged: main and side2 both advance from the feature tip, so the
	// default mode records a merge commit.
	mainTip := remoteCommitFile(t, srv, repo.Path, "mainwork.txt", "main\n", "main work")
	srv.RunGit(t, repo.Path, "checkout", "-q", "-b", "side2", "feature")
	sideTip := remoteCommitFile(t, srv, repo.Path, "sidework.txt", "side\n", "side work")
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")
	h.app.session.Reload()
	h.drain()

	openMergeDialogFromBranch(t, h, "side2")
	confirmMerge(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("diverged merge on the Linux server failed: %v", err)
	}
	fields = strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "--parents", "-n", "1", "HEAD"))
	if len(fields) != 3 {
		t.Fatalf("server diverged merge commit fields = %v, want a two-parent commit", fields)
	}
	if fields[1] != mainTip {
		t.Fatalf("server merge commit first parent = %q, want the original main tip %q", fields[1], mainTip)
	}
	if fields[2] != sideTip {
		t.Fatalf("server merge commit second parent = %q, want the side2 tip %q", fields[2], sideTip)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "main")); got != fields[0] {
		t.Fatalf("server main after diverged merge = %q, want HEAD %q", got, fields[0])
	}
	if branch := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD")); branch != "main" {
		t.Fatalf("server branch after diverged merge = %q, want main", branch)
	}
	// Git 2.25 emits "Merge branch '<x>' into main" when main is not named
	// master; newer Git omits "into main". Accept only those two exact forms.
	subject := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%s"))
	if subject != "Merge branch 'side2'" && subject != "Merge branch 'side2' into main" {
		t.Fatalf("server merge commit subject = %q, want Merge branch 'side2' [into main]", subject)
	}
	for rel, want := range map[string]string{
		"mainwork.txt": "main\n",
		"sidework.txt": "side\n",
		"feat.txt":     "feat\n",
		"a.txt":        "one\n",
	} {
		if got := srv.ReadFile(t, repo.Path, rel); string(got) != want {
			t.Fatalf("server %s after diverged merge = %q, want %q", rel, string(got), want)
		}
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("server working tree dirty after diverged merge: %q", out)
	}
	if remoteRefExists(t, srv, repo.Path, "MERGE_HEAD") {
		t.Fatal("server MERGE_HEAD exists after the merge commit concluded")
	}
	mergeBannerGone(t, h)
}
