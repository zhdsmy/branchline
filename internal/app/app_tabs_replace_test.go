package app

import (
	"strings"
	"testing"
)

func TestRepoTabCommitBlocksReplacement(t *testing.T) {
	h := newTestApp(t)
	r := newGitRepo(t, "writing")
	r.CommitFile("file", "first", "initial")
	r.WriteFile("file", "second")
	r.Git("add", "--", "file")
	first := h.openRepo(r.StoreRepo())
	h.drain()
	other, err := h.store.Add(newGitRepo(t, "other").StoreRepo())
	if err != nil {
		t.Fatal(err)
	}
	typeCommitMessage(t, h, "original")
	h.queue.PauseWorkers()
	if err := h.ui.Click("Commit"); err != nil {
		t.Fatal(err)
	}
	w := h.queue.WaitWorker(t)
	defer h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	openSwitcherPopup(t, h)
	clickSwitcherRepoRow(t, h, other.Name)
	if h.app.activeRepoID() != first.ID || !h.app.session.Busy() || !h.ui.HasText("Wait for the running operation in 'writing' to finish before replacing its repository.") {
		t.Fatal("a repository replacement detached the pending commit")
	}
	h.queue.ReleaseWorker(w)
	h.drain()
	if got := strings.TrimSpace(r.Git("log", "-1", "--format=%s")); got != "original" {
		t.Fatalf("latest commit = %q", got)
	}
	h.app.switchRepoByID(other.ID)
	h.drain()
	if h.app.activeRepoID() != other.ID {
		t.Fatal("switch still blocked after commit")
	}
}

func TestRepoTabLateQuestionAfterReplacement(t *testing.T) {
	h, _, srv, bare, before := askPassTabs(t, "fixture-only")
	next := newGitRepo(t, "replacement")
	next.CommitFile("a", "a", "first")
	prev := syncStateFor(h.app)
	w := startHeldPush(t, h)
	defer h.queue.ReleaseWorker(w)
	// Force a generation change below the UI guard while the old worker
	// still owns its prompter.
	h.app.session.Open(next.StoreRepo())
	h.ui.Frame()
	current := syncStateFor(h.app)
	h.queue.ReleaseWorker(w)
	h.drain()
	if current == prev || passwordShown(h) || passQueued(current) || passQueued(prev) {
		t.Fatal("late request from the old repository reached the replacement")
	}
	if got := srv.RunGit(t, bare, "rev-parse", "refs/heads/main"); got != before {
		t.Fatal("canceled push changed the remote")
	}
}
