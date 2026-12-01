package app

import (
	"image/color"
	"strings"
	"testing"
)

// A PNG changed in one commit of a configured Linux SSH repository (sshlab)
// previews both sides over the connection: the parent's smaller red image
// against the commit's larger blue one, sizes and content read on the
// server.
func TestConfiguredLinuxImageDiff(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	v1 := pngImageBytes(t, 24, 16, color.RGBA{R: 200, G: 40, B: 40, A: 255})
	v2 := pngImageBytes(t, 32, 20, color.RGBA{R: 40, G: 80, B: 200, A: 255})
	srv.WriteFile(t, repo.Path, "pic.png", v1)
	srv.RunGit(t, repo.Path, "add", "--", "pic.png")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "add pic")
	srv.WriteFile(t, repo.Path, "pic.png", v2)
	srv.RunGit(t, repo.Path, "commit", "-q", "-a", "-m", "recolor pic")
	head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	mustClick(t, h, "History")
	h.ui.Frame()
	h.drain()
	clickCommitRow(t, h, head, "recolor pic")
	h.drain()
	mustClick(t, h, fileRowLabel("pic.png"))
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))
}
