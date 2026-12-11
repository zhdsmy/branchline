// Package hosted is the hosted-service model: a remote URL of GitHub,
// GitLab, Bitbucket or Gitea parses into the host and repository path its
// web pages are built from. Credentials and ports never survive parsing, so
// a web URL is always plain https on the host itself and nothing the user
// typed as a secret can leak into the browser or an error message. It also
// picks the remotes of a snapshot a known service hosts, and the one web
// entries target by default. It is pure logic — no git commands run here.
package hosted

import (
	"net/url"
	"strings"
)

// Repo is a repository on a known hosting service: the service, its
// host and the repository path without .git, as in "group/sub/repo".
type Repo struct {
	Service string
	host    string
	path    string
}

// serviceOf names the hosting service of a host, case-insensitively, by
// the substring of its product name: github covers github.com and
// self-hosted GitHub Enterprise, gitlab covers gitlab.com and self-hosted
// instances, bitbucket covers the cloud and the server product, and gitea
// covers Gitea instances and Codeberg.
func serviceOf(host string) string {
	switch h := strings.ToLower(host); {
	case strings.Contains(h, "github"):
		return "GitHub"
	case strings.Contains(h, "gitlab"):
		return "GitLab"
	case strings.Contains(h, "bitbucket"):
		return "Bitbucket"
	case strings.Contains(h, "gitea"), strings.Contains(h, "codeberg"):
		return "Gitea"
	}
	return ""
}

// Parse parses the fetch URL of a remote into its hosted
// repository, or reports false for anything without a known service: local
// paths, file URLs, other schemes, unknown hosts and URLs without a
// repository path. The result never carries credentials: url.Parse drops
// them out of Hostname, and the SCP form cuts everything before the "@".
func Parse(rawurl string) (Repo, bool) {
	rawurl = strings.TrimSpace(rawurl)
	if rawurl == "" {
		return Repo{}, false
	}
	var host, path string
	if strings.Contains(rawurl, "://") {
		u, err := url.Parse(rawurl)
		if err != nil {
			return Repo{}, false
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "ssh", "git":
		default:
			// file: stays local and anything else is not a web page.
			return Repo{}, false
		}
		host, path = u.Hostname(), u.Path
	} else {
		// The SCP form [user@]host:owner/repo; a slash before the colon is a
		// local path, not a remote, and any "@" in the repository path stays
		// part of the path rather than trimming the host.
		h, p, found := strings.Cut(rawurl, ":")
		if !found || strings.ContainsAny(h, "/\\") {
			return Repo{}, false
		}
		if i := strings.LastIndex(h, "@"); i >= 0 {
			h = h[i+1:]
		}
		host, path = h, p
	}
	path = strings.Trim(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	if host == "" || path == "" || strings.ContainsAny(host, " \t\r\n?#") {
		return Repo{}, false
	}
	service := serviceOf(host)
	if service == "" {
		return Repo{}, false
	}
	return Repo{Service: service, host: host, path: path}, true
}

// escapeBranchPath escapes one branch name for the path segment of a web
// URL: slashes stay — the services read the rest of the path as the branch
// — and spaces, question marks, hashes and percents are percent-encoded.
func escapeBranchPath(branch string) string {
	return strings.ReplaceAll(url.PathEscape(branch), "%2F", "/")
}

// Home is the repository's main page, the target of View on '<service>' of
// a remote row.
func (r Repo) Home() string {
	return "https://" + r.host + "/" + r.path
}

// BranchPage is the page of branch on the hosting service, the target of
// View on '<service>' of a remote branch row.
func (r Repo) BranchPage(branch string) string {
	esc := escapeBranchPath(branch)
	switch r.Service {
	case "GitLab":
		return r.Home() + "/-/tree/" + esc
	case "Bitbucket":
		return r.Home() + "/src/" + esc
	case "Gitea":
		return r.Home() + "/src/branch/" + esc
	default:
		return r.Home() + "/tree/" + esc
	}
}

// PullRequestPage is the page that starts a pull request or merge request
// from branch, the target of the local branch entries.
func (r Repo) PullRequestPage(branch string) string {
	switch r.Service {
	case "GitLab":
		return r.Home() + "/-/merge_requests/new?merge_request%5Bsource_branch%5D=" + url.QueryEscape(branch)
	case "Bitbucket":
		return r.Home() + "/pull-requests/new?source=" + url.QueryEscape(branch)
	case "Gitea":
		return r.Home() + "/compare/" + escapeBranchPath(branch)
	default:
		return r.Home() + "/pull/new/" + escapeBranchPath(branch)
	}
}

// CommitPage is the page of the commit hash on the hosting service, the
// target of View on '<service>' of a History commit row. The hash goes in
// whole — a SHA-1 is 40 hex digits and a SHA-256 is 64 — because every
// service resolves the full commit and nothing would be gained by
// shortening it.
func (r Repo) CommitPage(hash string) string {
	switch r.Service {
	case "GitLab":
		return r.Home() + "/-/commit/" + hash
	case "Bitbucket":
		return r.Home() + "/commits/" + hash
	default:
		// GitHub and Gitea share the plain /commit/ path.
		return r.Home() + "/commit/" + hash
	}
}

// GitHubDotCom is the owner/repo of a repository on github.com itself —
// reached at github.com, www.github.com or the ssh.github.com endpoint of
// SSH over port 443 — and false for GitHub Enterprise, the other services
// and paths that are not exactly one owner and one repository.
func (r Repo) GitHubDotCom() (string, bool) {
	switch strings.ToLower(r.host) {
	case "github.com", "www.github.com", "ssh.github.com":
	default:
		return "", false
	}
	owner, name, ok := strings.Cut(r.path, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", false
	}
	return r.path, true
}
