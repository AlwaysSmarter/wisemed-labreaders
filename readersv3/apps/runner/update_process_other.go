//go:build !windows

package runner

import (
	"os/exec"
	"syscall"
)

func configureUpdateProcess(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
