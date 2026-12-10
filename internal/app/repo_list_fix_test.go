package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/store"
)

// A repository added again after the user renamed it must not lose the
// rename: re-adding the same repository through Add Local Repository keeps
// the display name the user chose and adds no second entry.
func TestRepoListFixReaddingKeepsRenamedNameUI(t *testing.T) {
	repo := newGitRepo(t, "renamekeep")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	closeSync(t, h)
	// Seed with the canonical path, the spelling every add flow stores, so
	// the re-add finds the same entry.
	canonical := strings.TrimSpace(runGitCommand(t, repo.Path(), "rev-parse", "--show-toplevel"))
	saved := h.openRepo(store.Repo{Kind: store.Local, Path: canonical, Name: "renamekeep"})
	h.drain()
	if err := h.store.Rename(saved.ID, "My Project"); err != nil {
		t.Fatalf("rename: %v", err)
	}

	// Add the same repository again through Add Local Repository.
	stubPickLocalFolder(t, func() (string, error) { return repo.Path(), nil })
	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	if err := h.ui.Click("Add Local Repository…"); err != nil {
		t.Fatalf("click Add Local Repository: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	repos := h.store.Repos()
	if len(repos) != 1 {
		t.Fatalf("store holds %d entries after re-adding, want one: %+v", len(repos), repos)
	}
	if repos[0].Name != "My Project" {
		t.Fatalf("display name after re-adding = %q, want the user's rename %q kept", repos[0].Name, "My Project")
	}
}

// A clone made through a symlinked parent folder is saved under the working
// tree root git reports, as every other way of adding a repository does:
// adding the same repository afterwards through its canonical path finds the
// clone's entry instead of adding a second one.
func TestRepoListFixCloneThroughSymlinkStoresToplevel(t *testing.T) {
	root := t.TempDir()
	bare := filepath.Join(root, "up.git")
	newBareCloneSource(t, "up", bare)
	realParent := filepath.Join(root, "realparent")
	if err := os.Mkdir(realParent, 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}
	linkParent := filepath.Join(root, "linkparent")
	if err := os.Symlink(realParent, linkParent); err != nil {
		t.Fatalf("symlink parent: %v", err)
	}

	h := newTestApp(t)
	closeSync(t, h)
	openCloneDialog(t, h)
	cloningInto(t, h, bare, linkParent)
	if h.app.cloneUI().open {
		t.Fatalf("clone failed: err %q", h.app.cloneUI().err)
	}
	if len(h.store.Repos()) != 1 {
		t.Fatalf("store after the clone = %+v, want one entry", h.store.Repos())
	}

	// What git answers inside either spelling is what the clone must be
	// saved as: the symlink is resolved.
	canonical := strings.TrimSpace(runGitCommand(t, filepath.Join(linkParent, "up"), "rev-parse", "--show-toplevel"))
	if canonical == filepath.Join(linkParent, "up") {
		t.Fatal("fixture: git did not resolve the symlinked clone path — the proof needs distinct spellings")
	}
	if got := h.store.Repos()[0].Path; got != canonical {
		t.Fatalf("clone saved as %q, want the working tree root %q", got, canonical)
	}

	// Add the same repository again through Add Local Repository with the
	// canonical path: the clone's entry answers, and no second entry appears.
	stubPickLocalFolder(t, func() (string, error) { return canonical, nil })
	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	if err := h.ui.Click("Add Local Repository…"); err != nil {
		t.Fatalf("click Add Local Repository: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	if repos := h.store.Repos(); len(repos) != 1 {
		t.Fatalf("store holds %d entries for one repository after adding the clone's canonical path: %+v, want one entry", len(repos), repos)
	}
}
