package app

import (
	"strings"
	"testing"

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
	if !h.ui.HasText("Failed.") {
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
