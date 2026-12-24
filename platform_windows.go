//go:build windows

package main

import (
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

func joinPath(parts ...string) string { return filepath.Join(parts...) }

// ---- 单实例（与 macOS 对齐：macOS 的 app 天然只能跑一个）----
//
// 用会话级命名互斥量：同一登录会话里只允许一个 ScrcpyDesk 实例。
// 已有实例在跑时不弹任何窗，直接把它的窗口提到前台然后退出。
// 失败（比如 CreateMutex 本身出错）时放行，宁可多开也别让人打不开。
var singleInstanceMutex syscall.Handle

func ensureSingleInstance() bool {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	createMutex := kernel32.NewProc("CreateMutexW")
	const ERROR_ALREADY_EXISTS = 183
	name, _ := syscall.UTF16PtrFromString(`Local\ScrcpyDesk-SingleInstance`)
	h, _, err := createMutex.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return true
	}
	// 句柄要一直留着（进程活着互斥量就存在），所以存到包级变量
	singleInstanceMutex = syscall.Handle(h)
	if errno, ok := err.(syscall.Errno); ok && errno == ERROR_ALREADY_EXISTS {
		bringExistingWindowToFront()
		return false
	}
	return true
}

// bringExistingWindowToFront 找到已有实例的主窗口（标题固定为 "Scrcpy Desk"）：
// 最小化先还原，再提到前台。找不到（比如浏览器兜底模式）就什么都不做。
func bringExistingWindowToFront() {
	user32 := syscall.NewLazyDLL("user32.dll")
	findWindow := user32.NewProc("FindWindowW")
	isIconic := user32.NewProc("IsIconic")
	showWindow := user32.NewProc("ShowWindow")
	setForeground := user32.NewProc("SetForegroundWindow")

	title, _ := syscall.UTF16PtrFromString("Scrcpy Desk")
	hwnd, _, _ := findWindow.Call(0, uintptr(unsafe.Pointer(title)))
	if hwnd == 0 {
		return
	}
	const SW_RESTORE = 9
	if v, _, _ := isIconic.Call(hwnd); v != 0 {
		showWindow.Call(hwnd, SW_RESTORE)
	}
	setForeground.Call(hwnd)
}

func openURL(url string) { _ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start() }

// requestCloseMainWindow 替用户走正常关闭流程：给主窗口发 WM_CLOSE。
// 之后 w.Run() 返回 → main.go 里 model.Shutdown()（停投屏、关 adb server）→ os.Exit(0)。
func requestCloseMainWindow(hwnd unsafe.Pointer) bool {
	if hwnd == nil {
		return false
	}
	user32 := syscall.NewLazyDLL("user32.dll")
	postMessage := user32.NewProc("PostMessageW")
	const WM_CLOSE = 0x0010
	r, _, _ := postMessage.Call(uintptr(hwnd), WM_CLOSE, 0, 0)
	return r != 0
}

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

// resizeContentHeight 保持宽度/左上角不变，按【内容区高度】调整窗口（物理像素）。
// 用 AdjustWindowRectEx 把内容高度换算成总窗口高度，避免和 WebView2 的口径差一个边框。
func resizeContentHeight(hwnd unsafe.Pointer, contentH int) {
	user32 := syscall.NewLazyDLL("user32.dll")
	getWindowRect := user32.NewProc("GetWindowRect")
	getWindowLong := user32.NewProc("GetWindowLongPtrW")
	adjustRect := user32.NewProc("AdjustWindowRectEx")
	setWindowPos := user32.NewProc("SetWindowPos")

	var r struct{ Left, Top, Right, Bottom int32 }
	if ok, _, _ := getWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&r))); ok == 0 {
		return
	}
	w := int(r.Right - r.Left)
	style, _, _ := getWindowLong.Call(uintptr(hwnd), uintptr(0xFFFFFFFFFFFFFFF0))   // GWL_STYLE
	exStyle, _, _ := getWindowLong.Call(uintptr(hwnd), uintptr(0xFFFFFFFFFFFFFFEC)) // GWL_EXSTYLE

	// 只按内容高度换算总高度；宽度保持当前总宽不变（避免每次调用宽度膨胀）
	rc := struct{ Left, Top, Right, Bottom int32 }{0, 0, int32(w), int32(contentH)}
	const menuFalse = 0
	adjustRect.Call(uintptr(unsafe.Pointer(&rc)), style, exStyle, menuFalse)
	totalW := w                       // 宽度原样保留，不重新换算
	totalH := int(rc.Bottom - rc.Top) // 高度按内容高度 + 边框换算

	const swpNoZOrder = 0x0004
	const swpNoActivate = 0x0010
	setWindowPos.Call(uintptr(hwnd), 0, uintptr(r.Left), uintptr(r.Top),
		uintptr(totalW), uintptr(totalH), swpNoZOrder|swpNoActivate)
}

