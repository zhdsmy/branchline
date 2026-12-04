package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// statsGit runs one git command in dir with the configuration files out of
// the way and the environment pairs passed through, failing the test on any
// error: a commit carries exactly the author the fixture names.
func statsGit(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// statsWrite writes content to a file of the repository, creating parent
// directories.
func statsWrite(t *testing.T, dir, relPath, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", relPath, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", relPath, err)
	}
}

// statsCommit writes and stages a file unique to the sequence number n and
// commits it with the given author, author time and message. The committer
// is the repository's configured user.
func statsCommit(t *testing.T, dir, name, email string, unix int64, message string, n int) {
	t.Helper()
	statsWrite(t, dir, fmt.Sprintf("file-%d.txt", n), fmt.Sprintf("content %d\n", n))
	statsGit(t, dir, nil, "add", "-A")
	when := time.Unix(unix, 0).UTC().Format(time.RFC3339)
	statsGit(t, dir, []string{
		"GIT_AUTHOR_NAME=" + name,
		"GIT_AUTHOR_EMAIL=" + email,
		"GIT_AUTHOR_DATE=" + when,
	}, "commit", "-q", "-m", message)
}

// statsFixtureRepo makes a repository whose history exercises every rule of
// the statistics read: authors with spaces and non-ASCII characters in
// their names, one merge commit the read never counts, one commit only
// another branch reaches, one commit only a tag reaches, and a mailmap
// folding two of the addresses into one person. The repository comes back
// on main, and the mailmap stays uncommitted exactly as a working-tree
// .mailmap sits in a clone.
func statsFixtureRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	statsGit(t, dir, nil, "init", "-q", "-b", "main")
	statsGit(t, dir, nil, "config", "user.name", "Seed")
	statsGit(t, dir, nil, "config", "user.email", "seed@example.com")
	statsGit(t, dir, nil, "config", "commit.gpgsign", "false")

	day := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC).Unix()
	statsCommit(t, dir, "Ann Example", "ann@example.com", day+3600, "one", 1)
	statsCommit(t, dir, "Ann Other", "ann-other@example.com", day+7200, "two", 2)
	statsCommit(t, dir, "Zoë Wǔ", "zoe@example.com", day+10800, "three", 3)

	statsGit(t, dir, nil, "checkout", "-q", "-b", "feature", "HEAD~1")
	statsCommit(t, dir, "Ann Example", "ann@example.com", day+14400, "four on feature", 4)
	statsGit(t, dir, nil, "checkout", "-q", "main")
	statsCommit(t, dir, "Ann Example", "ann@example.com", day+18000, "five on main", 5)
	statsGit(t, dir, []string{
		"GIT_AUTHOR_NAME=Seed", "GIT_AUTHOR_EMAIL=seed@example.com",
		"GIT_AUTHOR_DATE=" + time.Unix(day+21600, 0).UTC().Format(time.RFC3339),
	}, "merge", "-q", "--no-ff", "--no-edit", "feature")

	// Only a tag reaches this one: it sits on no branch at all.
	statsGit(t, dir, nil, "checkout", "-q", "--detach", "HEAD")
	statsCommit(t, dir, "Zoë Wǔ", "zoe@example.com", day+25200, "six tagged only", 6)
	statsGit(t, dir, nil, "tag", "tagged-only")
	statsGit(t, dir, nil, "checkout", "-q", "main")

	// The mailmap folds Ann Other's address into Ann Example: the two
	// addresses the commits carry become one person, exactly as shortlog
	// reads them.
	statsWrite(t, dir, ".mailmap", "Ann Example <ann@example.com> <ann-other@example.com>\n")
	return dir
}

// shortlogSNE answers the grouping of git shortlog -sne --no-merges over
// the revisions: keyed by "Name <email>", the commit count of each author,
// plus the total count. It is the independent oracle the statistics read
// matches: another git command grouping the same walk.
func shortlogSNE(t *testing.T, dir string, revs ...string) (map[string]int, int) {
	t.Helper()
	args := append([]string{"shortlog", "-sne", "--no-merges"}, revs...)
	out := statsGit(t, dir, nil, args...)
	counts := map[string]int{}
	total := 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n, rest, ok := strings.Cut(line, "\t")
		if !ok {
			t.Fatalf("shortlog line %q has no tab", line)
		}
		count, err := strconv.Atoi(strings.TrimSpace(n))
		if err != nil {
			t.Fatalf("shortlog count in %q: %v", line, err)
		}
		counts[strings.TrimSpace(rest)] = count
		total += count
	}
	return counts, total
}

// statsDataGroups folds one read's data into the same shape shortlogSNE
// answers: keyed by "Name <email>", plus the total commit count.
func statsDataGroups(data StatsData) (map[string]int, int) {
	counts := map[string]int{}
	for _, c := range data.Commits {
		a := data.Authors[c.Author]
		counts[a.Name+" <"+a.Email+">"]++
	}
	return counts, len(data.Commits)
}

