//go:build !windows

package tunnel

import "os/exec"

func hideCmdWindow(cmd *exec.Cmd) {}
