package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// cldoDiffLine is one content line of a unified diff: its sign — space for
// an unchanged line, '-' for a deletion, '+' for an insertion — and its
// exact text without the sign.
type cldoDiffLine struct {
	sign byte
	text string
}

// cldoParseUDiff parses the content lines a unified diff prints, in order:
// every hunk line with its sign, context and changes alike. Header lines,
// file headers, and the no-newline marker are not content. Comparing
// against the server's own git diff output is what checks the rendered
// coverage against git's own.
func cldoParseUDiff(raw string) []cldoDiffLine {
	var out []cldoDiffLine
	inHunk := false
	for _, line := range strings.Split(raw, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			inHunk = false
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case !inHunk || line == "":
		case strings.HasPrefix(line, " "), strings.HasPrefix(line, "+"), strings.HasPrefix(line, "-"):
			if strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "--- ") {
				continue
			}
			out = append(out, cldoDiffLine{sign: line[0], text: line[1:]})
		}
	}
	return out
}

// cldoUniverse collects every distinct line of the fixture contents, the
// names a diff line of the fixture can render under. Filtering the
// accessibility tree by it keeps unrelated text nodes of the same roles —
// buttons, labels, commit rows — out of the comparison.
func cldoUniverse(contents ...string) map[string]bool {
	out := map[string]bool{}
	for _, content := range contents {
		for _, line := range strings.Split(content, "\n") {
			if line != "" {
				out[line] = true
			}
		}
	}
	return out
}

// cldoUIDiffLines collects the fixture lines the rendered diff shows, in
// the order the accessibility tree walks them. The unified layout gives
// every diff line exactly one node — an insertion for an added line, a
// deletion for a removed one, a text for an unchanged one — while the
// split layout duplicates unchanged lines on both sides, which is why the
// exact comparisons run in the unified layout.
func cldoUIDiffLines(tt *ui.Tester, universe map[string]bool) []cldoDiffLine {
	var out []cldoDiffLine
	for _, a := range tt.AccessAll() {
		if !universe[a.Name] {
			continue
		}
		switch a.Role {
		case ui.RoleInsertion:
			out = append(out, cldoDiffLine{sign: '+', text: a.Name})
		case ui.RoleDeletion:
			out = append(out, cldoDiffLine{sign: '-', text: a.Name})
		case ui.RoleText:
			out = append(out, cldoDiffLine{sign: ' ', text: a.Name})
		}
	}
	return out
}

// cldoDiffLineKey is the sort key of one diff line: sign first so the
// multiset order is total.
func cldoDiffLineKey(l cldoDiffLine) string {
	return string(l.sign) + "\x00" + l.text
}

// cldoAssertDiffMatchesGit compares the lines the rendered diff shows
// against the server's own git output line by line: the same content lines
// with the same signs and the same multiplicities, nothing missing and
// nothing extra. oracleRaw is the output of a git diff run on the server
// with the diff's own parameters.
func cldoAssertDiffMatchesGit(t *testing.T, tt *ui.Tester, oracleRaw string, universe map[string]bool, label string) {
	t.Helper()
	want := cldoParseUDiff(oracleRaw)
	got := cldoUIDiffLines(tt, universe)
	wantKeys := make([]string, 0, len(want))
	for _, l := range want {
		wantKeys = append(wantKeys, cldoDiffLineKey(l))
	}
	gotKeys := make([]string, 0, len(got))
	for _, l := range got {
		gotKeys = append(gotKeys, cldoDiffLineKey(l))
	}
	slices.Sort(wantKeys)
	slices.Sort(gotKeys)
	if slices.Equal(gotKeys, wantKeys) {
		return
	}
	count := func(keys []string) map[string]int {
		m := map[string]int{}
		for _, k := range keys {
			m[k]++
		}
		return m
	}
	wantCount, gotCount := count(wantKeys), count(gotKeys)
	var missing, extra []string
	for k, n := range wantCount {
		if d := n - gotCount[k]; d > 0 {
			missing = append(missing, fmt.Sprintf("%dx %q", d, k))
		}
	}
	for k, n := range gotCount {
		if d := n - wantCount[k]; d > 0 {
			extra = append(extra, fmt.Sprintf("%dx %q", d, k))
		}
	}
	slices.Sort(missing)
	slices.Sort(extra)
	t.Fatalf("%s: rendered diff differs from the server's git output:\nmissing=%v\nextra=%v\ngot=%q\noracle:\n%s",
		label, missing, extra, gotKeys, oracleRaw)
}

