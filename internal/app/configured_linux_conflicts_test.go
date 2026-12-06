package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Conflict resolution on a configured Linux SSH container (sshlab): a merge
// started through the real sidebar dialog conflicts in two files. One file
// is resolved in the conflict editor by picking different sides per block
// and saving, the other by editing on the server and clicking the real Mark
// Resolved button; Continue then records a merge commit with the original
// main as first parent and the merged branch as second, byte-exact resolved
// files, no MERGE_HEAD and no unmerged entries. The external merge tool
// runs on this Mac against a fresh conflict, reading the versions from the
// server and writing its resolution back onto it.
func TestConfiguredLinuxConflictResolve(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// Two-file conflict fixture: feature edits both mid lines of m.txt and
	// rewrites n.txt, main does both differently.
	srv.WriteFile(t, repo.Path, "m.txt", []byte("top\nbase-mid1\ng1\ng2\ng3\ng4\ng5\ng6\ng7\ng8\nbase-mid2\ntail\n"))
	srv.WriteFile(t, repo.Path, "n.txt", []byte("n-base\n"))
	srv.RunGit(t, repo.Path, "add", "--", "m.txt", "n.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "base commit")
	srv.RunGit(t, repo.Path, "checkout", "-q", "-b", "feature")
	srv.WriteFile(t, repo.Path, "m.txt", []byte("top\nside-mid1\ng1\ng2\ng3\ng4\ng5\ng6\ng7\ng8\nside-mid2\ntail\n"))
	srv.WriteFile(t, repo.Path, "n.txt", []byte("side-n\n"))
	srv.RunGit(t, repo.Path, "commit", "-q", "-a", "-m", "side edits")
	feature := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "feature"))
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")
	srv.WriteFile(t, repo.Path, "m.txt", []byte("top\nmain-mid1\ng1\ng2\ng3\ng4\ng5\ng6\ng7\ng8\nmain-mid2\ntail\n"))
	srv.WriteFile(t, repo.Path, "n.txt", []byte("main-n\n"))
	srv.RunGit(t, repo.Path, "commit", "-q", "-a", "-m", "main edits")
	mainTip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	// The merge stops on both files.
	startMergeConflict(t, h)
	unmerged := srv.RunGit(t, repo.Path, "ls-files", "-u")
	if !strings.Contains(unmerged, "m.txt") || !strings.Contains(unmerged, "n.txt") {
		t.Fatalf("fixture: unmerged entries missing m.txt or n.txt: %q", unmerged)
	}

	// m.txt in the conflict editor: the first block takes ours, the second
	// block theirs, and Save and Mark Resolved writes the composed result.
	mustClick(t, h, "Changes")
	h.ui.Frame()
	selectConflictRow(t, h, "m.txt")
	openMergeHunks(t, h)
	mustClick(t, h, "Conflict 2: Use Theirs")
	h.ui.Frame()
	mustClick(t, h, "Conflict 1: Use Ours")
	h.ui.Frame()
	if btn := saveButton(t, h); btn.Disabled {
		t.Fatal("Save and Mark Resolved disabled with both blocks chosen")
	}
	mustClick(t, h, "Save and Mark Resolved")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("editor save on the Linux server failed: %v", err)
	}
	wantM := "top\nmain-mid1\ng1\ng2\ng3\ng4\ng5\ng6\ng7\ng8\nside-mid2\ntail\n"
	if got := srv.ReadFile(t, repo.Path, "m.txt"); string(got) != wantM {
		t.Fatalf("server m.txt after editor save = %q, want the composed resolution %q", string(got), wantM)
	}
	if unmergedAfter := srv.RunGit(t, repo.Path, "ls-files", "-u"); strings.Contains(unmergedAfter, "m.txt") {
		t.Fatalf("server m.txt still unmerged after editor save: %q", unmergedAfter)
	}
	if staged := srv.RunGit(t, repo.Path, "ls-files", "-s", "--", "m.txt"); !strings.Contains(staged, " 0\t") {
		t.Fatalf("server m.txt not staged at stage 0 after editor save: %q", staged)
	}
	if got := srv.RunGit(t, repo.Path, "show", ":m.txt"); got != strings.TrimRight(wantM, "\n") {
		t.Fatalf("server staged m.txt = %q, want the composed resolution", got)
	}

	// Mark Resolved refuses n.txt while conflict markers remain on disk, then
	// stages it once resolved on the server.
	if err := h.ui.Click("Mark Resolved n.txt"); err != nil {
		t.Fatalf("click Mark Resolved n.txt with markers: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err == nil || !strings.Contains(err.Error(), "conflict markers") {
		t.Fatalf("mark resolved of markered n.txt = %v, want conflict markers refusal", err)
	}
	if out := srv.RunGit(t, repo.Path, "ls-files", "-u"); !strings.Contains(out, "n.txt") {
		t.Fatalf("refused mark resolved cleared n.txt from server unmerged entries: %q", out)
	}

	srv.WriteFile(t, repo.Path, "n.txt", []byte("n-resolved\n"))
	if err := h.ui.Click("Mark Resolved n.txt"); err != nil {
		t.Fatalf("click Mark Resolved n.txt: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("mark resolved of n.txt on the Linux server failed: %v", err)
	}
	if out := srv.RunGit(t, repo.Path, "ls-files", "-u"); strings.TrimSpace(out) != "" {
		t.Fatalf("server unmerged entries survived the resolutions: %q", out)
	}
	if staged := srv.RunGit(t, repo.Path, "ls-files", "-s", "--", "n.txt"); !strings.Contains(staged, " 0\t") {
		t.Fatalf("server n.txt not staged at stage 0 after mark resolved: %q", staged)
	}
	if got := srv.RunGit(t, repo.Path, "show", ":n.txt"); got != "n-resolved" {
		t.Fatalf("server staged n.txt = %q, want n-resolved", got)
	}

	// Continue concludes the merge as a two-parent commit with the resolved
	// bytes in the committed tree and no merge state left.
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Continue Operation"); !ok || btn.Disabled {
		t.Fatalf("Continue Operation after resolutions = %+v found=%v, want enabled", btn, ok)
	}
	mustClick(t, h, "Continue Operation")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("merge continue on the Linux server failed: %v", err)
	}
	fields := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "--parents", "-n", "1", "HEAD"))
	if len(fields) != 3 || fields[1] != mainTip || fields[2] != feature {
		t.Fatalf("server merge commit fields = %v, want parents [%q %q]", fields, mainTip, feature)
	}
	// Git 2.25 emits "Merge branch '<x>' into main" when main is not named
	// master; newer Git omits "into main". Accept only those two exact forms.
	subject := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%s"))
	if subject != "Merge branch 'feature'" && subject != "Merge branch 'feature' into main" {
		t.Fatalf("server merge commit subject = %q, want Merge branch 'feature' [into main]", subject)
	}
	if got := srv.RunGit(t, repo.Path, "show", "HEAD:m.txt"); got != strings.TrimRight(wantM, "\n") {
		t.Fatalf("server committed m.txt = %q, want the composed resolution", got)
	}
	if got := srv.RunGit(t, repo.Path, "show", "HEAD:n.txt"); got != "n-resolved" {
		t.Fatalf("server committed n.txt = %q, want the resolved bytes", got)
	}
	if got := srv.ReadFile(t, repo.Path, "m.txt"); string(got) != wantM {
		t.Fatalf("server working tree m.txt after continue = %q, want %q", string(got), wantM)
	}
	if got := srv.ReadFile(t, repo.Path, "n.txt"); string(got) != "n-resolved\n" {
		t.Fatalf("server working tree n.txt after continue = %q, want n-resolved", string(got))
	}
	if remoteRefExists(t, srv, repo.Path, "MERGE_HEAD") {
		t.Fatal("server MERGE_HEAD exists after the merge concluded")
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("server working tree dirty after the merge concluded: %q", out)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("session state after continue = %q, want empty", got)
	}
	mergeBannerGone(t, h)

	t.Run("merge-tool", func(t *testing.T) {
		// Fresh conflict in t.txt: side2 and main both rewrite it after the
		// concluded merge, so the merge tool gets a real both-modified file.
		srv.WriteFile(t, repo.Path, "t.txt", []byte("tool-base\n"))
		srv.RunGit(t, repo.Path, "add", "--", "t.txt")
		srv.RunGit(t, repo.Path, "commit", "-q", "-m", "tool base")
		srv.RunGit(t, repo.Path, "checkout", "-q", "-b", "side2")
		srv.WriteFile(t, repo.Path, "t.txt", []byte("tool-side\n"))
		srv.RunGit(t, repo.Path, "commit", "-q", "-a", "-m", "side edits t")
		srv.RunGit(t, repo.Path, "checkout", "-q", "main")
		srv.WriteFile(t, repo.Path, "t.txt", []byte("tool-main\n"))
		srv.RunGit(t, repo.Path, "commit", "-q", "-a", "-m", "main edits t")
		h.app.session.Reload()
		h.drain()

		openMergeDialogFromBranch(t, h, "side2")
		confirmMerge(t, h)
		if out := srv.RunGit(t, repo.Path, "ls-files", "-u"); !strings.Contains(out, "t.txt") {
			t.Fatalf("fixture: server ls-files -u missing t.txt after side2 merge: %q", out)
		}
		if st := h.app.session.Snapshot().Status; !st.Conflicted() {
			t.Fatalf("fixture: merge of side2 did not conflict on the server: %+v", st)
		}

		recordDir, snapParent := setupMergeTool(t, h, writeResultOpts(t, "resolved-by-tool\n"))
		mustClick(t, h, "Changes")
		h.ui.Frame()
		chooseConflictMenuItem(t, h, "t.txt", "Open in Merge Tool")
		h.drain()

		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("merge tool resolution on the Linux server failed: %v", err)
		}
		if got := readToolRecord(t, recordDir, "record.base"); got != "tool-base\n" {
			t.Fatalf("tool BASE = %q, want base read from the server", got)
		}
		if got := readToolRecord(t, recordDir, "record.local"); got != "tool-main\n" {
			t.Fatalf("tool LOCAL = %q, want ours read from the server", got)
		}
		if got := readToolRecord(t, recordDir, "record.remote"); got != "tool-side\n" {
			t.Fatalf("tool REMOTE = %q, want theirs read from the server", got)
		}
		if got := srv.ReadFile(t, repo.Path, "t.txt"); string(got) != "resolved-by-tool\n" {
			t.Fatalf("server t.txt after the merge tool resolution = %q, want the tool's result", string(got))
		}
		if out := srv.RunGit(t, repo.Path, "ls-files", "-u"); strings.TrimSpace(out) != "" {
			t.Fatalf("server unmerged entries survived the merge tool resolution: %q", out)
		}
		if staged := srv.RunGit(t, repo.Path, "ls-files", "-s", "--", "t.txt"); !strings.Contains(staged, " 0\t") {
			t.Fatalf("server t.txt not staged at stage 0 after merge tool resolution: %q", staged)
		}
		if got := srv.RunGit(t, repo.Path, "show", ":t.txt"); got != "resolved-by-tool" {
			t.Fatalf("server staged t.txt = %q, want resolved-by-tool", got)
		}
		if got := extSnapshotDirs(t, snapParent); len(got) != 0 {
			t.Fatalf("snapshot folders after the tool exited = %v, want none", got)
		}
	})
}
