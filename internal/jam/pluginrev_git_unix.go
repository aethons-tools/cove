//go:build unix

package jam

import (
	"os/exec"
	"syscall"
)

// gitInOwnGroup puts git in its own process group and makes cancellation (the
// timeout) kill the whole group, so git's transport children can't outlive it.
func gitInOwnGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
