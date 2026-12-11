package hosted

import (
	"strings"
	"testing"
)

// Parsing recognizes every common remote URL shape of the four hosting
// services and builds the repository page out of host and path alone.
func TestRemoteWebParseHostedURLs(t *testing.T) {
	cases := []struct {
		name, rawurl, service, home string
	}{
		{"github https", "https://github.com/owner/repo.git", "GitHub", "https://github.com/owner/repo"},
		{"github http", "http://github.com/owner/repo.git", "GitHub", "https://github.com/owner/repo"},
		{"github enterprise", "https://github.corp.example/owner/repo.git", "GitHub", "https://github.corp.example/owner/repo"},
		{"github scp", "git@github.com:owner/repo.git", "GitHub", "https://github.com/owner/repo"},
		{"github scp no .git", "git@github.com:owner/repo", "GitHub", "https://github.com/owner/repo"},
		{"github ssh", "ssh://git@github.com/owner/repo.git", "GitHub", "https://github.com/owner/repo"},
		{"github ssh port", "ssh://git@github.com:2222/owner/repo.git", "GitHub", "https://github.com/owner/repo"},
		{"github git protocol", "git://github.com/owner/repo.git", "GitHub", "https://github.com/owner/repo"},
		{"gitlab subgroup", "https://gitlab.com/group/sub/repo.git", "GitLab", "https://gitlab.com/group/sub/repo"},
		{"gitlab scp subgroup", "git@gitlab.com:group/sub/repo.git", "GitLab", "https://gitlab.com/group/sub/repo"},
		{"gitlab selfhosted", "https://gitlab.example.com/group/repo", "GitLab", "https://gitlab.example.com/group/repo"},
		{"bitbucket https", "https://bitbucket.org/owner/repo.git", "Bitbucket", "https://bitbucket.org/owner/repo"},
		{"bitbucket scp", "git@bitbucket.org:owner/repo.git", "Bitbucket", "https://bitbucket.org/owner/repo"},
		{"gitea ssh", "ssh://git@gitea.example.com/owner/repo.git", "Gitea", "https://gitea.example.com/owner/repo"},
		{"codeberg scp", "git@codeberg.org:owner/repo.git", "Gitea", "https://codeberg.org/owner/repo"},
		{"github scp path with at", "git@github.com:owner/repo@v2.git", "GitHub", "https://github.com/owner/repo@v2"},
		{"github https drops query", "https://github.com/owner/repo.git?token=secret#frag", "GitHub", "https://github.com/owner/repo"},
		{"host case insensitive", "https://GitHub.COM/owner/repo.git", "GitHub", "https://GitHub.COM/owner/repo"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, ok := Parse(tc.rawurl)
			if !ok {
				t.Fatalf("Parse(%q) = false, want %q", tc.rawurl, tc.service)
			}
			if repo.Service != tc.service {
				t.Fatalf("Parse(%q).Service = %q, want %q", tc.rawurl, repo.Service, tc.service)
			}
			if got := repo.Home(); got != tc.home {
				t.Fatalf("Home of %q = %q, want %q", tc.rawurl, got, tc.home)
			}
		})
	}
}

// Input that is not a hosted remote URL — empty, local paths, file URLs,
// other schemes, a missing repository path or an unknown host — never
// parses, so the menu entries hide for it.
func TestRemoteWebParseRejectsNonHostedURLs(t *testing.T) {
	for _, rawurl := range []string{
		"",
		"   ",
		"/tmp/some/repo",
		"../relative/repo",
		"~/repo",
		"./repo",
		"file:///tmp/repo.git",
		"https://github.com/",
		"https://github.com",
		"git@github.com:",
		"https://example.com/a/b.git",
		"svn://github.com/owner/repo",
		"host-without-colon",
		"/tmp/foo@github.com:owner/repo",
		"./dir/git@github.com:owner/repo.git",
		"git@git hub.com:owner/repo.git",
	} {
		if repo, ok := Parse(rawurl); ok {
			t.Errorf("Parse(%q) = %+v, want rejected", rawurl, repo)
		}
	}
}

// Credentials in a remote URL never reach the web URL or anywhere else:
// they are dropped while parsing, whatever the scheme.
func TestRemoteWebParseStripsCredentials(t *testing.T) {
	for _, rawurl := range []string{
		"https://user:secret@github.com/owner/repo.git",
		"https://token@gitlab.com/group/repo.git",
		"ssh://user:secret@bitbucket.org/owner/repo.git",
		"git@github.com:owner/repo.git",
	} {
		repo, ok := Parse(rawurl)
		if !ok {
			t.Fatalf("Parse(%q) = false, want parsed", rawurl)
		}
		for _, page := range []string{repo.Home(), repo.BranchPage("b"), repo.PullRequestPage("b")} {
			if strings.Contains(page, "user") || strings.Contains(page, "secret") || strings.Contains(page, "token") || strings.Contains(page, "@") {
				t.Fatalf("page %q of %q carries credentials or userinfo", page, rawurl)
			}
		}
	}
}

