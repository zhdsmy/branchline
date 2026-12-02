package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
)

// untrustedRunGit runs a plain git command in dir with the test's isolated
// environment (inheriting any GIT_CONFIG_GLOBAL prepared by
// isolatedPrefsGitConfig) and the non-interactive variables LocalExecutor sets,
// without any of the executor's security -c flags. It tolerates failure — the
// trap scripts terminate transport commands — and returns combined output.
func untrustedRunGit(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"LC_ALL=C",
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// untrustedWriteMarkerScript writes an executable shell script that touches
// marker every time it runs. The traps of the untrusted-entry tests are such
// scripts: the marker appearing is the proof the program ran.
func untrustedWriteMarkerScript(t *testing.T, scriptPath, marker string) {
	t.Helper()
	script := "#!/bin/sh\ntouch " + git.ShellQuote(marker) + "\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write marker script %s: %v", scriptPath, err)
	}
}

// untrustedMarkerAbsent fails the test when marker exists: its existence
// means the trap program ran.
func untrustedMarkerAbsent(t *testing.T, marker string) {
	t.Helper()
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("the trap program ran: %s exists", marker)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// untrustedMarkerPresent fails the test when marker is missing. The control
// of a trap test runs the trap on purpose with plain git; a control that
// never writes the marker means the trap itself is broken and the protection
// assertions of the product entry prove nothing.
func untrustedMarkerPresent(t *testing.T, marker string) {
	t.Helper()
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("control: the trap program never wrote %s, the fixture is broken: %v", marker, err)
	}
}

