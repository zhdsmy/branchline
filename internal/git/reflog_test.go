package git

// Tests of the HEAD reflog read: the entries match what git reflog itself
// reports — selector numbering, action, commit and time — including through
// pagination, subjects holding punctuation, and the two empty cases an
// unborn HEAD and reflogging turned off both are.

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// reflogOracle is what git reflog itself reports of HEAD: one line per
// entry, newest first, as "<short hash> HEAD@{n}: <action and subject>".
// The reflog read must agree with exactly this ordering, numbering and
// text: it is the independent oracle of another git command reading the
// same entries.
type reflogOracleEntry struct {
	index  int
	short  string
	action string
}

func reflogOracle(t *testing.T, dir string) []reflogOracleEntry {
	t.Helper()
	out := statsGit(t, dir, nil, "reflog")
	var entries []reflogOracleEntry
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		short, rest, ok := strings.Cut(line, " ")
		if !ok {
			t.Fatalf("reflog line %q has no hash", line)
		}
		selector, action, ok := strings.Cut(rest, ": ")
		if !ok {
			t.Fatalf("reflog line %q has no action", line)
		}
		if !strings.HasPrefix(selector, "HEAD@{") || !strings.HasSuffix(selector, "}") {
			t.Fatalf("reflog line %q selector %q is not HEAD@{n}", line, selector)
		}
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(selector, "HEAD@{"), "}"))
		if err != nil {
			t.Fatalf("reflog line %q selector index: %v", line, err)
		}
		entries = append(entries, reflogOracleEntry{index: n, short: short, action: action})
	}
	return entries
}

// reflogFixture builds the scripted history of the reflog tests: three
// commits, then a hard reset dropping the third, an amend of the second,
// and a round trip through a side branch — the entries a recovery dialog
// exists for. Every operation carries a pinned committer date, which the
// reflog entries adopt as their own time, so the read's times are exact.
// It returns the directory, the full hashes of the initial, second and
// dropped commits, and the operation dates in reflog order (newest first).
func reflogFixture(t *testing.T) (dir string, initial, second, dropped string, times []time.Time) {
	t.Helper()
	dir = t.TempDir()
	statsGit(t, dir, nil, "init", "-q", "-b", "main")
	statsGit(t, dir, nil, "config", "user.name", "Seed")
	statsGit(t, dir, nil, "config", "user.email", "seed@example.com")
	statsGit(t, dir, nil, "config", "commit.gpgsign", "false")

	day := time.Date(2024, 3, 4, 10, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return day.Add(time.Duration(h) * time.Hour) }
	env := func(when time.Time) []string {
		stamp := when.UTC().Format(time.RFC3339)
		return []string{"GIT_AUTHOR_DATE=" + stamp, "GIT_COMMITTER_DATE=" + stamp}
	}
	commit := func(file, content, message string, when time.Time) string {
		statsWrite(t, dir, file, content)
		statsGit(t, dir, nil, "add", "-A")
		statsGit(t, dir, env(when), "commit", "-q", "-m", message)
		return statsGit(t, dir, nil, "rev-parse", "HEAD")
	}

	initial = commit("a.txt", "one\n", "initial commit", at(0))
	second = commit("b.txt", "two\n", "second commit", at(1))
	dropped = commit("c.txt", "drop me\n", "drop me", at(2))
	statsGit(t, dir, env(at(3)), "reset", "-q", "--hard", "HEAD~1")
	statsWrite(t, dir, "b.txt", "two amended\n")
	statsGit(t, dir, nil, "add", "-A")
	statsGit(t, dir, env(at(4)), "commit", "-q", "--amend", "-m", "second amended")
	statsGit(t, dir, env(at(5)), "checkout", "-q", "-b", "side")
	statsGit(t, dir, env(at(6)), "checkout", "-q", "main")
	// newest first: checkout back, checkout over, amend, reset, dropped,
	// second, initial.
	times = []time.Time{at(6), at(5), at(4), at(3), at(2), at(1), at(0)}
	return dir, initial, second, dropped, times
}