// The statistics read of the fixture repository matches git shortlog's
// grouping and totals for both scopes: the current branch counts the merged
// branch's commit but not the tagged-only one, all branches count
// everything, and the merge commit is in neither. Authors group by the
// mailmapped pair of name and email, so the mailmap's fold makes one author
// of the two addresses.
func TestStatsCommitsMatchShortlog(t *testing.T) {
	dir := statsFixtureRepo(t)
	r := New(&LocalExecutor{Dir: dir})

	for _, scope := range []StatsScope{StatsCurrentBranch, StatsAllBranches} {
		data, err := r.StatsCommits(scope, nil)
		if err != nil {
			t.Fatalf("StatsCommits(%d): %v", scope, err)
		}
		got, gotTotal := statsDataGroups(data)

		revs := []string{"HEAD"}
		if scope == StatsAllBranches {
			revs = []string{"--branches", "--remotes", "--tags"}
		}
		want, wantTotal := shortlogSNE(t, dir, revs...)

		if gotTotal != wantTotal {
			t.Errorf("scope %d: total commits = %d, want %d", scope, gotTotal, wantTotal)
		}
		if len(got) != len(want) {
			t.Errorf("scope %d: authors = %d, want %d; got %v want %v", scope, len(got), len(want), got, want)
		}
		for key, count := range want {
			if got[key] != count {
				t.Errorf("scope %d: %q commits = %d, want %d", scope, key, got[key], count)
			}
		}
		// Every author is the mailmapped one: the mailmap's other address
		// never appears, and the fold counts as one author.
		for _, a := range data.Authors {
			if a.Email == "ann-other@example.com" {
				t.Errorf("scope %d: unmapped address %q appears in the authors", scope, a.Email)
			}
		}
	}

	// The merge commit is not counted: its author is Seed, who authored
	// nothing else, so Seed is no author of either scope's result.
	data, err := r.StatsCommits(StatsCurrentBranch, nil)
	if err != nil {
		t.Fatalf("StatsCommits current branch: %v", err)
	}
	for _, a := range data.Authors {
		if a.Name == "Seed" {
			t.Errorf("the merge commit's author %q appears in the authors; merge commits are not counted", a.Name)
		}
	}
	if len(data.Commits) != 5 {
		t.Errorf("current branch commits = %d, want 5 (one, two, three, the merged four, five)", len(data.Commits))
	}
	data, err = r.StatsCommits(StatsAllBranches, nil)
	if err != nil {
		t.Fatalf("StatsCommits all branches: %v", err)
	}
	if len(data.Commits) != 6 {
		t.Errorf("all branches commits = %d, want 6 (the current branch's plus the tagged-only one)", len(data.Commits))
	}

	// Each commit carries its author time: the tagged-only commit's exact
	// second is in the all-branches read.
	day := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC).Unix()
	found := false
	for _, c := range data.Commits {
		if c.Time == day+25200 {
			found = true
		}
	}
	if !found {
		t.Error("the tagged-only commit's author time is missing from the all-branches read")
	}
}

// The current-branch read of an unborn repository — no commit yet — answers
// an empty result instead of failing, and the all-branches read of a
// repository without any reference answers empty the same way.
func TestStatsCommitsUnbornRepository(t *testing.T) {
	dir := t.TempDir()
	statsGit(t, dir, nil, "init", "-q", "-b", "main")
	r := New(&LocalExecutor{Dir: dir})

	data, err := r.StatsCommits(StatsCurrentBranch, nil)
	if err != nil {
		t.Fatalf("StatsCommits current branch of an unborn repository: %v", err)
	}
	if len(data.Commits) != 0 || len(data.Authors) != 0 {
		t.Errorf("unborn current-branch read = %d commits, %d authors, want none", len(data.Commits), len(data.Authors))
	}
	data, err = r.StatsCommits(StatsAllBranches, nil)
	if err != nil {
		t.Fatalf("StatsCommits all branches of an unborn repository: %v", err)
	}
	if len(data.Commits) != 0 || len(data.Authors) != 0 {
		t.Errorf("unborn all-branches read = %d commits, %d authors, want none", len(data.Commits), len(data.Authors))
	}
}

// statsFastImport builds count commits on main in one fast-import stream,
// every commit authored by the same person a second apart.
func statsFastImport(t *testing.T, dir string, count int) {
	t.Helper()
	var b strings.Builder
	base := int64(1700000000)
	for i := 0; i < count; i++ {
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\n", i+1)
		fmt.Fprintf(&b, "author Bulk Author <bulk@example.com> %d +0000\n", base+int64(i))
		fmt.Fprintf(&b, "committer Seed <seed@example.com> %d +0000\n", base+int64(i))
		msg := fmt.Sprintf("bulk %d", i)
		fmt.Fprintf(&b, "data %d\n%s\n", len(msg), msg)
		if i > 0 {
			fmt.Fprintf(&b, "from :%d\n", i)
		}
		content := fmt.Sprintf("content %d\n", i)
		fmt.Fprintf(&b, "M 100644 inline f.txt\ndata %d\n%s\n", len(content), content)
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import: %v\n%s", err, out)
	}
}

