package app

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// The setup functions of the second batch of screenshot scenes: the conflict
// list and the Merge Hunks editor, the five pages of the Settings window,
// the Fetch, Pull and Push dialogs, and the low Git version banner. Every
// input that could move a pixel between machines or runs is pinned here:
// commit timestamps are fixed, the SSH Keys page reads a throwaway home
// with one deterministic key pair, and the Git page reads a fixture global
// configuration instead of the machine's own.

// screenshotMorePinCommitDates fixes the author and committer timestamps of
// the fixture commits the setup is about to create. The env entry reaches
// the fixture's own git invocations through os.Environ, and the leaf
// subtest's t.Setenv restores the variable before capture.
func screenshotMorePinCommitDates(t *testing.T) {
	t.Helper()
	stamp := screenshotFixtureTime.Add(24 * time.Hour).UTC().Format(time.RFC3339)
	t.Setenv("GIT_AUTHOR_DATE", stamp)
	t.Setenv("GIT_COMMITTER_DATE", stamp)
}

// screenshotMoreOpenChanges opens the repository on the Changes page of the
// snapshot harness and drains the initial load, the snapshot-rendered
// spelling of openChangesHarness.
func screenshotMoreOpenChanges(t *testing.T, repo *gitRepoFixture) *testHarness {
	t.Helper()
	h := newSnapshotApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if h.app.route.page != pageChanges {
		t.Fatalf("initial page = %v, want pageChanges", h.app.route.page)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial snapshot load failed: %v", err)
	}
	return h
}

// screenshotMoreTwoFileConflict builds the conflict state the conflict-list
// and merge-hunks scenes capture: twoHunkMergeFixture's merge in progress
// with two conflict blocks inside f.txt, plus a second conflicted file
// g.txt written as a natural merge would have left it — the three stage
// entries by index plumbing, as the fixtures of the conflict tests build
// the conflicts a plain merge cannot produce, and the conflicted content
// with its markers in the working tree.
func screenshotMoreTwoFileConflict(t *testing.T, repo *gitRepoFixture) {
	t.Helper()
	twoHunkMergeFixture(t, repo)
	entry := ""
	for _, stage := range []struct {
		n       int
		content string
	}{
		{1, "g base\n"},
		{2, "g main\n"},
		{3, "g side\n"},
	} {
		blobOut, err := tryGitCommandStdin(repo.Path(), stage.content, "hash-object", "-w", "--stdin")
		if err != nil {
			t.Fatalf("fixture: write g.txt stage %d blob: %v\n%s", stage.n, err, blobOut)
		}
		entry += fmt.Sprintf("100644 %s %d\tg.txt\n", strings.TrimSpace(blobOut), stage.n)
	}
	if out, err := tryGitCommandStdin(repo.Path(), entry, "update-index", "--index-info"); err != nil {
		t.Fatalf("fixture: plumb g.txt conflict stages: %v\n%s", err, out)
	}
	repo.WriteFile("g.txt", "<<<<<<< HEAD\ng main\n=======\ng side\n>>>>>>> side\n")
	if lines := strings.Split(strings.TrimSpace(repo.Git("ls-files", "-u")), "\n"); len(lines) != 6 {
		t.Fatalf("fixture: unmerged entries = %q, want three stages for each of f.txt and g.txt", lines)
	}
}

