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

// scaledWindowSize 把"逻辑尺寸"换算成当前系统 DPI 下的物理像素，
// 并按工作区留出余量。
//
// 背景：CreateWindowEx 收的是**物理像素**。系统缩放 300% 时，
// 直接传 1010x760 会得到 337x253 逻辑尺寸——窗口小得几乎没法用。
func scaledWindowSize(logicalW, logicalH int) (uint, uint) {
	user32 := syscall.NewLazyDLL("user32.dll")
	getDpi := user32.NewProc("GetDpiForSystem")
	getWorkArea := user32.NewProc("SystemParametersInfoW")

	dpi := uintptr(96)
	if v, _, _ := getDpi.Call(); v > 0 {
		dpi = v
	}
	scale := float64(dpi) / 96.0

	w := int(float64(logicalW) * scale)
	h := int(float64(logicalH) * scale)

	// 工作区（不含任务栏），最多占 92%，避免在 300% 缩放下超出屏幕
	var rect struct {
		Left, Top, Right, Bottom int32
	}
	const spiGetWorkArea = 0x0030
	if ok, _, _ := getWorkArea.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&rect)), 0); ok != 0 {
		aw := int(rect.Right - rect.Left)
		ah := int(rect.Bottom - rect.Top)
		if aw > 0 && w > aw*92/100 {
			w = aw * 92 / 100
		}
		if ah > 0 && h > ah*92/100 {
			h = ah * 92 / 100
		}
	}
	if w < 640 {
		w = 640
	}
	if h < 480 {
		h = 480
	}
	return uint(w), uint(h)
}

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

// resizeWindowHeight 保持宽度/左上角不变，改窗口高度（物理像素）
func resizeWindowHeight(hwnd unsafe.Pointer, height int) {
	user32 := syscall.NewLazyDLL("user32.dll")
	getWindowRect := user32.NewProc("GetWindowRect")
	setWindowPos := user32.NewProc("SetWindowPos")
	var r struct{ Left, Top, Right, Bottom int32 }
	if ok, _, _ := getWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&r))); ok == 0 {
		return
	}
	w := int(r.Right - r.Left)
	const swpNoZOrder = 0x0004
	const swpNoActivate = 0x0010
	setWindowPos.Call(uintptr(hwnd), 0, uintptr(r.Left), uintptr(r.Top),
		uintptr(w), uintptr(height), swpNoZOrder|swpNoActivate)
}
