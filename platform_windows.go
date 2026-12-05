//go:build windows

package main

import (
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

func joinPath(parts ...string) string { return filepath.Join(parts...) }

func openFile(path string) { _ = exec.Command("explorer", path).Start() }

func openURL(url string) { _ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start() }

// setWindowIcon 用 Win32 消息给窗口挂上 ico（go-webview2 不直接暴露这个能力）
func setWindowIcon(hwnd unsafe.Pointer, icoPath string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	loadImage := user32.NewProc("LoadImageW")
	sendMessage := user32.NewProc("SendMessageW")
	toUTF16 := func(s string) *uint16 {
		p, _ := syscall.UTF16PtrFromString(s)
		return p
	}
	const (
		IMAGE_ICON      = 1
		LR_LOADFROMFILE = 0x00000010
		LR_DEFAULTSIZE  = 0x00000040
		WM_SETICON      = 0x0080
		ICON_SMALL      = 0
		ICON_BIG        = 1
	)
	ptr, _, _ := loadImage.Call(0, uintptr(unsafe.Pointer(toUTF16(icoPath))), IMAGE_ICON, 0, 0, LR_LOADFROMFILE|LR_DEFAULTSIZE)
	if ptr == 0 {
		return
	}
	sendMessage.Call(uintptr(hwnd), WM_SETICON, ICON_BIG, ptr)
	sendMessage.Call(uintptr(hwnd), WM_SETICON, ICON_SMALL, ptr)
}