// setupScreenshotConflictList captures the Changes page with the merge in
// progress: the Conflicted section listing f.txt and g.txt above the
// unstaged files, the first conflicted file selected and its conflict
// summary pane open with the quick resolutions.
func setupScreenshotConflictList(t *testing.T) *testHarness {
	t.Helper()
	screenshotMorePinCommitDates(t)
	repo := newDetGitRepo(t, "conflict-fixture")
	screenshotMoreTwoFileConflict(t, repo)

	h := screenshotMoreOpenChanges(t, repo)
	selectConflictRow(t, h, "f.txt")
	if !h.ui.HasText("Conflicted (2)") {
		t.Fatalf("conflict-list state missing the two-file Conflicted section; texts=%q", h.ui.Texts())
	}
	for _, path := range []string{"f.txt", "g.txt"} {
		if _, ok := h.ui.AccessByRole(ui.RoleListItem, "Conflicted "+path); !ok {
			t.Fatalf("conflict-list state missing the row of %s; texts=%q", path, h.ui.Texts())
		}
	}
	if !h.ui.HasText("Both sides modified this file.") {
		t.Fatalf("conflict-list state missing the summary explanation; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotMergeHunksEditor captures the same merge in progress with
// the hunk resolver of f.txt open: both conflict blocks in the visible
// area, their resolution buttons, and the conflicted draft in the result
// editor.
func setupScreenshotMergeHunksEditor(t *testing.T) *testHarness {
	t.Helper()
	screenshotMorePinCommitDates(t)
	repo := newDetGitRepo(t, "conflict-fixture")
	screenshotMoreTwoFileConflict(t, repo)

	h := screenshotMoreOpenChanges(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)
	h.ui.Frame()
	for _, want := range []string{"Conflict 1", "Conflict 2", "main-mid1", "side-mid1", "main-mid2", "side-mid2"} {
		if !h.ui.HasText(want) {
			t.Fatalf("merge-hunks-editor state missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	for _, control := range []struct {
		role  ui.Role
		label string
	}{
		{ui.RoleButton, "Use Ours for All Conflicts"},
		{ui.RoleButton, "Use Theirs for All Conflicts"},
		{ui.RoleButton, "Conflict 1: Use Ours"},
		{ui.RoleCheckBox, "Column layout"},
	} {
		if _, ok := h.ui.AccessByRole(control.role, control.label); !ok {
			t.Fatalf("merge-hunks-editor state missing the %s control; texts=%q", control.label, h.ui.Texts())
		}
	}
	return h
}

// screenshotMoreSettingsState builds the harness and Settings window tester
// of one Settings scene: no repository open, installed-editor scanning
// isolated from the host machine, the window opened through Cmd+comma via
// openSettingsTester, and the page's tab clicked as a user clicks it. A tab
// of "" keeps the General page the window opens on.
func screenshotMoreSettingsState(t *testing.T, tab string) (*testHarness, *ui.Tester) {
	t.Helper()
	stubEditorScan(t)
	h := newSnapshotApp(t)
	tt := openSettingsTester(t, h)
	if tab != "" {
		clickSettingsTab(t, tt, tab)
	}
	return h, tt
}

// setupScreenshotSettingsGeneral captures the General page of the Settings
// window as it opens: the appearance, commit order, tags, automatic
// refresh, refresh interval and terminal choices at the values of a fresh
// store. The stubbed editor scan never publishes before capture, so the
// Editor row stays hidden independently of the host's installed apps.
func setupScreenshotSettingsGeneral(t *testing.T) *testHarness {
	t.Helper()
	h, tt := screenshotMoreSettingsState(t, "")
	for _, want := range []string{"Appearance", "Commit Order", "Fetch all tags", "Refresh repository status automatically", "Terminal"} {
		if !tt.HasText(want) {
			t.Fatalf("settings-general state missing %q; texts=%q", want, tt.Texts())
		}
	}
	return h
}

// setupScreenshotSettingsDiff captures the Diff page of the Settings
// window: the font size and tab width radio rows, the change marks and
// whitespace checkboxes, and the external diff and merge tool pop-ups.
func setupScreenshotSettingsDiff(t *testing.T) *testHarness {
	t.Helper()
	h, tt := screenshotMoreSettingsState(t, "Diff")
	for _, want := range []string{"Diff Font Default", "Diff Tab Width 4", "Show +/- change marks", "Ignore whitespace changes", "External Diff Tool", "Merge Tool"} {
		if !tt.HasText(want) {
			t.Fatalf("settings-diff state missing %q; texts=%q", want, tt.Texts())
		}
	}
	return h
}

// setupScreenshotSettingsCommit captures the Commit page of the Settings
// window: the subject length limits, the page guide and the signed-off-by
// choice at the values of a fresh store.
func setupScreenshotSettingsCommit(t *testing.T) *testHarness {
	t.Helper()
	h, tt := screenshotMoreSettingsState(t, "Commit")
	for _, want := range []string{"Subject Soft Limit", "Subject Hard Limit", "Page guide at column", "Add Signed-off-by to commits", "Save Commit Settings"} {
		if !tt.HasText(want) {
			t.Fatalf("settings-commit state missing %q; texts=%q", want, tt.Texts())
		}
	}
	return h
}

// screenshotMoreIsolateGitGlobalConfig points the git invocations of the
// scene at an isolated fixture global configuration instead of the machine's
// one, so the Git page's identity inputs read the fixed fixture author
// rather than the user of the machine the baseline is rendered on.
func screenshotMoreIsolateGitGlobalConfig(t *testing.T) {
	t.Helper()
	path := isolatedPrefsGitConfig(t)
	content := "[user]\n\tname = Ada Lovelace\n\temail = ada@branchline.test\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write fixture gitconfig: %v", err)
	}
}

// setupScreenshotSettingsGit captures the Git page of the Settings window
// after its background reads settled: the global identity inputs filled
// from the fixture configuration, the Git Instance and ENV PATH pop-ups,
// and the verbose trace master switch.
func setupScreenshotSettingsGit(t *testing.T) *testHarness {
	t.Helper()
	screenshotMoreIsolateGitGlobalConfig(t)
	h, tt := screenshotMoreSettingsState(t, "Git")
	drainSettings(t, h, tt)
	for _, want := range []string{"Global User Information", "Git Instance", "ENV PATH", "Enable verbose Git output", "Save Git Settings"} {
		if !tt.HasText(want) {
			t.Fatalf("settings-git state missing %q; texts=%q", want, tt.Texts())
		}
	}
	for _, want := range []struct {
		label string
		value string
	}{
		{"Git user name", "Ada Lovelace"},
		{"Git user email", "ada@branchline.test"},
	} {
		field, ok := tt.AccessByRole(ui.RoleTextField, want.label)
		if !ok {
			t.Fatalf("settings-git state missing the %q field; texts=%q", want.label, tt.Texts())
		}
		if field.Value != want.value {
			t.Fatalf("settings-git %q = %q, want the fixture value %q", want.label, field.Value, want.value)
		}
	}
	return h
}

// --- deterministic SSH key fixture ---

// The key pair of the SSH Keys scene is derived from this fixed seed: the
// fingerprint and the public key line in the capture never change between
// runs, machines, or the light and dark captures of one run, and nothing
// secret ever enters the tree — the fixture files are generated into a
// temporary home at test time.
var screenshotMoreSSHKeySeed = bytes.Repeat([]byte{0x42}, ed25519.SeedSize)

// screenshotMoreSSHString appends one length-prefixed string in the wire
// encoding the OpenSSH formats use.
func screenshotMoreSSHString(buf *bytes.Buffer, data []byte) {
	_ = binary.Write(buf, binary.BigEndian, uint32(len(data)))
	buf.Write(data)
}

// screenshotMoreMarshalEd25519PublicBlob encodes the public key blob of an
// ed25519 key: the type string and the 32-byte key, length-prefixed.
func screenshotMoreMarshalEd25519PublicBlob(pub ed25519.PublicKey) []byte {
	var buf bytes.Buffer
	screenshotMoreSSHString(&buf, []byte("ssh-ed25519"))
	screenshotMoreSSHString(&buf, pub)
	return buf.Bytes()
}

// screenshotMoreMarshalEd25519PrivateBody encodes the unencrypted body of
// an OpenSSH private key file (cipher none): the openssh-key-v1 header,
// the none cipher and KDF answers, the public blob, and the private
// section with its fixed check integers, key halves, comment and padding.
func screenshotMoreMarshalEd25519PrivateBody(priv ed25519.PrivateKey, comment string) []byte {
	var buf bytes.Buffer
	buf.WriteString("openssh-key-v1\x00")
	screenshotMoreSSHString(&buf, []byte("none"))
	screenshotMoreSSHString(&buf, []byte("none"))
	screenshotMoreSSHString(&buf, nil)
	_ = binary.Write(&buf, binary.BigEndian, uint32(1))
	screenshotMoreSSHString(&buf, screenshotMoreMarshalEd25519PublicBlob(priv.Public().(ed25519.PublicKey)))

	var sec bytes.Buffer
	_ = binary.Write(&sec, binary.BigEndian, uint32(0x01020304))
	_ = binary.Write(&sec, binary.BigEndian, uint32(0x01020304))
	screenshotMoreSSHString(&sec, []byte("ssh-ed25519"))
	screenshotMoreSSHString(&sec, priv.Public().(ed25519.PublicKey))
	screenshotMoreSSHString(&sec, priv)
	screenshotMoreSSHString(&sec, []byte(comment))
	for pad := byte(1); sec.Len()%8 != 0; pad++ {
		sec.WriteByte(pad)
	}
	screenshotMoreSSHString(&buf, sec.Bytes())
	return buf.Bytes()
}

// screenshotMoreWriteSSHKeyPair writes the deterministic ed25519 key pair
// named name into dir, so the SSH Keys page lists one real row: the
// private key in the unencrypted OpenSSH format ssh-keygen writes, and the
// public line with its fixed comment. The private half exists only inside
// the test's temporary home; the seed above is fixture data, never a
// credential.
func screenshotMoreWriteSSHKeyPair(t *testing.T, dir, name string) {
	t.Helper()
	priv := ed25519.NewKeyFromSeed(screenshotMoreSSHKeySeed)
	pub := priv.Public().(ed25519.PublicKey)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir fixture SSH folder: %v", err)
	}
	body := screenshotMoreMarshalEd25519PrivateBody(priv, "fixture@branchline.test")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: body})
	privPath := filepath.Join(dir, name)
	if err := os.WriteFile(privPath, pemBytes, 0o600); err != nil {
		t.Fatalf("write fixture private key: %v", err)
	}
	blob := screenshotMoreMarshalEd25519PublicBlob(pub)
	pubLine := "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob) + " fixture@branchline.test\n"
	if err := os.WriteFile(privPath+".pub", []byte(pubLine), 0o644); err != nil {
		t.Fatalf("write fixture public key: %v", err)
	}

	// The encoding above is written once and read forever: prove with the
	// real ssh-keygen that the private key parses and its fingerprint is
	// the one the public line yields.
	out, err := exec.Command(sshKeygenPath(t), "-y", "-P", "", "-f", privPath).CombinedOutput()
	if err != nil {
		t.Fatalf("the fixture private key does not parse: %v\n%s", err, out)
	}
	derived := strings.TrimSpace(string(out))
	if derived != strings.TrimRight(pubLine, "\n") {
		t.Fatalf("the fixture private key derives %q, want the public line %q", derived, pubLine)
	}
}

