//go:build e2e && !linux

package e2e

import "syscall"

// sysProcAttr returns no attributes: only Linux can kill a child process when
// its parent dies. TestMain stops the processes when the tests end.
func sysProcAttr() *syscall.SysProcAttr { return nil }
