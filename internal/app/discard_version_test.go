package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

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
