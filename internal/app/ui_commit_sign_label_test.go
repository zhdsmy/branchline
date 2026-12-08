package app

// Tests of the signing key button's short caption: signKeyShortName maps
// every key shape to a name short enough to tell keys apart in the commit
// box's narrow row, and the button shows that name untruncated for the key
// shapes a short form exists for, with the complete key in the tooltip.

import (
	"testing"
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
