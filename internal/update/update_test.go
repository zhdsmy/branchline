package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// releasesJSON encodes the release entries the way the GitHub releases API
// returns them, so a fixture cannot drift from the real shape by accident.
func releasesJSON(t *testing.T, entries []map[string]any) string {
	t.Helper()
	b, err := json.Marshal(entries)
	if err != nil {
		t.Fatalf("encode releases fixture: %v", err)
	}
	return string(b)
}

func releaseEntry(tag, htmlURL string, draft, prerelease bool) map[string]any {
	return map[string]any{
		"tag_name":   tag,
		"html_url":   htmlURL,
		"draft":      draft,
		"prerelease": prerelease,
	}
}

// releasesServer answers every request with the given status and body and
// records the headers of the first request it saw.
type releasesServer struct {
	t        *testing.T
	server   *httptest.Server
	requests int32

	headerSeen chan http.Header
}

func newReleasesServer(t *testing.T, status int, body string) *releasesServer {
	t.Helper()
	rs := &releasesServer{t: t, headerSeen: make(chan http.Header, 1)}
	rs.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&rs.requests, 1)
		select {
		case rs.headerSeen <- r.Header.Clone():
		default:
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(rs.server.Close)
	return rs
}

func (rs *releasesServer) url() string { return rs.server.URL }

func (rs *releasesServer) header(t *testing.T) http.Header {
	t.Helper()
	select {
	case h := <-rs.headerSeen:
		return h
	case <-time.After(2 * time.Second):
		t.Fatal("the server never saw a request")
		return nil
	}
}

// The update check sends exactly the headers the design pins down: Accept
// and a User-Agent of Branchline/<version>, nothing else — no Authorization
// of the user's token, no cookies, no other identifying header — against the
// releases endpoint of the repository, thirty per page.
func TestLatestSendsExactlyThePinnedHeaders(t *testing.T) {
	body := releasesJSON(t, []map[string]any{
		releaseEntry("v0.2.0-alpha.9", "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.9", false, true),
	})
	rs := newReleasesServer(t, http.StatusOK, body)

	if _, err := Latest(context.Background(), rs.url(), "0.2.0-alpha.4"); err != nil {
		t.Fatalf("Latest: %v", err)
	}
	h := rs.header(t)

	var keys []string
	for k := range h {
		keys = append(keys, k)
	}
	for _, k := range keys {
		if k != "Accept" && k != "User-Agent" {
			t.Errorf("unexpected header %q (%q); the request must carry only Accept and User-Agent", k, h.Get(k))
		}
	}
	if got := h.Get("Accept"); got != "application/vnd.github+json" {
		t.Errorf("Accept = %q, want application/vnd.github+json", got)
	}
	if got := h.Get("User-Agent"); got != "Branchline/0.2.0-alpha.4" {
		t.Errorf("User-Agent = %q, want Branchline/0.2.0-alpha.4", got)
	}
	if got := h.Get("Authorization"); got != "" {
		t.Errorf("Authorization header present (%q); the check never sends a token", got)
	}
	if got := h.Get("Cookie"); got != "" {
		t.Errorf("Cookie header present (%q); the check never sends cookies", got)
	}
}

// The request goes to the releases endpoint of the repository, thirty per
// page.
func TestLatestRequestsTheReleasesEndpoint(t *testing.T) {
	var pathSeen, querySeen atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathSeen.Store(r.URL.Path)
		querySeen.Store(r.URL.RawQuery)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(srv.Close)

	if _, err := Latest(context.Background(), srv.URL, "0.2.0-alpha.4"); err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if got := pathSeen.Load(); got != "/repos/zhdsmy/branchline/releases" {
		t.Fatalf("request path = %v, want /repos/zhdsmy/branchline/releases", got)
	}
	if got := querySeen.Load(); got != "per_page=30" {
		t.Fatalf("request query = %v, want per_page=30", got)
	}
}

