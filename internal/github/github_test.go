package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testToken = "ghp_testtoken0123456789"

// pullsServer answers every request with status, headers and body, and
// records the last request it saw.
func pullsServer(t *testing.T, status int, headers map[string]string, body string) (*httptest.Server, **http.Request) {
	t.Helper()
	var last *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last = r.Clone(context.Background())
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &last
}

// TestOpenPullsRequest asks the pulls endpoint of the repository for the
// first hundred open pull requests by last update, with the API headers, and
// sends the token only when there is one.
func TestOpenPullsRequest(t *testing.T) {
	srv, last := pullsServer(t, 200, nil, "[]")
	if _, err := OpenPulls(context.Background(), srv.URL+"/", "octo-org/hello.world", testToken); err != nil {
		t.Fatalf("OpenPulls: %v", err)
	}
	r := *last
	if r.Method != http.MethodGet || r.URL.Path != "/repos/octo-org/hello.world/pulls" {
		t.Fatalf("request = %s %s, want GET /repos/octo-org/hello.world/pulls", r.Method, r.URL.Path)
	}
	q := r.URL.Query()
	for k, want := range map[string]string{"state": "open", "sort": "updated", "direction": "desc", "per_page": "100"} {
		if got := q.Get(k); got != want {
			t.Errorf("query %s = %q, want %q", k, got, want)
		}
	}
	for k, want := range map[string]string{
		"Accept":               "application/vnd.github+json",
		"X-Github-Api-Version": "2022-11-28",
		"User-Agent":           "Branchline",
		"Authorization":        "Bearer " + testToken,
	} {
		if got := r.Header.Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}
	if r.Header.Get("Cookie") != "" {
		t.Errorf("request carries a cookie")
	}

	if _, err := OpenPulls(context.Background(), srv.URL, "octo-org/hello.world", ""); err != nil {
		t.Fatalf("OpenPulls without a token: %v", err)
	}
	if got, ok := (*last).Header["Authorization"]; ok {
		t.Fatalf("request without a token carries Authorization %q", got)
	}
}

