//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hideChildWindow 让子进程不弹黑色控制台窗口（clip.exe 复制命令时用）。
// ⚠️ 「打开命令行」**绝不能**走这里 —— 那就等于没打开。
func hideChildWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= 0x08000000 // CREATE_NO_WINDOW
}
