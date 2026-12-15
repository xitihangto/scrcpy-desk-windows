// Package sysinfo 1 号卡「系统信息」要显示的静态信息（2026-12-15 与 mac 对齐）。
//
// ⚠️ **全程只读本机、零开销、不起任何外部进程**：
//   - 用户明确否掉了「起外部命令查系统」这条路（powershell 太吃性能、不是完全安全）；
//   - ⛔ 更不能用「手写原生结构体 + unsafe.Pointer」那套 —— 上一版查 USB 总线就是这么写的，
//     **拔线直接闪退**（进程直接死，recover 接不住；Windows 无控制台连日志都查不到）。
//
// ⛔ 2026-12-15 真机闪退后的加码约束：**不碰任何带句柄的 GDI API**。
// 上一版用 `GetDC(0)` + `GetDeviceCaps` 取分辨率与刷新率 —— 要申请/释放 DC 句柄，
// 是那轮唯一新增的原生调用，而 17:31 那版正是一启动就死（日志停在 `[启动] 参数=…`，
// 之后连轮询都没有）。
//
// ⛔ 2026-12-15 用户定：第四行已从「显示器分辨率」改成「当前已连接设备数量」，
// 分辨率 / 刷新率相关代码**整块删除**（含 user32 / GetSystemMetrics / fmt），不留残留。
// 现在这个包只剩「读注册表拿系统版本」一件事。
package sysinfo

import (
	"sync"

	"golang.org/x/sys/windows/registry"
)

var (
	osOnce   sync.Once
	osCached string
)

// OSVersion 系统版本，例如 `Windows 11 24H2 26100`。
//
// ⚠️ 注册表里的 ProductName 在 Windows 11 上仍然写着 "Windows 10"（微软一直没改），
// 所以要用 CurrentBuild 判断：build ≥ 22000 才是 Windows 11。
// 读不到就只给一个「Windows」，绝不编造版本号。
//
// 静态信息，**整个进程只算一次**（sync.Once），之后直接读缓存；全程 recover，
// 任何异常都退化成安全文案，绝不让 1 号卡把进程带走。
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
