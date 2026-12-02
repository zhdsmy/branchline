package app

// Layout tests of the commit box's action row: the Amend checkbox, the HEAD
// hash, the Sign checkbox, the signing key button and the Commit button.
// The key button carries the whole signing key — a 16 character key ID, a
// 40 character fingerprint, or a key::ssh-ed25519 string far longer — so it
// is the one control of the row that shrinks, its text cut in the middle.
// These tests prove the Commit button keeps its full width inside the
// commit area at the default and the minimum window size for every key
// shape, and still commits when clicked.

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// commitRowFingerprint40 is a full 40-character OpenPGP fingerprint shape.
const commitRowFingerprint40 = "0123456789ABCDEF01234567AB12CD34EF567890"

// commitRowSSHKey is a user.signingkey value in the key::ssh-ed25519 shape:
// far longer than any fingerprint, so the key button can never show it all.
const commitRowSSHKey = "key::ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFakeTestKeyMaterialForLayoutOnlyDoNotUseAnywhere0x"

// openCommitRowHarness opens the Changes page of a repository that signs
// every commit with key as its persisted signing key choice. The gpg of the
// repository is the test's own fake; nothing touches a real keyring.
func openCommitRowHarness(t *testing.T, name, key string) (*gitRepoFixture, *testHarness) {
	t.Helper()
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, name)
	repo.CommitFile("base.txt", "base\n", "initial commit")
	commitSignInstallLocalFakeGPG(t, repo)
	repo.Git("config", "commit.gpgsign", "true")
	repo.WriteFile("work.txt", "work\n")
	r := repo.StoreRepo()
	r.Local.GPGKey = key
	h := newTestApp(t)
	h.openRepo(r)
	h.drain()
	h.drain()
	if h.app.route.page != pageChanges {
		t.Fatalf("initial page = %v, want pageChanges", h.app.route.page)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial snapshot load failed: %v", err)
	}
	return repo, h
}

// commitRowControls reads the geometry of the commit action row: the Commit
// and Signing Key buttons, and the commit message field whose content width
// the action row shares, both children of the same full-width column.
func commitRowControls(t *testing.T, h *testHarness) (commit, key, area ui.AccessInfo) {
	t.Helper()
	commit = changesAccessButton(t, h, "Commit")
	key = changesAccessButton(t, h, "Signing Key")
	var ok bool
	area, ok = h.ui.AccessByRole(ui.RoleTextField, "Commit message")
	if !ok {
		t.Fatalf("no Commit message field; texts=%q", h.ui.Texts())
	}
	return commit, key, area
}

// assertCommitRowFits proves the Commit button is whole inside the window
// and the commit area, that it does not overlap the key button, and that
// the key button does not reach past the commit area either. The controls
// of the action row are laid out inside the row's width, which the message
// field's width matches exactly: a control reaching beyond the field's
// right edge has escaped the row into the padding or the split's clip.
func assertCommitRowFits(t *testing.T, h *testHarness, width, height int) {
	t.Helper()
	commit, key, area := commitRowControls(t, h)
	w, hh := float32(width), float32(height)
	if commit.Bounds.X < -0.5 || commit.Bounds.X+commit.Bounds.W > w+0.5 ||
		commit.Bounds.Y < -0.5 || commit.Bounds.Y+commit.Bounds.H > hh+0.5 {
		t.Errorf("Commit bounds %+v outside the %dx%d window", commit.Bounds, width, height)
	}
	areaRight := area.Bounds.X + area.Bounds.W
	if commit.Bounds.X+commit.Bounds.W > areaRight+0.5 {
		t.Errorf("Commit right edge %.2f past the commit area right edge %.2f; key=%+v area=%+v",
			commit.Bounds.X+commit.Bounds.W, areaRight, key.Bounds, area.Bounds)
	}
	if key.Bounds.X+key.Bounds.W > commit.Bounds.X+0.5 {
		t.Errorf("key button %+v overlaps the Commit button %+v", key.Bounds, commit.Bounds)
	}
	if key.Bounds.X < area.Bounds.X-0.5 || key.Bounds.X+key.Bounds.W > areaRight+0.5 {
		t.Errorf("key button %+v outside the commit area [%.2f, %.2f]", key.Bounds, area.Bounds.X, areaRight)
	}
	// Tester.Find locates the row's controls by their labels and text; both
	// the button and its caption stay inside the commit area too.
	for _, name := range []string{"Commit", "Signing Key"} {
		r, ok := h.ui.Find(name)
		if !ok {
			t.Errorf("Find(%q) missed", name)
			continue
		}
		if r.X+r.W > areaRight+0.5 {
			t.Errorf("Find(%q) right edge %.2f past the commit area right edge %.2f", name, r.X+r.W, areaRight)
		}
	}
	if t.Failed() {
		t.Logf("texts=%q", h.ui.Texts())
		t.FailNow()
	}
}

// assertCommitRowCommits clicks the Commit button where it lies and proves
// a signed commit lands: the working tree file is committed and the commit
// carries the gpgsig header the fake gpg writes.
func assertCommitRowCommits(t *testing.T, repo *gitRepoFixture, h *testHarness, subject string) {
	t.Helper()
	commitSignStageFileForTest(t, repo, h, "work.txt")
	typeCommitMessage(t, h, subject)
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	if got := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); got != subject {
		t.Fatalf("commit subject = %q, want %q", got, subject)
	}
	if raw := repo.Git("cat-file", "commit", "HEAD"); !strings.Contains(raw, "gpgsig") {
		t.Fatalf("the commit carries no gpgsig header:\n%s", raw)
	}
}

