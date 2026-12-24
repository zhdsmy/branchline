package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// A Git command with Show output opens the output dialog when it finishes:
// the dialog titles itself with the command's name, reports the success and
// shows what the command printed, and copying takes exactly the output into
// the clipboard. No success toast shows beside the dialog.
func TestCustomCommandOutputGitShowsDialog(t *testing.T) {
	repo, first, _ := customCommandsFixture(t, "cc-out-git")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Show subject", Command: "log -1 --format=ccout-%s ${sha}", Kind: "git", Target: "commit", ShowOutput: true},
	)
	openHistoryPage(t, h, repo.StoreRepo())

	row := commitRowLabel(first, "first commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Show subject"); err != nil {
		t.Fatalf("choose Show subject: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	if !hasExactText(h.ui, "Show subject") {
		t.Fatalf("output dialog missing its title; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Finished.") {
		t.Fatalf("output dialog misses the success status; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("ccout-first commit") {
		t.Fatalf("output dialog misses the command output; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Failed.") {
		t.Fatal("a successful command reported a failure")
	}
	if h.ui.HasText("Show subject finished") {
		t.Fatal("a Show output command still toasted its success")
	}
	if h.ui.HasText("No output.") {
		t.Fatal("the dialog claims no output though the command printed")
	}

	// Copy Output puts exactly the command's output on the clipboard, and
	// Close closes the dialog.
	if err := h.ui.Click("Copy Output"); err != nil {
		t.Fatalf("click Copy Output: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "ccout-first commit\n" {
		t.Fatalf("clipboard = %q, want exactly the command output %q", got, "ccout-first commit\n")
	}
	if !hasExactText(h.ui, "Show subject") {
		t.Fatal("copying the output closed the dialog")
	}
	if err := h.ui.Click("Close"); err != nil {
		t.Fatalf("click Close: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if hasExactText(h.ui, "Show subject") {
		t.Fatal("the output dialog survived its Close")
	}
}

// A shell script with Show output shows the lines it printed, one dialog for
// standard output of several lines.
func TestCustomCommandOutputScriptShowsDialog(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-out-script")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Print lines", Command: `printf 'alpha\nbeta\n'`, Kind: "bash", Target: "branch", ShowOutput: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Print lines"); err != nil {
		t.Fatalf("choose Print lines: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	if !h.ui.HasText("Finished.") {
		t.Fatalf("output dialog misses the success status; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("alpha") || !h.ui.HasText("beta") {
		t.Fatalf("output dialog misses the script output lines; texts=%q", h.ui.Texts())
	}
}

// A failing command with Show output opens the dialog all the same: the
// status reads Failed with the error, and the scroll shows what the command
// printed on standard output and on standard error.
func TestCustomCommandOutputFailureShowsErrorAndStderr(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-out-fail")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Fail loudly", Command: `echo out-line; echo err-line >&2; exit 3`, Kind: "bash", Target: "branch", ShowOutput: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Fail loudly"); err != nil {
		t.Fatalf("choose Fail loudly: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if h.app.session.ActionErr() == nil {
		t.Fatal("the failing command produced no action error")
	}
	// The dialog's title names the command; the status does not repeat it.
	if !hasExactText(h.ui, "Failed. err-line") {
		t.Fatalf("output dialog misses the failure status; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Finished.") {
		t.Fatal("a failed command reported success")
	}
	if !h.ui.HasText("err-line") {
		t.Fatalf("output dialog misses the standard error text; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("out-line") {
		t.Fatalf("output dialog misses the standard output text; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Fail loudly finished") {
		t.Fatal("the failed command toasted a success")
	}
}

// A failing Git command with Show output shows its failure the same way:
// git's own error text is visible in the dialog.
func TestCustomCommandOutputGitFailureShowsError(t *testing.T) {
	repo, first, _ := customCommandsFixture(t, "cc-out-gitfail")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Verify nothing", Command: "rev-parse --verify nonexistent-${sha}", Kind: "git", Target: "commit", ShowOutput: true},
	)
	openHistoryPage(t, h, repo.StoreRepo())

	row := commitRowLabel(first, "first commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Verify nothing"); err != nil {
		t.Fatalf("choose Verify nothing: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if h.app.session.ActionErr() == nil {
		t.Fatal("the failing command produced no action error")
	}
	if !h.ui.HasText("Failed.") {
		t.Fatalf("output dialog misses the failure status; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("fatal") {
		t.Fatalf("output dialog misses git's error text; texts=%q", h.ui.Texts())
	}
}

// A successful command that prints nothing reports Finished with the plain
// No output line where the output would be.
func TestCustomCommandOutputEmptyShowsNoOutput(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-out-empty")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Silent marker", Command: "config branchline.silent yes", Kind: "git", Target: "branch", ShowOutput: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Silent marker"); err != nil {
		t.Fatalf("choose Silent marker: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "config", "branchline.silent"); got != "yes" {
		t.Fatalf("branchline.silent = %q, want yes: the command never ran", got)
	}
	if !h.ui.HasText("Finished.") {
		t.Fatalf("output dialog misses the success status; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("No output.") {
		t.Fatalf("output dialog misses the no-output line; texts=%q", h.ui.Texts())
	}
}

// Output past 256 KiB truncates to the first 256 KiB: a line of context
// explains how much was cut off, and Copy Output copies exactly the displayed
// part, not the notice, not the cut-off tail.
func TestCustomCommandOutputTruncates(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-out-trunc")

	// 270000 ASCII bytes, no trailing newline: 7856 bytes over the limit.
	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Flood", Command: `awk 'BEGIN{for(i=0;i<27000;i++)printf "xxxxxxxxxx"}'`, Kind: "bash", Target: "branch", ShowOutput: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Flood"); err != nil {
		t.Fatalf("choose Flood: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	if !h.ui.HasText("Output truncated: 7856 bytes not shown.") {
		t.Fatalf("truncation notice missing or wrong; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Copy Output"); err != nil {
		t.Fatalf("click Copy Output: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	want := strings.Repeat("x", 256*1024)
	if got := h.ui.Clipboard(); got != want {
		t.Fatalf("clipboard holds %d bytes, want exactly the displayed %d bytes; prefix match: %v", len(got), len(want), strings.HasPrefix(got, want[:64]))
	}
}

// A command without Show output behaves exactly as before: a success toasts
// and no output dialog opens.
func TestCustomCommandNoShowOutputKeepsToast(t *testing.T) {
	repo, first, _ := customCommandsFixture(t, "cc-out-toast")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Quiet subject", Command: "log -1 --format=%s ${sha}", Kind: "git", Target: "commit"},
	)
	openHistoryPage(t, h, repo.StoreRepo())

	row := commitRowLabel(first, "first commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Quiet subject"); err != nil {
		t.Fatalf("choose Quiet subject: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	if !h.ui.HasText("Quiet subject finished") {
		t.Fatalf("success toast missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Finished.") {
		t.Fatal("an output dialog opened for a command without Show output")
	}
	if hasExactText(h.ui, "Quiet subject") {
		t.Fatal("the command's name appears as a dialog title though the command asks for no output")
	}
}

// A failing Git command without Show output surfaces the same error type,
// error message, toolbar status, and failed Activity entry as before, without
// opening the output dialog or showing a success toast.
func TestCustomCommandNoShowOutputGitFailureMatchesRun(t *testing.T) {
	repo, first, _ := customCommandsFixture(t, "cc-out-git-fail-quiet")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Quiet missing ref", Command: "rev-parse --verify missing-ref-${sha}", Kind: "git", Target: "commit"},
	)
	openHistoryPage(t, h, repo.StoreRepo())

	row := commitRowLabel(first, "first commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Quiet missing ref"); err != nil {
		t.Fatalf("choose Quiet missing ref: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("failing Git command produced no ActionErr")
	}
	var ge *git.Error
	if !errors.As(err, &ge) {
		t.Fatalf("ActionErr type = %T (%v), want wrapped *git.Error", err, err)
	}
	if ge.ExitCode == 0 {
		t.Fatalf("git.Error ExitCode = 0, want nonzero")
	}
	if !strings.HasPrefix(err.Error(), "git rev-parse:") {
		t.Fatalf("ActionErr = %q, want git rev-parse: prefix", err.Error())
	}
	if !h.ui.HasText("git rev-parse:") {
		t.Fatalf("toolbar error misses git rev-parse message; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Quiet missing ref finished") {
		t.Fatal("failing command showed a success toast")
	}
	if h.ui.HasText("Failed.") || h.ui.HasText("Copy Output") {
		t.Fatalf("command without Show output opened the output dialog; texts=%q", h.ui.Texts())
	}

	var entry *activity.Entry
	for _, e := range activityEntries(h) {
		if e.Label == "Quiet missing ref" {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Quiet missing ref activity entry among %d entries", len(activityEntries(h)))
	}
	if entry.Status() != activity.Failed {
		t.Fatalf("activity entry status = %q, want Failed", entry.Status())
	}
	if !strings.HasPrefix(entry.Err, "git rev-parse:") {
		t.Fatalf("activity entry err = %q, want git rev-parse: prefix", entry.Err)
	}
}

// Multi-line stderr on a failing Show output command keeps the status row to a
// single line so the dialog stays compact and buttons remain onscreen, while
// the scrollable body (and Copy Output) preserves the complete stderr.
func TestCustomCommandOutputMultiLineStderrSingleLineStatus(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-out-multiline-err")

	script := `printf 'stdout-marker\n'
i=1
while [ "$i" -le 40 ]; do
	printf 'stderr-line-%02d\n' "$i" >&2
	i=$((i + 1))
done
exit 2
`
	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Fail multiline", Command: script, Kind: "bash", Target: "branch", ShowOutput: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Fail multiline"); err != nil {
		t.Fatalf("choose Fail multiline: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	dlg, ok := h.ui.AccessByRole(ui.RoleDialog, "Fail multiline")
	if !ok {
		t.Fatalf("output dialog missing; texts=%q", h.ui.Texts())
	}
	if dlg.Bounds.H > 520 {
		t.Fatalf("output dialog height = %.1f, want <= 520 (multi-line stderr overflowed the header)", dlg.Bounds.H)
	}
	closeBtn, ok := h.ui.AccessByRole(ui.RoleButton, "Close")
	if !ok || closeBtn.Offscreen {
		t.Fatalf("Close button missing or offscreen: found=%v info=%+v", ok, closeBtn)
	}

	var statusLine string
	for _, txt := range h.ui.Texts() {
		if strings.HasPrefix(txt, "Failed.") {
			statusLine = txt
			break
		}
	}
	if statusLine == "" {
		t.Fatalf("no Failed. status line in dialog; texts=%q", h.ui.Texts())
	}
	if strings.ContainsAny(statusLine, "\r\n") {
		t.Fatalf("status line spans multiple lines: %q", statusLine)
	}
	if !strings.Contains(statusLine, "stderr-line-01") {
		t.Fatalf("status line = %q, want first stderr line", statusLine)
	}
	if strings.Contains(statusLine, "stderr-line-02") || strings.Contains(statusLine, "stderr-line-40") {
		t.Fatalf("status line leaked later stderr lines: %q", statusLine)
	}

	if err := h.ui.Click("Copy Output"); err != nil {
		t.Fatalf("click Copy Output: %v; texts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	clip := h.ui.Clipboard()
	if !strings.Contains(clip, "stdout-marker\n") {
		t.Fatalf("copied output missing stdout marker: %q", clip)
	}
	for i := 1; i <= 40; i++ {
		want := fmt.Sprintf("stderr-line-%02d", i)
		if !strings.Contains(clip, want) {
			t.Fatalf("copied output missing %q", want)
		}
	}
	if strings.Contains(clip, "Failed.") {
		t.Fatalf("Copy Output copied the status line into the clipboard: %q", clip)
	}
}

// Truncating past 256 KiB backs off to a UTF-8 rune boundary when a multi-byte
// character straddles the cut, reports the exact dropped byte count, and does
// not drop bytes when invalid bytes occur earlier in the output.
func TestTruncateCustomCommandOutputUTF8Boundary(t *testing.T) {
	t.Run("3-byte rune straddling cut", func(t *testing.T) {
		for _, offset := range []int{1, 2} {
			prefix := strings.Repeat("a", customCommandOutputLimit-offset)
			text := prefix + "中" + "tail"
			shown, dropped := truncateCustomCommandOutput(text)
			if !utf8.ValidString(shown) {
				t.Fatalf("offset %d: truncated output ends in invalid UTF-8", offset)
			}
			if shown != prefix {
				t.Fatalf("offset %d: len(shown) = %d, want %d", offset, len(shown), len(prefix))
			}
			if dropped != len(text)-len(prefix) {
				t.Fatalf("offset %d: dropped = %d, want %d", offset, dropped, len(text)-len(prefix))
			}
		}
	})

	t.Run("4-byte rune straddling cut", func(t *testing.T) {
		prefix := strings.Repeat("a", customCommandOutputLimit-3)
		text := prefix + "😀" + "tail"
		shown, dropped := truncateCustomCommandOutput(text)
		if !utf8.ValidString(shown) {
			t.Fatal("truncated output ends in invalid UTF-8")
		}
		if shown != prefix {
			t.Fatalf("len(shown) = %d, want %d", len(shown), len(prefix))
		}
		if dropped != len(text)-len(prefix) {
			t.Fatalf("dropped = %d, want %d", dropped, len(text)-len(prefix))
		}
	})

	t.Run("earlier invalid byte does not shrink ASCII cut", func(t *testing.T) {
		text := "\xff" + strings.Repeat("b", customCommandOutputLimit+20)
		shown, dropped := truncateCustomCommandOutput(text)
		if len(shown) != customCommandOutputLimit {
			t.Fatalf("len(shown) = %d, want %d", len(shown), customCommandOutputLimit)
		}
		if dropped != 21 {
			t.Fatalf("dropped = %d, want 21", dropped)
		}
	})
}
