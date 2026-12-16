//go:build !windows

package main

import "os/exec"

// hideChildWindow 非 Windows 平台不需要（仅用于跨平台编译通过）。
func hideChildWindow(cmd *exec.Cmd) {}
