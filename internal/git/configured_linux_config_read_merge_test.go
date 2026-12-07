package git_test

// Both merged configuration read matrices on a configured Linux SSH host
// (sshlab): the filter matrix and the CommitBoxConfig matrix run their
// HOME-independent cases against the server's git, whose version differs
// from this machine's — the cases never ask git for anything a Git 2.25
// does not know. Without a configured host the test skips as every
// TestConfiguredLinux* does.

import (
	"testing"

	"github.com/zhdsmy/branchline/internal/sshtest"
)

func TestConfiguredLinuxConfigReadMerge(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	t.Run("FilterMerge", func(t *testing.T) {
		runFilterMergeMatrix(t, serverFilterMergeOps(srv))
	})
	t.Run("CommitBox", func(t *testing.T) {
		runCommitBoxMatrix(t, serverCommitBoxOps(srv))
	})
}