// The progress callback of the statistics read fires exactly once per 2000
// commits read, carrying the count read so far: 4100 commits report 2000
// and 4000 and nothing more, and every commit is counted in the result.
func TestStatsCommitsProgress(t *testing.T) {
	dir := t.TempDir()
	statsGit(t, dir, nil, "init", "-q", "-b", "main")
	statsGit(t, dir, nil, "config", "user.name", "Seed")
	statsGit(t, dir, nil, "config", "user.email", "seed@example.com")
	statsFastImport(t, dir, 4100)

	r := New(&LocalExecutor{Dir: dir})
	var progress []int
	data, err := r.StatsCommits(StatsCurrentBranch, func(n int) {
		progress = append(progress, n)
	})
	if err != nil {
		t.Fatalf("StatsCommits: %v", err)
	}
	if len(data.Commits) != 4100 {
		t.Fatalf("commits = %d, want 4100", len(data.Commits))
	}
	want := []int{2000, 4000}
	if fmt.Sprint(progress) != fmt.Sprint(want) {
		t.Errorf("progress calls = %v, want %v", progress, want)
	}
}

// statsBlockingExecutor blocks every git invocation until released or its
// context ends, so a cancellation reaches it deterministically. It never
// runs a real command.
type statsBlockingExecutor struct {
	entered  chan struct{}
	release  chan struct{}
	canceled chan struct{}
}

func (e *statsBlockingExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if e.entered != nil {
		select {
		case e.entered <- struct{}{}:
		default:
		}
	}
	select {
	case <-e.release:
		return nil, nil
	case <-ctx.Done():
		if e.canceled != nil {
			select {
			case e.canceled <- struct{}{}:
			default:
			}
		}
		return nil, ctx.Err()
	}
}

func (e *statsBlockingExecutor) Describe() string { return "stats blocking executor" }

// Canceling the context of the Repo's copy stops the statistics read: the
// command in flight ends and the error reports the cancellation, as
// errors.Is(err, context.Canceled) shows.
func TestStatsCommitsCancel(t *testing.T) {
	ex := &statsBlockingExecutor{
		entered:  make(chan struct{}, 1),
		release:  make(chan struct{}),
		canceled: make(chan struct{}, 1),
	}
	r := New(ex)
	ctx, cancel := context.WithCancel(context.Background())
	rc := r.WithContext(ctx)

	done := make(chan error, 1)
	go func() {
		_, err := rc.StatsCommits(StatsCurrentBranch, nil)
		done <- err
	}()

	select {
	case <-ex.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the read never entered the executor")
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("StatsCommits error = %v, want a cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the read did not return after cancellation")
	}
	select {
	case <-ex.canceled:
	default:
		t.Error("the cancellation never reached the command in flight")
	}
	close(ex.release)
}

// statsStaticExecutor returns a fixed stdout or error for git log, letting
// unit tests exercise malformed and truncated streams and transport failures.
type statsStaticExecutor struct {
	stdout []byte
	err    error
}

func (e *statsStaticExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if e.err != nil {
		return nil, e.err
	}
	return e.stdout, nil
}

func (e *statsStaticExecutor) Describe() string { return "stats static executor" }

// Failures that are not an unborn HEAD — a non-Git directory, a corrupt HEAD,
// or an SSH transport exit 255 — must surface as errors instead of being
// silently reported as an empty repository.
func TestStatsCommitsErrorsNotSwallowedAsUnborn(t *testing.T) {
	t.Run("non-git directory", func(t *testing.T) {
		plain := t.TempDir()
		r := New(&LocalExecutor{Dir: plain})
		if _, err := r.StatsCommits(StatsCurrentBranch, nil); err == nil {
			t.Fatal("StatsCommits(CurrentBranch) succeeded in a non-Git directory, want error")
		}
		if _, err := r.StatsCommits(StatsAllBranches, nil); err == nil {
			t.Fatal("StatsCommits(AllBranches) succeeded in a non-Git directory, want error")
		}
	})

	t.Run("corrupt HEAD", func(t *testing.T) {
		dir := t.TempDir()
		statsGit(t, dir, nil, "init", "-q", "-b", "main")
		statsGit(t, dir, nil, "config", "user.name", "Seed")
		statsGit(t, dir, nil, "config", "user.email", "seed@example.com")
		statsGit(t, dir, nil, "config", "commit.gpgsign", "false")
		statsCommit(t, dir, "Ann", "ann@example.com", 1700000000, "one", 1)
		if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("not-a-valid-head\n"), 0o644); err != nil {
			t.Fatalf("corrupt HEAD: %v", err)
		}
		r := New(&LocalExecutor{Dir: dir})
		if _, err := r.StatsCommits(StatsCurrentBranch, nil); err == nil {
			t.Fatal("StatsCommits(CurrentBranch) succeeded with a corrupt HEAD, want error")
		}
	})

	t.Run("ssh exit 255", func(t *testing.T) {
		r := New(&statsStaticExecutor{
			err: &Error{Args: []string{"log"}, ExitCode: 255, Stderr: "ssh: connect to host example: Connection refused\n"},
		})
		_, err := r.StatsCommits(StatsCurrentBranch, nil)
		if err == nil {
			t.Fatal("StatsCommits(CurrentBranch) swallowed exit 255 error")
		}
		if ExitCode(err) != 255 {
			t.Errorf("exit code = %d, want 255 (err=%v)", ExitCode(err), err)
		}
	})
}

