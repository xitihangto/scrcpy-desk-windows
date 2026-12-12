package netprobe

import "time"

// SlowScanSeconds 【调试】期望整段扫描大约花这么多秒（0 = 不启用）。
// 由 main 的 --slow-scan=N 参数设置；不再用 build tag 另造一个 slow.exe，
// 避免装错版本（踩过坑：装错 exe 导致误判为代码 bug）。
var SlowScanSeconds float64

// demoSlowPerHost 按地址数算出每个地址该等多久（0 表示不启用）
func demoSlowPerHost(hostCount int) time.Duration {
	if SlowScanSeconds <= 0 || hostCount <= 0 {
		return 0
	}
	return time.Duration(SlowScanSeconds / float64(hostCount) * float64(time.Second))
}

func demoSlow(d time.Duration) {
	if d > 0 {
		time.Sleep(d)
	}
}

// slowScanTargetSecForLog 供日志使用
func slowScanTargetSecForLog() float64 { return SlowScanSeconds }
