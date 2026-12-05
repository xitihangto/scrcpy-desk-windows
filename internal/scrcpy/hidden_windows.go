//go:build windows

package scrcpy

import (
	"os/exec"
	"syscall"
)

// 只加 CREATE_NO_WINDOW：scrcpy.exe 是控制台子系统，不加会弹黑框；
// 但绝不能用 HideWindow/STARTF_USESHOWWINDOW(SW_HIDE) —— 那会把它的第一个窗口
// （投屏窗口）以隐藏状态创建，表现为"投屏中却没有窗口"。
func setupHidden(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}
