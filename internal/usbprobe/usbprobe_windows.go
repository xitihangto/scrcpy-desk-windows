//go:build windows

// Package usbprobe 查询 Windows 当前枚举到的 USB 设备实例 ID，用于总原则 4
// 「USB 总线能看到设备 SN」这一条件的判断。
//
// ⚠️ 历史踩坑（2026-12-15）：
//   - setupapi + 手写 SP_DEVINFO_DATA + unsafe 那版拔线时直接闪退（进程死，recover 接不住）；
//   - PowerShell Get-PnpDevice 版因性能与安全原因被用户否决。
//
// 现在只调用 cfgmgr32 的两个最简列表 API：
//   - CM_Get_Device_ID_List_SizeW：问缓冲区长度（uint32）；
//   - CM_Get_Device_ID_ListW：把当前在场 USB 设备的实例 ID（多字符串）读进 uint16 缓冲区。
//
// 不打开任何设备句柄、不碰 setupapi 设备信息集、不定义原生结构体数组；
// 只传一个对齐的 uint32 与一段 UTF-16 缓冲区，全程 recover，任何异常都按「总线没有」降级。
// 调用频率也受控：只在正常轮询里「adb 名单可见但处于握手/非 device 状态的 USB」才问一次，
// 每个轮询周期每台设备最多一次。
package usbprobe

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// CM_GETIDLIST_FILTER_ENUMERATOR：pszFilter 是枚举器名（"USB"）
	cmGetIDListFilterEnumerator = 0x00000001
	// CM_GETIDLIST_FILTER_PRESENT：只返回当前在场的设备
	cmGetIDListFilterPresent = 0x00000100
)

var (
	cfgmgr32 = windows.NewLazySystemDLL("cfgmgr32.dll")
	procSize = cfgmgr32.NewProc("CM_Get_Device_ID_List_SizeW")
	procList = cfgmgr32.NewProc("CM_Get_Device_ID_ListW")
)

// HasSerial 系统 USB 总线当前是否能查到该 SN（不区分大小写，按子串匹配设备实例 ID）。
//
// 任何异常 / API 不可用都返回 false（保守按「总线不在」处理，走两拍确认）。
func HasSerial(serial string) (found bool) {
	defer func() {
		if recover() != nil {
			found = false
		}
	}()
	serial = strings.TrimSpace(serial)
	if serial == "" || len(serial) > 256 {
		return false
	}
	if err := cfgmgr32.Load(); err != nil {
		return false
	}
	filter, err := windows.UTF16PtrFromString("USB")
	if err != nil {
		return false
	}
	flags := uintptr(cmGetIDListFilterEnumerator | cmGetIDListFilterPresent)

	// ULONG 在 Windows 上恒为 32 位，uint32 对齐即可。
	var length uint32
	r1, _, _ := procSize.Call(
		uintptr(unsafe.Pointer(&length)),
		uintptr(unsafe.Pointer(filter)),
		flags,
	)
	if r1 != 0 || length == 0 || length > 1<<20 {
		return false
	}
	buf := make([]uint16, length)
	r1, _, _ = procList.Call(
		uintptr(unsafe.Pointer(filter)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(length),
		flags,
	)
	if r1 != 0 {
		return false
	}
	target := strings.ToLower(serial)
	for i := 0; i < len(buf); {
		j := i
		for j < len(buf) && buf[j] != 0 {
			j++
		}
		if j == i {
			break // 多字符串结束标记（空串）
		}
		id := strings.ToLower(windows.UTF16ToString(buf[i:j]))
		if strings.Contains(id, target) {
			return true
		}
		i = j + 1
	}
	return false
}
