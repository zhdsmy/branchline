package app

import (
	"testing"
)

// setupScreenshotLFSDialog captures the Git LFS dialog of an initialized
// repository: the fixed version of the stand-in, two tracked patterns, and
// the preview of *.psd listing the fixture's two files. Everything moving —
// the git-lfs lookup, the version, the file names — is frozen: the stand-in
// under the controlled PATH prints one version line, and the fixture's
// files never change.
func setupScreenshotLFSDialog(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	r.WriteFile(".gitattributes", "*.psd filter=lfs diff=lfs merge=lfs -text\nvideo/*.mov filter=lfs\n")
	r.WriteFile("art/logo.psd", "logo\n")
	r.WriteFile("art/icon.psd", "icon\n")
	r.WriteFile("video/clip.mov", "clip\n")
	r.Git("add", "-A")
	r.Git("commit", "-q", "-m", "Add artwork")
	r.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	r.Git("config", "filter.lfs.process", "git-lfs filter-process")

	h := newSnapshotApp(t)
	installLFSEnvironment(t, h, true)
	rig := installMenuBar(h)
	h.openRepo(r.StoreRepo())
	h.drain()

	clickMenuItem(t, rig, menuIDLFS)
	h.ui.Frame()
	if !lfsUI(h.app).open {
		t.Fatalf("lfs dialog scene: the dialog did not open; texts=%q", h.ui.Texts())
	}
	h.drain()

	for _, want := range []string{"git-lfs/3.6.1", "*.psd", "video/*.mov", "Tracked Patterns", "Objects"} {
		if !h.ui.HasText(want) {
			t.Fatalf("lfs dialog scene missing %q; texts=%q", want, h.ui.Texts())
		}
	}

	// Type the pattern and preview it, so the scene carries the listing.
	typeInLFSField(t, h, "Pattern to Track", "*.psd")
	clickLFSButton(t, h, "Preview Matches")
	h.drain()
	for _, want := range []string{"art/icon.psd", "art/logo.psd"} {
		if countAccessNamed(h.ui, want) == 0 {
			t.Fatalf("lfs dialog scene preview missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	return h
}

// setupScreenshotLFSFiles captures the Git LFS dialog with its files
// listing shown: three fixed rows — one downloaded and locked by Ada, one
// pointer-only, one plainly downloaded — of the stand-in's fixed answers.
// Everything moving is frozen: the object ids, the owner and the paths
// come from the fixture files the test writes.
func setupScreenshotLFSFiles(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	r.WriteFile(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	r.WriteFile("art/logo.bin", "logo\n")
	r.WriteFile("art/icon.bin", "icon\n")
	r.WriteFile("video/clip.bin", "clip\n")
	r.Git("add", "-A")
	r.Git("commit", "-q", "-m", "Add artwork")
	r.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	r.Git("config", "filter.lfs.process", "git-lfs filter-process")

	h := newSnapshotApp(t)
	installLFSEnvironment(t, h, true)
	lfsFilesStateWrite(t, "ls-files.txt", "aaaa1111 * art/logo.bin\nbbbb2222 - art/icon.bin\ncccc3333 * video/clip.bin\n")
	lfsFilesStateWrite(t, "locks.json", `[{"path":"art/logo.bin","owner":{"name":"Ada"},"id":"42"}]`)
	rig := installMenuBar(h)
	h.openRepo(r.StoreRepo())
	h.drain()

	clickMenuItem(t, rig, menuIDLFS)
	h.ui.Frame()
	if !lfsUI(h.app).open {
		t.Fatalf("lfs files scene: the dialog did not open; texts=%q", h.ui.Texts())
	}
	h.drain()

	clickLFSShowFiles(t, h)
	h.drain()
	for _, want := range []string{
		"art/logo.bin, Downloaded, Locked by Ada",
		"art/icon.bin, Pointer only",
		"video/clip.bin, Downloaded",
	} {
		if countAccessNamed(h.ui, want) == 0 {
			t.Fatalf("lfs files scene missing row %q; texts=%q", want, h.ui.Texts())
		}
	}
	return h
}

// setupScreenshotLFSNotInstalled captures the Git LFS dialog of a machine
// without git-lfs: the controlled PATH holds none, so the not-installed
// state shows whatever the host machine carries.
func setupScreenshotLFSNotInstalled(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	r.WriteFile("a.txt", "one\n")
	r.Git("add", "-A")
	r.Git("commit", "-q", "-m", "Initial commit")

	h := newSnapshotApp(t)
	installLFSEnvironment(t, h, false)
	rig := installMenuBar(h)
	h.openRepo(r.StoreRepo())
	h.drain()

	clickMenuItem(t, rig, menuIDLFS)
	h.ui.Frame()
	if !lfsUI(h.app).open {
		t.Fatalf("lfs not-installed scene: the dialog did not open; texts=%q", h.ui.Texts())
	}
	h.drain()

	for _, want := range []string{"Git LFS is not installed on this Mac.", "Install git-lfs, then open this dialog again."} {
		if !h.ui.HasText(want) {
			t.Fatalf("lfs not-installed scene missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	return h
}
