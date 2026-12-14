//go:build windows

package adb

import (
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// 直接问系统：这台手机此刻在不在 USB 总线上。
//
// 用来区分两种「投屏突然断了」：
//   - 总线上也没有 → 线材 / 接口 / 手机 USB 口断了（物理问题）
//   - 总线上还有，但 adb 列表里没了 → adbd 或 adb server 掉了（软件问题）
//
// ⛔ **不能用 powershell 查**（2026-12-14 用户拍板）：powershell 光启动就要 1~2 秒，
// 而判掉线前要当场复核 3 次，叠起来会拖垮 2 秒轮询周期。
// 这里直接调 Windows 原生接口（setupapi.dll），**不启动任何外部进程**，毫秒级返回 ——
// 与 mac 那边问 IOKit 是完全对等的做法。

const (
	digcfPresent    = 0x02 // 只列当前在场的设备
	digcfAllClasses = 0x04 // 不按类 GUID 过滤，由 Enumerator 决定
)

var (
	modSetupapi               = syscall.NewLazyDLL("setupapi.dll")
	procSetupDiGetClassDevsW  = modSetupapi.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceInfo = modSetupapi.NewProc("SetupDiEnumDeviceInfo")
	procSetupDiGetInstanceIdW = modSetupapi.NewProc("SetupDiGetDeviceInstanceIdW")
	procSetupDiDestroyInfoSet = modSetupapi.NewProc("SetupDiDestroyDeviceInfoSet")
	spDevInfoDataSize         = uint32(unsafe.Sizeof(spDevInfoData{}))
	invalidHandleValue        = ^uintptr(0)
)

// spDevInfoData 对应 Win32 的 SP_DEVINFO_DATA。
type spDevInfoData struct {
	cbSize    uint32
	classGuid guid
	devInst   uint32
	reserved  uintptr
}

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

// USBOnBus 按 USB 序列号（通常就是手机的 SN）判断设备是否插在总线上。
// 与 mac 的 `USBProbe.isOnBus(serial:)` 一一对应。
func USBOnBus(serial string) bool {
	if serial == "" {
		return false
	}
	enum, err := syscall.UTF16PtrFromString("USB")
	if err != nil {
		return false
	}
	// Enumerator 传 "USB"：只枚举 USB 设备；DIGCF_PRESENT：只算此刻在场的。
	set, _, _ := procSetupDiGetClassDevsW.Call(
		0, uintptr(unsafe.Pointer(enum)), 0,
		uintptr(digcfPresent|digcfAllClasses))
	if set == invalidHandleValue || set == 0 {
		return false
	}
	defer procSetupDiDestroyInfoSet.Call(set)

	for i := uint32(0); ; i++ {
		var data spDevInfoData
		data.cbSize = spDevInfoDataSize
		r, _, _ := procSetupDiEnumDeviceInfo.Call(set, uintptr(i), uintptr(unsafe.Pointer(&data)))
		if r == 0 { // 枚举结束
			break
		}
		// 实例 ID 形如  USB\VID_12D1&PID_xxxx\FPP0221914004477
		// 最后一段就是 USB 序列号（设备没有 iSerialNumber 时是 & 开头的实例号，匹配不上，天然安全）。
		var buf [512]uint16
		var need uint32
		r, _, _ = procSetupDiGetInstanceIdW.Call(set, uintptr(unsafe.Pointer(&data)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&need)))
		if r == 0 {
			continue
		}
		id := syscall.UTF16ToString(buf[:])
		if idx := strings.LastIndex(id, `\`); idx >= 0 {
			id = id[idx+1:]
		}
		// Windows 的设备 ID 不保证大小写与 adb 报的一致，所以先精确比、再忽略大小写比。
		if id == serial || strings.EqualFold(id, serial) {
			return true
		}
	}
	return false
}

// USBOnBusWithRecheck 判掉线前当场复核：最多问 3 次总线，每次隔 0.3 秒，任何一次「在」都算握手。
//
// ⚠️ 手机**重新枚举 USB 的那一瞬间，设备会短暂从 USB 总线上也消失**，
// 跟真拔线在探测上一模一样，单问一次必然误判。
// 这不是握手时间窗口（不设秒数）：真拔线时三次都不在，照常判掉线，只多花 0.6 秒。
func USBOnBusWithRecheck(serial string) bool {
	for attempt := 1; attempt <= 3; attempt++ {
		if USBOnBus(serial) {
			return true
		}
		if attempt < 3 {
			time.Sleep(300 * time.Millisecond)
		}
	}
	return false
}
