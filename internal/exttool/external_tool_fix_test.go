package exttool

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// The FileMerge preset pipes opendiff into cat so the command stays alive
// until the user closes the FileMerge window, but the pipe must not decide
// the command's exit status: opendiff failing to start — exiting 127 with
// its complaint on standard error, as it does on a Mac whose FileMerge is
// missing — is an *ExitError carrying that status and message, for the diff
// command and for the merge command alike.
func TestExternalToolFixFileMergePipeKeepsToolFailure(t *testing.T) {
	dir := t.TempDir()
	program := writeFakeTool(t, dir, "opendiff", "#!/bin/sh\necho 'opendiff: FileMerge: no such file or directory' >&2\nexit 127\n")
	find := func(candidates []string, prog string) string { return program }

	tool, err := ResolveDiff("FileMerge", "", "", find)
	if err != nil {
		t.Fatalf("ResolveDiff: %v", err)
	}
	err = RunDiff(context.Background(), tool, Vars{Local: "l", Remote: "r"})
	var exitErr *ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("diff of a failing opendiff = %v, want *ExitError", err)
	}
	if exitErr.ExitCode != 127 {
		t.Errorf("diff ExitCode = %d, want the opendiff status 127", exitErr.ExitCode)
	}
	if !strings.Contains(exitErr.Stderr, "no such file or directory") {
		t.Errorf("diff Stderr = %q, want the opendiff complaint", exitErr.Stderr)
	}

	tool, err = ResolveMerge("FileMerge", "", "", find)
	if err != nil {
		t.Fatalf("ResolveMerge: %v", err)
	}
	err = RunMerge(context.Background(), tool, Vars{Local: "l", Remote: "r", Base: "b", Merged: "m"})
	if !errors.As(err, &exitErr) {
		t.Fatalf("merge of a failing opendiff = %v, want *ExitError", err)
	}
	if exitErr.ExitCode != 127 {
		t.Errorf("merge ExitCode = %d, want the opendiff status 127", exitErr.ExitCode)
	}
	if !strings.Contains(exitErr.Stderr, "no such file or directory") {
		t.Errorf("merge Stderr = %q, want the opendiff complaint", exitErr.Stderr)
	}
}

// The surviving pipe keeps the established exit-status contract of both
// commands: exit 0 succeeds everywhere, exit 1 is a successful diff —
// differences found — but a failed merge.
func TestExternalToolFixFileMergePipeKeepsStatusContract(t *testing.T) {
	dir := t.TempDir()
	find := func(program string) Finder {
		return func(candidates []string, prog string) string { return program }
	}
	writeExitTool := func(name string, code int) string {
		return writeFakeTool(t, dir, name, fmt.Sprintf("#!/bin/sh\nexit %d\n", code))
	}
	vars := Vars{Local: "l", Remote: "r", Base: "b", Merged: "m"}
	ctx := context.Background()

	tool, err := ResolveDiff("FileMerge", "", "", find(writeExitTool("opendiff0", 0)))
	if err != nil {
		t.Fatal(err)
	}
	if err := RunDiff(ctx, tool, vars); err != nil {
		t.Errorf("diff exit 0: %v", err)
	}
	tool, err = ResolveMerge("FileMerge", "", "", find(writeExitTool("opendiffm0", 0)))
	if err != nil {
		t.Fatal(err)
	}
	if err := RunMerge(ctx, tool, vars); err != nil {
		t.Errorf("merge exit 0: %v", err)
	}

	tool, err = ResolveDiff("FileMerge", "", "", find(writeExitTool("opendiff1", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if err := RunDiff(ctx, tool, vars); err != nil {
		t.Errorf("diff exit 1 must stay a successful diff: %v", err)
	}
	tool, err = ResolveMerge("FileMerge", "", "", find(writeExitTool("opendiffm1", 1)))
	if err != nil {
		t.Fatal(err)
	}
	err = RunMerge(ctx, tool, vars)
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode != 1 {
		t.Errorf("merge exit 1 = %v, want *ExitError with code 1", err)
	}
}

// Everything opendiff writes to its standard output still flows through the
// pipe to the command's own standard output, unchanged: the status recovery
// happens on a file descriptor of its own, never in the data stream.
func TestExternalToolFixFileMergePipePassesOutputThrough(t *testing.T) {
	dir := t.TempDir()
	payload := "opendiff output line one\nopendiff output line two\n"
	program := writeFakeTool(t, dir, "opendiff", "#!/bin/sh\nprintf '%s\\n%s\\n' 'opendiff output line one' 'opendiff output line two'\nexit 0\n")
	find := func(candidates []string, prog string) string { return program }

	for _, resolve := range []struct {
		name string
		tool func() (Tool, error)
	}{
		{"diff", func() (Tool, error) { return ResolveDiff("FileMerge", "", "", find) }},
		{"merge", func() (Tool, error) { return ResolveMerge("FileMerge", "", "", find) }},
	} {
		tool, err := resolve.tool()
		if err != nil {
			t.Fatal(err)
		}
		// The command is the one /bin/sh -c receives; run it the same way to
		// observe its standard output, which RunDiff deliberately does not
		// return to its caller.
		cmd := exec.Command("/bin/sh", "-c", tool.Command)
		cmd.Env = toolEnv(Vars{Local: "l", Remote: "r", Base: "b", Merged: "m"})
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s command: %v", resolve.name, err)
		}
		if string(out) != payload {
			t.Errorf("%s command stdout = %q, want the opendiff output %q verbatim", resolve.name, out, payload)
		}
	}
}
