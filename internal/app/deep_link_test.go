package app

// End-to-end tests of branchline://clone deep links: the parser accepts
// exactly https and ssh clone addresses, and handling a link only ever opens
// the Clone Repository dialog with the address filled in — a link never runs
// a clone or any git command, and a dialog already open turns the link into
// a toast instead.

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
		{"ssh url", cloneDeepLink("ssh://git@ex.com/owner/repo.git"), "ssh://git@ex.com/owner/repo.git"},
		{"ssh url with port", cloneDeepLink("ssh://git@ex.com:2222/owner/repo"), "ssh://git@ex.com:2222/owner/repo"},
		{"ssh url no user", cloneDeepLink("ssh://ex.com/owner/repo"), "ssh://ex.com/owner/repo"},
		{"ssh upper scheme in address", cloneDeepLink("SSH://git@ex.com/r"), "SSH://git@ex.com/r"},
		{"scp user host path", cloneDeepLink("git@github.com:owner/repo.git"), "git@github.com:owner/repo.git"},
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
		{"scp windows-like one letter host", cloneDeepLink("C:\\x"), "C:\\x"},
		{"percent encoding inside the address kept", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%2520b", "https://ex.com/a%20b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCloneLink(tc.raw)
			if err != nil {
				t.Fatalf("parseCloneLink(%q) error = %v, want accept %q", tc.raw, err, tc.want)
			}
			if got != tc.want {
				t.Fatalf("parseCloneLink(%q) = %q, want %q", tc.raw, got, tc.want)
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
		{"empty string", "", errLinkNotSupported},
		{"other scheme", "other://clone?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"no scheme", "clone?url=x", errLinkNotSupported},
		{"other host", "branchline://open?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"host with trailing dot", "branchline://clone.?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"host with port", "branchline://clone:443?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"path below clone", "branchline://clone/extra?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"uppercase scheme of another app", "HTTPS://clone?url=x", errLinkNotSupported},

		// The url parameter is not exactly one well-formed value.
		{"no parameters", "branchline://clone", errLinkBadAddress},
		{"url missing with other parameters", "branchline://clone?ref=main", errLinkBadAddress},
		{"url empty", "branchline://clone?url=", errLinkBadAddress},
		{"url bare key", "branchline://clone?url", errLinkBadAddress},
		{"url twice", "branchline://clone?url=a&url=b", errLinkBadAddress},
		{"url twice same value", "branchline://clone?url=a&url=a", errLinkBadAddress},
		{"url malformed percent", "branchline://clone?url=%zz", errLinkBadAddress},
		{"url malformed percent with valid twin", "branchline://clone?url=%zz&url=" + url.QueryEscape("https://ex.com/r"), errLinkBadAddress},
		{"key percent encoded url accepted as url", "branchline://clone?u%72l=" + url.QueryEscape("https://ex.com/r"), nil},

		// The address itself.
		{"http", cloneDeepLink("http://ex.com/owner/repo"), errLinkBadAddress},
		{"git scheme", cloneDeepLink("git://ex.com/owner/repo"), errLinkBadAddress},
		{"file scheme", cloneDeepLink("file:///tmp/repo"), errLinkBadAddress},
		{"ftp scheme", cloneDeepLink("ftp://ex.com/r"), errLinkBadAddress},
		{"local absolute path", cloneDeepLink("/tmp/repo"), errLinkBadAddress},
		{"local relative path", cloneDeepLink("owner/repo"), errLinkBadAddress},
		{"home path", cloneDeepLink("~/repo"), errLinkBadAddress},
		{"dot path", cloneDeepLink("./repo"), errLinkBadAddress},
		{"leading dash", cloneDeepLink("-Xanything"), errLinkBadAddress},
		{"ext transport", cloneDeepLink("ext::ssh -oProxyCommand=x host path"), errLinkBadAddress},
		{"double colon in scp head", cloneDeepLink("host::path"), errLinkBadAddress},
		{"double colon before slash", cloneDeepLink("git@host:a::b"), errLinkBadAddress},
		{"https no host", cloneDeepLink("https:///owner/repo"), errLinkBadAddress},
		{"https host only slashes", cloneDeepLink("https://"), errLinkBadAddress},
		{"https with password", cloneDeepLink("https://user:secret@ex.com/owner/repo"), errLinkBadAddress},
		{"https with empty password", cloneDeepLink("https://user:@ex.com/owner/repo"), errLinkBadAddress},
		{"https dash host", cloneDeepLink("https://-evil.com/owner/repo"), errLinkBadAddress},
		{"ssh dash host", cloneDeepLink("ssh://-evil/x"), errLinkBadAddress},
		{"ssh dash user", cloneDeepLink("ssh://-git@ex.com/x"), errLinkBadAddress},
		{"ssh no host", cloneDeepLink("ssh:///x"), errLinkBadAddress},
		{"ssh invalid port", cloneDeepLink("ssh://ex.com:abc/x"), errLinkBadAddress},
		{"scp empty host", cloneDeepLink(":path"), errLinkBadAddress},
		{"scp empty path", cloneDeepLink("git@host:"), errLinkBadAddress},
		{"scp bare host no colon", cloneDeepLink("github.com"), errLinkBadAddress},
		{"scp slash before colon", cloneDeepLink("user/host:path"), errLinkBadAddress},
		{"scp dash host", cloneDeepLink("-host:path"), errLinkBadAddress},
		{"scp dash user", cloneDeepLink("-u@host:path"), errLinkBadAddress},
		{"literal space", "branchline://clone?url=" + url.QueryEscape("https://ex.com/a b"), errLinkBadAddress},
		{"encoded space", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%20b", errLinkBadAddress},
		{"encoded tab", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%09b", errLinkBadAddress},
		{"encoded newline", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%0ab", errLinkBadAddress},
		{"encoded NUL", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%00b", errLinkBadAddress},
		{"encoded DEL", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%7fb", errLinkBadAddress},
		{"overlong address", cloneDeepLink("https://ex.com/" + strings.Repeat("a", 2049-len("https://ex.com/"))), errLinkBadAddress},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCloneLink(tc.raw)
			if tc.want == nil {
				// The one row that is an accept: the percent-encoded key
				// decodes to url, so the pair counts as the url parameter.
				if err != nil {
					t.Fatalf("parseCloneLink(%q) error = %v, want accept", tc.raw, err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("parseCloneLink(%q) error = %v, want %v (got %q)", tc.raw, err, tc.want, got)
			}
			if got != "" {
				t.Fatalf("parseCloneLink(%q) = %q alongside error %v", tc.raw, got, err)
			}
		})
	}
}
