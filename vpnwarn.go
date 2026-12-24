package main

import "os"

// —— VPN 干扰局域网探测提示（2026-12-24 用户定）——
//
// 真实局域网某个 /24 被判定为僵尸网段（命中 > 阈值）→ 弹窗提示并冻结全部流程，
// 不再自行恢复（逻辑复杂）。点「知道了」由 app 替用户走正常关闭流程退出，不留后台。
//
// ⛔ 冻结是单向、不可逆的：一旦进入只等用户点「知道了」关窗；期间不弹其他弹窗、不跑扫描/自愈。
// ⛔ 仅限真实局域网（netprobe.LocalIPv4s 返回的网卡 /24）触发。

// triggerVpnWarn 真实局域网被僵尸网络影响 → 弹 VPN 提示并冻结全部流程。
// 任一阶段（预热 / 重新探测 / 轮询网段扫描）判定命中 > ZombieThreshold 时调用。
func (m *Model) triggerVpnWarn(prefix string, hits int) {
	m.mu.Lock()
	if m.vpnWarnActive {
		m.mu.Unlock()
		return
	}
	m.vpnWarnActive = true
	m.paused = true // 冻结自动行为：轮询 / 刷新 / 自愈 / 扫描入口都会让路
	if m.zombiePrefixes != nil {
		m.zombiePrefixes[prefix] = true
	}
	// 压掉其他弹窗与倒计时：VPN 弹窗最高优先级
	m.stuckDialogShown = false
	m.stuckCountdown = 0
	m.mu.Unlock()
	m.debugf("[VPN] 真实局域网 %s.0/24 命中 %d/254（疑似 VPN 影响局域网探测）→ 弹窗并冻结全部流程", prefix, hits)
	m.flush()
}

// vpnFrozen 是否已进入 VPN 提示冻结态。可在任意 goroutine 调用（内部短锁）。
func (m *Model) vpnFrozen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.vpnWarnActive
}

// ackVpnWarn 用户点「知道了」：替用户走正常关闭流程。
// 主窗口存在时给 HWND 发 WM_CLOSE → w.Run() 返回 → main.go 里 model.Shutdown() → os.Exit(0)；
// 浏览器兜底模式（--serve）没有窗口，直接走同一套退出清理后退出。
func (m *Model) ackVpnWarn() {
	m.mu.Lock()
	if !m.vpnWarnActive || m.vpnWarnClosing {
		m.mu.Unlock()
		return
	}
	m.vpnWarnClosing = true
	hwnd := m.hwnd
	m.mu.Unlock()
	m.debugf("[VPN] 用户点「知道了」→ 替用户正常关闭 App")
	if requestCloseMainWindow(hwnd) {
		return
	}
	go func() {
		m.Shutdown()
		os.Exit(0)
	}()
}
