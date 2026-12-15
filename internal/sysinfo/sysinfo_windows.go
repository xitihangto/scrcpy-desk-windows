// Package sysinfo 1 号卡「系统信息」要显示的两项静态信息（2026-12-15 与 mac 对齐）。
//
// ⚠️ **全程只读本机、零开销、不起任何外部进程**：
//   - 用户明确否掉了「起外部命令查系统」这条路（powershell 太吃性能、不是完全安全）；
//   - ⛔ 更不能用「手写原生结构体 + unsafe.Pointer」那套 —— 上一版查 USB 总线就是这么写的，
//     **拔线直接闪退**（进程直接死，recover 接不住；Windows 无控制台连日志都查不到）。
//     所以这里只调**纯整型参数、纯整型返回值**的 API（GetDeviceCaps），
//     以及 x/sys 官方封装的注册表读取，**不定义任何原生结构体**。
package sysinfo

import (
	"fmt"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

var (
	gdi32          = syscall.NewLazyDLL("gdi32.dll")
	procGetDC      = gdi32.NewProc("GetDC")
	procReleaseDC  = gdi32.NewProc("ReleaseDC")
	procGetDevCaps = gdi32.NewProc("GetDeviceCaps")
)

const (
	horzres  = 8   // HORZRES
	vertres  = 10  // VERTRES
	vrefresh = 116 // VREFRESH
)

// OSVersion 系统版本，例如 `Windows 11 24H2 26100`。
//
// ⚠️ 注册表里的 ProductName 在 Windows 11 上仍然写着 "Windows 10"（微软一直没改），
// 所以要用 CurrentBuild 判断：build ≥ 22000 才是 Windows 11。
// 读不到就只给一个「Windows」，绝不编造版本号。
func OSVersion() string {
	name := "Windows"
	build := ""
	display := ""
	k, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err == nil {
		defer k.Close()
		if v, _, e := k.GetStringValue("CurrentBuild"); e == nil {
			build = v
		}
		if v, _, e := k.GetStringValue("DisplayVersion"); e == nil {
			display = v
		}
	}
	// build ≥ 22000 → Windows 11（ProductName 仍写 Windows 10，不能直接用）
	if n := atoi(build); n >= 22000 {
		name = "Windows 11"
	} else if n > 0 {
		name = "Windows 10"
	}
	out := name
	if display != "" {
		out += " " + display
	}
	if build != "" {
		out += " " + build
	}
	return out
}

// Display 主显示器，例如 `显示器 2560×1440 @ 120Hz`。
//
// 用 GetDeviceCaps 拿主显示器的当前分辨率与刷新率 —— 全部是整型调用，无结构体。
// 刷新率读不到（0）就不显示后半段。
func Display() string {
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return "显示器 读取失败"
	}
	defer procReleaseDC.Call(0, hdc)
	w, _, _ := procGetDevCaps.Call(hdc, horzres)
	h, _, _ := procGetDevCaps.Call(hdc, vertres)
	hz, _, _ := procGetDevCaps.Call(hdc, vrefresh)
	if w == 0 || h == 0 {
		return "显示器 读取失败"
	}
	if hz > 1 {
		return fmt.Sprintf("显示器 %d×%d @ %dHz", w, h, hz)
	}
	return fmt.Sprintf("显示器 %d×%d", w, h)
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
