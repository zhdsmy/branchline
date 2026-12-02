//go:build !unix

package sshconfig

import (
	"os/exec"
	"time"
)

// configureResolveCancel bounds the wait for the pipes of a canceled ssh -G
// command; without process groups there is no way to reach Match exec children.
func configureResolveCancel(cmd *exec.Cmd) {
	cmd.WaitDelay = 2 * time.Second
}
