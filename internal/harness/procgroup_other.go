//go:build !unix

package harness

import "os/exec"

// setProcessGroup is a no-op on platforms without POSIX process groups; the
// exec.CommandContext default cancel (kill the direct child) plus cmd.WaitDelay
// still apply.
func setProcessGroup(cmd *exec.Cmd) {}
