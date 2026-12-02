package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// untrustedDashScriptInPATH writes an executable marker-touching script
// named name inside a fresh temporary directory, prepends that directory to
// PATH for the duration of the test, and returns name. The reference and
// remote names of these tests carry only the script's base name — a slash in
// the name would change how the sidebar parses it — and git resolves the
// program through PATH when the unprotected command line runs it.
func untrustedDashScriptInPATH(t *testing.T, marker, name string) string {
	t.Helper()
	binDir := t.TempDir()
	untrustedWriteMarkerScript(t, filepath.Join(binDir, name), marker)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return name
}

// untrustedDashConfigRemote writes the remote name into the repository's
// configuration directly, exactly as a careless or hostile repository setup
// can carry it: git remote add itself refuses a name starting with "-".
func untrustedDashConfigRemote(t *testing.T, repo *gitRepoFixture, name, url string) {
	t.Helper()
	repo.Git("config", "remote."+name+".url", url)
	repo.Git("config", "remote."+name+".fetch", "+refs/heads/*:refs/remotes/"+name+"/*")
}

// Remote and branch names starting with "-" must never become command-line
// options of the git commands the sidebar entries run: shaped like
// --upload-pack=<program> or --receive-pack=<program>, they would make the
// program run. The references and the remotes are written into the repository
// directly because git branch and git remote add refuse such names, and every
// subtest's control proves plain git with the unprotected arguments does run
// the program. The repositories are opened by clicking their rows in the
// Repository Switcher, the same path a user takes.
func TestUntrustedDashNames(t *testing.T) {
	// A remote-tracking branch origin/--upload-pack=<program> pulled into
	// main through its sidebar menu: the confirmation shows an error and
	// nothing in the repository moves — HEAD, every reference, the working
	// tree — and the program never runs.
	t.Run("pull-into", func(t *testing.T) {
		isolatedPrefsGitConfig(t)

		repo := newGitRepo(t, "dash-pull")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.AddBareRemote("origin")
		marker := filepath.Join(t.TempDir(), "executed")
		script := untrustedDashScriptInPATH(t, marker, "uppack.sh")
		evil := "--upload-pack=" + script
		head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
		repo.Git("update-ref", "refs/remotes/origin/"+evil, head)

		// Control: plain git pull handed the branch name as a positional
		// argument reads it as the --upload-pack option and runs the program,
		// so the trap is live. The fetch fails inside the program, which is
		// expected: only the marker matters.
		_, _ = untrustedRunGit(t, repo.Path(), "pull", "--no-edit", "--no-rebase", "origin", evil)
		untrustedMarkerPresent(t, marker)
		untrustedRemoveMarker(t, marker)

		headBefore := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
		refsBefore := repo.Git("for-each-ref")
		statusBefore := repo.Git("status", "--porcelain")

		h := newTestApp(t, repo.StoreRepo())
		closeSync(t, h)
		openRepoViaSwitcher(t, h, "dash-pull")
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("snapshot load failed: %v", err)
		}

		row := "origin/" + evil
		chooseRemotePullInto(t, h, row, "main")
		assertPullDialog(t, h, row, "main")
		confirmRemotePull(t, h)

		// The marker comes first: it is the security assertion, and it must
		// be the failure a weakened protection produces rather than a
		// mismatch of which error the pull surfaced.
		untrustedMarkerAbsent(t, marker)
		assertRepoErrorShown(t, h, "invalid remote branch")
		if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != headBefore {
			t.Fatalf("HEAD after the refused pull = %q, want unchanged %q", got, headBefore)
		}
		if got := repo.Git("for-each-ref"); got != refsBefore {
			t.Fatalf("references changed by the refused pull:\nbefore:\n%s\nafter:\n%s", refsBefore, got)
		}
		if got := repo.Git("status", "--porcelain"); got != statusBefore {
			t.Fatalf("working tree or index status changed by the refused pull:\nbefore:\n%s\nafter:\n%s", statusBefore, got)
		}
		assertFileBytes(t, repo, "a.txt", "one\n")
		if _, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err == nil {
			t.Fatal("a merge is in progress even though the pull was refused")
		}
	})

	// A remote itself named --upload-pack=<program>, fetched through the
	// Fetch item of its sidebar row: the name stays behind the end-of-options
	// separator, so the fetch treats it as the remote it is and succeeds —
	// the tracking reference appears — without ever running the program.
	t.Run("fetch", func(t *testing.T) {
		isolatedPrefsGitConfig(t)

		repo := newGitRepo(t, "dash-fetch")
		c1 := repo.CommitFile("a.txt", "one\n", "initial commit")
		originBare := newBareRemote(t, repo, "origin-bare")
		c2 := repo.CommitFile("b.txt", "two\n", "remote-only commit")
		evilBare := newBareRemote(t, repo, "evil-bare")
		repo.Git("reset", "--hard", c1)
		// The control's unprotected fetch has no positional remote either —
		// the name is parsed as an option in both directions — and defaults
		// to origin like a user's repository would. Pointing origin and the
		// dash-named remote at distinct bare commits proves the product fetch
		// reached the dash-named remote specifically.
		repo.Git("remote", "add", "origin", originBare)
		marker := filepath.Join(t.TempDir(), "executed")
		script := untrustedDashScriptInPATH(t, marker, "uppack.sh")
		evil := "--upload-pack=" + script
		untrustedDashConfigRemote(t, repo, evil, evilBare)

		// Control: plain git fetch handed the exact arguments the product
		// would build without the separator reads the name as the
		// --upload-pack option and runs the program.
		_, _ = untrustedRunGit(t, repo.Path(), "fetch", "--prune", evil)
		untrustedMarkerPresent(t, marker)
		untrustedRemoveMarker(t, marker)
		if _, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "--quiet", "refs/remotes/"+evil+"/main"); err == nil {
			t.Fatal("tracking reference for the dash-named remote existed before the product fetch")
		}

		h := newTestApp(t, repo.StoreRepo())
		closeSync(t, h)
		openRepoViaSwitcher(t, h, "dash-fetch")
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("snapshot load failed: %v", err)
		}

		if _, ok := h.ui.AccessByRole(ui.RoleListItem, evil); !ok {
			t.Fatalf("remote row %q missing from the sidebar; texts=%q", evil, h.ui.Texts())
		}
		if err := h.ui.RightClick(evil); err != nil {
			t.Fatalf("right-click remote row %q: %v\ntexts=%q", evil, err, h.ui.Texts())
		}
		h.ui.Frame()
		if err := h.ui.ChooseMenuItem("Fetch '" + evil + "'"); err != nil {
			t.Fatalf("choose Fetch '%s': %v; menu=%q", evil, err, h.ui.Menu())
		}
		h.ui.Frame()
		h.drain()

		untrustedMarkerAbsent(t, marker)
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("fetching the dash-named remote failed: %v", err)
		}
		// The fetch really reached the dash-named bare repository and only
		// that remote: its unique commit landed on the dash remote's tracking
		// reference while origin stayed untouched.
		want := gitOutTrim(t, evilBare, "rev-parse", "refs/heads/main")
		if want != c2 {
			t.Fatalf("evil bare main = %q, want %q", want, c2)
		}
		if got := gitOutTrim(t, repo.Path(), "rev-parse", "refs/remotes/"+evil+"/main"); got != want {
			t.Fatalf("tracking reference after the fetch = %q, want the bare repository's main %q", got, want)
		}
		if _, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "--quiet", "refs/remotes/origin/main"); err == nil {
			t.Fatal("fetching the dash-named remote also populated origin's tracking reference")
		}
	})

	// A current branch whose upstream sits on a remote named
	// --receive-pack=<program>: the Push to item of its sidebar row opens the
	// Push dialog preselected with that remote, and confirming the push never
	// reaches git at all — the dialog's guard refuses a remote name starting
	// with "-" before any command runs, so the program never executes and
	// neither the bare repository nor the tracking reference moves. Where the
	// direct push the menu ran before could treat the name as the remote, the
	// dialog refuses it outright.
	t.Run("push", func(t *testing.T) {
		isolatedPrefsGitConfig(t)

		repo := newGitRepo(t, "dash-push")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		bareDir := newBareRemote(t, repo, "upstream")
		marker := filepath.Join(t.TempDir(), "executed")
		script := untrustedDashScriptInPATH(t, marker, "dnpack.sh")
		evil := "--receive-pack=" + script
		untrustedDashConfigRemote(t, repo, evil, bareDir)
		// The current branch tracks the dash-named remote's main and is one
		// commit ahead of it, so the push has work to do.
		base := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
		repo.Git("config", "branch.main.remote", evil)
		repo.Git("config", "branch.main.merge", "refs/heads/main")
		repo.Git("update-ref", "refs/remotes/"+evil+"/main", base)
		ahead := repo.CommitFile("ahead.txt", "ahead\n", "local work")
		if ahead == base {
			t.Fatal("local ahead commit matched base")
		}

		// Control: plain git push handed the exact arguments the product
		// would build without the separator reads the name as the
		// --receive-pack option and runs the program. The push fails inside
		// the marker script, leaving the bare repository's main at base.
		_, _ = untrustedRunGit(t, repo.Path(), "push", evil, "refs/heads/main:refs/heads/main", "--porcelain")
		untrustedMarkerPresent(t, marker)
		untrustedRemoveMarker(t, marker)
		if got := gitOutTrim(t, bareDir, "rev-parse", "refs/heads/main"); got != base {
			t.Fatalf("control push moved bare refs/heads/main to %q, want unchanged %q", got, base)
		}

		h := newTestApp(t, repo.StoreRepo())
		closeSync(t, h)
		openRepoViaSwitcher(t, h, "dash-push")
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("snapshot load failed: %v", err)
		}

		upstream := evil + "/main"
		if err := h.ui.RightClick("main"); err != nil {
			t.Fatalf("right-click main: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		if err := h.ui.ChooseMenuItem("Push to '" + upstream + "'…"); err != nil {
			t.Fatalf("choose Push to '%s'…: %v; menu=%q", upstream, err, h.ui.Menu())
		}
		h.ui.Frame()
		if !pushDialogUI(h.app).open {
			t.Fatalf("Push dialog did not open for the dash-named upstream; texts=%q", h.ui.Texts())
		}
		if st := pushDialogUI(h.app); st.remote != evil || st.dest != "main" || st.branch != "main" {
			t.Fatalf("dialog preselection = (branch %q, remote %q, dest %q), want (main, %q, main)", st.branch, st.remote, st.dest, evil)
		}
		confirmOpenPushDialog(t, h)
		h.drain()

		// The marker comes first: it is the security assertion, and it must
		// be the failure a weakened protection produces rather than a
		// mismatch of which error the push surfaced.
		untrustedMarkerAbsent(t, marker)
		assertRepoErrorShown(t, h, "invalid remote")
		if got := gitOutTrim(t, bareDir, "rev-parse", "refs/heads/main"); got != base {
			t.Fatalf("bare refs/heads/main after the refused push = %q, want unchanged %q", got, base)
		}
		if got := gitOutTrim(t, repo.Path(), "rev-parse", "refs/remotes/"+evil+"/main"); got != base {
			t.Fatalf("remote-tracking ref after the refused push = %q, want unchanged %q", got, base)
		}
	})
}
