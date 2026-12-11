// Package github reads the open pull requests of a repository on github.com
// through the REST API. It is deliberately small: one GET of the pulls
// endpoint, the first page of one hundred sorted by last update. A token,
// when there is one, goes into the Authorization header and nowhere else:
// no error ever quotes it, nor the response body it might be echoed in.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// API is the REST API root of github.com.
const API = "https://api.github.com"

// PageSize is how many pull requests one read asks for. Only the first page
// is read, so a repository with more shows its most recently updated.
const PageSize = 100

// maxBody is the most one read takes of an answer: a full page of pull
// requests is a few hundred kilobytes, so anything past it is not the
// answer asked for.
const maxBody = 8 << 20

// defaultClient is the one HTTP client of the reads: twenty seconds for the
// whole exchange, connecting, waiting and reading.
var defaultClient = &http.Client{Timeout: 20 * time.Second}

// PullRequest is one open pull request as the sidebar shows it.
type PullRequest struct {
	Number int
	Title  string
	Author string
	Draft  bool
	// Head is the branch on the head repository, HeadRepo that repository
	// as owner/repo — empty once the fork it came from was deleted — and
	// Base the branch it asks to merge into.
	Head     string
	HeadRepo string
	Base     string
	Updated  time.Time
}

// PullPage is the web page of pull request number of ownerRepo on
// github.com.
func PullPage(ownerRepo string, number int) string {
	return "https://github.com/" + ownerRepo + "/pull/" + strconv.Itoa(number)
}

// OpenPulls reads the open pull requests of ownerRepo from the API root
// api, the most recently updated first, PageSize at most. token is the
// personal access token to send, empty for none.
func OpenPulls(ctx context.Context, api, ownerRepo, token string) ([]PullRequest, error) {
	return openPulls(ctx, defaultClient, api, ownerRepo, token, time.Local)
}

// pullJSON is the part of one pulls entry the list reads.
type pullJSON struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Draft     bool      `json:"draft"`
	UpdatedAt time.Time `json:"updated_at"`
	User      *struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		Ref  string `json:"ref"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

// openPulls is OpenPulls with the client and the time zone of the rate
// limit's reset time explicit, so tests neither wait out the real timeout
// nor depend on the machine's zone.
func openPulls(ctx context.Context, client *http.Client, api, ownerRepo, token string, loc *time.Location) ([]PullRequest, error) {
	owner, name, ok := strings.Cut(ownerRepo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, fmt.Errorf("%q is not a GitHub repository", ownerRepo)
	}
	u := strings.TrimSuffix(api, "/") + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) +
		"/pulls?state=open&sort=updated&direction=desc&per_page=" + strconv.Itoa(PageSize)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "Branchline")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, requestError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp, ownerRepo, token != "", loc)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("reading GitHub's answer failed: %w", requestError(err))
	}
	if len(body) > maxBody {
		return nil, errors.New("GitHub's answer is too large to be a list of pull requests.")
	}
	var entries []pullJSON
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, errors.New("GitHub's answer is not a list of pull requests.")
	}
	out := make([]PullRequest, 0, len(entries))
	for _, e := range entries {
		if e.Number <= 0 {
			continue
		}
		pr := PullRequest{
			Number:  e.Number,
			Title:   oneLine(e.Title),
			Draft:   e.Draft,
			Head:    e.Head.Ref,
			Base:    e.Base.Ref,
			Updated: e.UpdatedAt,
		}
		if e.User != nil {
			pr.Author = oneLine(e.User.Login)
		}
		if e.Head.Repo != nil {
			pr.HeadRepo = e.Head.Repo.FullName
		}
		out = append(out, pr)
	}
	return out, nil
}

// requestError is a transport failure as the sidebar tells it. The URL
// net/http wraps around the cause holds no secret — the token travels in
// a header — but the cause alone reads better.
func requestError(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		if uerr.Timeout() {
			return errors.New("GitHub did not answer in time.")
		}
		return fmt.Errorf("cannot reach GitHub: %w", uerr.Err)
	}
	return err
}

// statusError is the answer other than 200 OK as the sidebar tells it:
// a refused token, a used-up request limit with the time it resets, a
// repository GitHub does not show — private ones need a token — or the
// bare status. The body is never quoted: it can echo what was sent.
func statusError(resp *http.Response, ownerRepo string, authed bool, loc *time.Location) error {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		if authed {
			return errors.New("GitHub rejected the token. Check it in Git settings.")
		}
		return errors.New("GitHub asks for a token. Add one in Git settings.")
	case http.StatusForbidden, http.StatusTooManyRequests:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" {
			msg := "GitHub's request limit is used up"
			if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && reset > 0 {
				msg += " until " + time.Unix(reset, 0).In(loc).Format("15:04")
			}
			msg += "."
			if !authed {
				msg += " A token in Git settings raises the limit."
			}
			return errors.New(msg)
		}
		if wait, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && wait >= 0 {
			return fmt.Errorf("GitHub asks to wait %d seconds before the next request.", wait)
		}
		return fmt.Errorf("GitHub refused the request (%s).", resp.Status)
	case http.StatusNotFound:
		if authed {
			return fmt.Errorf("GitHub cannot find %s, or the token cannot read it.", ownerRepo)
		}
		return fmt.Errorf("GitHub cannot find %s. A private repository needs a token in Git settings.", ownerRepo)
	}
	return fmt.Errorf("GitHub answered %s.", resp.Status)
}

// oneLine folds the control characters of a title or a login into spaces,
// so a row is always one line.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}
