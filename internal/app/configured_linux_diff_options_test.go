package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// cldoParseUDiff extracts every hunk content line (context ' ', deletion '-',
// insertion '+') from unified git diff output in exact order, keeping the sign
// prefix. Unlike clcpDiffContentLines — which extracts one sign at a time
// without tracking @@ hunk boundaries or relative order across context and
// changed lines — diff-option checks must compare unchanged context and
// changed lines together in order.
func cldoParseUDiff(raw string) []string {
	var out []string
	inHunk := false
	for _, line := range strings.Split(raw, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			inHunk = false
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case !inHunk || line == "":
		case line[0] == ' ' || line[0] == '+' || line[0] == '-':
			out = append(out, line)
		}
	}
	return out
}

// cldoPanelDiffLines reads the ordered hunk lines directly from a diffPanel's
// loaded patch state, verifying the panel rendered without error.
func cldoPanelDiffLines(t *testing.T, panel *diffPanel) []string {
	t.Helper()
	if panel.err != nil {
		t.Fatalf("diff panel error: %v", panel.err)
	}
	if panel.loading || panel.state == nil || panel.empty || panel.binary || panel.tooLarge {
		t.Fatalf("diff panel not showing a textual diff (loading=%v state=%v empty=%v binary=%v tooLarge=%v)",
			panel.loading, panel.state != nil, panel.empty, panel.binary, panel.tooLarge)
	}
	var out []string
	for _, hk := range panel.patch.Hunks {
		for _, line := range hk.Lines {
			if len(line) > 0 && (line[0] == ' ' || line[0] == '+' || line[0] == '-') {
				out = append(out, line)
			}
		}
	}
	return out
}

// cldoUIDiffLines reads the rendered unified diff lines strictly from
// editor.DiffView's "New text" text-field region in the accessibility tree,
// in exact top-to-bottom order. Scoping to that text field and its line
// descriptions ("Line N" / "Old line N") prevents unrelated UI text elsewhere
// in the window from contaminating the comparison.
func cldoUIDiffLines(t *testing.T, tt *ui.Tester) []string {
	t.Helper()
	var out []string
	foundField := false
	in := false
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleTextField {
			if a.Name == "New text" {
				foundField = true
				in = true
			} else {
				in = false
			}
			continue
		}
		if !in {
			continue
		}
		if strings.HasPrefix(a.Description, "Line ") || strings.HasPrefix(a.Description, "Old line ") {
			switch a.Role {
			case ui.RoleText:
				out = append(out, " "+a.Name)
				continue
			case ui.RoleDeletion:
				out = append(out, "-"+a.Name)
				continue
			case ui.RoleInsertion:
				out = append(out, "+"+a.Name)
				continue
			}
		}
		// Hunk separators between multiple hunks in a unified diff appear as
		// group nodes; any other role ends the diff field's line run.
		if a.Role == ui.RoleGroup {
			continue
		}
		in = false
	}
	if !foundField {
		t.Fatalf("unified diff text field %q missing from accessibility tree", "New text")
	}
	return out
}

// cldoRowsExpectedDiff builds the exact ordered unified diff lines expected
// by construction for rowsFixtureContent(total, changeAt, false→true) with ctx
// lines of unchanged context on each side of the edited row.
func cldoRowsExpectedDiff(total, changeAt, ctx int) []string {
	lo := max(1, changeAt-ctx)
	hi := min(total, changeAt+ctx)
	out := make([]string, 0, hi-lo+2)
	for i := lo; i < changeAt; i++ {
		out = append(out, fmt.Sprintf(" row %02d", i))
	}
	out = append(out, fmt.Sprintf("-row %02d", changeAt), fmt.Sprintf("+row %02d edited", changeAt))
	for i := changeAt + 1; i <= hi; i++ {
		out = append(out, fmt.Sprintf(" row %02d", i))
	}
	return out
}

