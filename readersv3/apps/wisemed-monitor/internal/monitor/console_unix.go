//go:build !windows

package monitor

import "os/exec"

func hideConsole(cmd *exec.Cmd) {}