// Malformed or truncated log lines produce readable git log errors rather than
// silently dropping commits or hanging.
func TestStatsCommitsMalformedOutput(t *testing.T) {
	cases := []struct {
		name    string
		stdout  string
		wantSub string
	}{
		{"missing first NUL", "1700000000 Ann ann@example.com\n", "malformed statistics line"},
		{"missing second NUL (embedded newline split)", "1700000000\x00Ann\nExample\x00ann@example.com\n", "malformed statistics line"},
		{"bad timestamp", "not-a-unix-time\x00Ann\x00ann@example.com\n", "malformed author time"},
		{"truncated trailing line", "1700000000\x00Ann\x00ann@example.com", "truncated statistics line"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := New(&statsStaticExecutor{stdout: []byte(tc.stdout)})
			_, err := r.StatsCommits(StatsAllBranches, nil)
			if err == nil {
				t.Fatalf("StatsCommits(%s) succeeded, want error containing %q", tc.name, tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

// StatsCommits handles real repository edge cases: an unmerged commit on
// another branch (counted only in All Branches), a detached HEAD, an orphan
// unborn branch when other branches exist, a repository path containing spaces
// and non-ASCII characters, and a repository with an active merge conflict.
func TestStatsCommitsEdgeCases(t *testing.T) {
	t.Run("unmerged branch, detached HEAD, and orphan branch", func(t *testing.T) {
		dir := t.TempDir()
		statsGit(t, dir, nil, "init", "-q", "-b", "main")
		statsGit(t, dir, nil, "config", "user.name", "Seed")
		statsGit(t, dir, nil, "config", "user.email", "seed@example.com")
		statsGit(t, dir, nil, "config", "commit.gpgsign", "false")

		day := time.Date(2025, 2, 1, 12, 0, 0, 0, time.UTC).Unix()
		statsCommit(t, dir, "Ann Example", "ann@example.com", day+3600, "main one", 1)
		statsGit(t, dir, nil, "checkout", "-q", "-b", "side")
		statsCommit(t, dir, "Zoë Wǔ", "zoe@example.com", day+7200, "side only", 2)
		statsGit(t, dir, nil, "checkout", "-q", "main")

		r := New(&LocalExecutor{Dir: dir})
		cur, err := r.StatsCommits(StatsCurrentBranch, nil)
		if err != nil {
			t.Fatalf("CurrentBranch: %v", err)
		}
		if len(cur.Commits) != 1 {
			t.Errorf("CurrentBranch commits = %d, want 1 (unmerged side branch excluded)", len(cur.Commits))
		}
		all, err := r.StatsCommits(StatsAllBranches, nil)
		if err != nil {
			t.Fatalf("AllBranches: %v", err)
		}
		if len(all.Commits) != 2 {
			t.Errorf("AllBranches commits = %d, want 2 (includes unmerged side branch)", len(all.Commits))
		}

		// Detached HEAD at side's tip sees both commits.
		statsGit(t, dir, nil, "checkout", "-q", "--detach", "side")
		det, err := r.StatsCommits(StatsCurrentBranch, nil)
		if err != nil {
			t.Fatalf("detached HEAD CurrentBranch: %v", err)
		}
		if len(det.Commits) != 2 {
			t.Errorf("detached HEAD commits = %d, want 2", len(det.Commits))
		}

		// Unborn orphan branch: CurrentBranch is empty, AllBranches still sees main + side.
		statsGit(t, dir, nil, "checkout", "-q", "--orphan", "fresh-orphan")
		orphanCur, err := r.StatsCommits(StatsCurrentBranch, nil)
		if err != nil {
			t.Fatalf("orphan CurrentBranch: %v", err)
		}
		if len(orphanCur.Commits) != 0 {
			t.Errorf("orphan CurrentBranch commits = %d, want 0", len(orphanCur.Commits))
		}
		orphanAll, err := r.StatsCommits(StatsAllBranches, nil)
		if err != nil {
			t.Fatalf("orphan AllBranches: %v", err)
		}
		if len(orphanAll.Commits) != 2 {
			t.Errorf("orphan AllBranches commits = %d, want 2", len(orphanAll.Commits))
		}
	})

	t.Run("path with spaces and non-ASCII", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "repo with 空格 café")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		statsGit(t, dir, nil, "init", "-q", "-b", "main")
		statsGit(t, dir, nil, "config", "user.name", "Seed")
		statsGit(t, dir, nil, "config", "user.email", "seed@example.com")
		statsGit(t, dir, nil, "config", "commit.gpgsign", "false")
		statsCommit(t, dir, "Ann Example", "ann@example.com", 1700000000, "initial", 1)

		r := New(&LocalExecutor{Dir: dir})
		data, err := r.StatsCommits(StatsCurrentBranch, nil)
		if err != nil {
			t.Fatalf("StatsCommits in non-ASCII path: %v", err)
		}
		if len(data.Commits) != 1 {
			t.Errorf("commits = %d, want 1", len(data.Commits))
		}
	})

	t.Run("merge conflict in progress", func(t *testing.T) {
		dir := t.TempDir()
		statsGit(t, dir, nil, "init", "-q", "-b", "main")
		statsGit(t, dir, nil, "config", "user.name", "Seed")
		statsGit(t, dir, nil, "config", "user.email", "seed@example.com")
		statsGit(t, dir, nil, "config", "commit.gpgsign", "false")

		statsWrite(t, dir, "shared.txt", "base\n")
		statsGit(t, dir, nil, "add", "shared.txt")
		statsGit(t, dir, []string{"GIT_AUTHOR_NAME=Ann", "GIT_AUTHOR_EMAIL=ann@example.com", "GIT_AUTHOR_DATE=2025-01-01T12:00:00Z"}, "commit", "-q", "-m", "base")

		statsGit(t, dir, nil, "checkout", "-q", "-b", "other")
		statsWrite(t, dir, "shared.txt", "other\n")
		statsGit(t, dir, nil, "add", "shared.txt")
		statsGit(t, dir, []string{"GIT_AUTHOR_NAME=Zoe", "GIT_AUTHOR_EMAIL=zoe@example.com", "GIT_AUTHOR_DATE=2025-01-02T12:00:00Z"}, "commit", "-q", "-m", "other")

		statsGit(t, dir, nil, "checkout", "-q", "main")
		statsWrite(t, dir, "shared.txt", "main\n")
		statsGit(t, dir, nil, "add", "shared.txt")
		statsGit(t, dir, []string{"GIT_AUTHOR_NAME=Ann", "GIT_AUTHOR_EMAIL=ann@example.com", "GIT_AUTHOR_DATE=2025-01-03T12:00:00Z"}, "commit", "-q", "-m", "main")

		// Start a conflicting merge so MERGE_HEAD and unmerged entries exist.
		cmd := exec.Command("git", "-C", dir, "merge", "other")
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_TERMINAL_PROMPT=0")
		if err := cmd.Run(); err == nil {
			t.Fatal("expected merge conflict, got clean merge")
		}

		r := New(&LocalExecutor{Dir: dir})
		cur, err := r.StatsCommits(StatsCurrentBranch, nil)
		if err != nil {
			t.Fatalf("CurrentBranch during conflict: %v", err)
		}
		if len(cur.Commits) != 2 {
			t.Errorf("CurrentBranch commits during conflict = %d, want 2", len(cur.Commits))
		}
		all, err := r.StatsCommits(StatsAllBranches, nil)
		if err != nil {
			t.Fatalf("AllBranches during conflict: %v", err)
		}
		if len(all.Commits) != 3 {
			t.Errorf("AllBranches commits during conflict = %d, want 3", len(all.Commits))
		}
		// Read-only: MERGE_HEAD must remain untouched.
		if _, err := os.Stat(filepath.Join(dir, ".git", "MERGE_HEAD")); err != nil {
			t.Errorf("MERGE_HEAD disappeared after StatsCommits: %v", err)
		}
	})
}

// statsTestData builds a StatsData value from (unix, author index) pairs
// over the given author table, the compact input of the summary tests.
func statsTestData(authors []StatsAuthor, commits ...[2]int64) StatsData {
	data := StatsData{Authors: append([]StatsAuthor(nil), authors...)}
	for _, c := range commits {
		data.Commits = append(data.Commits, StatsCommit{Time: c[0], Author: int(c[1])})
	}
	return data
}

// statsSummaryNow is the fixed "now" of the summary tests: 2025-06-15 12:00
// UTC, a moment no fixture commit crosses accidentally.
func statsSummaryNow() time.Time {
	return time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
}

// The three periods count exactly the commits inside their boundary: Last
// 30 Days reaches back exactly 30×24 hours and Last 12 Months exactly 12
// calendar months, a commit at the boundary counts, one a second older does
// not, and a commit authored ahead of now counts in every period.
func TestSummarizeStatsBoundaryCommitSets(t *testing.T) {
	now := statsSummaryNow()
	authors := []StatsAuthor{{Name: "Ada", Email: "ada@example.com"}}
	day30 := now.Add(-30 * 24 * time.Hour).Unix()
	month12 := now.AddDate(0, -12, 0).Unix()
	future := now.Add(time.Hour).Unix()
	recent := now.Add(-10 * 24 * time.Hour).Unix()
	data := statsTestData(authors,
		[2]int64{day30, 0},       // exactly 30 days back: counts
		[2]int64{day30 - 1, 0},   // one second before: only All Time
		[2]int64{month12, 0},     // exactly 12 calendar months back: counts
		[2]int64{month12 - 1, 0}, // one second before: only All Time
		[2]int64{future, 0},      // an hour ahead of now: counts everywhere
		[2]int64{recent, 0},      // ten days back: counts everywhere
	)
	loc := time.UTC
	for _, w := range []struct {
		period StatsPeriod
		total  int
	}{
		{StatsAllTime, 6},      // every commit counts
		{StatsLast12Months, 5}, // all but the one before the 12-month boundary
		{StatsLast30Days, 3},   // the boundary commit, the future one, the recent one
	} {
		got := SummarizeStats(data, w.period, now, loc)
		if got.TotalCommits != w.total {
			t.Errorf("period %d commits = %d, want %d", w.period, got.TotalCommits, w.total)
		}
	}
}

// Buckets cover the whole period without gaps: All Time one row per year
// from the earliest commit's year to the current year, Last 12 Months the
// twelve calendar months ending this month, Last 30 Days the thirty days
// ending today — empty buckets listed with a zero, and a commit later than
// now counted in the last bucket. The labels use the local timezone.
func TestSummarizeStatsBuckets(t *testing.T) {
	now := statsSummaryNow()
	loc := time.UTC
	authors := []StatsAuthor{{Name: "Ada", Email: "ada@example.com"}}
	day := func(y int, m time.Month, d int) int64 {
		return time.Date(y, m, d, 10, 0, 0, 0, time.UTC).Unix()
	}

	// All Time: commits in 2021, 2023 and 2025 — the years in between read
	// as zeros.
	data := statsTestData(authors,
		[2]int64{day(2021, 3, 1), 0},
		[2]int64{day(2023, 7, 1), 0},
		[2]int64{day(2025, 1, 1), 0},
	)
	sum := SummarizeStats(data, StatsAllTime, now, loc)
	if len(sum.Buckets) != 5 {
		t.Fatalf("All Time buckets = %d, want 5 (2021 through 2025)", len(sum.Buckets))
	}
	for i, w := range []struct {
		label string
		count int
	}{
		{"2021", 1}, {"2022", 0}, {"2023", 1}, {"2024", 0}, {"2025", 1},
	} {
		if sum.Buckets[i].Label != w.label || sum.Buckets[i].Commits != w.count {
			t.Errorf("bucket %d = %+v, want %s with %d", i, sum.Buckets[i], w.label, w.count)
		}
	}

	// Last 12 Months: twelve rows from 2024-07 to 2025-06 — this month and
	// the eleven before it — the empty months at zero. The commit exactly
	// at the boundary is inside June 2024, before the first bucket's own
	// month, and counts in the first one.
	data = statsTestData(authors,
		[2]int64{now.AddDate(0, -12, 0).Unix(), 0},
		[2]int64{day(2025, 1, 15), 0},
	)
	sum = SummarizeStats(data, StatsLast12Months, now, loc)
	if len(sum.Buckets) != 12 {
		t.Fatalf("Last 12 Months buckets = %d, want 12", len(sum.Buckets))
	}
	if sum.Buckets[0].Label != "2024-07" || sum.Buckets[0].Commits != 1 {
		t.Errorf("first monthly bucket = %+v, want 2024-07 with the boundary commit clamped into it", sum.Buckets[0])
	}
	if sum.Buckets[5].Label != "2024-12" || sum.Buckets[5].Commits != 0 {
		t.Errorf("empty monthly bucket = %+v, want 2024-12 with zero", sum.Buckets[5])
	}
	if sum.Buckets[6].Label != "2025-01" || sum.Buckets[6].Commits != 1 {
		t.Errorf("monthly bucket of the January commit = %+v, want 2025-01 with 1", sum.Buckets[6])
	}
	if sum.Buckets[11].Label != "2025-06" || sum.Buckets[11].Commits != 0 {
		t.Errorf("last monthly bucket = %+v, want 2025-06 with zero", sum.Buckets[11])
	}

	// Last 30 Days: thirty rows ending today; the commit exactly at the
	// boundary is before the first bucket's day in the local calendar and
	// counts in the first bucket, the future one in the last.
	data = statsTestData(authors,
		[2]int64{now.Add(-30 * 24 * time.Hour).Unix(), 0},
		[2]int64{now.Add(time.Hour).Unix(), 0},
	)
	sum = SummarizeStats(data, StatsLast30Days, now, loc)
	if len(sum.Buckets) != 30 {
		t.Fatalf("Last 30 Days buckets = %d, want 30", len(sum.Buckets))
	}
	if sum.Buckets[0].Commits != 1 {
		t.Errorf("first daily bucket commits = %d, want the boundary commit clamped into it", sum.Buckets[0].Commits)
	}
	if sum.Buckets[29].Commits != 1 {
		t.Errorf("last daily bucket commits = %d, want the future commit in it", sum.Buckets[29].Commits)
	}
	today := now.In(loc).Format("2006-01-02")
	if sum.Buckets[29].Label != today {
		t.Errorf("last daily bucket label = %q, want today %q", sum.Buckets[29].Label, today)
	}
	firstDay := now.AddDate(0, 0, -29).In(loc).Format("2006-01-02")
	if sum.Buckets[0].Label != firstDay {
		t.Errorf("first daily bucket label = %q, want %q", sum.Buckets[0].Label, firstDay)
	}
}

// A commit far ahead of now widens the All Time range to its own year, and
// it still lands in that last bucket.
func TestSummarizeStatsFutureYearWidensAllTime(t *testing.T) {
	now := statsSummaryNow()
	authors := []StatsAuthor{{Name: "Ada", Email: "ada@example.com"}}
	data := statsTestData(authors,
		[2]int64{time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC).Unix(), 0},
		[2]int64{time.Date(2031, 1, 1, 10, 0, 0, 0, time.UTC).Unix(), 0},
	)
	sum := SummarizeStats(data, StatsAllTime, now, time.UTC)
	if len(sum.Buckets) == 0 {
		t.Fatal("All Time buckets empty")
	}
	last := sum.Buckets[len(sum.Buckets)-1]
	if last.Label != "2031" || last.Commits != 1 {
		t.Errorf("last bucket = %+v, want 2031 with the future commit", last)
	}
}

// statsAuthorFixture builds a StatsData value whose authors commit in the
// order (name, email, count) triples name them, every commit an hour before
// the fixed now.
func statsAuthorFixture(now time.Time, triples ...any) StatsData {
	data := StatsData{}
	recent := now.Add(-time.Hour).Unix()
	for i := 0; i+2 < len(triples)+1; i += 3 {
		name, email, count := triples[i].(string), triples[i+1].(string), triples[i+2].(int)
		idx := len(data.Authors)
		data.Authors = append(data.Authors, StatsAuthor{Name: name, Email: email})
		for j := 0; j < count; j++ {
			data.Commits = append(data.Commits, StatsCommit{Time: recent, Author: idx})
		}
	}
	return data
}

// The author table sorts by count first and breaks ties by name and then
// email, ascending, and the percentage is one decimal of the period's
// total.
func TestSummarizeStatsAuthorOrderAndShare(t *testing.T) {
	now := statsSummaryNow()
	data := statsAuthorFixture(now,
		"Zoe", "zoe@example.com", 2,
		"Ada", "ada@example.com", 2,
		"Sam", "sam-b@example.com", 1,
		"Sam", "sam-a@example.com", 1,
	)
	sum := SummarizeStats(data, StatsAllTime, now, time.UTC)
	if len(sum.Rows) != 4 {
		t.Fatalf("author rows = %d, want 4", len(sum.Rows))
	}
	order := []string{"Ada", "Zoe", "Sam", "Sam"}
	emails := []string{"ada@example.com", "zoe@example.com", "sam-a@example.com", "sam-b@example.com"}
	counts := []int{2, 2, 1, 1}
	for i := range order {
		row := sum.Rows[i]
		if row.Name != order[i] || row.Email != emails[i] || row.Commits != counts[i] {
			t.Errorf("row %d = %+v, want %s <%s> with %d", i, row, order[i], emails[i], counts[i])
		}
	}
	if sum.Rows[0].Share != "33.3%" {
		t.Errorf("first row share = %q, want 33.3%% of the 6 commits", sum.Rows[0].Share)
	}
	if sum.Rows[2].Share != "16.7%" {
		t.Errorf("third row share = %q, want 16.7%%", sum.Rows[2].Share)
	}
}

// Past one hundred authors the rest fold into one line: with a single
// author and a single commit left both words read singular.
func TestSummarizeStatsFoldSingular(t *testing.T) {
	now := statsSummaryNow()
	triples := []any{"Top", "top@example.com", 2}
	for i := 0; i < 100; i++ {
		triples = append(triples, fmt.Sprintf("A%03d", i), fmt.Sprintf("a%03d@example.com", i), 1)
	}
	sum := SummarizeStats(statsAuthorFixture(now, triples...), StatsAllTime, now, time.UTC)
	if len(sum.Rows) != 100 {
		t.Fatalf("author rows = %d, want exactly the top 100", len(sum.Rows))
	}
	if sum.Rows[0].Name != "Top" {
		t.Errorf("first row = %q, want the two-commit author first", sum.Rows[0].Name)
	}
	if sum.MoreLine != "and 1 more author with 1 commit" {
		t.Errorf("fold line = %q, want the singular spelling", sum.MoreLine)
	}
}

// The fold line reads plural with several authors and several commits.
func TestSummarizeStatsFoldPlural(t *testing.T) {
	now := statsSummaryNow()
	var triples []any
	for i := 0; i < 100; i++ {
		triples = append(triples, fmt.Sprintf("aa%03d", i), fmt.Sprintf("aa%03d@example.com", i), 3)
	}
	for i := 0; i < 3; i++ {
		triples = append(triples, fmt.Sprintf("zz%d", i), fmt.Sprintf("zz%d@example.com", i), 3)
	}
	sum := SummarizeStats(statsAuthorFixture(now, triples...), StatsAllTime, now, time.UTC)
	if len(sum.Rows) != 100 {
		t.Fatalf("author rows = %d, want exactly the top 100", len(sum.Rows))
	}
	// Every author has three commits, so the names decide: the zz authors
	// sort past the aa ones and fold together.
	if sum.MoreLine != "and 3 more authors with 9 commits" {
		t.Errorf("fold line = %q, want the plural spelling", sum.MoreLine)
	}
}

// The summary counts the authors of the period, formats the earliest and
// latest dates in the local timezone, and keeps an empty period empty.
func TestSummarizeStatsTotalsAndDates(t *testing.T) {
	now := statsSummaryNow()
	loc := time.UTC
	authors := []StatsAuthor{
		{Name: "Ada", Email: "ada@example.com"},
		{Name: "Zoe", Email: "zoe@example.com"},
	}
	data := statsTestData(authors,
		[2]int64{time.Date(2022, 2, 3, 10, 0, 0, 0, time.UTC).Unix(), 0},
		[2]int64{time.Date(2025, 6, 1, 10, 0, 0, 0, time.UTC).Unix(), 1},
		[2]int64{time.Date(2025, 6, 1, 11, 0, 0, 0, time.UTC).Unix(), 1},
	)
	sum := SummarizeStats(data, StatsAllTime, now, loc)
	if sum.TotalCommits != 3 || sum.TotalAuthors != 2 {
		t.Errorf("All Time totals = %d commits by %d authors, want 3 by 2", sum.TotalCommits, sum.TotalAuthors)
	}
	if sum.Earliest != "2022-02-03" || sum.Latest != "2025-06-01" {
		t.Errorf("dates = %q – %q, want 2022-02-03 – 2025-06-01", sum.Earliest, sum.Latest)
	}

	// Last 30 Days sees only Zoe's two commits.
	sum = SummarizeStats(data, StatsLast30Days, now, loc)
	if sum.TotalCommits != 2 || sum.TotalAuthors != 1 {
		t.Errorf("Last 30 Days totals = %d commits by %d authors, want 2 by 1", sum.TotalCommits, sum.TotalAuthors)
	}
	if sum.Earliest != "2025-06-01" || sum.Latest != "2025-06-01" {
		t.Errorf("dates = %q – %q, want the single day twice", sum.Earliest, sum.Latest)
	}

	// Nothing in a period: zero totals, no rows.
	sum = SummarizeStats(data, StatsLast12Months, now.AddDate(1, 0, 0), loc)
	if sum.TotalCommits != 0 || len(sum.Rows) != 0 {
		t.Errorf("empty period = %d commits and %d rows, want none", sum.TotalCommits, len(sum.Rows))
	}
}

// The day of a commit — and with it the formatted dates and the buckets —
// follows the timezone the caller passes, not UTC.
func TestSummarizeStatsTimezone(t *testing.T) {
	now := statsSummaryNow()
	pacific, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatalf("load timezone: %v", err)
	}
	authors := []StatsAuthor{{Name: "Ada", Email: "ada@example.com"}}
	// 01:30 UTC on June 2 is 18:30 Pacific on June 1.
	data := statsTestData(authors,
		[2]int64{time.Date(2025, 6, 2, 1, 30, 0, 0, time.UTC).Unix(), 0},
	)
	if got := SummarizeStats(data, StatsAllTime, now, time.UTC).Latest; got != "2025-06-02" {
		t.Errorf("UTC latest = %q, want 2025-06-02", got)
	}
	if got := SummarizeStats(data, StatsAllTime, now, pacific).Latest; got != "2025-06-01" {
		t.Errorf("Pacific latest = %q, want 2025-06-01", got)
	}
}
