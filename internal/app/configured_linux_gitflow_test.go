package app

import (
	"strings"
	"testing"
)

// Git Flow on a configured Linux SSH container: initialize, start a release,
// finish it with the tag, the back-merge and the branch deletion — every step
// verified through the Git CLI on the Linux server itself, never through the
// snapshot.
func TestConfiguredLinuxGitFlow(t *testing.T) {

	// The release cycle end to end: the config keys land on the server, the
	// release branch starts from develop, and the finish leaves main a merge
	// commit carrying the release work, the tag on exactly that commit,
	// develop containing main, and the release branch gone.
	t.Run("release-cycle", func(t *testing.T) {
		repo, srv := configuredLinuxRepo(t)
		repoDir := repo.Path

		h := newTestApp(t, repo)
		closeSync(t, h)
		selectRepo(t, h, repo)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("SSH snapshot load failed: %v", err)
		}

		// Initialize through the dialog's defaults.
		chooseGitFlowItem(t, h, "Initialize Git Flow…")
		if err := h.ui.Click("Initialize"); err != nil {
			t.Fatalf("click Initialize: %v", err)
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("initialize errored: %v", err)
		}
		for key, want := range map[string]string{
			"gitflow.branch.master":  "main",
			"gitflow.branch.develop": "develop",
			"gitflow.prefix.release": "release/",
		} {
			if got := strings.TrimSpace(srv.RunGit(t, repoDir, "config", "--get", key)); got != want {
				t.Fatalf("server %s = %q, want %q", key, got, want)
			}
		}
		// develop was created from main on the server.
		mainTip := srv.RunGit(t, repoDir, "rev-parse", "main")
		if got := srv.RunGit(t, repoDir, "rev-parse", "develop"); got != mainTip {
			t.Fatalf("server develop = %q, want main's tip %q", got, mainTip)
		}

		// Give develop a commit of its own so the release start point is
		// distinguishable from main.
		srv.RunGit(t, repoDir, "checkout", "-q", "develop")
		srv.WriteFile(t, repoDir, "dev.txt", []byte("dev\n"))
		srv.RunGit(t, repoDir, "add", "dev.txt")
		srv.RunGit(t, repoDir, "commit", "-q", "-m", "develop work")
		devTip := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "develop"))
		srv.RunGit(t, repoDir, "checkout", "-q", "main")
		h.app.session.Reload()
		h.drain()

		// Start the release: the branch starts at the develop tip.
		chooseGitFlowItem(t, h, "Start Release…")
		typeField(t, h, "Release name", "1.2.0", false)
		if err := h.ui.Click("Start Release"); err != nil {
			t.Fatalf("click Start Release: %v", err)
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("start release errored: %v", err)
		}
		if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "refs/heads/release/1.2.0")); got != devTip {
			t.Fatalf("server release/1.2.0 points at %q, want the develop tip %q", got, devTip)
		}
		if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != "release/1.2.0" {
			t.Fatalf("server current branch after start = %q, want release/1.2.0", got)
		}

		// Commit release work on the server so the finish merges real changes.
		srv.WriteFile(t, repoDir, "rel.txt", []byte("release notes\n"))
		srv.RunGit(t, repoDir, "add", "rel.txt")
		srv.RunGit(t, repoDir, "commit", "-q", "-m", "release work")
		relTip := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
		h.app.session.Reload()
		h.drain()

		// Finish with the defaults: tag v1.2.0, back-merge, delete.
		chooseGitFlowItem(t, h, "Finish Release 'release/1.2.0'…")
		if !hasExactText(h.ui, "Finish Release") {
			t.Fatalf("Finish Release dialog did not open; texts=%q", h.ui.Texts())
		}
		if err := h.ui.Click("Finish"); err != nil {
			t.Fatalf("click Finish: %v", err)
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("finish release errored: %v", err)
		}

		// main is a merge commit whose second parent is the release tip.
		parents := strings.Fields(srv.RunGit(t, repoDir, "rev-list", "--parents", "-n", "1", "main"))
		if len(parents) != 3 {
			t.Fatalf("server main tip parents = %v, want a merge commit with two parents", parents[1:])
		}
		mainMerge := parents[0]
		if parents[2] != relTip {
			t.Fatalf("server main merge second parent = %q, want the release tip %q", parents[2], relTip)
		}
		// The tag points at exactly that merge commit.
		if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "v1.2.0^{}")); got != mainMerge {
			t.Fatalf("server v1.2.0 points at %q, want the merge commit %q", got, mainMerge)
		}
		// develop contains main after the back-merge.
		out := srv.RunShell(t, "cd "+shellQ(repoDir)+"; git merge-base --is-ancestor main develop; echo rc=$?")
		if strings.TrimSpace(out) != "rc=0" {
			t.Fatalf("server main not merged back into develop: %q", out)
		}
		// The release branch is gone and the checkout ended on develop.
		if branches := srv.RunGit(t, repoDir, "branch", "--list", "release/1.2.0"); strings.TrimSpace(branches) != "" {
			t.Fatal("server release/1.2.0 survived the finish with delete ticked")
		}
		if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != "develop" {
			t.Fatalf("server current branch after the back-merge finish = %q, want develop", got)
		}
	})
}
