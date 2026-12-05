//go:build !windows

package scrcpy

import "os/exec"

func setupHidden(cmd *exec.Cmd) {}
