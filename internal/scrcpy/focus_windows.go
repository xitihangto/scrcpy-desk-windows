//go:build windows

package scrcpy

import "syscall"

var procAllowSetForegroundWindow = syscall.NewLazyDLL("user32.dll").NewProc("AllowSetForegroundWindow")

// allowChildForeground 把切换前台的许可授予子进程（scrcpy）。
//
// Windows 的前台锁默认只允许当前前台进程及其子进程切到前台。父 App 主动
// 调一次 AllowSetForegroundWindow(child pid)，scrcpy 自己 ShowWindow /
// SDL_RaiseWindow 时即可自然接管前台 —— 父 App 不需要轮询窗口，也不需要
// 用 SetForegroundWindow 硬抬，和 mac 端 NSApp.deactivate 的语义一致。
func allowChildForeground(pid int) {
	if pid <= 0 {
		return
	}
	procAllowSetForegroundWindow.Call(uintptr(uint32(pid)))
}
