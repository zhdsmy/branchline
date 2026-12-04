package app

import (
	"strconv"
	"testing"
	"time"
)

// The statistics dialog of a configured Linux SSH repository reads the
// current branch: the summary names the exact totals and author dates of
// the fixture commits, through the SSH executor's streaming read.
func TestConfiguredLinuxStatsDialog(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// The initial commit is Branchline Test's, authored when the fixture
	// was created; the fixture's own commits follow it hour by hour from
	// two more authors.
	initialAt, err := strconv.ParseInt(srv.RunGit(t, repo.Path, "log", "-1", "--format=%at", "HEAD"), 10, 64)
	if err != nil {
		t.Fatalf("parse initial commit time: %v", err)
	}
	day := initialAt + 3600

	srv.WriteFile(t, repo.Path, "one.txt", []byte("one\n"))
	srv.RunGit(t, repo.Path, "add", "one.txt")
	statsSSHCommit(t, srv, repo.Path, "Zoë Wǔ", "zoe@example.com", day+3600, "zoe one")
	srv.WriteFile(t, repo.Path, "two.txt", []byte("two\n"))
	srv.RunGit(t, repo.Path, "add", "two.txt")
	statsSSHCommit(t, srv, repo.Path, "Ann Example", "ann@example.com", day+7200, "ann two")

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	openStatisticsThroughMenu(t, h)
	h.drain()

	earliest := time.Unix(initialAt, 0).Format("2006-01-02")
	latest := time.Unix(day+7200, 0).Format("2006-01-02")
	want := statsSummaryText(3, 3, earliest, latest)
	if !h.ui.HasText(want) {
		t.Errorf("Linux SSH statistics summary missing %q; texts=%q", want, h.ui.Texts())
	}
}
