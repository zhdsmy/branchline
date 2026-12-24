package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDiscardEditDuringCheck(t *testing.T) {
	r := newGitRepo(t, "checking")
	r.CommitFile("file", "base", "initial")
	r.WriteFile("file", "shown")
	h := openChangesHarness(t, r)
	h.queue.PauseWorkers()
	mustClick(t, h, "Discard file")
	w := h.queue.WaitWorker(t)
	defer h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.ui.Frame()
	r.WriteFile("file", "saved during check")
	h.queue.ReleaseWorker(w)
	h.drain()
	if b, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Discard"); !ok || !b.Disabled || !h.ui.HasText("file changed while checking. Review the changes before discarding.") {
		t.Fatal("accepted a file saved after opening the dialog")
	}
	mustClick(t, h, "Cancel")
	h.drain()
	assertFileBytes(t, r, "file", "saved during check")
	mustClick(t, h, "Discard file")
	mustClick(t, h, "Confirm Discard")
	h.drain()
	assertFileBytes(t, r, "file", "base")
}

// A file can carry a time still to come, from an unpacked archive or a clock
// that was set back. That is not a save made during the check.
func TestDiscardFutureFileTime(t *testing.T) {
	r := newGitRepo(t, "future")
	r.CommitFile("file", "base", "initial")
	r.WriteFile("file", "shown")
	setFutureFileTime(t, r, "file")
	h := openChangesHarness(t, r)
	mustClick(t, h, "Discard file")
	h.drain()
	mustClick(t, h, "Confirm Discard")
	h.drain()
	assertFileBytes(t, r, "file", "base")
}

func setFutureFileTime(t *testing.T, r *gitRepoFixture, rel string) {
	t.Helper()
	at := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(r.Path(), rel), at, at); err != nil {
		t.Fatal(err)
	}
}

func TestDiscardLaterEdit(t *testing.T) {
	for _, file := range []string{"tracked", "untracked", "index"} {
		t.Run(file, func(t *testing.T) {
			r := newGitRepo(t, "discard")
			r.CommitFile("tracked", "base", "initial")
			r.WriteFile("tracked", "shown")
			r.WriteFile("untracked", "shown")
			h := openChangesHarness(t, r)
			mustClick(t, h, "Discard All")
			h.ui.Frame()
			if b, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Discard"); !ok || !b.Disabled {
				t.Fatal("discard enabled before reading files")
			}
			h.drain()
			if file == "index" {
				r.WriteFile("tracked", "new index")
				r.Git("add", "--", "tracked")
				r.WriteFile("tracked", "shown")
			} else {
				r.WriteFile(file, "later edit")
			}
			wantTracked := readWorktreeFile(t, r, "tracked")
			wantUntracked := readWorktreeFile(t, r, "untracked")
			mustClick(t, h, "Confirm Discard")
			h.drain()
			if err := h.app.session.ActionErr(); err == nil || !strings.Contains(err.Error(), "index changed") {
				t.Fatalf("expected a refusal, got %v", err)
			}
			assertFileBytes(t, r, "tracked", wantTracked)
			assertFileBytes(t, r, "untracked", wantUntracked)
		})
	}
}

func TestDiscardLaterEditLoopbackSSH(t *testing.T) {
	meta, srv := loopbackSSHRepo(t)
	srv.WriteFile(t, meta.Path, "new.txt", []byte("shown"))
	h := newTestApp(t)
	h.openRepo(meta)
	h.drain()
	mustClick(t, h, "Discard new.txt")
	h.drain()
	srv.WriteFile(t, meta.Path, "new.txt", []byte("later edit"))
	mustClick(t, h, "Confirm Discard")
	h.drain()
	if h.app.session.ActionErr() == nil || string(srv.ReadFile(t, meta.Path, "new.txt")) != "later edit" {
		t.Fatal("SSH discard lost a later edit")
	}
}
