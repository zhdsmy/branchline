// Package update checks the application's releases on GitHub for a newer
// version. It is deliberately small: one GET against the releases endpoint
// with exactly two headers — Accept and a User-Agent of Branchline/<version>
// — never a token, a cookie or any other identifying header, and a strict
// semver ordering written here because the project carries no semver
// dependency. It also holds the daily rule deciding when the automatic
// check is due.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxReleaseBody is the most the check reads of one answer: the releases
// list of thirty entries is a few dozen kilobytes, so anything past two
// mebibytes is not the answer it asked for.
const maxReleaseBody = 2 << 20

// releasesIndexURL is the download page used when a release's own page does
// not point into the repository's releases area.
const releasesIndexURL = "https://github.com/zhdsmy/branchline/releases"

// releaseURLPrefix is the only place a release's html_url may point at:
// anything else — another host, a lookalike path, plain HTTP — falls back to
// the releases index, so the link the dialog opens is always the project's.
const releaseURLPrefix = "https://github.com/zhdsmy/branchline/releases/"

// defaultClient is the one HTTP client of the check: fifteen seconds for the
// whole exchange — connecting, waiting and reading — over the transport
// that sends no headers of its own.
var defaultClient = &http.Client{
	Timeout:   15 * time.Second,
	Transport: updateTransport(),
}

// updateTransport is the default transport with automatic compression off:
// the check sends exactly the two headers it sets, and the compression the
// transport would otherwise add is a third one.
func updateTransport() *http.Transport {
	base, _ := http.DefaultTransport.(*http.Transport)
	tr := base.Clone()
	tr.DisableCompression = true
	return tr
}

// Version is one parsed semantic version: the numeric core and the
// dot-separated pre-release identifiers. Build metadata is accepted and
// dropped, as semver precedence ignores it.
type Version struct {
	core [3]int
	pre  []string
}

// String spells the version without a leading v: the numeric core, then the
// pre-release chain when there is one.
func (v Version) String() string {
	s := strconv.Itoa(v.core[0]) + "." + strconv.Itoa(v.core[1]) + "." + strconv.Itoa(v.core[2])
	if len(v.pre) > 0 {
		s += "-" + strings.Join(v.pre, ".")
	}
	return s
}

// ParseVersion reads v?MAJOR.MINOR.PATCH with an optional -pre.release chain
// and ignored +build metadata. Identifiers are ASCII letters, digits and
// hyphens, none of them empty; anything else — a missing part, an illegal
// character, padding — fails, and the caller skips the tag rather than
// guessing its order.
func ParseVersion(tag string) (Version, error) {
	var v Version
	s := strings.TrimPrefix(tag, "v")
	s, _, _ = strings.Cut(s, "+")
	core, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return v, fmt.Errorf("%q is not major.minor.patch", tag)
	}
	for i, part := range parts {
		if part == "" {
			return v, fmt.Errorf("%q has an empty version part", tag)
		}
		for j := 0; j < len(part); j++ {
			if part[j] < '0' || part[j] > '9' {
				return v, fmt.Errorf("%q has a non-numeric version part %q", tag, part)
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return v, fmt.Errorf("%q has an unreadable version part %q", tag, part)
		}
		v.core[i] = n
	}
	if hasPre {
		ids := strings.Split(pre, ".")
		for _, id := range ids {
			if !validPreReleaseID(id) {
				return v, fmt.Errorf("%q has an invalid pre-release identifier", tag)
			}
		}
		v.pre = ids
	}
	return v, nil
}