// Branch and pull request pages follow the service's URL shape, keep the
// slashes of a branch name in path segments and escape what URLs cannot
// carry literally.
func TestRemoteWebBranchAndPullRequestPages(t *testing.T) {
	services := []struct {
		rawurl, service, branch, pr string
	}{
		{"https://github.com/o/r.git", "GitHub",
			"https://github.com/o/r/tree/feature/login",
			"https://github.com/o/r/pull/new/feature/login"},
		{"https://gitlab.com/g/s/r.git", "GitLab",
			"https://gitlab.com/g/s/r/-/tree/feature/login",
			"https://gitlab.com/g/s/r/-/merge_requests/new?merge_request%5Bsource_branch%5D=feature%2Flogin"},
		{"https://bitbucket.org/o/r.git", "Bitbucket",
			"https://bitbucket.org/o/r/src/feature/login",
			"https://bitbucket.org/o/r/pull-requests/new?source=feature%2Flogin"},
		{"https://gitea.example.com/o/r.git", "Gitea",
			"https://gitea.example.com/o/r/src/branch/feature/login",
			"https://gitea.example.com/o/r/compare/feature/login"},
	}
	for _, tc := range services {
		t.Run(tc.service, func(t *testing.T) {
			repo, ok := Parse(tc.rawurl)
			if !ok {
				t.Fatalf("Parse(%q) = false", tc.rawurl)
			}
			if got := repo.BranchPage("feature/login"); got != tc.branch {
				t.Errorf("BranchPage = %q, want %q", got, tc.branch)
			}
			if got := repo.PullRequestPage("feature/login"); got != tc.pr {
				t.Errorf("PullRequestPage = %q, want %q", got, tc.pr)
			}
		})
	}

	// Characters a URL path cannot carry are percent-encoded.
	repo, ok := Parse("https://github.com/o/r.git")
	if !ok {
		t.Fatal("github URL did not parse")
	}
	if got := repo.BranchPage("a b%"); !strings.Contains(got, "a%20b%25") {
		t.Errorf("BranchPage with space and percent = %q, want percent-encoded", got)
	}
	if got := repo.BranchPage("q?x#y"); !strings.Contains(got, "q%3Fx%23y") {
		t.Errorf("BranchPage with ? and # = %q, want percent-encoded", got)
	}
}

// The commit page of every hosting service carries the full hash verbatim in
// the service's own URL shape: GitHub and Gitea under /commit/, GitLab under
// /-/commit/ even for repositories several groups deep, Bitbucket under
// /commits/. A 64 character hash stays whole — nothing is shortened.
func TestRemoteWebCommitPages(t *testing.T) {
	const hash40 = "0123456789abcdef0123456789abcdef01234567"
	const hash64 = "0123456789abcdef0123456789abcdef012345670123456789abcdef01234567"
	cases := []struct {
		name, rawurl, hash, want string
	}{
		{"github", "https://github.com/owner/repo.git", hash40,
			"https://github.com/owner/repo/commit/" + hash40},
		{"gitlab subgroup", "https://gitlab.com/group/sub/repo.git", hash40,
			"https://gitlab.com/group/sub/repo/-/commit/" + hash40},
		{"bitbucket", "https://bitbucket.org/owner/repo.git", hash40,
			"https://bitbucket.org/owner/repo/commits/" + hash40},
		{"gitea", "https://gitea.example.com/owner/repo.git", hash40,
			"https://gitea.example.com/owner/repo/commit/" + hash40},
		{"github sha256", "https://github.com/owner/repo.git", hash64,
			"https://github.com/owner/repo/commit/" + hash64},
		{"github strips credentials", "https://user:s3cr3t@github.com/owner/repo.git?token=x#frag", hash40,
			"https://github.com/owner/repo/commit/" + hash40},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, ok := Parse(tc.rawurl)
			if !ok {
				t.Fatalf("Parse(%q) = false", tc.rawurl)
			}
			if got := repo.CommitPage(tc.hash); got != tc.want {
				t.Fatalf("CommitPage = %q, want %q", got, tc.want)
			}
		})
	}
}

// GitHubDotCom answers owner/repo for every URL shape of a repository on
// github.com, the SSH-over-443 endpoint included, and nothing for GitHub
// Enterprise, other services or paths of another depth.
func TestGitHubDotCom(t *testing.T) {
	cases := []struct {
		rawurl, want string
	}{
		{"https://github.com/owner/repo.git", "owner/repo"},
		{"https://GitHub.com/Owner/Repo", "Owner/Repo"},
		{"https://www.github.com/owner/repo.git", "owner/repo"},
		{"git@github.com:owner/repo.git", "owner/repo"},
		{"ssh://git@ssh.github.com:443/owner/repo.git", "owner/repo"},
		{"https://user:secret@github.com/owner/repo.git", "owner/repo"},
		{"https://github.corp.example/owner/repo.git", ""},
		{"https://gitlab.com/owner/repo.git", ""},
		{"https://github.com/group/sub/repo.git", ""},
		{"https://github.com/owner", ""},
		{"https://notgithub.com/owner/repo.git", ""},
	}
	for _, tc := range cases {
		repo, ok := Parse(tc.rawurl)
		got := ""
		if ok {
			got, _ = repo.GitHubDotCom()
		}
		if got != tc.want {
			t.Errorf("GitHubDotCom(%q) = %q, want %q", tc.rawurl, got, tc.want)
		}
	}
}
