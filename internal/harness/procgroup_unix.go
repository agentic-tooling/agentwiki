//go:build unix

package harness

import (
	"os/exec"
	"syscall"
)

// setProcessGroup puts the child in its own process group and, on context
// cancel, SIGKILLs the entire group (negative pgid) rather than just the direct
// child. `claude` is a Node app that spawns grandchildren (MCP servers,
// subprocesses); killing only the direct child would orphan them.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// With Setpgid the child's pgid equals its pid, so -pid is the group.
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			// Fall back to killing just the direct child if the group is gone.
			return cmd.Process.Kill()
		}
		return nil
	}
}