// The newest release wins by semver ordering, not by position in the list:
// numeric pre-release segments compare by value, a pre-release sorts before
// its release, drafts never count, and tags that do not parse are skipped.
// A newer release than the current version is reported with its version
// without the leading v, its prerelease flag and its download page.
func TestLatestPicksNewestByVersionOrdering(t *testing.T) {
	good := "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.10"
	body := releasesJSON(t, []map[string]any{
		releaseEntry("v0.2.0-alpha.2", "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.2", false, true),
		releaseEntry("v0.2.0-alpha.10", good, false, true),
		releaseEntry("v0.2.0-alpha.9", "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.9", false, true),
		// A draft of an impossibly high version must never win.
		releaseEntry("v9.9.9", "https://github.com/zhdsmy/branchline/releases/tag/v9.9.9", true, false),
		// Tags that do not parse are skipped, whatever they carry.
		releaseEntry("nightly-build", "https://github.com/zhdsmy/branchline/releases/tag/nightly-build", false, false),
		releaseEntry("", "https://github.com/zhdsmy/branchline/releases/tag/", false, false),
	})
	rs := newReleasesServer(t, http.StatusOK, body)

	rel, err := Latest(context.Background(), rs.url(), "0.2.0-alpha.4")
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if rel == nil {
		t.Fatal("no release reported though alpha.10 is newer than alpha.4")
	}
	if got := rel.Version.String(); got != "0.2.0-alpha.10" {
		t.Fatalf("release version = %q, want 0.2.0-alpha.10 without the leading v", got)
	}
	if rel.URL != good {
		t.Fatalf("release URL = %q, want the whitelisted html_url %q", rel.URL, good)
	}
	if !rel.Prerelease {
		t.Fatal("release not marked a pre-release though the API flags it")
	}
}

// A finished release outranks every pre-release of the same core, and a
// pre-release chain orders by each segment: alpha before beta, numbers
// before words, longer chains after their prefixes.
func TestLatestReleaseOutranksPrerelease(t *testing.T) {
	body := releasesJSON(t, []map[string]any{
		releaseEntry("v0.2.0-beta.1", "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-beta.1", false, true),
		releaseEntry("v0.2.0", "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0", false, false),
		releaseEntry("v0.2.0-alpha.99", "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.99", false, true),
	})
	rs := newReleasesServer(t, http.StatusOK, body)

	rel, err := Latest(context.Background(), rs.url(), "0.2.0-alpha.4")
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if rel == nil || rel.Version.String() != "0.2.0" {
		t.Fatalf("release = %+v, want 0.2.0 outranking its pre-releases", rel)
	}
	if rel.Prerelease {
		t.Fatal("the finished release reads as a pre-release")
	}
}

// Nothing newer than the current version is no update: an equal newest
// release, an older one, and a list of drafts or unparseable tags alone all
// answer nil without an error.
func TestLatestNothingNewerMeansNoUpdate(t *testing.T) {
	cases := map[string][]map[string]any{
		"equal newest": {
			releaseEntry("v0.2.0-alpha.4", "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.4", false, true),
			releaseEntry("v0.2.0-alpha.3", "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.3", false, true),
		},
		"older newest": {
			releaseEntry("v0.2.0-alpha.3", "https://github.com/zhdsmy/branchline/releases/tag/v0.2.0-alpha.3", false, true),
		},
		"only drafts": {
			releaseEntry("v9.9.9", "https://github.com/zhdsmy/branchline/releases/tag/v9.9.9", true, false),
		},
		"only unparseable": {
			releaseEntry("nightly", "https://github.com/zhdsmy/branchline/releases/tag/nightly", false, false),
		},
		"empty": {},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			rs := newReleasesServer(t, http.StatusOK, releasesJSON(t, entries))
			rel, err := Latest(context.Background(), rs.url(), "0.2.0-alpha.4")
			if err != nil {
				t.Fatalf("Latest: %v", err)
			}
			if rel != nil {
				t.Fatalf("release %+v reported though nothing is newer than 0.2.0-alpha.4", rel)
			}
		})
	}
}

