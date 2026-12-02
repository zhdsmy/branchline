package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Single tags on a configured Linux SSH container (sshlab): the New Tag
// dialog creates a lightweight tag at HEAD and an annotated tag — its
// message holding non-ASCII letters — at a typed non-HEAD commit on the
// server, the tag row's Push publishes them to the server's bare remote with
// identical object ids, and the force push overwrites a moved remote tag
// only through the probed lease and the explicit agreement, never when the
// lease is stale. Delete from Remote removes the bare's tag while the local
// one survives; deleting the local tag leaves the bare untouched.
func TestConfiguredLinuxTags(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	repoDir := repo.Path
	bareDir := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
	srv.RunGit(t, repoDir, "push", "-q", "origin", "main")

	// A second commit on the server, so the first one is a non-HEAD target.
	first := srv.RunGit(t, repoDir, "rev-parse", "HEAD")
	srv.WriteFile(t, repoDir, "b.txt", []byte("two\n"))
	srv.RunGit(t, repoDir, "add", "b.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "second commit")
	second := srv.RunGit(t, repoDir, "rev-parse", "HEAD")

	h := newTestApp(t)
	closeSync(t, h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	// A lightweight tag at HEAD through the real dialog.
	if err := h.ui.Click("New Tag"); err != nil {
		t.Fatalf("click New Tag: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.ui.Type("lx")
	h.ui.Frame()
	if err := h.ui.Click("Create Tag"); err != nil {
		t.Fatalf("click Create Tag: %v", err)
	}
	h.drain()
	if !sshTagRefExists(t, srv, repoDir, "lx") {
		t.Fatal("lx was not created on the server")
	}
	if got := srv.RunGit(t, repoDir, "cat-file", "-t", "refs/tags/lx"); got != "commit" {
		t.Fatalf("lx object type = %q, want commit (lightweight)", got)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/tags/lx"); got != second {
		t.Fatalf("lx target = %q, want HEAD %q", got, second)
	}

	// An annotated tag on the first commit, typed into the target field, with
	// a message holding non-ASCII letters.
	if err := h.ui.Click("New Tag"); err != nil {
		t.Fatalf("click New Tag again: %v", err)
	}
	h.ui.Frame()
	focusField(t, h, "Target commit")
	clearInput(t, h.ui)
	h.ui.Type(first)
	h.ui.Frame()
	focusField(t, h, "Tag name")
	h.ui.Type("ann")
	h.ui.Frame()
	focusField(t, h, "Tag message")
	h.ui.Type("发布 数据 notes")
	h.ui.Frame()
	if err := h.ui.Click("Create Tag"); err != nil {
		t.Fatalf("click Create Tag for ann: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected tag create error: %v", err)
	}
	if got := srv.RunGit(t, repoDir, "cat-file", "-t", "refs/tags/ann"); got != "tag" {
		t.Fatalf("ann object type = %q, want tag (annotated)", got)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/tags/ann^{}"); got != first {
		t.Fatalf("ann commit = %q, want the non-HEAD commit %q", got, first)
	}
	if got := srv.RunGit(t, repoDir, "for-each-ref", "--format=%(contents)", "refs/tags/ann"); strings.TrimSpace(got) != "发布 数据 notes" {
		t.Fatalf("ann message = %q, want %q", got, "发布 数据 notes")
	}
	lxOID := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "refs/tags/lx"))
	annOID := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "refs/tags/ann"))
	if lxOID != second {
		t.Fatalf("fixture: lx oid = %q, want the commit %q itself", lxOID, second)
	}
	if annOID == first || annOID == second {
		t.Fatalf("fixture: annotated ann oid %q must be its own tag object, not the commit", annOID)
	}

	// Push the annotated tag: the bare holds the identical tag object.
	openTagPushDialog(t, h, "ann")
	if err := h.ui.Click("Confirm Push Tag"); err != nil {
		t.Fatalf("click Confirm Push Tag for ann: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("pushing ann failed: %v", err)
	}
	if !sshBareTagExists(t, srv, bareDir, "ann") {
		t.Fatal("ann did not reach the bare remote")
	}
	if got := sshBareTagOID(t, srv, bareDir, "ann"); got != annOID {
		t.Fatalf("bare ann = %q, want the local object %q", got, annOID)
	}

	// Push the lightweight tag, then move the bare's tag onto the first
	// commit: the force push overwrites it only after the probe and the
	// explicit agreement.
	openTagPushDialog(t, h, "lx")
	if err := h.ui.Click("Confirm Push Tag"); err != nil {
		t.Fatalf("click Confirm Push Tag for lx: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("pushing lx failed: %v", err)
	}
	if got := sshBareTagOID(t, srv, bareDir, "lx"); got != lxOID {
		t.Fatalf("bare lx = %q, want the local object %q", got, lxOID)
	}

	srv.RunGit(t, bareDir, "update-ref", "refs/tags/lx", first)
	openTagPushDialog(t, h, "lx")
	clickForcePushBox(t, h)
	h.drain()
	if !h.ui.HasText("will be overwritten") {
		t.Fatalf("overwrite warning missing; texts=%q", h.ui.Texts())
	}
	clickForceAgreement(t, h)
	if err := h.ui.Click("Confirm Force Push Tag"); err != nil {
		t.Fatalf("click Confirm Force Push Tag: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("confirmed force push of lx failed: %v", err)
	}
	if got := sshBareTagOID(t, srv, bareDir, "lx"); got != lxOID {
		t.Fatalf("bare lx after the force push = %q, want %q", got, lxOID)
	}

	// Probe the remote again, then move the bare's tag behind the dialog's
	// back: the stale lease refuses atomically and the moved tag survives.
	openTagPushDialog(t, h, "lx")
	clickForcePushBox(t, h)
	h.drain()
	clickForceAgreement(t, h)
	srv.RunGit(t, bareDir, "update-ref", "refs/tags/lx", first)
	if err := h.ui.Click("Confirm Force Push Tag"); err != nil {
		t.Fatalf("click Confirm Force Push Tag with a stale lease: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("stale force push of lx produced no error")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); !ok {
		t.Fatalf("no Repository Error after the stale force push; texts=%q", h.ui.Texts())
	}
	if got := sshBareTagOID(t, srv, bareDir, "lx"); got != first {
		t.Fatalf("bare lx after the refused force push = %q, want the moved %q untouched", got, first)
	}
	if err := h.ui.Click("Dismiss Error"); err != nil {
		t.Fatalf("dismiss the stale lease error: %v", err)
	}
	h.ui.Frame()

	// Delete from Remote: canceling leaves the bare's tag in place, the
	// confirmed delete removes it there while the local tag survives.
	chooseTagMenuItem(t, h, "lx", "Delete from Remote…", "Delete Tag from Remote")
	h.drain()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Delete Remote Tag"); !ok || btn.Disabled {
		t.Fatalf("Confirm Delete Remote Tag missing after the probe; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Delete Tag from Remote: %v", err)
	}
	h.ui.Frame()
	if got := sshBareTagOID(t, srv, bareDir, "lx"); got != first {
		t.Fatalf("bare lx after canceling the remote delete = %q, want unchanged %q", got, first)
	}

	chooseTagMenuItem(t, h, "lx", "Delete from Remote…", "Delete Tag from Remote")
	h.drain()
	if err := h.ui.Click("Confirm Delete Remote Tag"); err != nil {
		t.Fatalf("click Confirm Delete Remote Tag: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Linux SSH remote tag delete failed: %v", err)
	}
	if sshBareTagExists(t, srv, bareDir, "lx") {
		t.Fatal("lx survived on the bare remote after the confirmed deletion")
	}
	if !sshTagRefExists(t, srv, repoDir, "lx") {
		t.Fatal("the remote deletion removed the server's local tag lx")
	}

	// Delete the local tag: canceled first, then confirmed — the local tag is
	// removed while every reference of the bare remote stays exactly as it was.
	openTagDeleteDialog(t, h, "lx")
	h.drain()
	if !h.ui.HasText("Lightweight tag") {
		t.Fatalf("lightweight kind not shown; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Delete Tag: %v", err)
	}
	h.ui.Frame()
	if !sshTagRefExists(t, srv, repoDir, "lx") {
		t.Fatal("lx was deleted even though the dialog was canceled")
	}

	bareBefore := srv.RunGit(t, bareDir, "for-each-ref")
	openTagDeleteDialog(t, h, "lx")
	h.drain()
	if err := h.ui.Click("Confirm Delete Tag"); err != nil {
		t.Fatalf("click Confirm Delete Tag: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Linux SSH local tag delete failed: %v", err)
	}
	if sshTagRefExists(t, srv, repoDir, "lx") {
		t.Fatal("lx survived the confirmed local delete on the server")
	}
	if got := srv.RunGit(t, bareDir, "for-each-ref"); got != bareBefore {
		t.Fatalf("the bare remote changed while deleting a local tag:\nbefore=%q\nafter=%q", bareBefore, got)
	}
	if !sshTagRefExists(t, srv, repoDir, "ann") {
		t.Fatal("deleting lx removed the wrong tag: ann is gone")
	}
}
