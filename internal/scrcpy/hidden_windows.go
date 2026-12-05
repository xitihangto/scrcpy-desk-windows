//go:build windows

package scrcpy

import "os/exec"

// scrcpy.exe 是 GUI 子系统程序，本身不会弹控制台；
// 千万不能加 HideWindow / CREATE_NO_WINDOW —— 那会让它创建的第一个窗口
// （也就是投屏窗口）以 SW_HIDE 出现，表现为"投屏中但没有窗口"。
func setupHidden(cmd *exec.Cmd) {}
