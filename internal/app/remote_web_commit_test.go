package app

import (
	"testing"
)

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
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, ok := parseHostedRepo(tc.rawurl)
			if !ok {
				t.Fatalf("parseHostedRepo(%q) = false", tc.rawurl)
			}
			if got := repo.commitPage(tc.hash); got != tc.want {
				t.Fatalf("commitPage = %q, want %q", got, tc.want)
			}
		})
	}
}