// validPreReleaseID reports whether id is one non-empty ASCII alphanumeric
// or hyphen identifier.
func validPreReleaseID(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// numericID reports whether id is all ASCII digits.
func numericID(id string) bool {
	for i := 0; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return len(id) > 0
}

// comparePreReleaseIDs orders two single identifiers: numeric ones by their
// value — leading zeros stripped, the longer digit string the larger number —
// numeric before alphanumeric, alphanumeric lexically.
func comparePreReleaseIDs(a, b string) int {
	an, bn := numericID(a), numericID(b)
	switch {
	case an && bn:
		aa, bb := strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if len(aa) != len(bb) {
			if len(aa) < len(bb) {
				return -1
			}
			return 1
		}
		return strings.Compare(aa, bb)
	case an:
		return -1
	case bn:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

// CompareVersions is semver precedence: the numeric core first, then the
// pre-release chain — a version carrying one sorts before the same core
// without it, identifiers compared piecewise, a shorter chain before its
// extension. It answers -1, 0 or 1.
func CompareVersions(a, b Version) int {
	for i := 0; i < 3; i++ {
		if a.core[i] != b.core[i] {
			if a.core[i] < b.core[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		if c := comparePreReleaseIDs(a.pre[i], b.pre[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(a.pre) < len(b.pre):
		return -1
	case len(a.pre) > len(b.pre):
		return 1
	}
	return 0
}

// Release is the newest published release the check found: its version
// without a leading v, the download page the dialog opens, and whether it is
// a pre-release.
type Release struct {
	Version    Version
	URL        string
	Prerelease bool
}

// releaseJSON is one entry of the releases endpoint's answer: the four
// fields the check reads, the rest of the document ignored.
type releaseJSON struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// Latest asks the releases endpoint of the repository under base — the API
// root, https://api.github.com in production — whether a release newer than
// current exists. It answers nil without an error when nothing newer is
// published: drafts never count, tags that do not parse are skipped, and the
// ordering is semver precedence, not the list's order. The download page is
// the release's own page only when it points into the repository's releases
// area. Any failure — the network, a non-200 answer, a response past the
// size limit, malformed JSON — is the error.
func Latest(ctx context.Context, base, current string) (*Release, error) {
	return latest(ctx, defaultClient, base, current)
}

// latest is Latest with the HTTP client explicit, so tests can shorten the
// timeout instead of waiting out the real one.
func latest(ctx context.Context, client *http.Client, base, current string) (*Release, error) {
	cur, err := ParseVersion(current)
	if err != nil {
		return nil, fmt.Errorf("the current version %q does not parse: %w", current, err)
	}
	entries, err := fetchReleases(ctx, client, base, current)
	if err != nil {
		return nil, err
	}
	best := -1
	var bestV Version
	for i, e := range entries {
		if e.Draft {
			continue
		}
		v, err := ParseVersion(e.TagName)
		if err != nil {
			continue
		}
		if best < 0 || CompareVersions(v, bestV) > 0 {
			best, bestV = i, v
		}
	}
	if best < 0 || CompareVersions(bestV, cur) <= 0 {
		return nil, nil
	}
	url := entries[best].HTMLURL
	if !strings.HasPrefix(url, releaseURLPrefix) {
		url = releasesIndexURL
	}
	return &Release{Version: bestV, URL: url, Prerelease: entries[best].Prerelease}, nil
}

// fetchReleases is the one request of the check: a GET of the repository's
// releases endpoint, thirty per page, carrying exactly Accept and the
// User-Agent naming the application and its version — never Authorization,
// a cookie or another header. The response must be 200 within the size
// limit and parse as the endpoint's array; everything else is the error.
func fetchReleases(ctx context.Context, client *http.Client, base, current string) ([]releaseJSON, error) {
	url := strings.TrimSuffix(base, "/") + "/repos/zhdsmy/branchline/releases?per_page=30"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Branchline/"+current)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub returned %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxReleaseBody {
		return nil, fmt.Errorf("the releases response is larger than 2 MiB")
	}
	var entries []releaseJSON
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, fmt.Errorf("the releases response is not valid JSON: %w", err)
	}
	if entries == nil {
		return nil, fmt.Errorf("the releases response is not a list of releases")
	}
	return entries, nil
}

// CheckDue is the scheduling rule of the automatic check, a pure
// decision over exactly its three inputs: the moment, when the last check
// completed — the zero time meaning never — and whether the user switched
// the automatic check off. Disabled never checks; never-checked checks at
// once; afterwards a check is due once twenty-four hours passed since the
// last one, so a check by hand counts toward the same daily budget.
func CheckDue(now, last time.Time, disabled bool) bool {
	if disabled {
		return false
	}
	if last.IsZero() {
		return true
	}
	return !now.Before(last.Add(24 * time.Hour))
}