// setupScreenshotSettingsSSHKeys captures the SSH Keys page of the
// Settings window over a throwaway home directory, so the machine's own
// ~/.ssh never enters the capture: one deterministic key pair lists with
// its Use checkbox, type and fingerprint, selected so its comment and
// public key fill the details pane.
func setupScreenshotSettingsSSHKeys(t *testing.T) *testHarness {
	t.Helper()
	home := isolateSSHKeysTest(t)
	dir := filepath.Join(home, ".ssh")
	screenshotMoreWriteSSHKeyPair(t, dir, "id_ed25519")
	stubEditorScan(t)

	h := newSnapshotApp(t)
	tt := openSSHKeysPage(t, h)
	if err := tt.Click("id_ed25519"); err != nil {
		t.Fatalf("select the key row: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if box, ok := tt.AccessByRole(ui.RoleCheckBox, "Use id_ed25519"); !ok {
		t.Fatalf("settings-ssh-keys state missing the Use checkbox; texts=%q", tt.Texts())
	} else if box.Checked {
		t.Fatal("settings-ssh-keys state shows the fixture key active although nothing activated it")
	}
	if !tt.HasText("SHA256:") {
		t.Fatalf("settings-ssh-keys state missing the fingerprint; texts=%q", tt.Texts())
	}
	if !tt.HasText("Copy Public Key") || !tt.HasText("New SSH Key") {
		t.Fatalf("settings-ssh-keys state missing its actions; texts=%q", tt.Texts())
	}
	return h
}

// setupScreenshotFetchDialog captures the Fetch dialog opened from the
// toolbar of the rich repository: the upstream's remote chosen, and the
// three fetch checkboxes at the defaults of a fresh store.
func setupScreenshotFetchDialog(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	h := newSnapshotApp(t)
	openSyncRepo(t, h, r.StoreRepo())
	openToolbarFetchDialog(t, h)
	if !h.ui.HasText("Fetch the latest changes from a remote.") {
		t.Fatalf("fetch-dialog state missing its description; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotPullDialog captures the Pull dialog opened from the
// toolbar of the rich repository: the upstream's remote and branch chosen,
// the Into line, and the rebase and stash checkboxes.
func setupScreenshotPullDialog(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	h := newSnapshotApp(t)
	openSyncRepo(t, h, r.StoreRepo())
	openToolbarPullDialog(t, h)
	if !h.ui.HasText("Rebase instead of merge") || !h.ui.HasText("Stash and reapply local changes") {
		t.Fatalf("pull-dialog state missing its checkboxes; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotPushDialog captures the Push dialog opened from the
// toolbar of the rich repository: the local branch, the remote and its
// branch name, upstream tracking, and the force and tags choices.
func setupScreenshotPushDialog(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	h := newSnapshotApp(t)
	openSyncRepo(t, h, r.StoreRepo())
	openToolbarPushDialog(t, h)
	if !h.ui.HasText("Set upstream tracking") || !h.ui.HasText("Force push (with lease)") {
		t.Fatalf("push-dialog state missing its checkboxes; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotCustomCommandOutput runs a shell custom command of the
// feature branch — output a few fixed lines, nothing of the repository in
// them — and captures the output dialog the finished run opens: the success
// status, the output in its scroll, and the Copy Output and Close buttons.
func setupScreenshotCustomCommandOutput(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")

	h := newSnapshotApp(t)
	seedCommands(t, h,
		store.CustomCommand{
			Name:       "Review recent commits",
			Command:    `printf '%s\n' '8f4d2c1 Use greeting helper in main' 'a1b9e07 Handle empty names in greeting' 'c3e5f28 Add greeting helper'`,
			Kind:       "bash",
			Target:     "branch",
			ShowOutput: true,
		},
	)
	h.openRepo(r.StoreRepo())
	h.drain()
	if err := h.ui.RightClick("feature"); err != nil {
		t.Fatalf("right-click feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Review recent commits"); err != nil {
		t.Fatalf("choose Review recent commits: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()
	if !h.ui.HasText("Finished.") || !h.ui.HasText("8f4d2c1 Use greeting helper in main") {
		t.Fatalf("custom-command-output state missing status or output; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleDialog, "Review recent commits"); !ok {
		t.Fatalf("custom-command-output state missing its dialog; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotGitVersionBanner captures the Changes page of the rich
// repository opened behind a version probe answering Git 2.24.1: the
// non-blocking banner across the top names the low version with its
// Dismiss button, over the ordinary page.
func setupScreenshotGitVersionBanner(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	over := newVersionOverrideExecutor()
	over.armVersion("git version 2.24.1", nil)
	h := newSnapshotApp(t)
	installVersionOverrides(h, map[string]*versionOverrideExecutor{r.Path(): over})
	h.openRepo(r.StoreRepo())
	h.drain()
	if !h.app.session.Loaded() {
		t.Fatal("repository behind the low-version probe failed to open")
	}
	if !h.ui.HasText("Git 2.24.1 is older than 2.25") {
		t.Fatalf("git-version-banner state missing the banner text; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.Find("Dismiss Git Version Warning"); !ok {
		t.Fatalf("git-version-banner state missing the dismiss button; texts=%q", h.ui.Texts())
	}
	return h
}