// cldoAssertOrderedDiff verifies that the independent test-constructed
// expectation, the server's own git diff output (for test-chosen parameters),
// the diffPanel's loaded patch state, and the rendered DiffView accessibility
// lines all match line-by-line in exact order.
func cldoAssertOrderedDiff(t *testing.T, h *testHarness, panel *diffPanel, wantConstructed []string, serverGitRaw string, label string) {
	t.Helper()
	wantGit := cldoParseUDiff(serverGitRaw)
	if !slices.Equal(wantGit, wantConstructed) {
		t.Fatalf("%s: server git diff oracle %q differs from constructed expectation %q\nraw git diff:\n%s",
			label, wantGit, wantConstructed, serverGitRaw)
	}
	gotPanel := cldoPanelDiffLines(t, panel)
	if !slices.Equal(gotPanel, wantConstructed) {
		t.Fatalf("%s: diffPanel patch lines = %q, want %q", label, gotPanel, wantConstructed)
	}
	gotUI := cldoUIDiffLines(t, h.ui)
	if !slices.Equal(gotUI, wantConstructed) {
		t.Fatalf("%s: rendered unified diff lines = %q, want %q", label, gotUI, wantConstructed)
	}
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
// ignore-whitespace each render in exact order the lines expected by
// construction and printed by the server's git for the same choices, and a
// file-turned-symlink commit shows both halves of its type change.
func TestConfiguredLinuxDiffOptions(t *testing.T) {

	// The entire-file choice covers a file whose name holds a space and
	// non-ASCII bytes: with it on, the diff of a change in the middle
	// shows every row, matching both the constructed 16-row expectation and
	// the server's git diff -U16; off, only the change and 3 context rows
	// stay, excluding row 04 and row 12 and matching the server's bare git diff.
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

		wantEntire := cldoRowsExpectedDiff(16, 8, 16)
		wantDefault := cldoRowsExpectedDiff(16, 8, 3)

		h := newTestApp(t, sshRepo)
		openSSHRepoInApp(t, h, sshRepo)
		cldoCommitFileDiff(t, h, head, "edit middle", file)

		if btn := diffOptionsButton(t, h, "Show Entire File"); !btn.Checked {
			t.Fatalf("Show Entire File starts %+v, want on by default", btn)
		}

		// The split layout the diff opens in shows the first and the last
		// row of the entire file.
		got := diffFixtureLines(h.ui)
		for _, row := range []string{"row 01", "row 16"} {
			if !got[row] {
				t.Fatalf("entire-file diff over SSH missing %q: %v", row, got)
			}
		}

		// The unified layout renders every diff line in exact order, matching
		// both the constructed 16-row diff and the server's git diff -U16.
		mustClick(t, h, "Unified")
		h.ui.Frame()
		cldoAssertOrderedDiff(t, h, &h.app.historyView.diff, wantEntire,
			srv.RunGit(t, dir, "diff", "-U16", parent, head, "--", file), "entire-file")

		// Narrowing to the change leaves only its 3 lines of context: rows 04
		// and 12 (distance 4) and rows 01 and 16 are absent.
		mustClick(t, h, "Show Entire File")
		h.drain()
		if btn := diffOptionsButton(t, h, "Show Entire File"); btn.Checked {
			t.Fatalf("Show Entire File after toggling off = %+v, want unchecked", btn)
		}
		got = diffFixtureLines(h.ui)
		for _, row := range []string{"row 01", "row 04", "row 12", "row 16"} {
			if got[row] {
				t.Fatalf("changes-only diff over SSH still shows %q outside 3-line context", row)
			}
		}
		cldoAssertOrderedDiff(t, h, &h.app.historyView.diff, wantDefault,
			srv.RunGit(t, dir, "diff", parent, head, "--", file), "changes-only")

		// Toggling back on restores the whole file.
		mustClick(t, h, "Show Entire File")
		h.drain()
		if btn := diffOptionsButton(t, h, "Show Entire File"); !btn.Checked {
			t.Fatalf("Show Entire File after toggling back on = %+v, want checked", btn)
		}
		got = diffFixtureLines(h.ui)
		for _, row := range []string{"row 01", "row 16"} {
			if !got[row] {
				t.Fatalf("toggling back on did not restore %q", row)
			}
		}
		cldoAssertOrderedDiff(t, h, &h.app.historyView.diff, wantEntire,
			srv.RunGit(t, dir, "diff", "-U16", parent, head, "--", file), "entire-file restored")
	})

	// The context stepper walks its ladder on the server: Show Entire File
	// disables both ends of it; off, each step matches both the independent
	// constructed row range for the test-chosen context count n (excluding
	// rows at distance n+1) and the server's git diff -U<n> in exact order,
	// and each end disables once the ladder runs out.
	t.Run("context", func(t *testing.T) {
		sshRepo, srv := configuredLinuxRepo(t)
		dir := sshRepo.Path

		srv.WriteFile(t, dir, "rows.txt", []byte(rowsFixtureContent(32, 16, false)))
		srv.RunGit(t, dir, "add", "--", "rows.txt")
		srv.RunGit(t, dir, "commit", "-q", "-m", "base")
		srv.WriteFile(t, dir, "rows.txt", []byte(rowsFixtureContent(32, 16, true)))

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
		for _, name := range []string{"Decrease Context Lines", "Increase Context Lines"} {
			if btn := diffOptionsButton(t, h, name); btn.Disabled {
				t.Fatalf("%s = %+v with the default of 3, want enabled", name, btn)
			}
		}

		mustClick(t, h, "Unified")
		h.ui.Frame()
		assertStep := func(ctx int, label string) {
			t.Helper()
			want := cldoRowsExpectedDiff(32, 16, ctx)
			uarg := fmt.Sprintf("-U%d", ctx)
			cldoAssertOrderedDiff(t, h, &h.app.changesView.diff, want,
				srv.RunGit(t, dir, "diff", uarg, "--", "rows.txt"), label)
			// Explicitly assert rows at distance ctx+1 are absent.
			gotUI := cldoUIDiffLines(t, h.ui)
			if before := 16 - ctx - 1; before >= 1 {
				if outside := fmt.Sprintf(" row %02d", before); slices.Contains(gotUI, outside) {
					t.Fatalf("%s (-U%d): row %02d at distance %d+1 unexpectedly shown", label, ctx, before, ctx)
				}
			}
			if after := 16 + ctx + 1; after <= 32 {
				if outside := fmt.Sprintf(" row %02d", after); slices.Contains(gotUI, outside) {
					t.Fatalf("%s (-U%d): row %02d at distance %d+1 unexpectedly shown", label, ctx, after, ctx)
				}
			}
		}
		assertStep(3, "default")

		// Up the ladder: 3 → 5 → 10, where the context starts swallowing
		// the rows before the change.
		mustClick(t, h, "Increase Context Lines")
		h.drain()
		assertStep(5, "one step up")
		mustClick(t, h, "Increase Context Lines")
		h.drain()
		assertStep(10, "two steps up")

		// Down past the start: 10 → 5 → 3 → 1 → 0, where only the changed
		// rows are left.
		for i := 0; i < 3; i++ {
			mustClick(t, h, "Decrease Context Lines")
			h.drain()
		}
		assertStep(1, "one line of context")
		if btn := diffOptionsButton(t, h, "Decrease Context Lines"); btn.Disabled {
			t.Fatalf("Decrease Context Lines = %+v at -U1, want enabled", btn)
		}

		mustClick(t, h, "Decrease Context Lines")
		h.drain()
		assertStep(0, "no context")
		if btn := diffOptionsButton(t, h, "Decrease Context Lines"); !btn.Disabled {
			t.Fatalf("Decrease Context Lines = %+v at -U0, want disabled at the ladder's end", btn)
		}

		// Back up to the top of the ladder: 0 → 1 → 3 → 5 → 10 → 25, where
		// the context reaches past the file's start and Increase disables.
		for i := 0; i < 5; i++ {
			mustClick(t, h, "Increase Context Lines")
			h.drain()
		}
		assertStep(25, "top of the ladder")
		if btn := diffOptionsButton(t, h, "Increase Context Lines"); !btn.Disabled {
			t.Fatalf("Increase Context Lines = %+v at -U25, want disabled at the ladder's end", btn)
		}
	})

	// The ignore-whitespace toggle reloads a commit file diff of the
	// server with whitespace changes dropped and real changes kept: on,
	// only the real change's hunk renders, matching both the constructed
	// expectation and the server's git diff -w in exact order; off, both
	// hunks return, matching the server's plain git diff in exact order.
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

		// Independent constructed expectations with Show Entire File off (default -U3):
		// whitespaceContent puts 8 filler lines around var x and var y, so -w keeps
		// only the var y hunk while plain diff keeps both separated hunks.
		wantIgnoreWS := []string{
			" filler b", " filler b", " filler b",
			"-var y = 1", "+var y = 2",
		}
		wantPlain := []string{
			" filler a", " filler a", " filler a",
			"-var x = 1", "+var x  =  1",
			" filler b", " filler b", " filler b",
			" filler b", " filler b", " filler b",
			"-var y = 1", "+var y = 2",
		}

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

		// In the unified layout the rendered lines match both the constructed
		// expectation and the server's git diff -w in exact order; the
		// whitespace-only line does not appear at all.
		mustClick(t, h, "Unified")
		h.ui.Frame()
		cldoAssertOrderedDiff(t, h, &h.app.historyView.diff, wantIgnoreWS,
			srv.RunGit(t, dir, "diff", "-w", parent, head, "--", "code.go"), "ignore-whitespace on")

		// Toggling back off brings both hunks back, matching the constructed
		// expectation and the server's plain git diff in exact order.
		mustClick(t, h, "Ignore Whitespace")
		h.drain()
		if btn := diffOptionsButton(t, h, "Ignore Whitespace"); btn.Checked {
			t.Fatalf("Ignore Whitespace after toggling off = %+v, want unchecked", btn)
		}
		cldoAssertOrderedDiff(t, h, &h.app.historyView.diff, wantPlain,
			srv.RunGit(t, dir, "diff", parent, head, "--", "code.go"), "ignore-whitespace off")
	})

	// A commit turning a plain file into a symbolic link on the server
	// shows both halves of the type change: the deletion of the content
	// the file had and the addition of the link target it became, in order.
	t.Run("typechange", func(t *testing.T) {
		sshRepo, srv := configuredLinuxRepo(t)
		srv.RunShell(t, "set -eu\nexport GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C\ncd "+git.ShellQuote(sshRepo.Path)+`
printf 'plain text\n' > alpha.txt
git add alpha.txt
git commit -q -m 'seed file'
git rm -q alpha.txt
ln -s target.txt alpha.txt
git add alpha.txt
git commit -q -m 'type change'
`)

		head := srv.RunGit(t, sshRepo.Path, "rev-parse", "HEAD")
		parent := srv.RunGit(t, sshRepo.Path, "rev-parse", "HEAD~1")

		h := newTestApp(t, sshRepo)
		openSSHRepoInApp(t, h, sshRepo)
		cldoCommitFileDiff(t, h, head, "type change", "alpha.txt")

		hv := &h.app.historyView
		if len(hv.files) != 1 || hv.files[0].Path != "alpha.txt" || hv.files[0].Status != 'T' {
			t.Fatalf("SSH commit files = %q, want the single typechange row of alpha.txt", compareFileLines(hv.files))
		}
		if hv.diff.err != nil {
			t.Fatalf("SSH typechange diff error: %v", hv.diff.err)
		}
		wantPair := compareFixtureLite{deleted: "plain text", added: "target.txt"}
		assertTypechangeDiff(t, h, wantPair)
		assertTypechangeEachOnce(t, h, wantPair, "split")

		mustClick(t, h, "Unified")
		h.ui.Frame()
		assertTypechangeEachOnce(t, h, wantPair, "unified")
		cldoAssertOrderedDiff(t, h, &hv.diff, []string{"-plain text", "+target.txt"},
			srv.RunGit(t, sshRepo.Path, "diff", parent, head, "--", "alpha.txt"), "typechange")
	})
}