// cldoCommitFileDiff opens the History page of the open repository, clicks
// the commit and its file row, and drains the diff load: the real entry a
// user takes to a commit file diff.
func cldoCommitFileDiff(t *testing.T, h *testHarness, head, subject, path string) {
	t.Helper()
	mustClick(t, h, "History")
	h.ui.Frame()
	clickCommitRow(t, h, head, subject)
	h.drain()
	mustClick(t, h, fileRowLabel(path))
	h.drain()
}

// The diff toolbar choices of a repository on a configured Linux SSH
// container (sshlab): the entire-file toggle, the context stepper, and
// ignore-whitespace each render exactly the lines the server's own git
// prints for the same choices, and a file-turned-symlink commit shows both
// halves of its type change.
func TestConfiguredLinuxDiffOptions(t *testing.T) {

	// The entire-file choice covers a file whose name holds a space and
	// non-ASCII bytes: with it on, the diff of a change in the middle
	// shows every row, matching the server's git diff with a context wide
	// enough for the whole file; off, only the change and its context
	// stay, matching the server's bare git diff.
	t.Run("entire-file", func(t *testing.T) {
		sshRepo, srv := configuredLinuxRepo(t)
		dir := sshRepo.Path
		file := "docs/说明 one.txt"

		writeRemote := func(edited bool) {
			t.Helper()
			srv.WriteFile(t, dir, file, []byte(rowsFixtureContent(16, 8, edited)))
		}
		writeRemote(false)
		srv.RunGit(t, dir, "add", "--", file)
		srv.RunGit(t, dir, "commit", "-q", "-m", "base")
		writeRemote(true)
		srv.RunGit(t, dir, "add", "--", file)
		srv.RunGit(t, dir, "commit", "-q", "-m", "edit middle")
		head := srv.RunGit(t, dir, "rev-parse", "HEAD")
		parent := srv.RunGit(t, dir, "rev-parse", "HEAD~1")
		universe := cldoUniverse(rowsFixtureContent(16, 8, false), rowsFixtureContent(16, 8, true))

		h := newTestApp(t, sshRepo)
		openSSHRepoInApp(t, h, sshRepo)
		cldoCommitFileDiff(t, h, head, "edit middle", file)

		// The split layout the diff opens in shows the first and the last
		// row of the entire file.
		got := diffFixtureLines(h.ui)
		for _, row := range []string{"row 01", "row 16"} {
			if !got[row] {
				t.Fatalf("entire-file diff over SSH missing %q: %v", row, got)
			}
		}

		// The unified layout renders every diff line exactly once: what
		// shows must be the server's own diff of the commit with a context
		// covering the 16-line file.
		mustClick(t, h, "Unified")
		h.ui.Frame()
		cldoAssertDiffMatchesGit(t, h.ui, srv.RunGit(t, dir, "diff", "-U16", parent, head, "--", file), universe, "entire-file")

		// Narrowing to the change leaves only its context, matching the
		// server's bare git diff.
		mustClick(t, h, "Show Entire File")
		h.drain()
		got = diffFixtureLines(h.ui)
		for _, row := range []string{"row 01", "row 16"} {
			if got[row] {
				t.Fatalf("changes-only diff over SSH still shows %q away from the change", row)
			}
		}
		cldoAssertDiffMatchesGit(t, h.ui, srv.RunGit(t, dir, "diff", parent, head, "--", file), universe, "changes-only")

		// Toggling back on restores the whole file.
		mustClick(t, h, "Show Entire File")
		h.drain()
		got = diffFixtureLines(h.ui)
		for _, row := range []string{"row 01", "row 16"} {
			if !got[row] {
				t.Fatalf("toggling back on did not restore %q", row)
			}
		}
		cldoAssertDiffMatchesGit(t, h.ui, srv.RunGit(t, dir, "diff", "-U16", parent, head, "--", file), universe, "entire-file restored")
	})

	// The context stepper walks its ladder on the server exactly as the
	// server's git does: Show Entire File disables both ends of it; off,
	// the coverage tracks git diff -U at every step — fewer rows at -U1,
	// none but the change at -U0 — and each end disables once the ladder
	// runs out.
	t.Run("context", func(t *testing.T) {
		sshRepo, srv := configuredLinuxRepo(t)
		dir := sshRepo.Path

		srv.WriteFile(t, dir, "rows.txt", []byte(rowsFixtureContent(32, 16, false)))
		srv.RunGit(t, dir, "add", "--", "rows.txt")
		srv.RunGit(t, dir, "commit", "-q", "-m", "base")
		srv.WriteFile(t, dir, "rows.txt", []byte(rowsFixtureContent(32, 16, true)))
		universe := cldoUniverse(rowsFixtureContent(32, 16, false), rowsFixtureContent(32, 16, true))

		h := newTestApp(t, sshRepo)
		// The unified view of the widest step is the whole file in one
		// column; give it the room the accessibility tree needs to carry
		// every line.
		resize(t, h, 1200, 1000)
		openSSHRepoInApp(t, h, sshRepo)
		mustClick(t, h, "Unstaged rows.txt")
		h.drain()

		for _, name := range []string{"Decrease Context Lines", "Increase Context Lines"} {
			if btn := diffOptionsButton(t, h, name); !btn.Disabled {
				t.Fatalf("%s = %+v while the entire file shows, want disabled", name, btn)
			}
		}

		mustClick(t, h, "Show Entire File")
		h.drain()
		if btn := diffOptionsButton(t, h, "Increase Context Lines"); btn.Disabled {
			t.Fatalf("Increase Context Lines = %+v with the default of 3, want enabled", btn)
		}

		mustClick(t, h, "Unified")
		h.ui.Frame()
		assertCoverage := func(uarg, label string) {
			t.Helper()
			cldoAssertDiffMatchesGit(t, h.ui, srv.RunGit(t, dir, "diff", uarg, "--", "rows.txt"), universe, label)
		}
		assertCoverage("-U3", "default")

		// Up the ladder: 3 → 5 → 10, where the context starts swallowing
		// the rows before the change.
		mustClick(t, h, "Increase Context Lines")
		h.drain()
		assertCoverage("-U5", "one step up")
		mustClick(t, h, "Increase Context Lines")
		h.drain()
		assertCoverage("-U10", "two steps up")

		// Down past the start: 10 → 5 → 3 → 1 → 0, where only the changed
		// rows are left.
		for i := 0; i < 3; i++ {
			mustClick(t, h, "Decrease Context Lines")
			h.drain()
		}
		assertCoverage("-U1", "one line of context")
		if btn := diffOptionsButton(t, h, "Decrease Context Lines"); btn.Disabled {
			t.Fatalf("Decrease Context Lines = %+v at -U1, want enabled", btn)
		}

		mustClick(t, h, "Decrease Context Lines")
		h.drain()
		assertCoverage("-U0", "no context")
		if btn := diffOptionsButton(t, h, "Decrease Context Lines"); !btn.Disabled {
			t.Fatalf("Decrease Context Lines = %+v at -U0, want disabled at the ladder's end", btn)
		}

		// Back up to the top of the ladder: 0 → 1 → 3 → 5 → 10 → 25, where
		// the context reaches past the file's start and Increase disables.
		for i := 0; i < 5; i++ {
			mustClick(t, h, "Increase Context Lines")
			h.drain()
		}
		assertCoverage("-U25", "top of the ladder")
		if btn := diffOptionsButton(t, h, "Increase Context Lines"); !btn.Disabled {
			t.Fatalf("Increase Context Lines = %+v at -U25, want disabled at the ladder's end", btn)
		}
	})

	// The ignore-whitespace toggle reloads a commit file diff of the
	// server with whitespace changes dropped and real changes kept: on,
	// the rendered diff is exactly the server's git diff -w; off, the
	// server's plain git diff, both changes back.
	t.Run("whitespace", func(t *testing.T) {
		sshRepo, srv := configuredLinuxRepo(t)
		dir := sshRepo.Path

		writeRemote := func(wsLine, realLine string) {
			t.Helper()
			srv.WriteFile(t, dir, "code.go", []byte(whitespaceContent(wsLine, realLine)))
		}
		writeRemote("var x = 1", "var y = 1")
		srv.RunGit(t, dir, "add", "--", "code.go")
		srv.RunGit(t, dir, "commit", "-q", "-m", "base")
		writeRemote("var x  =  1", "var y = 2")
		srv.RunGit(t, dir, "add", "--", "code.go")
		srv.RunGit(t, dir, "commit", "-q", "-m", "ws and real change")
		head := srv.RunGit(t, dir, "rev-parse", "HEAD")
		parent := srv.RunGit(t, dir, "rev-parse", "HEAD~1")
		universe := cldoUniverse(whitespaceContent("var x = 1", "var y = 1"), whitespaceContent("var x  =  1", "var y = 2"))

		h := newTestApp(t, sshRepo)
		openSSHRepoInApp(t, h, sshRepo)
		mustClick(t, h, "History")
		h.ui.Frame()
		clickCommitRow(t, h, head, "ws and real change")
		h.drain()

		// The shared assertions mirror the loopback test in the split
		// layout: both changes show before the toggle, the whitespace-only
		// one leaves with ignore-whitespace on, and the toggle ends on.
		assertWhitespaceToggleEffect(t, h)

		// In the unified layout the rendered lines are exactly the
		// server's git diff -w of the commit.
		mustClick(t, h, "Unified")
		h.ui.Frame()
		cldoAssertDiffMatchesGit(t, h.ui, srv.RunGit(t, dir, "diff", "-w", parent, head, "--", "code.go"), universe, "ignore-whitespace on")

		// Toggling back off brings both lines back, exactly the server's
		// plain git diff.
		mustClick(t, h, "Ignore Whitespace")
		h.drain()
		ins := diffAccessLines(h.ui, ui.RoleInsertion)
		if !slices.Contains(ins, "var x  =  1") {
			t.Fatalf("whitespace-only insertion missing after toggling back off: insertions=%q", ins)
		}
		if !slices.Contains(ins, "var y = 2") {
			t.Fatalf("real insertion missing after toggling back off: insertions=%q", ins)
		}
		cldoAssertDiffMatchesGit(t, h.ui, srv.RunGit(t, dir, "diff", parent, head, "--", "code.go"), universe, "ignore-whitespace off")
	})

	// A commit turning a plain file into a symbolic link on the server
	// shows both halves of the type change: the deletion of the content
	// the file had and the addition of the link target it became.
	t.Run("typechange", func(t *testing.T) {
		sshRepo, srv := configuredLinuxRepo(t)
		srv.RunShell(t, "set -eu; cd "+git.ShellQuote(sshRepo.Path)+`
printf 'plain text\n' > alpha.txt
git add alpha.txt
git commit -q -m 'seed file'
git rm -q alpha.txt
ln -s target.txt alpha.txt
git add alpha.txt
git commit -q -m 'type change'
`)

		h := newTestApp(t, sshRepo)
		openSSHRepoInApp(t, h, sshRepo)
		mustClick(t, h, "History")
		h.ui.Frame()

		head := srv.RunGit(t, sshRepo.Path, "rev-parse", "HEAD")
		clickCommitRow(t, h, head, "type change")
		h.drain()

		hv := &h.app.historyView
		if len(hv.files) != 1 || hv.files[0].Path != "alpha.txt" || hv.files[0].Status != 'T' {
			t.Fatalf("SSH commit files = %q, want the single typechange row of alpha.txt", compareFileLines(hv.files))
		}
		if hv.diff.err != nil {
			t.Fatalf("SSH typechange diff error: %v", hv.diff.err)
		}
		assertTypechangeDiff(t, h, compareFixtureLite{deleted: "plain text", added: "target.txt"})
	})
}