// The download page is trusted only inside the repository's own releases
// area: an html_url anywhere else — another host, a lookalike path — falls
// back to the releases index.
func TestLatestDownloadPageWhitelist(t *testing.T) {
	const index = "https://github.com/zhdsmy/branchline/releases"
	cases := []struct {
		name    string
		htmlURL string
		want    string
	}{
		{"tag page kept", "https://github.com/zhdsmy/branchline/releases/tag/v0.3.0", "https://github.com/zhdsmy/branchline/releases/tag/v0.3.0"},
		{"other host refused", "https://evil.example.com/branchline/releases/tag/v0.3.0", index},
		{"lookalike path refused", "https://github.com/zhdsmy/branchline/releasesfoo/tag/v0.3.0", index},
		{"lookalike repository refused", "https://github.com/zhdsmy/branchline-evil/releases/tag/v0.3.0", index},
		{"empty refused", "", index},
		{"http refused", "http://github.com/zhdsmy/branchline/releases/tag/v0.3.0", index},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := releasesJSON(t, []map[string]any{
				releaseEntry("v0.3.0", tc.htmlURL, false, false),
			})
			rs := newReleasesServer(t, http.StatusOK, body)
			rel, err := Latest(context.Background(), rs.url(), "0.2.0-alpha.4")
			if err != nil {
				t.Fatalf("Latest: %v", err)
			}
			if rel == nil {
				t.Fatal("no release reported though 0.3.0 is newer")
			}
			if rel.URL != tc.want {
				t.Fatalf("download page for html_url %q = %q, want %q", tc.htmlURL, rel.URL, tc.want)
			}
		})
	}
}

// A non-200 answer is a failure naming the status, never a half-parsed
// result.
func TestLatestNon200FailsWithStatus(t *testing.T) {
	rs := newReleasesServer(t, http.StatusForbidden, `{"message":"API rate limit exceeded"}`)
	rel, err := Latest(context.Background(), rs.url(), "0.2.0-alpha.4")
	if err == nil {
		t.Fatalf("a 403 answer produced no error (release %+v)", rel)
	}
	if rel != nil {
		t.Fatalf("a 403 answer produced release %+v", rel)
	}
	if !strings.Contains(err.Error(), "GitHub returned 403 Forbidden") {
		t.Fatalf("error %q does not name the status as 'GitHub returned 403 Forbidden'", err)
	}
}

// A response beyond the response limit fails rather than reading on, and
// one exactly at the limit parses when it is valid.
func TestLatestResponseSizeLimit(t *testing.T) {
	// A valid document padded past the limit inside its whitespace.
	pad := strings.Repeat(" ", 2<<20)
	oversized := releasesJSON(t, []map[string]any{
		releaseEntry("v0.3.0", "https://github.com/zhdsmy/branchline/releases/tag/v0.3.0", false, false),
	})
	oversized = oversized[:len(oversized)-1] + pad + "]"

	rs := newReleasesServer(t, http.StatusOK, oversized)
	rel, err := Latest(context.Background(), rs.url(), "0.2.0-alpha.4")
	if err == nil {
		t.Fatalf("a response past the size limit produced no error (release %+v)", rel)
	}
	if rel != nil {
		t.Fatalf("a response past the size limit produced release %+v", rel)
	}
	if !strings.Contains(err.Error(), "2 MiB") {
		t.Fatalf("error %q does not name the size limit", err)
	}

	// A valid document padded to exactly 2 MiB parses cleanly.
	base := releasesJSON(t, []map[string]any{
		releaseEntry("v0.3.0", "https://github.com/zhdsmy/branchline/releases/tag/v0.3.0", false, false),
	})
	exact := base[:len(base)-1] + strings.Repeat(" ", (2<<20)-len(base)) + "]"
	rsExact := newReleasesServer(t, http.StatusOK, exact)
	rel, err = Latest(context.Background(), rsExact.url(), "0.2.0-alpha.4")
	if err != nil {
		t.Fatalf("a response at exactly 2 MiB failed: %v", err)
	}
	if rel == nil || rel.Version.String() != "0.3.0" {
		t.Fatalf("exact-limit release = %+v, want 0.3.0", rel)
	}
}

