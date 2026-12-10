package deeplink

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

// cloneDeepLink percent-encodes addr into the url parameter of a clone deep
// link, as a sending application would.
func cloneDeepLink(addr string) string {
	return "branchline://clone?url=" + url.QueryEscape(addr)
}

// The parser accepts the https and ssh forms a clone link may carry — the
// scheme and host of the link itself case-insensitively, an empty or root
// path, unrelated extra parameters — and hands back the decoded address.
func TestParseCloneLinkAccepts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"https", cloneDeepLink("https://github.com/owner/repo.git"), "https://github.com/owner/repo.git"},
		{"https upper scheme in address", cloneDeepLink("HTTPS://ex.com/owner/repo"), "HTTPS://ex.com/owner/repo"},
		{"https username without password", cloneDeepLink("https://user@ex.com/owner/repo"), "https://user@ex.com/owner/repo"},
		{"https ipv6 host", cloneDeepLink("https://[::1]/owner/repo"), "https://[::1]/owner/repo"},
		{"https ipv6 host with port", cloneDeepLink("https://[2001:db8::1]:8443/owner/repo"), "https://[2001:db8::1]:8443/owner/repo"},
		{"ssh url", cloneDeepLink("ssh://git@ex.com/owner/repo.git"), "ssh://git@ex.com/owner/repo.git"},
		{"ssh url with port", cloneDeepLink("ssh://git@ex.com:2222/owner/repo"), "ssh://git@ex.com:2222/owner/repo"},
		{"ssh url no user", cloneDeepLink("ssh://ex.com/owner/repo"), "ssh://ex.com/owner/repo"},
		{"ssh ipv6 host", cloneDeepLink("ssh://[::1]/owner/repo"), "ssh://[::1]/owner/repo"},
		{"ssh ipv6 host with user and port", cloneDeepLink("ssh://git@[2001:db8::1]:2222/owner/repo"), "ssh://git@[2001:db8::1]:2222/owner/repo"},
		{"ssh upper scheme in address", cloneDeepLink("SSH://git@ex.com/r"), "SSH://git@ex.com/r"},
		{"scp user host path", cloneDeepLink("git@github.com:owner/repo.git"), "git@github.com:owner/repo.git"},
		{"scp one letter host with user", cloneDeepLink("git@h:owner/repo"), "git@h:owner/repo"},
		{"scp host path no user", cloneDeepLink("github.com:owner/repo.git"), "github.com:owner/repo.git"},
		{"scp colonless user", cloneDeepLink("@host:path"), "@host:path"},
		{"scp upper host user", cloneDeepLink("GIT@HOST:owner/repo"), "GIT@HOST:owner/repo"},
		{"link scheme and host uppercase", "BRANCHLINE://CLONE?url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"link mixed case", "Branchline://Clone/?url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"link no slash host", "branchline://clone?url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"link trailing root path", "branchline://clone/?url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"extra parameters ignored", cloneDeepLink("https://ex.com/r") + "&ref=main&x=1", "https://ex.com/r"},
		{"extra parameters before", "branchline://clone?ref=main&url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"malformed unrelated parameter ignored", "branchline://clone?junk=%zz&url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"encoded question mark", cloneDeepLink("https://ex.com/r?ref=a?b"), "https://ex.com/r?ref=a?b"},
		{"encoded ampersand", cloneDeepLink("https://ex.com/r?a=1&b=2"), "https://ex.com/r?a=1&b=2"},
		{"encoded fragment", cloneDeepLink("https://ex.com/r#frag"), "https://ex.com/r#frag"},
		{"fragment after link", cloneDeepLink("https://ex.com/r") + "#frag", "https://ex.com/r"},
		{"address at length limit", cloneDeepLink("https://ex.com/" + strings.Repeat("a", 2048-len("https://ex.com/"))), "https://ex.com/" + strings.Repeat("a", 2048-len("https://ex.com/"))},
		{"scp path with colons deeper", cloneDeepLink("git@host:dir/a:b"), "git@host:dir/a:b"},
		{"scp tilde path", cloneDeepLink("git@host:~/repo.git"), "git@host:~/repo.git"},
		{"percent encoding inside the address kept", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%2520b", "https://ex.com/a%20b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseClone(tc.raw)
			if err != nil {
				t.Fatalf("ParseClone(%q) error = %v, want accept %q", tc.raw, err, tc.want)
			}
			if got != tc.want {
				t.Fatalf("ParseClone(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

// The parser rejects everything else: links that are not the clone task are
// not supported, and a clone link whose address is missing, malformed, or
// not an https or ssh address is a bad address.
func TestParseCloneLinkRejects(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
		want error
	}{
		// Not the clone task at all.
		{"empty string", "", ErrNotSupported},
		{"other scheme", "other://clone?url=" + url.QueryEscape("https://ex.com/r"), ErrNotSupported},
		{"no scheme", "clone?url=x", ErrNotSupported},
		{"other host", "branchline://open?url=" + url.QueryEscape("https://ex.com/r"), ErrNotSupported},
		{"host with trailing dot", "branchline://clone.?url=" + url.QueryEscape("https://ex.com/r"), ErrNotSupported},
		{"host with port", "branchline://clone:443?url=" + url.QueryEscape("https://ex.com/r"), ErrNotSupported},
		{"host with userinfo", "branchline://user@clone?url=" + url.QueryEscape("https://ex.com/r"), ErrNotSupported},
		{"path below clone", "branchline://clone/extra?url=" + url.QueryEscape("https://ex.com/r"), ErrNotSupported},
		{"uppercase scheme of another app", "HTTPS://clone?url=x", ErrNotSupported},

		// The url parameter is not exactly one well-formed value.
		{"no parameters", "branchline://clone", ErrBadAddress},
		{"url missing with other parameters", "branchline://clone?ref=main", ErrBadAddress},
		{"url empty", "branchline://clone?url=", ErrBadAddress},
		{"url bare key", "branchline://clone?url", ErrBadAddress},
		{"url twice", "branchline://clone?url=a&url=b", ErrBadAddress},
		{"url twice same value", "branchline://clone?url=a&url=a", ErrBadAddress},
		{"url malformed percent", "branchline://clone?url=%zz", ErrBadAddress},
		{"url malformed percent with valid twin", "branchline://clone?url=%zz&url=" + url.QueryEscape("https://ex.com/r"), ErrBadAddress},
		{"key percent encoded url accepted as url", "branchline://clone?u%72l=" + url.QueryEscape("https://ex.com/r"), nil},

		// The address itself.
		{"http", cloneDeepLink("http://ex.com/owner/repo"), ErrBadAddress},
		{"git scheme", cloneDeepLink("git://ex.com/owner/repo"), ErrBadAddress},
		{"git+ssh scheme", cloneDeepLink("git+ssh://ex.com/owner/repo"), ErrBadAddress},
		{"file scheme", cloneDeepLink("file:///tmp/repo"), ErrBadAddress},
		{"file scheme with host", cloneDeepLink("file://localhost/tmp/repo"), ErrBadAddress},
		{"ftp scheme", cloneDeepLink("ftp://ex.com/r"), ErrBadAddress},
		{"local absolute path", cloneDeepLink("/tmp/repo"), ErrBadAddress},
		{"local relative path", cloneDeepLink("owner/repo"), ErrBadAddress},
		{"home path", cloneDeepLink("~/repo"), ErrBadAddress},
		{"dot path", cloneDeepLink("./repo"), ErrBadAddress},
		{"windows drive backslash path", cloneDeepLink(`C:\x`), ErrBadAddress},
		{"windows drive deep path", cloneDeepLink(`C:\Users\owner\repo`), ErrBadAddress},
		{"windows drive slash path", cloneDeepLink("C:/Users/owner/repo"), ErrBadAddress},
		{"windows drive lowercase", cloneDeepLink(`c:\repo`), ErrBadAddress},
		{"leading dash", cloneDeepLink("-Xanything"), ErrBadAddress},
		{"ext transport", cloneDeepLink("ext::ssh -oProxyCommand=x host path"), ErrBadAddress},
		{"ext transport without space", cloneDeepLink("ext::cmd"), ErrBadAddress},
		{"ext transport with url scheme", cloneDeepLink("ext::ssh://ex.com/r"), ErrBadAddress},
		{"fd transport", cloneDeepLink("fd::17/foo"), ErrBadAddress},
		{"https double colon", cloneDeepLink("https::foo/bar"), ErrBadAddress},
		{"https double colon with url", cloneDeepLink("https::https://ex.com/r"), ErrBadAddress},
		{"double colon in scp head", cloneDeepLink("host::path"), ErrBadAddress},
		{"double colon before slash", cloneDeepLink("git@host:a::b"), ErrBadAddress},
		{"https no host", cloneDeepLink("https:///owner/repo"), ErrBadAddress},
		{"https host only slashes", cloneDeepLink("https://"), ErrBadAddress},
		{"https with password", cloneDeepLink("https://user:secret@ex.com/owner/repo"), ErrBadAddress},
		{"https with empty password", cloneDeepLink("https://user:@ex.com/owner/repo"), ErrBadAddress},
		{"https dash host", cloneDeepLink("https://-evil.com/owner/repo"), ErrBadAddress},
		{"https bracketed dash host", cloneDeepLink("https://[-evil]/x"), ErrBadAddress},
		{"https invalid port", cloneDeepLink("https://ex.com:abc/x"), ErrBadAddress},
		{"ssh dash host", cloneDeepLink("ssh://-evil/x"), ErrBadAddress},
		{"ssh bracketed dash host", cloneDeepLink("ssh://[-evil]/x"), ErrBadAddress},
		{"ssh empty bracketed host", cloneDeepLink("ssh://[]/x"), ErrBadAddress},
		{"ssh dash user", cloneDeepLink("ssh://-git@ex.com/x"), ErrBadAddress},
		{"ssh no host", cloneDeepLink("ssh:///x"), ErrBadAddress},
		{"ssh invalid port", cloneDeepLink("ssh://ex.com:abc/x"), ErrBadAddress},
		{"ssh negative port", cloneDeepLink("ssh://ex.com:-22/x"), ErrBadAddress},
		{"scp empty host", cloneDeepLink(":path"), ErrBadAddress},
		{"scp empty path", cloneDeepLink("git@host:"), ErrBadAddress},
		{"scp bare host empty path", cloneDeepLink("host:"), ErrBadAddress},
		{"scp bare host no colon", cloneDeepLink("github.com"), ErrBadAddress},
		{"scp slash before colon", cloneDeepLink("user/host:path"), ErrBadAddress},
		{"scp backslash before colon", cloneDeepLink(`dir\host:path`), ErrBadAddress},
		{"scp dash host", cloneDeepLink("-host:path"), ErrBadAddress},
		{"scp dash user", cloneDeepLink("-u@host:path"), ErrBadAddress},
		{"scp bracketed dash host", cloneDeepLink("[-oProxyCommand=id]:repo"), ErrBadAddress},
		{"scp user bracketed dash host", cloneDeepLink("git@[-oProxyCommand=id]:repo"), ErrBadAddress},
		{"scp bracketed ipv6 empty path", cloneDeepLink("[2001:db8:0:0:0:0:0:1]:"), ErrBadAddress},
		{"scp bracketed ipv6", cloneDeepLink("[2001:db8::1]:owner/repo"), ErrBadAddress},
		{"literal space", "branchline://clone?url=" + url.QueryEscape("https://ex.com/a b"), ErrBadAddress},
		{"encoded space", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%20b", ErrBadAddress},
		{"encoded tab", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%09b", ErrBadAddress},
		{"encoded newline", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%0ab", ErrBadAddress},
		{"encoded carriage return", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%0db", ErrBadAddress},
		{"encoded NUL", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%00b", ErrBadAddress},
		{"encoded DEL", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%7fb", ErrBadAddress},
		{"encoded nbsp", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%c2%a0b", ErrBadAddress},
		{"overlong address", cloneDeepLink("https://ex.com/" + strings.Repeat("a", 2049-len("https://ex.com/"))), ErrBadAddress},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseClone(tc.raw)
			if tc.want == nil {
				// The one row that is an accept: the percent-encoded key
				// decodes to url, so the pair counts as the url parameter.
				if err != nil {
					t.Fatalf("ParseClone(%q) error = %v, want accept", tc.raw, err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("ParseClone(%q) error = %v, want %v (got %q)", tc.raw, err, tc.want, got)
			}
			if got != "" {
				t.Fatalf("ParseClone(%q) = %q alongside error %v", tc.raw, got, err)
			}
		})
	}
}
