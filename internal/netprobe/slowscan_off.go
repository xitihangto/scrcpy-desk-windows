//go:build !slowscan

package netprobe

import "time"

// demoSlowPerHost 正常构建：不启用慢扫描
func demoSlowPerHost(hostCount int) time.Duration { return 0 }

// demoSlow 正常构建：什么都不做
func demoSlow(d time.Duration) {}

// slowScanTargetSecForLog 正常构建：0
func slowScanTargetSecForLog() float64 { return 0 }
