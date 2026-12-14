//go:build !windows

package adb

// 非 Windows 平台不提供总线探测（win 包本来就只在 Windows 上跑，这里只是让 mac 上的
// 交叉编译 / go vet 能通过）。
func USBOnBus(serial string) bool { return false }

func USBOnBusWithRecheck(serial string) bool { return false }