// windowRectPhysical 返回窗口当前物理像素宽高
func windowRectPhysical(hwnd unsafe.Pointer) (int, int) {
	user32 := syscall.NewLazyDLL("user32.dll")
	getWindowRect := user32.NewProc("GetWindowRect")
	var r struct{ Left, Top, Right, Bottom int32 }
	if ok, _, _ := getWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&r))); ok == 0 {
		return 0, 0
	}
	return int(r.Right - r.Left), int(r.Bottom - r.Top)
}

// scaledWindowSizeNoClamp 直接返回物理像素（不做 DPI 换算、不裁剪、不下限）。
// 本机 para 是 HiDPI(物理3840但系统报DPI=96假象)，WebView2 已按真实缩放处理，
// 这里直接把传入值当物理像素使用，得到精确的物理窗口尺寸。
func scaledWindowSizeNoClamp(logicalW, logicalH int) (uint, uint) {
	return uint(logicalW), uint(logicalH)
}

// ---- 最小窗口尺寸限制（拦 WM_GETMINMAXINFO）----
var (
	procSetWindowLongPtr = user32NewProc("SetWindowLongPtrW")
	procCallWindowProc   = user32NewProc("CallWindowProcW")
	minTrackW, minTrackH int32
	oldWndProc           uintptr
	minMaxCb             uintptr       // 保持 callback 引用，防被 GC
	deviceChangeCh       chan struct{} // USB 插拔信号（由 WM_DEVICECHANGE 触发）
)

var (
	user32mu = syscall.NewLazyDLL("user32.dll")
	_        = user32mu
)

func user32NewProc(name string) *syscall.LazyProc {
	return syscall.NewLazyDLL("user32.dll").NewProc(name)
}

// setMinWindowSize 用子类化方式把窗口最小 track size 设为【内容逻辑宽高】换算后的总窗口像素
func setMinWindowSize(hwnd unsafe.Pointer, totalW, totalH int) {
	if totalW <= 0 || totalH <= 0 {
		return
	}
	minTrackW = int32(totalW)
	minTrackH = int32(totalH)
	if deviceChangeCh == nil {
		deviceChangeCh = make(chan struct{}, 1)
	}
	cb := syscall.NewCallback(minMaxInfoProc)
	minMaxCb = cb
	oldProc, _, _ := procSetWindowLongPtr.Call(uintptr(hwnd),
		uintptr(0xFFFFFFFFFFFFFFFC), uintptr(cb))
	oldWndProc = oldProc
}

func minMaxInfoProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	const WM_GETMINMAXINFO = 0x0024
	const WM_DEVICECHANGE = 0x0219
	if msg == WM_DEVICECHANGE {
		// 只在"设备到达/移除"时通知，其他子事件忽略
		// wParam: 0x8000=DBT_DEVICEARRIVAL, 0x8004=DBT_DEVICEREMOVECOMPLETE
		if (wParam == 0x8000 || wParam == 0x8004) && deviceChangeCh != nil {
			select {
			case deviceChangeCh <- struct{}{}:
			default: // 通道满就丢掉，不阻塞窗口消息循环
			}
		}
	}
	if msg == WM_GETMINMAXINFO {
		// MINMAXINFO 结构：ptMinTrackSize 在偏移 24 (x) 和 28 (y)
		p := (*[10]int32)(unsafe.Pointer(lParam))
		if minTrackW > 0 && minTrackH > 0 {
			p[6] = minTrackW // ptMinTrackSize.x
			p[7] = minTrackH // ptMinTrackSize.y
		}
	}
	if oldWndProc != 0 {
		ret, _, _ := procCallWindowProc.Call(oldWndProc, hwnd, msg, wParam, lParam)
		return ret
	}
	return 0
}
