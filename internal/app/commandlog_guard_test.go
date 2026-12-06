package app

import (
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// requireCommandLogComplete fails when l dropped records. A CommandLog holds
// at most git.MaxLoggedCommands entries and counts what does not fit instead
// of keeping it, so a test asserting from the log — above all one proving a
// command never ran — reads a prefix of what really happened once anything
// dropped, and the assertion proves nothing.
func requireCommandLogComplete(t *testing.T, l *git.CommandLog) {
	t.Helper()
	if _, dropped := l.Snapshot(); dropped > 0 {
		t.Fatalf("the command log dropped %d record(s) past the %d-entry cap: assertions about what did not run are unreliable because the dropped commands are invisible", dropped, git.MaxLoggedCommands)
	}
}
