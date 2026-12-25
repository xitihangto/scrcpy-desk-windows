package main

import (
	"os"
	"strings"
	"time"

	"scrcpydesk/internal/adb"
)

// —— VPN 干扰局域网探测提示（2026-12-24 用户定；2026-12-25 加「使用USB」出口）——
//
// 真实局域网某个 /24 被判定为僵尸网段（命中 > 阈值）→ 弹窗提示并冻结全部流程。
// 弹窗两个按钮：
//   · 「使用USB」：仅本次运行切换为仅 USB 模式（关闭全部 WiFi 相关功能），不落盘、关闭 App 即恢复；
//   · 「关闭程序」：替用户走正常关闭流程退出，不留后台。
//
// ⛔ 冻结期间不弹其他弹窗、不跑扫描/自愈。
// ⛔ 仅限真实局域网（netprobe.LocalIPv4s 返回的网卡 /24）触发。

// triggerVpnWarn 真实局域网被僵尸网络影响 → 弹 VPN 提示并冻结全部流程。
// 任一阶段（预热 / 重新探测 / 轮询网段扫描）判定命中 > ZombieThreshold 时调用。
func (m *Model) triggerVpnWarn(prefix string, hits int) {
	m.mu.Lock()
	if m.vpnWarnActive || m.usbOnly {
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

// isUsbOnly 是否处于本次运行的仅 USB 模式（内部短锁，任意 goroutine 可调）。
func (m *Model) isUsbOnly() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.usbOnly
}

// useUSBOnly 用户点「使用USB」：解除冻结，本次运行切换为仅 USB 模式。
// 立即踢出所有 WiFi 设备与无线状态、停掉所有 WiFi 相关功能；仅内存有效，关闭 App 即释放。
func (m *Model) useUSBOnly() {
	m.mu.Lock()
	if !m.vpnWarnActive || m.vpnWarnClosing {
		m.mu.Unlock()
		return
	}
	m.vpnWarnActive = false
	m.vpnWarnClosing = false
	m.usbOnly = true
	m.paused = false
	m.linkMode = "usb"
	m.linkTip = ""
	m.zombiePrefixes = map[string]bool{}
	m.pendingUSBWifiAttempts = nil

	// 复位扫描进度/探测状态（弹窗可能打断在预热或轮询扫描中）
	m.scan = ScanState{}
	m.scanStage = ""
	m.redetecting = false
	m.progressFilling = false
	m.showFinishing = false
	m.displayTickerOn = false
	m.scanFound = 0
	m.scanDeviceCount = 0
	m.scanShownCount = 0
	m.shownTickerOn = false
	m.shownTextLocked = false
	m.rawScanned = 0
	m.scanShown = 0
	m.scanTotalUI = 0
	m.scanStartAt = time.Time{}
	m.scanEpoch++
	m.lastPollScanSig = ""
	m.pollScanInFlight = false
	m.pendingIdentify = map[string]bool{}

	// 清空尚未处理的轮询扫描队列（丢弃旧 WiFi 扫描遗留任务）
	for {
		select {
		case <-m.pollScanQueue:
		default:
			goto queueDrained
		}
	}
queueDrained:

	// 记录并踢出所有非 USB 的无线连接；设备列表只保留 USB
	var disconnect []string
	kept := make([]adb.Device, 0, len(m.devices))
	for _, d := range m.devices {
		if d.IsUSB {
			kept = append(kept, d)
			continue
		}
		if d.Online() {
			disconnect = append(disconnect, d.Serial)
		}
	}
	removedRows := 0
	for key, st := range m.presence {
		if st == nil {
			continue
		}
		if !st.HasUSB {
			delete(m.presence, key)
			removedRows++
			continue
		}
		st.HasWifi = false
		st.WifiDropPending = false
		st.WifiFresh = false
		st.WifiProbeTried = false
		st.LastIP = ""
	}
	// 地址→SN 映射也清掉（无线地址都带冒号），避免残留 WiFi 身份
	for k := range m.serialAlias {
		if strings.Contains(k, ":") {
			delete(m.serialAlias, k)
		}
	}
	// 当前选中/已选如果不在保留的 USB 设备上，一并清空
	activeOK := false
	if m.active != "" {
		for _, d := range kept {
			if d.Serial == m.active {
				activeOK = true
				break
			}
		}
	}
	if !activeOK {
		m.active = ""
		m.userPicked = ""
		for _, st := range m.presence {
			if st != nil {
				st.IsPicked = false
			}
		}
	}
	m.devices = kept
	m.merged = m.buildMerged(kept)
	m.mu.Unlock()

	for _, a := range disconnect {
		addr := a
		go func() {
			m.adb.Disconnect(addr)
			m.debugf("[VPN] 已断开无线连接 %s", addr)
		}()
	}
	m.logf("🔌 已切换为仅 USB 模式：本次运行关闭所有 WiFi 相关的功能，请用数据线连接手机")
	m.debugf("[VPN] 用户点「使用USB」→ 进入本次运行仅 USB 模式（不落盘、重启恢复；踢出 WiFi 行 %d 个，断开无线连接 %d 个）",
		removedRows, len(disconnect))
	m.flush()
	// 立即刷新一次纯 USB 设备列表，不用等 2 秒轮询
	go m.refreshDevices(false)
}

// ackVpnWarn 用户点「关闭程序」：替用户走正常关闭流程。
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
	m.debugf("[VPN] 用户点「关闭程序」→ 替用户正常关闭 App")
	if requestCloseMainWindow(hwnd) {
		return
	}
	go func() {
		m.Shutdown()
		os.Exit(0)
	}()
}