// resizeCommitRowWindow puts the window at the given size and settles it.
func resizeCommitRowWindow(t *testing.T, h *testHarness, width, height int) {
	t.Helper()
	h.ui.SetSize(width, height)
	h.ui.Frame()
	h.ui.Frame()
}

// commitRowScenario is one shape of the signing key row: the key string the
// button carries and whether Amend shows the HEAD hash beside it.
type commitRowScenario struct {
	name  string
	key   string
	amend bool
}

func commitRowScenarios() []commitRowScenario {
	return []commitRowScenario{
		{name: "key ID 16", key: commitSignKeyID},
		{name: "fingerprint 40", key: commitRowFingerprint40},
		{name: "ssh key string", key: commitRowSSHKey},
		{name: "amend head hash", key: commitRowFingerprint40, amend: true},
	}
}

// At the default window size the whole action row of the commit box fits
// for every key shape: the key button narrows instead of pushing the Commit
// button out, and the Commit button still commits.
func TestCommitRowFitsDefaultWindow(t *testing.T) {
	for _, sc := range commitRowScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			repo, h := openCommitRowHarness(t, "rowfit-wide-"+strings.ReplaceAll(sc.name, " ", "-"), sc.key)
			if info := commitSignCheckbox(t, h); !info.Checked {
				t.Fatal("Sign does not start ticked with commit.gpgsign=true")
			}
			if sc.amend {
				selectAmend(t, h)
				h.drain()
			}
			resizeCommitRowWindow(t, h, 1180, 780)
			assertCommitRowFits(t, h, 1180, 780)
			assertCommitRowCommits(t, repo, h, "fit at the default window")
		})
	}
}

// At the minimum window size the action row fits the same way.
func TestCommitRowFitsMinimumWindow(t *testing.T) {
	for _, sc := range commitRowScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			repo, h := openCommitRowHarness(t, "rowfit-min-"+strings.ReplaceAll(sc.name, " ", "-"), sc.key)
			if sc.amend {
				selectAmend(t, h)
				h.drain()
			}
			resizeCommitRowWindow(t, h, 880, 580)
			assertCommitRowFits(t, h, 880, 580)
			assertCommitRowCommits(t, repo, h, "fit at the minimum window")
		})
	}
}

// The caption the key button cuts in the middle is not where the whole key
// lives: resting the pointer on the button shows the complete key in its
// tooltip, and the default choice says whose key the commit is signed with.
func TestCommitRowFitsKeyTooltipHasFullKey(t *testing.T) {
	t.Run("chosen key", func(t *testing.T) {
		_, h := openCommitRowHarness(t, "rowtip-key", commitRowSSHKey)
		hoverButtonCenter(t, h, "Signing Key")
		if !h.ui.HasText("Signing key: " + commitRowSSHKey) {
			t.Fatalf("the tooltip does not carry the complete key; texts=%q", h.ui.Texts())
		}
	})
	t.Run("default key", func(t *testing.T) {
		_, h := openCommitRowHarness(t, "rowtip-default", "")
		hoverButtonCenter(t, h, "Signing Key")
		if !h.ui.HasText("Signing key: the default key of the git configuration or gpg") {
			t.Fatalf("the tooltip does not name the default key choice; texts=%q", h.ui.Texts())
		}
	})
}

// Replacing Button's built-in text with a truncating child keeps the same
// button metrics when the key fits, keeps the accessible name "Signing Key",
// and stays focusable and activatable from the keyboard.
func TestCommitRowFitsKeyButtonAccessAndKeyboard(t *testing.T) {
	t.Run("short key matches plain button metrics", func(t *testing.T) {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Padding(12).Gap(8).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Button(c.Key("plain"), "Key: Default").Label("Plain").FontSize(11).Padding(2, 6)
				})
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					b := ui.Button(c.Key("child"), "").Label("Child").FontSize(11).Padding(2, 6).Shrink(1).MaxWidth(signKeyButtonMaxWidth)
					b.Children(func() {
						ui.Text(c, "Key: Default").SingleLine().TruncateMiddle().Shrink(1).MinWidth(0)
					})
				})
			})
		}, 400, 120)
		tt.Frame()
		plain, ok := tt.AccessByRole(ui.RoleButton, "Plain")
		if !ok {
			t.Fatal("Plain button missing")
		}
		child, ok := tt.AccessByRole(ui.RoleButton, "Child")
		if !ok {
			t.Fatal("Child button missing")
		}
		if plain.Bounds.W != child.Bounds.W || plain.Bounds.H != child.Bounds.H {
			t.Fatalf("short key button bounds = %+v, want same W/H as plain button %+v", child.Bounds, plain.Bounds)
		}
	})

	t.Run("keyboard focus and activation open dialog", func(t *testing.T) {
		_, h := openCommitRowHarness(t, "rowkey-kbd", commitRowFingerprint40)
		// Focus the Sign Commit checkbox right before the key button by
		// toggling it off and back on, then Tab onto Signing Key and press Space.
		mustClick(t, h, "Sign Commit")
		mustClick(t, h, "Sign Commit")
		h.ui.Key(0, ui.KeyTab)
		h.ui.Frame()
		btn, ok := h.ui.AccessByRole(ui.RoleButton, "Signing Key")
		if !ok {
			t.Fatalf("Signing Key button missing; texts=%q", h.ui.Texts())
		}
		if !btn.Focused {
			t.Fatalf("Tab from Sign Commit did not focus Signing Key; info=%+v", btn)
		}
		h.ui.Key(0, ui.KeySpace)
		h.drain()
		if !h.ui.HasText("Signing key Default") || !h.ui.HasText("Cancel") {
			t.Fatalf("pressing Space on Signing Key did not open the key dialog; texts=%q", h.ui.Texts())
		}
	})
}
