//go:build windows

package adb

import (
	"net"
	"os/exec"
	"syscall"
	"time"
)

// hideWindow 让 adb / scrcpy 子进程不弹出黑色控制台窗口
func hideWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= 0x08000000 // CREATE_NO_WINDOW
}

func dialTimeout(ip string, port int, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("tcp", net.JoinHostPort(ip, itoa(port)), timeout)
}
