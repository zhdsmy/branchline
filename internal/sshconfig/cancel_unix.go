//go:build unix

package sshconfig

import (
	"os/exec"
	"syscall"
	"time"
)

// configureResolveCancel puts ssh -G in its own process group so canceling
// or timing out stops Match exec children together with ssh, instead of
// leaving them holding the output pipes open.
func configureResolveCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
}