// A document that is not the JSON array of the API is a failure, not a
// silent empty list.
func TestLatestMalformedJSONFails(t *testing.T) {
	for name, body := range map[string]string{
		"not json":   "this is not json",
		"an object":  `{"tag_name":"v0.3.0"}`,
		"truncated":  `[{"tag_name":"v0.3.0"`,
		"wrong type": `42`,
		"null":       `null`,
	} {
		t.Run(name, func(t *testing.T) {
			rs := newReleasesServer(t, http.StatusOK, body)
			rel, err := Latest(context.Background(), rs.url(), "0.2.0-alpha.4")
			if err == nil {
				t.Fatalf("malformed body produced no error (release %+v)", rel)
			}
			if rel != nil {
				t.Fatalf("malformed body produced release %+v", rel)
			}
		})
	}
}

// A server that never answers fails the check when the client's timeout
// ends the wait — the request must not hang forever.
func TestLatestTimesOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	client := &http.Client{Timeout: 100 * time.Millisecond, Transport: updateTransport()}
	start := time.Now()
	rel, err := latest(context.Background(), client, srv.URL, "0.2.0-alpha.4")
	if err == nil {
		t.Fatalf("a hanging server produced no error (release %+v)", rel)
	}
	if rel != nil {
		t.Fatalf("a hanging server produced release %+v", rel)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("the check took %v against a hanging server; the timeout did not end it", elapsed)
	}
}

// Cancelling the context aborts the request in flight: the caller's Cancel
// button really stops waiting.
func TestLatestCancellationAbortsTheRequest(t *testing.T) {
	reached := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(reached)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		rel, err := Latest(ctx, srv.URL, "0.2.0-alpha.4")
		if rel != nil && err == nil {
			err = fmt.Errorf("release %+v answered a cancelled request", rel)
		}
		done <- err
	}()
	select {
	case <-reached:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("the server never saw the request")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled request produced no error")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error %v is not the context cancellation", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the cancelled request never returned")
	}
}

// A current version that does not parse is the caller's own error, before
// any request goes out.
func TestLatestUnparseableCurrentVersionFailsWithoutRequest(t *testing.T) {
	rs := newReleasesServer(t, http.StatusOK, "[]")
	rel, err := Latest(context.Background(), rs.url(), "not-a-version")
	if err == nil {
		t.Fatalf("an unparseable current version produced no error (release %+v)", rel)
	}
	if rel != nil {
		t.Fatalf("an unparseable current version produced release %+v", rel)
	}
	if got := atomic.LoadInt32(&rs.requests); got != 0 {
		t.Fatalf("the check sent %d request(s) for an unparseable current version, want none", got)
	}
}