// The reflog read lists HEAD's entries newest first, each carrying the
// positional selector git reflog agrees on, the entry's action text, the
// commit the entry moved HEAD to, the pinned time the operation ran at,
// and the commit's own fields — the amend's author time is the original
// commit's, never the reflog entry's.
func TestReflogEntriesMatchGitReflog(t *testing.T) {
	dir, initial, second, dropped, times := reflogFixture(t)
	r := New(&LocalExecutor{Dir: dir})

	entries, err := r.Reflog(0, 100)
	if err != nil {
		t.Fatalf("Reflog: %v", err)
	}
	oracle := reflogOracle(t, dir)
	if len(entries) != len(oracle) {
		t.Fatalf("Reflog returned %d entries, git reflog reports %d", len(entries), len(oracle))
	}
	if len(entries) != 7 {
		t.Fatalf("fixture produced %d entries, want 7", len(entries))
	}
	for i, e := range entries {
		if e.Index != i {
			t.Errorf("entry %d Index = %d, want %d", i, e.Index, i)
		}
		if want := fmt.Sprintf("HEAD@{%d}", i); e.Selector != want {
			t.Errorf("entry %d Selector = %q, want %q", i, e.Selector, want)
		}
		if e.Action != oracle[i].action {
			t.Errorf("entry %d Action = %q, git reflog says %q", i, e.Action, oracle[i].action)
		}
		if !strings.HasPrefix(e.Commit.Hash, oracle[i].short) {
			t.Errorf("entry %d Hash = %q, git reflog says %q", i, e.Commit.Hash, oracle[i].short)
		}
		if !e.Time.Equal(times[i]) {
			t.Errorf("entry %d Time = %v, want %v", i, e.Time, times[i])
		}
		if e.Commit.Author != "Seed" || e.Commit.AuthorEmail != "seed@example.com" {
			t.Errorf("entry %d author = %q <%q>, want Seed <seed@example.com>", i, e.Commit.Author, e.Commit.AuthorEmail)
		}
	}
	// The reset entry's commit is the one HEAD moved to — the second
	// commit — and the dropped commit is exactly the entry the recovery
	// dialog exists for.
	if entries[3].Commit.Hash != second {
		t.Errorf("reset entry hash = %q, want the second commit %q", entries[3].Commit.Hash, second)
	}
	if entries[4].Commit.Hash != dropped {
		t.Errorf("dropped entry hash = %q, want %q", entries[4].Commit.Hash, dropped)
	}
	if entries[6].Commit.Hash != initial {
		t.Errorf("initial entry hash = %q, want %q", entries[6].Commit.Hash, initial)
	}
	// The amend's reflog time is the amend's own pinned moment while the
	// commit keeps the author time of the commit it rewrites.
	if entries[2].Action != "commit (amend): second amended" {
		t.Errorf("amend action = %q", entries[2].Action)
	}
	if entries[2].Commit.Subject != "second amended" {
		t.Errorf("amend subject = %q", entries[2].Commit.Subject)
	}
	if !entries[2].Commit.Date.Equal(times[5]) {
		t.Errorf("amend commit author time = %v, want the original commit's %v", entries[2].Commit.Date, times[5])
	}
	if entries[2].Time.Equal(entries[2].Commit.Date) {
		t.Error("the test cannot tell the reflog time from the author time: they are equal")
	}
}

// The skip of a page leaves the numbering of the walk untouched: the
// first entry of the second page is exactly the oracle's entry at the
// skip, numbered by its position rather than by zero.
func TestReflogPaginationKeepsNumbering(t *testing.T) {
	dir, _, _, _, times := reflogFixture(t)
	r := New(&LocalExecutor{Dir: dir})

	first, err := r.Reflog(0, 4)
	if err != nil {
		t.Fatalf("Reflog first page: %v", err)
	}
	if len(first) != 4 {
		t.Fatalf("first page = %d entries, want 4", len(first))
	}
	second, err := r.Reflog(4, 4)
	if err != nil {
		t.Fatalf("Reflog second page: %v", err)
	}
	if len(second) != 3 {
		t.Fatalf("second page = %d entries, want the remaining 3", len(second))
	}
	oracle := reflogOracle(t, dir)
	for i, e := range second {
		n := 4 + i
		if e.Index != n {
			t.Errorf("page two entry %d Index = %d, want %d", i, e.Index, n)
		}
		if want := fmt.Sprintf("HEAD@{%d}", n); e.Selector != want {
			t.Errorf("page two entry %d Selector = %q, want %q", i, e.Selector, want)
		}
		if e.Action != oracle[n].action {
			t.Errorf("page two entry %d Action = %q, git reflog says %q", i, e.Action, oracle[n].action)
		}
		if !e.Time.Equal(times[n]) {
			t.Errorf("page two entry %d Time = %v, want %v", i, e.Time, times[n])
		}
	}
	// No overlap and no gap: the two pages join into the walk.
	joined := append(append([]ReflogEntry{}, first...), second...)
	if len(joined) != 7 {
		t.Fatalf("joined pages = %d entries, want 7", len(joined))
	}
	for i, e := range joined {
		if e.Index != i {
			t.Fatalf("joined entry %d Index = %d: a page overlaps or skips", i, e.Index)
		}
	}
}

