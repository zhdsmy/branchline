package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestQuickPushChangedDestination(t *testing.T) {
	r := newGitRepo(t, "quick-push")
	initial := r.CommitFile("base", "base\n", "initial")
	original := r.AddBareRemote("origin")
	replacement := newBareRemote(t, r, "other")
	r.CommitFile("file", "work\n", "private work")
	h := newTestApp(t)
	openSyncRepo(t, h, r.StoreRepo())
	r.Git("remote", "set-url", "--push", "origin", replacement)
	if err := h.ui.ClickWith(ui.Alt, "Push"); err != nil {
		t.Fatal(err)
	}
	h.drain()
	for _, dir := range []string{original, replacement} {
		if got := strings.TrimSpace(runGitCommand(t, dir, "rev-parse", "refs/heads/main")); got != initial {
			t.Fatal("quick push updated a remote after its URL changed")
		}
	}
	if h.app.session.ActionErr() == nil {
		t.Fatal("missing destination error")
	}
}

func TestRemoteWebPushPRChangedDestination(t *testing.T) {
	r, original := hostedRepoFixture(t, "push-pr", "https://github.com/example/demo.git")
	replacement := newBareRemote(t, r, "other")
	r.CheckoutNewBranch("feature")
	r.CommitFile("file", "work\n", "private work")
	r.Checkout("main")
	h := openHostedRepo(t, r)
	opened := captureRemoteWebOpener(t, h)
	openPushPRDialog(t, h, "feature")
	r.Git("remote", "set-url", "--add", "--push", "origin", replacement)
	confirmPushPR(t, h)
	h.drain()
	for _, dir := range []string{original, replacement} {
		if _, err := tryGitCommand(dir, "rev-parse", "--verify", "refs/heads/feature"); err == nil {
			t.Error("published feature after an extra push URL was added")
		}
	}
	if h.app.session.ActionErr() == nil || len(*opened) != 0 {
		t.Fatal("expected a refusal without opening the PR page")
	}
}

func TestPushAfterCommitChangedDestination(t *testing.T) {
	r := newGitRepo(t, "push-after")
	initial := r.CommitFile("base", "base\n", "initial")
	original := r.AddBareRemote("origin")
	replacement := newBareRemote(t, r, "other")
	r.WriteFile("work.txt", "private work")
	h, _ := openPushAfterHarness(t, r)
	togglePushAfterCommit(t, h)
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "save locally")
	r.Git("remote", "set-url", "--push", "origin", replacement)
	mustClick(t, h, "Commit and Push")
	drainCommitAndPush(t, h)
	if headOf(t, r) == initial {
		t.Fatal("the local commit was lost")
	}
	for _, dir := range []string{original, replacement} {
		if got := strings.TrimSpace(runGitCommand(t, dir, "rev-parse", "refs/heads/main")); got != initial {
			t.Fatal("commit was pushed to a changed destination")
		}
	}
	if h.app.session.ActionErr() == nil {
		t.Fatal("missing destination error")
	}
}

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