// TestOpenPullsParses reads number, title, author, draft, head branch and
// repository, base and update time; a deleted fork leaves the head
// repository empty, control characters fold into spaces and entries
// without a number drop.
func TestOpenPullsParses(t *testing.T) {
	body := `[
	 {"number": 12, "title": "Add\tthe thing", "draft": true, "updated_at": "2026-12-10T08:30:00Z",
	  "user": {"login": "alice"}, "head": {"ref": "feature/x", "repo": {"full_name": "octo-org/hello"}}, "base": {"ref": "main"}},
	 {"number": 9, "title": "From a fork", "draft": false, "updated_at": "2026-12-09T08:30:00Z",
	  "user": {"login": "bob"}, "head": {"ref": "main", "repo": {"full_name": "bob/hello"}}, "base": {"ref": "main"}},
	 {"number": 3, "title": "From a deleted fork", "user": null, "head": {"ref": "fix", "repo": null}, "base": {"ref": "dev"}},
	 {"title": "no number"}
	]`
	srv, _ := pullsServer(t, 200, nil, body)
	got, err := OpenPulls(context.Background(), srv.URL, "octo-org/hello", "")
	if err != nil {
		t.Fatalf("OpenPulls: %v", err)
	}
	want := []PullRequest{
		{Number: 12, Title: "Add the thing", Author: "alice", Draft: true, Head: "feature/x", HeadRepo: "octo-org/hello", Base: "main",
			Updated: time.Date(2026, 12, 10, 8, 30, 0, 0, time.UTC)},
		{Number: 9, Title: "From a fork", Author: "bob", Head: "main", HeadRepo: "bob/hello", Base: "main",
			Updated: time.Date(2026, 12, 9, 8, 30, 0, 0, time.UTC)},
		{Number: 3, Title: "From a deleted fork", Head: "fix", Base: "dev"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d pull requests, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if !got[i].Updated.Equal(want[i].Updated) {
			t.Errorf("pull %d updated %v, want %v", i, got[i].Updated, want[i].Updated)
		}
		got[i].Updated, want[i].Updated = time.Time{}, time.Time{}
		if got[i] != want[i] {
			t.Errorf("pull %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestOpenPullsErrors tells each failure in a sentence of its own and never
// quotes the token, even when the answer echoes it.
func TestOpenPullsErrors(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		headers map[string]string
		body    string
		token   string
		want    string
	}{
		{"token rejected", 401, nil, "", testToken, "GitHub rejected the token. Check it in Git settings."},
		{"token needed", 401, nil, "", "", "GitHub asks for a token. Add one in Git settings."},
		{"limit with token", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1796396640"}, "", testToken,
			"GitHub's request limit is used up until " + time.Unix(1796396640, 0).UTC().Format("15:04") + "."},
		{"limit without token", 429, map[string]string{"X-RateLimit-Remaining": "0"}, "", "",
			"GitHub's request limit is used up. A token in Git settings raises the limit."},
		{"secondary limit", 403, map[string]string{"Retry-After": "60"}, "", testToken, "GitHub asks to wait 60 seconds before the next request."},
		{"forbidden", 403, nil, "", testToken, "GitHub refused the request (403 Forbidden)."},
		{"not found with token", 404, nil, "", testToken, "GitHub cannot find octo/hello, or the token cannot read it."},
		{"not found without token", 404, nil, "", "", "GitHub cannot find octo/hello. A private repository needs a token in Git settings."},
		{"server error", 502, nil, "", testToken, "GitHub answered 502 Bad Gateway."},
		{"not json", 200, nil, "<html>" + testToken, testToken, "GitHub's answer is not a list of pull requests."},
		{"object not list", 200, nil, `{"message": "` + testToken + `"}`, testToken, "GitHub's answer is not a list of pull requests."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			if body == "" {
				body = `{"message": "Bearer ` + testToken + `"}`
			}
			srv, _ := pullsServer(t, tc.status, tc.headers, body)
			_, err := openPulls(context.Background(), defaultClient, srv.URL, "octo/hello", tc.token, time.UTC)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), testToken) {
				t.Fatalf("error quotes the token: %v", err)
			}
		})
	}
}

// TestOpenPullsTooLarge refuses an answer past the size limit.
func TestOpenPullsTooLarge(t *testing.T) {
	srv, _ := pullsServer(t, 200, nil, "["+strings.Repeat(" ", maxBody)+"]")
	_, err := OpenPulls(context.Background(), srv.URL, "octo/hello", "")
	if err == nil || err.Error() != "GitHub's answer is too large to be a list of pull requests." {
		t.Fatalf("error = %v", err)
	}
}

// TestOpenPullsTransport tells a server that does not answer in time and
// one that cannot be reached apart, and refuses a path that is not one
// owner and one repository without asking anything.
func TestOpenPullsTransport(t *testing.T) {
	hang := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-hang }))
	t.Cleanup(func() { close(hang); slow.Close() })
	client := &http.Client{Timeout: 100 * time.Millisecond}
	_, err := openPulls(context.Background(), client, slow.URL, "octo/hello", testToken, time.UTC)
	if err == nil || err.Error() != "GitHub did not answer in time." {
		t.Fatalf("slow server error = %v", err)
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	_, err = OpenPulls(context.Background(), closed.URL, "octo/hello", testToken)
	if err == nil || !strings.HasPrefix(err.Error(), "cannot reach GitHub: ") || strings.Contains(err.Error(), testToken) {
		t.Fatalf("unreachable server error = %v", err)
	}

	for _, bad := range []string{"octo", "octo/", "/hello", "a/b/c"} {
		if _, err := OpenPulls(context.Background(), closed.URL, bad, ""); err == nil || !strings.Contains(err.Error(), "is not a GitHub repository") {
			t.Errorf("OpenPulls(%q) error = %v", bad, err)
		}
	}
}

// TestPullPage builds the pull request's page on github.com.
func TestPullPage(t *testing.T) {
	if got := PullPage("octo/hello", 42); got != "https://github.com/octo/hello/pull/42" {
		t.Fatalf("PullPage = %q", got)
	}
}