// A subject holding a pipe, a tab and non-ASCII characters parses whole:
// none of them is a separator of the format the read runs.
func TestReflogSubjectPunctuation(t *testing.T) {
	dir := t.TempDir()
	statsGit(t, dir, nil, "init", "-q", "-b", "main")
	statsGit(t, dir, nil, "config", "user.name", "Seed")
	statsGit(t, dir, nil, "config", "user.email", "seed@example.com")
	subject := "fix a|b\ttabbed ünïcödé 中文"
	statsWrite(t, dir, "a.txt", "one\n")
	statsGit(t, dir, nil, "add", "-A")
	statsGit(t, dir, nil, "commit", "-q", "-m", subject)

	r := New(&LocalExecutor{Dir: dir})
	entries, err := r.Reflog(0, 10)
	if err != nil {
		t.Fatalf("Reflog: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if entries[0].Commit.Subject != subject {
		t.Errorf("subject = %q, want %q", entries[0].Commit.Subject, subject)
	}
	// Git normalizes whitespace in reflog messages: the tab of the subject
	// is a space in the entry's message, as git reflog itself shows it,
	// while the pipe and the non-ASCII characters pass through whole.
	wantAction := "commit (initial): fix a|b tabbed ünïcödé 中文"
	if entries[0].Action != wantAction {
		t.Errorf("action = %q, want %q", entries[0].Action, wantAction)
	}
	if oracle := reflogOracle(t, dir); len(oracle) != 1 || oracle[0].action != wantAction {
		t.Errorf("git reflog reports %q, the read and the oracle disagree", oracle[0].action)
	}
}

// An unborn HEAD — the empty repository — has no reflog at all, and the
// read answers empty rather than failing: git's "bad revision 'HEAD'" of
// the walk is the no-entries answer of a repository without commits.
func TestReflogUnbornRepository(t *testing.T) {
	dir := t.TempDir()
	statsGit(t, dir, nil, "init", "-q", "-b", "main")
	r := New(&LocalExecutor{Dir: dir})

	entries, err := r.Reflog(0, 100)
	if err != nil {
		t.Fatalf("Reflog of an unborn repository: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("unborn repository entries = %d, want none", len(entries))
	}
}

// A repository with core.logAllRefUpdates off writes no reflog: the read
// answers empty even though the repository holds commits.
func TestReflogDisabledRefUpdates(t *testing.T) {
	dir := t.TempDir()
	statsGit(t, dir, nil, "init", "-q", "-b", "main")
	statsGit(t, dir, nil, "config", "user.name", "Seed")
	statsGit(t, dir, nil, "config", "user.email", "seed@example.com")
	statsGit(t, dir, nil, "config", "core.logAllRefUpdates", "false")
	statsWrite(t, dir, "a.txt", "one\n")
	statsGit(t, dir, nil, "add", "-A")
	statsGit(t, dir, nil, "commit", "-q", "-m", "initial commit")

	r := New(&LocalExecutor{Dir: dir})
	entries, err := r.Reflog(0, 100)
	if err != nil {
		t.Fatalf("Reflog without reflogging: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries with reflogging off = %d, want none", len(entries))
	}
}

// The selector carries the unix seconds of the entry only because the
// read asks for them: the positional numbering comes from the walk's own
// order, so a reflog written with uneven intervals still numbers 0, 1, 2.
func TestReflogNumberingIsPositional(t *testing.T) {
	dir, _, _, _, _ := reflogFixture(t)
	r := New(&LocalExecutor{Dir: dir})
	entries, err := r.Reflog(1, 3)
	if err != nil {
		t.Fatalf("Reflog: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	for i, e := range entries {
		if e.Index != 1+i {
			t.Errorf("entry %d of the page Index = %d, want %d", i, e.Index, 1+i)
		}
	}
}

// Removing the repository's reflog files leaves HEAD readable with no
// reflog entries, matching git reflog's empty exit-0 answer.
func TestReflogMissingLogFilesReturnsEmpty(t *testing.T) {
	dir, _, _, _, _ := reflogFixture(t)
	if err := os.RemoveAll(filepath.Join(dir, ".git", "logs")); err != nil {
		t.Fatalf("remove .git/logs: %v", err)
	}
	r := New(&LocalExecutor{Dir: dir})
	entries, err := r.Reflog(0, 100)
	if err != nil {
		t.Fatalf("Reflog without .git/logs: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries without .git/logs = %d, want none", len(entries))
	}
	if oracle := reflogOracle(t, dir); len(oracle) != 0 {
		t.Fatalf("git reflog without .git/logs = %d entries, want none", len(oracle))
	}
}

// A detached HEAD's reflog entries match git reflog in order, numbering,
// short hash and action, including the detach entry at HEAD@{0}.
func TestReflogDetachedHeadMatchesGitReflog(t *testing.T) {
	dir, _, _, dropped, _ := reflogFixture(t)
	detachTime := time.Date(2024, 3, 4, 17, 0, 0, 0, time.UTC)
	stamp := detachTime.Format(time.RFC3339)
	statsGit(t, dir, []string{"GIT_AUTHOR_DATE=" + stamp, "GIT_COMMITTER_DATE=" + stamp}, "checkout", "-q", "--detach", dropped)

	r := New(&LocalExecutor{Dir: dir})
	entries, err := r.Reflog(0, 100)
	if err != nil {
		t.Fatalf("Reflog on detached HEAD: %v", err)
	}
	oracle := reflogOracle(t, dir)
	if len(entries) != len(oracle) {
		t.Fatalf("detached Reflog = %d entries, git reflog reports %d", len(entries), len(oracle))
	}
	if entries[0].Commit.Hash != dropped {
		t.Errorf("HEAD@{0} hash = %q, want detached commit %q", entries[0].Commit.Hash, dropped)
	}
	if !entries[0].Time.Equal(detachTime) {
		t.Errorf("HEAD@{0} time = %v, want %v", entries[0].Time, detachTime)
	}
	for i, e := range entries {
		if e.Index != i || e.Selector != fmt.Sprintf("HEAD@{%d}", i) {
			t.Errorf("entry %d selector = %q (index %d)", i, e.Selector, e.Index)
		}
		if e.Action != oracle[i].action {
			t.Errorf("entry %d action = %q, git reflog says %q", i, e.Action, oracle[i].action)
		}
		if !strings.HasPrefix(e.Commit.Hash, oracle[i].short) {
			t.Errorf("entry %d hash = %q, git reflog says %q", i, e.Commit.Hash, oracle[i].short)
		}
	}
}

// A non-Git directory and a corrupt HEAD both fail git log -g with exit
// code 128; Reflog must return the error instead of misreading either as
// an unborn repository.
func TestReflogReadFailureReturnsError(t *testing.T) {
	t.Run("non-git directory", func(t *testing.T) {
		r := New(&LocalExecutor{Dir: t.TempDir()})
		entries, err := r.Reflog(0, 100)
		if err == nil {
			t.Fatalf("Reflog in a non-Git directory succeeded with %d entries, want error", len(entries))
		}
	})

	t.Run("corrupt HEAD", func(t *testing.T) {
		dir, _, _, _, _ := reflogFixture(t)
		if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("corrupt head contents\n"), 0o644); err != nil {
			t.Fatalf("corrupt .git/HEAD: %v", err)
		}
		r := New(&LocalExecutor{Dir: dir})
		entries, err := r.Reflog(0, 100)
		if err == nil {
			t.Fatalf("Reflog on corrupt HEAD succeeded with %d entries, want error", len(entries))
		}
	})
}
