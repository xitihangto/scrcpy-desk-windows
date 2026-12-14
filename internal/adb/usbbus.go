package adb

import (
	"strings"
	"time"
)

// 物理插拔提示用的总线查询（2026-12-14 与 mac 的 USBProbe 对齐）。
//
// ⛔ **绝不用手写原生结构体调 setupapi.dll** —— 2026-12-14 试过，拔线直接闪退
//（进程直接死，Go 的 recover 接不住；Windows 无控制台，日志里也查不到根因）。
// 这里用外部命令：崩不了、最坏情况只是查不到。
//
// ⚠️ **powershell 光启动就要 1~2 秒**，所以这个查询**只给提示用**，绝不参与掉线判定
//（判定必须快，2 秒轮询等不起）。调用方必须异步跑，不能卡轮询。

const timeoutBusQuery = 5 * time.Second

// USBSerialOnBus 查某个 USB 序列号此刻是否在系统总线上。
// 返回值：onBus = 是否在总线上；ok = 这次查询本身是否可信（查不到就当不可信，调用方跳过）。
func USBSerialOnBus(serial string) (onBus bool, ok bool) {
	if serial == "" {
		return false, false
	}
	// Get-PnpDevice 列出当前在场的 USB 设备，取实例 ID（含序列号的那一段）。
	ps := "Get-PnpDevice -PresentOnly -Class USB -ErrorAction SilentlyContinue | " +
		"ForEach-Object { $_.InstanceId }"
	out, err := runCmd(timeoutBusQuery, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	if err != nil || len(out) == 0 {
		return false, false // 查不到 ≠ 不在总线上，别据此乱报
	}
	// 实例 ID 形如 USB\VID_12D1&PID_xxxx\FPP0221914004477，末段是序列号。
	for _, line := range strings.Split(string(out), "\n") {
		id := strings.TrimSpace(line)
		if id == "" {
			continue
		}
		if idx := strings.LastIndex(id, `\`); idx >= 0 {
			id = id[idx+1:]
		}
		// Windows 的设备 ID 不保证大小写与 adb 一致 → 精确比优先，再忽略大小写比。
		if id == serial || strings.EqualFold(id, serial) {
			return true, true
		}
	}
	return false, true
}
