//go:build e2e && linux

package e2e

import "syscall"

// sysProcAttr makes the kernel kill a child process when the test binary
// dies, so that a test timeout leaves no etcd or kube-apiserver behind.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