// untrustedRemoveMarker removes the marker the control run wrote, so the
// assertions following the product entry start from nothing.
func untrustedRemoveMarker(t *testing.T, marker string) {
	t.Helper()
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// Opening a repository through the Repository Switcher never executes the
// programs its own configuration names — core.fsmonitor or a filter — neither
// in the snapshot load the switch starts nor in the automatic refresh's
// interval check, while Local Changes still lists the worktree's files.
// Plain git on the same checkout does run them, the control proving each
// trap is live.
func TestUntrustedSwitcherOpen(t *testing.T) {
	// A repository whose own configuration names a core.fsmonitor program,
	// opened by clicking its row in the Repository Switcher: the program
	// never runs, and the modified and untracked files still reach Local
	// Changes, on the opening load and on the interval check alike.
	t.Run("fsmonitor", func(t *testing.T) {
		isolatedPrefsGitConfig(t)

		plain := newGitRepo(t, "sw-fs-plain")
		plain.CommitFile("p.txt", "plain\n", "plain commit")

		repo := newGitRepo(t, "sw-fs-hostile")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.WriteFile("a.txt", "one\ntwo\n")
		repo.WriteFile("untracked.txt", "new\n")

		// The hook and its marker live next to the repository inside this
		// test's own temporary directory; the hook is wired last so no setup
		// command can already trigger it.
		scratch := filepath.Dir(repo.Path())
		marker := filepath.Join(scratch, "fsmonitor-ran")
		hook := filepath.Join(scratch, "fsmonitor-hook")
		untrustedWriteMarkerScript(t, hook, marker)
		repo.Git("config", "core.fsmonitor", hook)

		// Control: plain git status with the same flags and environment the
		// product uses executes the hook, so the trap is live. What the app
		// does is measured after the marker is removed.
		if out, err := untrustedRunGit(t, repo.Path(), "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all", "--ignore-submodules=dirty"); err != nil {
			t.Fatalf("control git status failed: %v\n%s", err, out)
		}
		untrustedMarkerPresent(t, marker)
		untrustedRemoveMarker(t, marker)

		h := newTestApp(t, plain.StoreRepo(), repo.StoreRepo())
		rig := installAutoRefresh(t, h)
		openRepoViaSwitcher(t, h, "sw-fs-plain")
		tickAutoRefresh(t, h)
		openRepoViaSwitcher(t, h, "sw-fs-hostile")
		tickAutoRefresh(t, h)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("snapshot load failed: %v", err)
		}
		if got := h.app.session.Meta().Name; got != "sw-fs-hostile" {
			t.Fatalf("active repository after switch = %q, want sw-fs-hostile", got)
		}

		untrustedMarkerAbsent(t, marker)
		if !h.ui.HasText("a.txt") {
			t.Errorf("a.txt missing in Local Changes; texts=%q", h.ui.Texts())
		}
		if !h.ui.HasText("untracked.txt") {
			t.Errorf("untracked.txt missing in Local Changes; texts=%q", h.ui.Texts())
		}

		// The automatic refresh's interval check must not run it either.
		rig.clock.advance(61 * time.Second)
		tickAutoRefresh(t, h)
		checkStamped(t, rig, "the interval check in the hostile repository")
		untrustedMarkerAbsent(t, marker)
	})

	// A repository whose .git/config defines a filter for its text files,
	// opened by clicking its row in the Repository Switcher: the filter never
	// runs, not on the opening load and not on the automatic refresh's
	// interval check, while the modified file still reaches Local Changes.
	t.Run("filter", func(t *testing.T) {
		isolatedPrefsGitConfig(t)

		plain := newGitRepo(t, "sw-flt-plain")
		plain.CommitFile("p.txt", "plain\n", "plain commit")

		repo := newGitRepo(t, "sw-flt-hostile")
		scratch := filepath.Dir(repo.Path())
		cleanLog := filepath.Join(scratch, "clean.log")
		cleanSh := filepath.Join(scratch, "filter-clean.sh")
		script := "#!/bin/sh\necho ran >> " + git.ShellQuote(cleanLog) + "\nexec cat\n"
		if err := os.WriteFile(cleanSh, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		repo.Git("config", "filter.x.clean", "sh "+git.ShellQuote(cleanSh))
		repo.WriteFile(".gitattributes", "*.txt filter=x\n")
		repo.WriteFile("f.txt", "hello\n")
		repo.Git("add", ".gitattributes", "f.txt")
		repo.Git("commit", "-q", "-m", "initial")
		// The commits above legitimately ran the filter while staging; the
		// test measures only what the app runs afterwards.
		untrustedRemoveMarker(t, cleanLog)
		// The rewrite keeps the file's size: a length change alone would
		// answer the status without ever converting the content, and the
		// filter would have nothing to do even for plain git.
		repo.WriteFile("f.txt", "world\n")

		// Control: plain git status with the same flags and environment the
		// product uses runs the filter, so the trap is live.
		if out, err := untrustedRunGit(t, repo.Path(), "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all", "--ignore-submodules=dirty"); err != nil {
			t.Fatalf("control git status failed: %v\n%s", err, out)
		}
		untrustedMarkerPresent(t, cleanLog)
		untrustedRemoveMarker(t, cleanLog)

		h := newTestApp(t, plain.StoreRepo(), repo.StoreRepo())
		rig := installAutoRefresh(t, h)
		openRepoViaSwitcher(t, h, "sw-flt-plain")
		tickAutoRefresh(t, h)
		openRepoViaSwitcher(t, h, "sw-flt-hostile")
		tickAutoRefresh(t, h)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("snapshot load failed: %v", err)
		}
		if got := h.app.session.Meta().Name; got != "sw-flt-hostile" {
			t.Fatalf("active repository after switch = %q, want sw-flt-hostile", got)
		}

		untrustedMarkerAbsent(t, cleanLog)
		cache := h.app.changesView.listCache.lookup(h.app.session.Snapshot().Status)
		if _, ok := cache.lookupUnstaged("f.txt"); !ok {
			t.Fatal("the modified file is missing from Local Changes")
		}
		if !h.ui.HasText("f.txt") {
			t.Errorf("f.txt missing in Local Changes UI; texts=%q", h.ui.Texts())
		}

		rig.clock.advance(61 * time.Second)
		tickAutoRefresh(t, h)
		checkStamped(t, rig, "the interval check in the hostile repository")
		untrustedMarkerAbsent(t, cleanLog)
	})
}
