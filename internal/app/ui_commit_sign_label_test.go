package app

// Tests of the signing key button's short caption: signKeyShortName maps
// every key shape to a name short enough to tell keys apart in the commit
// box's narrow row, and the button shows that name untruncated for the key
// shapes a short form exists for, with the complete key in the tooltip.

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestSignKeyShortName covers every shape a user.signingkey value takes:
// key IDs and fingerprints in hex, key:: literal keys, public key file
// paths, and anything else passing through unchanged.
func TestSignKeyShortName(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string
		want string
	}{
		{"empty is default", "", "Default"},
		{"key ID 16", "AB12CD34EF567890", "567890"},
		{"fingerprint 40", "0123456789ABCDEF01234567AB12CD34EF567890", "567890"},
		{"hex exactly 8", "ABCDEF12", "CDEF12"},
		{"hex lowercase", "ab12cd34ef567890", "567890"},
		{"hex mixed case", "Ab12cD34eF567890", "567890"},
		{"hex 0x prefix", "0xAB12CD34EF567890", "567890"},
		{"hex 0X prefix", "0XAB12CD34EF567890", "567890"},
		{"hex 0x with 7 digits is not an ID", "0xABCDEF1", "0xABCDEF1"},
		{"hex double 0x prefix is not an ID", "0x0x12345678", "0x0x12345678"},
		{"hex spaced groups", "0123 4567 89AB CDEF 0123 4567 AB12 CD34 EF56 7890", "567890"},
		{"hex 7 is not an ID", "ABCDEF1", "ABCDEF1"},
		{"hex non-hex letters pass through", "AB12CD34EF56789Z", "AB12CD34EF56789Z"},
		{"ssh literal ed25519", "key::ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFakeTestKeyMaterialForLayoutOnlyDoNotUseAnywhere0x", "ed25519"},
		{"ssh literal rsa", "key::ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQC7fake", "rsa"},
		{"ssh literal ecdsa keeps full type", "key::ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAI", "ecdsa-sha2-nistp256"},
		{"ssh literal comment cut with blob", "key::ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFake0x me@host", "ed25519"},
		{"ssh literal no blob falls back", "key::ssh-ed25519", "key::ssh-ed25519"},
		{"home path drops pub", "~/.ssh/id_ed25519.pub", "id_ed25519"},
		{"home path without pub", "~/.ssh/id_ed25519", "id_ed25519"},
		{"absolute path", "/Users/ada/keys/work.pub", "work"},
		{"deep tilde path", "~/keys/sub/signing_key.pub", "signing_key"},
		{"tilde alone passes through", "~", "~"},
		{"plain string passes through", "my key name", "my key name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := signKeyShortName(tc.key); got != tc.want {
				t.Errorf("signKeyShortName(%q) = %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}

// signKeyCaptionNaturalWidth measures the width a single-line caption of
// the key button takes untruncated, in the same size 11 the button hands
// its child text.
func signKeyCaptionNaturalWidth(t *testing.T, caption string) float32 {
	t.Helper()
	var w float32
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			w, _ = c.MeasureText(0, ui.Span{Text: caption, Size: 11})
		})
	}, 100, 100)
	tt.Frame()
	if w <= 0 {
		t.Fatalf("MeasureText(%q) = %v, want a positive width", caption, w)
	}
	return w
}

// TestSignKeyButtonShortLabel drives the commit box's key button at the
// default window size for every key shape: the caption is the short name
// with no prefix, the shapes a short form exists for — hexadecimal keys
// and the default choice — render untruncated, the tooltip keeps the
// complete key, and the Commit button stays whole.
func TestSignKeyButtonShortLabel(t *testing.T) {
	// Measure every uniform six-digit uppercase hex caption so the widest
	// real glyph is found directly rather than assumed, and verify it fits
	// inside the row's narrowest caption room (50.49pt) both in MeasureText
	// and in the live commit box below.
	var widestHex string
	var widestW float32
	for _, d := range "0123456789ABCDEF" {
		cand := strings.Repeat(string(d), 6)
		if w := signKeyCaptionNaturalWidth(t, cand); w > widestW {
			widestHex, widestW = cand, w
		}
	}
	t.Logf("widest six-digit hex short name %q width %.2fpt", widestHex, widestW)
	if widestW > 50.49 {
		t.Fatalf("widest six-digit hex short name %q measures %.2fpt, want <= 50.49", widestHex, widestW)
	}

	scenarios := []struct {
		name     string
		key      string
		want     string
		fitExact bool
	}{
		{name: "key ID 16", key: commitSignKeyID, want: "567890", fitExact: true},
		{name: "fingerprint 40", key: commitRowFingerprint40, want: "567890", fitExact: true},
		{name: "widest hex 6", key: "0123456789" + widestHex, want: widestHex, fitExact: true},
		{name: "ssh key path", key: "~/.ssh/id_ed25519.pub", want: "id_ed25519", fitExact: false},
		{name: "ssh key literal", key: commitRowSSHKey, want: "ed25519", fitExact: false},
		{name: "default key", key: "", want: "Default", fitExact: true},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			_, h := openCommitRowHarness(t, "keylabel-"+strings.ReplaceAll(sc.name, " ", "-"), sc.key)
			if info := commitSignCheckbox(t, h); !info.Checked {
				t.Fatal("Sign does not start ticked with commit.gpgsign=true")
			}
			resizeCommitRowWindow(t, h, 1180, 780)

			r, ok := h.ui.Find(sc.want)
			if !ok {
				t.Fatalf("the key button does not show the short name %q; texts=%q", sc.want, h.ui.Texts())
			}
			natural := signKeyCaptionNaturalWidth(t, sc.want)
			btn := changesAccessButton(t, h, "Signing Key")
			if r.X < btn.Bounds.X-0.5 || r.X+r.W > btn.Bounds.X+btn.Bounds.W+0.5 ||
				r.Y < btn.Bounds.Y-0.5 || r.Y+r.H > btn.Bounds.Y+btn.Bounds.H+0.5 {
				t.Errorf("caption %q rect %+v lies outside Signing Key button %+v", sc.want, r, btn.Bounds)
			}
			t.Logf("caption %q laid out %.2f natural %.2f button W %.2f", sc.want, r.W, natural, btn.Bounds.W)
			if sc.fitExact && natural+0.5 < r.W {
				t.Errorf("caption wider than its natural width: laid out %.2f, natural %.2f", r.W, natural)
			}
			if sc.fitExact && r.W+0.5 < natural {
				t.Errorf("caption %q truncated: laid out %.2f, natural %.2f", sc.want, r.W, natural)
			}

			hoverButtonCenter(t, h, "Signing Key")
			if sc.key == "" {
				if !h.ui.HasText("Signing key: the default key of the git configuration or gpg") {
					t.Fatalf("the tooltip does not name the default key choice; texts=%q", h.ui.Texts())
				}
			} else if !h.ui.HasText("Signing key: " + sc.key) {
				t.Fatalf("the tooltip does not carry the complete key; texts=%q", h.ui.Texts())
			}
			h.ui.Move(0, 0)
			h.ui.Frame()

			assertCommitRowFits(t, h, 1180, 780)
		})
	}
}
