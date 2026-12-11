//go:build slowscan

package netprobe

import "time"

// slowScanTargetSec 【调试】期望整段扫描大约花这么多秒。
// 每个地址的延迟由 ScanAll 自己算（目标秒数 ÷ 地址数）。
// 只在 -tags slowscan 时参与编译，正常构建完全不受影响。
const slowScanTargetSec = 6.0

// demoSlowPerHost 按地址数算出每个地址该等多久（0 表示不启用）
func demoSlowPerHost(hostCount int) time.Duration {
	if hostCount <= 0 {
		return 0
	}
	return time.Duration(slowScanTargetSec / float64(hostCount) * float64(time.Second))
}

func demoSlow(d time.Duration) {
	if d > 0 {
		time.Sleep(d)
	}
}

// slowScanTargetSecForLog 供日志使用
func slowScanTargetSecForLog() float64 { return slowScanTargetSec }
