package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// prServerFixture builds the github.com stand-in next to the repository on
// the server: a bare repository holding branch feature and
// refs/pull/7/head, and a fake ssh program that serves it, which the
// repository's own core.sshCommand names for its origin
// git@github.com:octo/demo.git. It answers the heads of feature and of the
// fork's work.
func prServerFixture(t *testing.T, srv *sshtest.Target, repoDir string) (featureHead, forkHead string) {
	t.Helper()
	work := srv.TempDir(t, "pr-remote")
	q := git.ShellQuote
	bare, contrib, fake := q(work+"/bare.git"), q(work+"/contrib"), q(work+"/fake-ssh")
	out := srv.RunShell(t, `set -eu
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C
git init -q --bare `+bare+`
git -C `+bare+` fetch -q `+q(repoDir)+` main:refs/heads/main
git init -q `+contrib+`
cd `+contrib+`
git fetch -q `+bare+` main
git checkout -q -b feature FETCH_HEAD
printf 'feature\n' > feature.txt
git add feature.txt
git -c user.name=T -c user.email=t@branchline.invalid -c commit.gpgsign=false commit -q -m 'Add the feature'
git checkout -q -b forkwork HEAD~1
printf 'fork\n' > fork.txt
git add fork.txt
git -c user.name=T -c user.email=t@branchline.invalid -c commit.gpgsign=false commit -q -m 'Fix from a fork'
git -C `+bare+` fetch -q `+contrib+` feature:refs/heads/feature forkwork:refs/pull/7/head
printf '#!/bin/sh\nexec %s upload-pack %s\n' "$(command -v git)" `+bare+` > `+fake+`
chmod 755 `+fake+`
cd `+q(repoDir)+`
git remote add origin git@github.com:octo/demo.git
git config core.sshCommand `+fake+`
git config ssh.variant simple
git -C `+contrib+` rev-parse feature forkwork
`)
	heads := strings.Fields(out)
	if len(heads) != 2 {
		t.Fatalf("server fixture heads = %q", out)
	}
	return heads[0], heads[1]
}

// Over a real loopback SSH connection, a repository whose origin is on
// github.com shows the Pull Requests section, and both checkouts run on the
// server: the same-repository pull request as a tracking branch, the fork's
// through refs/pull/7/head as a branch without upstream.
func TestPullRequestsLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	featureHead, forkHead := prServerFixture(t, srv, repo.Path)

	h := newTestApp(t)
	f := installPullRequestsFetch(h, fixedPulls(prSame, prFork))
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	h.drain()
	if got, want := prSectionRows(h), []string{"#5 Add the feature", "#7 Fix from a fork"}; !slices.Equal(got, want) {
		t.Fatalf("section rows = %q, want %q", got, want)
	}
	if f.count() != 1 || f.last().ownerRepo != "octo/demo" {
		t.Fatalf("reads = %+v, want one of octo/demo", f.calls)
	}

	choosePRItem(t, h, "#5 Add the feature", "Check Out…")
	mustClick(t, h, "Confirm Check Out Pull Request")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("checkout of #5: %v", err)
	}
	if got := srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature" {
		t.Fatalf("server branch = %q, want feature", got)
	}
	if got := srv.RunGit(t, repo.Path, "rev-parse", "HEAD"); got != featureHead {
		t.Fatalf("server HEAD = %s, want %s", got, featureHead)
	}
	if got := srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "feature@{upstream}"); got != "origin/feature" {
		t.Fatalf("server upstream = %q", got)
	}

	srv.RunGit(t, repo.Path, "checkout", "-q", "main")
	h.app.session.Reload()
	h.drain()
	doubleClick(t, h.ui, "#7 Fix from a fork")
	mustClick(t, h, "Confirm Check Out Pull Request")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("checkout of #7: %v", err)
	}
	if got := srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "pr/7" {
		t.Fatalf("server branch = %q, want pr/7", got)
	}
	if got := srv.RunGit(t, repo.Path, "rev-parse", "HEAD"); got != forkHead {
		t.Fatalf("server HEAD = %s, want %s", got, forkHead)
	}
	if got := srv.RunShell(t, "GIT_CONFIG_GLOBAL=/dev/null git -C "+git.ShellQuote(repo.Path)+" config --get branch.pr/7.merge || true"); strings.TrimSpace(got) != "" {
		t.Fatalf("pr/7 has an upstream: %q", got)
	}
}
