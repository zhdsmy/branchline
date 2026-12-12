package app

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPushDialogChangedDestination(t *testing.T) {
	r := newGitRepo(t, "changed-destination")
	initial := r.CommitFile("base", "base\n", "initial")
	original := r.AddBareRemote("origin")
	replacement := filepath.Join(t.TempDir(), "other.git")
	runGitCommand(t, "", "clone", "--bare", original, replacement)
	tip := r.CommitFile("file", "change\n", "next")
	h := newTestApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()
	openToolbarPushDialog(t, h)
	r.Git("remote", "set-url", "--push", "origin", original)
	r.Git("remote", "set-url", "--add", "--push", "origin", replacement)
	mustClick(t, h, "Confirm Push")
	h.drain()
	readRef := func(dir string) string {
		return strings.TrimSpace(runGitCommand(t, dir, "rev-parse", "refs/heads/main"))
	}
	if readRef(original) != initial {
		t.Fatal("original updated unexpectedly")
	}
	if h.app.session.ActionErr() == nil || readRef(replacement) == tip {
		t.Error("push went to new destination after the dialog opened")
	}
}
