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

// setWindowIcon 给窗口挂图标。
//
// 注意尺寸：Windows 的窗口图标分 small（标题栏，16px @96dpi）与 big（任务栏 / Alt-Tab，
// 32px @96dpi）。高 DPI 下必须按比例取更大一档（48/64），否则系统会把 32px 拉伸放大，
// 看起来就是"糊的 16×16"。这里按窗口 DPI 算出真实像素尺寸再 LoadImage。
func setWindowIcon(hwnd unsafe.Pointer, icoPath string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	loadImage := user32.NewProc("LoadImageW")
	sendMessage := user32.NewProc("SendMessageW")
	getDpi := user32.NewProc("GetDpiForWindow")

	dpi := uintptr(96)
	if r, _, _ := getDpi.Call(uintptr(hwnd)); r > 0 {
		dpi = r
	}
	scaled := func(base int) uintptr { return uintptr(base) * dpi / 96 }

	const (
		IMAGE_ICON      = 1
		LR_LOADFROMFILE = 0x00000010
		WM_SETICON      = 0x0080
		ICON_SMALL      = 0
		ICON_BIG        = 1
	)
	path, _ := syscall.UTF16PtrFromString(icoPath)
	load := func(px uintptr) uintptr {
		h, _, _ := loadImage.Call(0, uintptr(unsafe.Pointer(path)), IMAGE_ICON, px, px, LR_LOADFROMFILE)
		return h
	}
	if small := load(scaled(16)); small != 0 {
		sendMessage.Call(uintptr(hwnd), WM_SETICON, ICON_SMALL, small)
	}
	if big := load(scaled(32)); big != 0 {
		sendMessage.Call(uintptr(hwnd), WM_SETICON, ICON_BIG, big)
	}
}
