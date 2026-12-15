// Package sysinfo 1 号卡「系统信息」要显示的两项静态信息（2026-12-15 与 mac 对齐）。
//
// ⚠️ **全程只读本机、零开销、不起任何外部进程**：
//   - 用户明确否掉了「起外部命令查系统」这条路（powershell 太吃性能、不是完全安全）；
//   - ⛔ 更不能用「手写原生结构体 + unsafe.Pointer」那套 —— 上一版查 USB 总线就是这么写的，
//     **拔线直接闪退**（进程直接死，recover 接不住；Windows 无控制台连日志都查不到）。
//
// ⛔ 2026-12-15 真机闪退后的加码约束：**不碰任何带句柄的 GDI API**。
// 上一版用 `GetDC(0)` + `GetDeviceCaps` 取分辨率与刷新率 —— 要申请/释放 DC 句柄，
// 是这轮唯一新增的原生调用，而 17:31 那版正是一启动就死（日志停在 `[启动] 参数=…`，
// 之后连轮询都没有）。现在只用 **纯整型参数、纯整型返回值、零句柄** 的
// `GetSystemMetrics`，刷新率拿不到就不显示，绝不为了一个数字去碰 GDI。
//
// 另外：两项都是静态信息，**整个进程只算一次**（sync.Once），之后直接读缓存；
// 并且全程 recover —— 任何异常都退化成安全文案，绝不让 1 号卡把进程带走。
package sysinfo

import (
	"fmt"
	"sync"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
)

const (
	smCXScreen = 0 // SM_CXSCREEN：主显示器宽度（物理像素）
	smCYScreen = 1 // SM_CYSCREEN：主显示器高度（物理像素）
)

var (
	osOnce      sync.Once
	osCached    string
	displayOnce sync.Once
	displayCach string
)

// OSVersion 系统版本，例如 `Windows 11 24H2 26100`。
//
// ⚠️ 注册表里的 ProductName 在 Windows 11 上仍然写着 "Windows 10"（微软一直没改），
// 所以要用 CurrentBuild 判断：build ≥ 22000 才是 Windows 11。
// 读不到就只给一个「Windows」，绝不编造版本号。
func OSVersion() string {
	osOnce.Do(func() { osCached = safeOSVersion() })
	return osCached
}

func safeOSVersion() (out string) {
	out = "Windows"
	defer func() {
		if r := recover(); r != nil {
			out = "Windows"
		}
	}()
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
	out = name
	if display != "" {
		out += " " + display
	}
	if build != "" {
		out += " " + build
	}
	return out
}

// Display 主显示器，例如 `显示器 2560×1440`。
//
// 只用 `GetSystemMetrics`：纯整型进、纯整型出，**不申请任何句柄**。
// 刷新率需要 GDI 的 DC 才能拿到 —— 2026-12-15 真机闪退后决定不再碰，缺这一项。
func Display() string {
	displayOnce.Do(func() { displayCach = safeDisplay() })
	return displayCach
}

func safeDisplay() (out string) {
	out = "显示器 读取失败"
	defer func() {
		if r := recover(); r != nil {
			out = "显示器 读取失败"
		}
	}()
	w, _, _ := procGetSystemMetrics.Call(smCXScreen)
	h, _, _ := procGetSystemMetrics.Call(smCYScreen)
	if w == 0 || h == 0 {
		return out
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
