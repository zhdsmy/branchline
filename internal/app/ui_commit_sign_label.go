package app

import (
	"path"
	"strings"
	"unicode"
)

// signKeyShortName is the signing key button's caption: a short form of the
// key value that still tells the keys apart. The button sits right behind
// the Sign checkbox, so the caption carries no prefix; the tooltip keeps
// the complete key. A hexadecimal key ID or fingerprint of eight digits or
// more — spaces and a 0x or 0X prefix ignored — shows as its last six digits
// in upper case, which fits the row's narrowest key button. A key:: literal
// key shows only its type without the ssh- prefix, a public key file path
// its base name without the .pub suffix — both allowed to truncate in the
// middle — and anything else passes through unchanged. The empty choice
// names the default key.
func signKeyShortName(key string) string {
	if key == "" {
		return "Default"
	}
	if hex, ok := signKeyHexDigits(key); ok {
		return strings.ToUpper(hex[len(hex)-6:])
	}
	if rest, ok := strings.CutPrefix(key, "key::"); ok {
		if typ, _, ok := strings.Cut(rest, " "); ok && strings.Contains(typ, "-") {
			return strings.TrimPrefix(typ, "ssh-")
		}
		return key
	}
	if strings.HasPrefix(key, "~") || strings.Contains(key, "/") {
		return strings.TrimSuffix(path.Base(key), ".pub")
	}
	return key
}

// signKeyHexDigits strips spaces and a 0x or 0X prefix of a key value and
// reports whether what remains is a hexadecimal key ID or fingerprint of
// eight digits or more.
func signKeyHexDigits(key string) (string, bool) {
	hex := strings.ReplaceAll(key, " ", "")
	if strings.HasPrefix(hex, "0x") || strings.HasPrefix(hex, "0X") {
		hex = hex[2:]
	}
	if len(hex) < 8 {
		return "", false
	}
	for _, r := range hex {
		if !unicode.Is(unicode.ASCII_Hex_Digit, r) {
			return "", false
		}
	}
	return hex, true
}