func TestParseVersion(t *testing.T) {
	valid := []struct {
		tag  string
		want string
	}{
		{"v0.2.0", "0.2.0"},
		{"0.2.0", "0.2.0"},
		{"v1.20.300", "1.20.300"},
		{"v0.2.0-alpha.4", "0.2.0-alpha.4"},
		{"v0.2.0-alpha-1.x", "0.2.0-alpha-1.x"},
		// Build metadata is accepted and dropped.
		{"v0.2.0+build.5", "0.2.0"},
		{"v0.2.0-alpha.4+build.5", "0.2.0-alpha.4"},
	}
	for _, tc := range valid {
		v, err := ParseVersion(tc.tag)
		if err != nil {
			t.Errorf("ParseVersion(%q): %v", tc.tag, err)
			continue
		}
		if got := v.String(); got != tc.want {
			t.Errorf("ParseVersion(%q).String() = %q, want %q", tc.tag, got, tc.want)
		}
	}

	invalid := []string{
		"", "v", "nightly-build", "v1.2", "v1.2.3.4", "v1..3", "v.2.3",
		"va.2.3", "v1.2.x", "v0.2.0-", "v0.2.0-alpha..1", "v0.2.0-al_pha",
		"v0.2.0 alpha", "v0.2.0-alpha/1", "v0.2.0-alpha.1 ", " v0.2.0",
	}
	for _, tag := range invalid {
		if v, err := ParseVersion(tag); err == nil {
			t.Errorf("ParseVersion(%q) = %v, want an error", tag, v)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	// Each pair is strictly ordered: the left side is the smaller one.
	ordered := [][2]string{
		{"0.2.0-alpha.4", "0.2.0-alpha.10"},
		{"0.2.0-alpha.9", "0.2.0-alpha.10"},
		{"0.2.0-alpha.2", "0.2.0-alpha.9"},
		{"0.1.9", "0.2.0"},
		{"0.2.0", "0.2.1"},
		{"0.2.0", "1.0.0"},
		{"0.2.0-alpha.99", "0.2.0"},
		{"0.2.0-alpha", "0.2.0-beta"},
		{"0.2.0-alpha.2", "0.2.0-alpha.x"},
		{"0.2.0-1", "0.2.0-alpha"},
		{"0.2.0-alpha.1", "0.2.0-alpha.1.x"},
		{"0.2.0-beta", "0.2.0-beta.1"},
	}
	for _, pair := range ordered {
		a, err := ParseVersion(pair[0])
		if err != nil {
			t.Fatalf("ParseVersion(%q): %v", pair[0], err)
		}
		b, err := ParseVersion(pair[1])
		if err != nil {
			t.Fatalf("ParseVersion(%q): %v", pair[1], err)
		}
		if got := CompareVersions(a, b); got >= 0 {
			t.Errorf("CompareVersions(%s, %s) = %d, want the first smaller", pair[0], pair[1], got)
		}
		if got := CompareVersions(b, a); got <= 0 {
			t.Errorf("CompareVersions(%s, %s) = %d, want the second larger", pair[1], pair[0], got)
		}
	}

	equal := [][2]string{
		{"0.2.0", "0.2.0"},
		{"v0.2.0-alpha.4", "0.2.0-alpha.4"},
		// Build metadata never decides.
		{"0.2.0+build.1", "0.2.0+build.2"},
		{"0.2.0-alpha.4+x", "0.2.0-alpha.4"},
	}
	for _, pair := range equal {
		a, err := ParseVersion(pair[0])
		if err != nil {
			t.Fatalf("ParseVersion(%q): %v", pair[0], err)
		}
		b, err := ParseVersion(pair[1])
		if err != nil {
			t.Fatalf("ParseVersion(%q): %v", pair[1], err)
		}
		if got := CompareVersions(a, b); got != 0 {
			t.Errorf("CompareVersions(%s, %s) = %d, want equal", pair[0], pair[1], got)
		}
	}
}

// The scheduling rule in isolation: disabled never checks, never-checked
// always does, inside twenty-four hours does not, at or past them does.
func TestCheckDueRule(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	last := t0
	cases := []struct {
		name     string
		now      time.Time
		last     time.Time
		disabled bool
		want     bool
	}{
		{"never checked", t0, time.Time{}, false, true},
		{"disabled never checked", t0, time.Time{}, true, false},
		{"disabled past interval", t0.Add(48 * time.Hour), last, true, false},
		{"one hour ago", last.Add(time.Hour), last, false, false},
		{"just under a day", last.Add(24*time.Hour - time.Minute), last, false, false},
		{"exactly a day", last.Add(24 * time.Hour), last, false, true},
		{"past a day", last.Add(25 * time.Hour), last, false, true},
		{"clock jumped back", last.Add(-time.Hour), last, false, false},
	}
	for _, tc := range cases {
		if got := CheckDue(tc.now, tc.last, tc.disabled); got != tc.want {
			t.Errorf("%s: CheckDue() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
