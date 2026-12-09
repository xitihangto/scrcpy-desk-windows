package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"scrcpydesk/internal/adb"
	"scrcpydesk/internal/netprobe"
	"scrcpydesk/internal/scrcpy"
	"scrcpydesk/internal/store"
)

// ---------- 无线连接 ----------

func (m *Model) connectWireless() {
	m.mu.Lock()
	rec := m.record
	busy, running := m.busy, m.running
	m.mu.Unlock()
	if running || busy || rec == nil {
		return
	}
	m.setBusy(true)
	defer m.setBusy(false)

	addr := fmt.Sprintf("%s:%d", rec.IP, rec.Port)
	m.logf("正在连接 %s …", addr)
	if m.adb.Connect(addr) {
		m.setHint("已连接 · "+addr, "ok")
		m.logf("✅ 已连接 %s", addr)
	} else {
		// 一次失败后重启 adb server 再试（治 server 卡死），但投屏中绝不这么做
		m.logf("连接失败，重启 adb server 后重试")
		m.adb.KillServer()
		if m.adb.Connect(addr) {
			m.setHint("已连接 · "+addr, "ok")
			m.logf("✅ 重启 adb 后连上 %s", addr)
		} else {
			m.setHint("连不上 "+addr+"：确认手机解锁、和电脑在同一 Wi-Fi", "bad")
			m.logf("❌ 仍连不上 %s", addr)
		}
	}
	m.refreshDevices(false)
	m.flush()
}

func (m *Model) disconnectWireless() {
	m.mu.Lock()
	busy, running := m.busy, m.running
	rec := m.record
	m.mu.Unlock()
	if busy || running || rec == nil {
		return
	}
	m.setBusy(true)
	defer m.setBusy(false)
	addr := fmt.Sprintf("%s:%d", rec.IP, rec.Port)
	m.adb.Disconnect(addr)
	m.logf("已断开 %s", addr)
	m.setHint("已断开，点「连接」可重连", "warn")
	m.refreshDevices(false)
	m.flush()
}

// ---------- 插线自动探测 ----------

func (m *Model) autoUSBCheck() {
	m.mu.Lock()
	busy, running := m.busy, m.running
	var usb *adb.Device
	for i := range m.devices {
		if m.devices[i].IsUSB && m.devices[i].Online() {
			usb = &m.devices[i]
			break
		}
	}
	hasWifi := false
	for _, d := range m.devices {
		if !d.IsUSB && d.Online() {
			hasWifi = true
			break
		}
	}
	m.mu.Unlock()
	// 投屏中 / 忙 / 已有无线连接时不折腾（adb tcpip 会让 adbd 重启，掐断投屏）
	if usb == nil || busy || running || hasWifi {
		return
	}
	m.detectUSBFor(usb.Serial)
}

// detectUSB 是按钮入口
func (m *Model) detectUSB() {
	m.mu.Lock()
	var serial string
	for _, d := range m.devices {
		if d.IsUSB && d.Online() {
			serial = d.Serial
			break
		}
	}
	m.mu.Unlock()
	if serial == "" {
		// 资源管理器能看到手机、adb 却看不到 —— 常见于 adb server 起得太早或驱动没装好。
		// 先重启一次 server 再试；仍失败就把系统侧的设备状态写进日志，方便定位。
		m.logf("adb 里没有 USB 设备，重启 adb server 后重试…")
		m.adb.KillServer()
		time.Sleep(1200 * time.Millisecond)
		m.refreshDevices(false)
		m.mu.Lock()
		for _, d := range m.devices {
			if d.IsUSB && d.Online() {
				serial = d.Serial
				break
			}
		}
		m.mu.Unlock()
		if serial == "" {
			if pnp := adb.PnPStatus(); pnp != "" {
				m.logf("系统侧设备状态：\n%s", pnp)
			} else {
				m.logf("系统侧没找到 Android/HUAWEI 相关设备（可能被其它驱动占用）")
			}
			m.setHint("adb 看不到手机：检查手机上「USB 调试」是否开启并已授权", "warn")
			m.flush()
			return
		}
	}
	m.detectUSBFor(serial)
}

// detectUSBFor：从 USB 设备读 Wi-Fi IP → tcpip → connect → 写记录
func (m *Model) detectUSBFor(serial string) {
	m.mu.Lock()
	if m.busy || m.running {
		m.mu.Unlock()
		return
	}
	m.busy = true
	m.mu.Unlock()
	defer m.setBusy(false)

	m.logf("🔌 检测到 USB 设备 %s，开始探测 IP …", serial)
	ip := m.adb.WifiIPv4(serial)
	if ip == "" {
		m.setHint("读不到手机的 Wi-Fi IP：确认手机连着 Wi-Fi", "warn")
		m.logf("❌ 读取 wlan0 地址失败")
		m.flush()
		return
	}
	m.logf("📝 手机 Wi-Fi IP：%s", ip)

	// 是否和本机同一网段，不同就走有线兜底
	if !m.sameSubnet(ip) {
		m.logf("🔌 手机 %s 与本机不在同一网段 → 走 USB 有线投屏", ip)
		m.setHint("手机与电脑不在同一网段，将走 USB 有线投屏", "warn")
		m.saveRecord(ip, serial)
		m.flush()
		return
	}

	if out, ok := m.adb.TCPIP(serial, 5555); ok {
		m.logf("adb tcpip 5555 → %s", strings.TrimSpace(out))
	} else {
		m.logf("⚠️ adb tcpip 返回异常：%s", strings.TrimSpace(out))
	}
	addr := ip + ":5555"
	time.Sleep(1200 * time.Millisecond)
	if m.adb.Connect(addr) {
		m.setHint("无线已连接，可以拔线了 · "+addr, "ok")
		m.logf("✅ 已切到无线 %s", addr)
	} else {
		m.setHint("切无线失败，可继续用 USB 投屏", "warn")
		m.logf("❌ connect %s 失败", addr)
	}
	m.saveRecord(ip, serial)
	m.refreshDevices(false)
	m.flush()
}

func (m *Model) saveRecord(ip, usbSerial string) {
	rec := store.DeviceRecord{IP: ip, Port: 5555, Source: "usb", SerialUSB: usbSerial,
		Model: m.modelOf(usbSerial)}
	m.mu.Lock()
	m.record = &rec
	m.mu.Unlock()
	m.st.SaveRecord(rec)
	// 顺手把 SN → IP 写进缓存，后续 TCP 设备能凭 IP 认出是谁
	if kd, ok := m.known[usbSerial]; ok {
		kd.LastIP = ip
		m.known[usbSerial] = kd
		m.st.SaveKnown(m.known)
	}
}

func (m *Model) sameSubnet(ip string) bool {
	for _, ifc := range netprobe.LocalIPv4s() {
		if ifc.Prefix == prefixOf(ip) {
			return true
		}
	}
	return false
}

func prefixOf(ip string) string {
	if i := strings.LastIndex(ip, "."); i > 0 {
		return ip[:i]
	}
	return ip
}

// ---------- 局域网扫描 ----------

func (m *Model) scanLAN() {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		m.logf("⏸ 投屏进行中，禁止扫描（会干扰正在用的传输）")
		m.flush()
		return
	}
	if m.scan.Running {
		m.mu.Unlock()
		return
	}
	m.scan = ScanState{Phase: "扫描中 …", Running: true}
	m.scanStage = "scanning"
	m.scanStartAt = time.Now()
	// 进探测态：清空设备列表、禁止 prune/自动重连（与 macOS 一致）
	m.redetecting = true
	m.progressFilling = false
	m.devices = nil
	m.active = ""          // 1 号卡也清空，扫描期间显示默认状态
	m.merged = nil
	m.rawScanned = 0
	m.scanShown = 0
	m.scanStartAt = time.Now()
	m.display75At = time.Time{}
	m.mu.Unlock()
	m.startScanDisplayTicker()
	m.flush()

	ifaces := netprobe.LocalIPv4s()
	if len(ifaces) == 0 {
		m.logf("❌ 没有可扫描的真实局域网网卡")
		m.mu.Lock()
		m.scan = ScanState{Phase: "没有可用的局域网"}
		m.mu.Unlock()
		m.setHint("只找到虚拟网卡（VPN / 虚拟机），没有可用局域网", "warn")
		m.flush()
		return
	}
	if skipped := netprobe.Skipped(); len(skipped) > 0 {
		m.logf("🚫 已忽略虚拟网卡：%s", strings.Join(sortStrings(skipped), ", "))
	}
	ifc := ifaces[0]
	m.logf("🌐 网段：%s.0/24（%s %s）", ifc.Prefix, ifc.Name, ifc.IP)

	port := 5555
	if m.record != nil && m.record.Port != 0 {
		port = m.record.Port
	}
	m.mu.Lock()
	m.scanTotalUI = 254
	m.mu.Unlock()
	// 文案与 macOS 一致：无命中时"扫描 x.x.x.1-254 的 5555 …"，有命中时"发现 N 个 adb 端口，继续扫…"
	m.mu.Lock()
	m.scan.Phase = fmt.Sprintf("扫描 %s.1-254 的 %d …", ifc.Prefix, port)
	m.mu.Unlock()
	m.flush()
	hits := netprobe.Scan(ifc.Prefix, port, func(done, total, found int) {
		m.mu.Lock()
		m.rawScanned = done
		m.scanTotalUI = total
		if found > 0 {
			m.scan.Phase = fmt.Sprintf("发现 %d 个 adb 端口，继续扫…", found)
		}
		m.mu.Unlock()
		m.flush()
	})

	// 先补完进度条（2 秒节奏 + 0.25s 停留），再进入识别阶段
	m.mu.Lock()
	m.scan.Running = false
	m.mu.Unlock()
	m.finishScanProgress()

	// 进度条走完之后，才切到「正在识别 N 台设备」
	var found []string
	if len(hits) > 0 {
		m.mu.Lock()
		m.scan.Phase = fmt.Sprintf("正在识别 %d 台设备", len(hits))
		m.showFinishing = false      // 立刻从「正在结束扫描」切过来
		m.scanStage = "identifying"
		m.mu.Unlock()
		m.flush()
	}
	identifyStart := time.Now()
	for _, h := range hits {
		addr := fmt.Sprintf("%s:%d", h.IP, port)
		m.logf("识别 %s …", addr)
		// 先断开旧 transport：WiFi 已断时 adb server 里可能还留着僵尸连接，
		// 不先断会"连上"旧记录，导致刚断网也能识别出设备
		m.adb.Disconnect(addr)
		// 识别阶段 2 秒足够：局域网内超过 2 秒说明设备不适合投屏，直接放弃
		connected := m.adb.ConnectTimeout(addr, 2*time.Second)
		// 关键：connect 成功不代表真在线（WiFi 刚断时会返回 already connected）。
		// 必须再查 adb devices，确认状态是 device 才算识别成功。
		online := false
		if connected {
			if list, err := m.adb.Devices(); err == nil {
				for _, d := range list {
					if d.Serial == addr && d.Online() {
						online = true
					}
				}
			} else {
			}
		}
		if online {
			meta := m.adb.FetchMetaTimeout(addr, 2*time.Second)
			if meta.SN != "" {
				m.mu.Lock()
				m.known[addr] = store.KnownDevice{Serial: meta.SN, Brand: meta.Brand,
					Model: meta.Model, Market: meta.Market, Android: meta.Android, LastIP: h.IP}
				m.mu.Unlock()
				found = append(found, addr)
				m.logf("→ %s（device）", m.displayName(adb.Device{Serial: addr, State: "device"}))
			}
		} else {
			m.logf("→ 端口未开或已离线")
		}
	}
	m.st.SaveKnown(m.known)

	// 「正在识别 N 台设备」至少停留 1 秒
	if el := time.Since(identifyStart).Seconds(); el < 1.0 {
		time.Sleep(time.Duration((1.0 - el) * float64(time.Second)))
	}
	if len(found) == 0 {
		m.mu.Lock()
		m.scanFound = 0
		m.scan.Phase = "没发现设备"
		m.redetecting = false
		m.progressFilling = false
		m.scanStage = ""
		m.mu.Unlock()
		m.setHint("局域网没扫到设备，请解锁手机", "warn")
		m.logf("探测结束：0 台")
		m.flush()
		return
	}
	m.mu.Lock()
	if len(found) == 1 {
		m.scanFound = 1
		m.active = found[0]
	} else {
		m.scanFound = len(found)
	}
	// 用扫描结果直接构建设备列表（以扫描为准，不依赖 adb 里的残留记录）
	devs := make([]adb.Device, 0, len(found))
	for _, addr := range found {
		devs = append(devs, adb.Device{Serial: addr, State: "device", IsUSB: false})
	}
	m.devices = devs
	m.merged = m.buildMerged(devs)
	m.redetecting = false
	m.progressFilling = false
	m.scanStage = ""
	m.mu.Unlock()
	// 扫描结果为准：不再 refreshDevices，否则 adb 里的残留 transport 会把
	// 刚扫描为空的结果又填回来（"幽灵设备"）。设备列表已由识别阶段写入。
	m.flush()
}

// Shutdown 退出前的清理：停投屏、关 adb server，别在后台留东西
func (m *Model) Shutdown() {
	m.stopOnce.Do(func() { close(m.stopCh) }) // 先停 2 秒轮询，否则它会再拉起 adb
	m.mu.Lock()
	r := m.runner
	m.mu.Unlock()
	if r != nil {
		r.Stop()
	}
	m.logf("开始退出清理：停投屏、关 adb server")
	if _, err := os.Stat(m.adb.Bin); err == nil {
		m.adb.KillServerHard()
	}
	m.logf("已退出：投屏进程与 adb server 均已关闭")
}

func (m *Model) setBusy(v bool) {
	m.mu.Lock()
	m.busy = v
	m.mu.Unlock()
	m.flush()
}

// ---------- 投屏 ----------

func (m *Model) startMirror() {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return
	}
	// 选目标设备（语义与 macOS 版 targetDevice 一致）：
	//   ① active 且当前仍在线 → 用它
	//   ② 否则：第一台在线的无线
	//   ③ 再否则：第一台在线的 USB（兜底）
	//   ④ 都没有：退回上次记录的 IP
	// 关键点：**每次启动都重新校验 active 是否还活着**，
	// 避免"双在线时断开 WiFi，active 还停在旧无线地址"导致投不出画面。
	serial := ""
	activeAlive := false
	for _, d := range m.devices {
		if d.Online() && d.Serial == m.active {
			activeAlive = true
			break
		}
	}
	if activeAlive {
		serial = m.active
	}
	if serial == "" {
		for _, d := range m.devices {
			if d.Online() && !d.IsUSB {
				serial = d.Serial
				break
			}
		}
	}
	if serial == "" {
		for _, d := range m.devices {
			if d.Online() && d.IsUSB {
				serial = d.Serial
				break
			}
		}
	}
	if serial == "" && m.record != nil {
		serial = fmt.Sprintf("%s:%d", m.record.IP, m.record.Port)
	}
	prefs := m.prefs
	m.mu.Unlock()
	if serial == "" {
		m.setHint("没有可用设备：请插线或先探测", "bad")
		m.flush()
		return
	}
	if _, err := os.Stat(m.scrcpyExe); err != nil {
		m.setHint("找不到 bin\\scrcpy.exe，请检查安装是否完整", "bad")
		m.logf("❌ 缺少 %s", m.scrcpyExe)
		m.flush()
		return
	}

	args := []string{"-s", serial}
	if prefs.MaxSize != "0" {
		args = append(args, "-m", prefs.MaxSize)
	}
	args = append(args, "-b", prefs.Bitrate)
	if prefs.FPS != "0" {
		args = append(args, "--max-fps", prefs.FPS)
	}
	if prefs.Codec != "h264" {
		args = append(args, "--video-codec", prefs.Codec)
	}
	if prefs.NoAudio {
		args = append(args, "--no-audio")
	}
	if prefs.Fullscreen {
		args = append(args, "-f")
	}
	if prefs.StayAwake {
		args = append(args, "--stay-awake")
	}
	if prefs.TurnScreenOff {
		args = append(args, "-S")
	}

	isUSB := !strings.Contains(serial, ":")
	env := append(os.Environ(),
		"ADB="+m.adb.Bin,
		"SCRCPY_SERVER_PATH="+m.serverPath(),
		"SCRCPY_ICON_PATH="+m.iconPath(),
	)

	m.mu.Lock()
	m.running = true
	m.usbMir = isUSB
	m.stopReq = false
	m.busy = false
	m.hint = "投屏运行中，关闭投屏窗口即可结束"
	m.hintTone = "accent"
	m.mu.Unlock()
	// 只记录"用户关心"的参数，不打印原始命令行
	paramParts := []string{}
	if m.prefs.MaxSize == "0" {
		paramParts = append(paramParts, "📐 原生分辨率")
	} else {
		paramParts = append(paramParts, "📐 "+m.prefs.MaxSize)
	}
	paramParts = append(paramParts, "📊 "+m.prefs.Bitrate)
	if m.prefs.Codec == "h265" {
		paramParts = append(paramParts, "🎞 H.265")
	} else {
		paramParts = append(paramParts, "🎞 H.264")
	}
	if m.prefs.FPS == "0" {
		paramParts = append(paramParts, "⚡ 不限帧率")
	} else {
		paramParts = append(paramParts, "⚡ "+m.prefs.FPS+"FPS")
	}
	if m.prefs.NoAudio {
		paramParts = append(paramParts, "🔇 静音")
	}
	if m.prefs.Fullscreen {
		paramParts = append(paramParts, "🖥 全屏")
	}
	if m.prefs.StayAwake {
		paramParts = append(paramParts, "☕ 保持唤醒")
	}
	if m.prefs.TurnScreenOff {
		paramParts = append(paramParts, "🌙 启动即熄屏")
	}
	via := "无线"
	if isUSB {
		via = "USB"
	}
	m.logf("🚀 开始投屏（%s %s）", via, serial)
	m.logf("   %s", strings.Join(paramParts, " · "))
	m.flush()

	r, err := scrcpy.Start(m.scrcpyExe, args, env,
		func(line string) {
			if friendly, ok := friendlyScrcpyLine(line); ok {
				m.logf("%s", friendly)
			}
		},
		func(code int) { m.onMirrorExit(code) })
	if err != nil {
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
		m.setHint("启动投屏失败："+err.Error(), "bad")
		m.logf("❌ 启动失败：%v", err)
		m.flush()
		return
	}
	m.mu.Lock()
	m.runner = r
	m.mu.Unlock()
	m.flush()
}

func (m *Model) stopMirror() {
	m.mu.Lock()
	r := m.runner
	m.mu.Unlock()
	if r == nil {
		return
	}
	m.mu.Lock()
	m.stopReq = true
	m.mu.Unlock()
	m.logf("正在停止投屏…")
	r.Stop()
}

func (m *Model) onMirrorExit(code int) {
	m.mu.Lock()
	m.running = false
	m.usbMir = false
	m.runner = nil
	manual := m.stopReq
	m.stopReq = false
	m.mu.Unlock()
	if manual {
		m.logf("已停止投屏")
	} else if code == 0 {
		m.logf("⏹ 投屏已结束")
	} else {
		m.logf("⚠️ 投屏意外中断：设备或链路掉线")
		m.setHint("投屏中断（设备或链路掉线）", "warn")
	}
	m.flush()
	go m.refreshDevices(false)
}

func (m *Model) serverPath() string {
	return joinPath(m.exeDir, "bin", "scrcpy-server")
}

func (m *Model) iconPath() string {
	return joinPath(m.exeDir, "Resources", "icon.png")
}

// ---------- 快捷操作（主窗口内，发送按键给手机） ----------

// commandSerial 选出当前可用于发命令的设备地址（优先无线、其次 USB、最后记录）
func (m *Model) commandSerial() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.devices {
		if d.Online() && !d.IsUSB {
			return d.Serial
		}
	}
	for _, d := range m.devices {
		if d.Online() && d.IsUSB {
			return d.Serial
		}
	}
	if m.record != nil {
		return fmt.Sprintf("%s:%d", m.record.IP, m.record.Port)
	}
	return ""
}

// sendKey 给手机发一个 Android 按键（input keyevent）。
// key: 显示名（如 "返回"），value: keycode。
// 投屏期间安全：只发 shell input，不碰 adb 连接。
func (m *Model) sendKey(key string, value any) {
	serial := m.commandSerial()
	if serial == "" {
		m.logf("⚠️ 快捷键 %s 无可用设备", key)
		return
	}
	code := 0
	switch v := value.(type) {
	case float64:
		code = int(v)
	case string:
		fmt.Sscanf(v, "%d", &code)
	}
	if code == 0 {
		m.logf("⚠️ 快捷键 %s 缺少 keycode", key)
		return
	}
	_ = m.adb.Shell(serial, fmt.Sprintf("input keyevent %d", code), 6*time.Second)
	m.logf("⌨️ %s", key)
}

// toggleRotation 切换手机横竖屏
func (m *Model) toggleRotation() {
	serial := m.commandSerial()
	if serial == "" {
		m.logf("⚠️ 旋转无可用设备")
		return
	}
	cur := strings.TrimSpace(m.adb.Shell(serial, "settings get system user_rotation", 6*time.Second))
	next := "1"
	if cur == "1" {
		next = "0"
	}
	_ = m.adb.Shell(serial, "settings put system user_rotation "+next, 6*time.Second)
	if next == "1" {
		m.logf("🔄 已切横屏")
	} else {
		m.logf("🔄 已切竖屏")
	}
}

// startScanDisplayTicker 显示进度钟：scanShown 平滑追赶 rawScanned（减速曲线），
// 并记录显示值到达 75% 的时刻。
func (m *Model) startScanDisplayTicker() {
	m.mu.Lock()
	if m.displayTickerOn {
		m.mu.Unlock()
		return
	}
	m.displayTickerOn = true
	total := m.scanTotalUI
	if total <= 0 {
		total = 254
	}
	m.scanStartAt = time.Now()
	m.mu.Unlock()

	// 进度条固定 2 秒走完 0→100%（不跟真实扫描进度），尾部减速（easeOut）
	go func() {
		startAt := time.Now()
		for {
			m.mu.Lock()
			if !m.displayTickerOn {
				m.mu.Unlock()
				return
			}
			t := time.Since(startAt).Seconds() / 2.0
			if t > 1 {
				t = 1
			}
			eased := 1 - (1-t)*(1-t)
			v := int(float64(total) * eased)
			if v < 1 {
				v = 1
			}
			if v > total {
				v = total
			}
			m.scanShown = v
			m.scan.Progress = float64(v) / float64(total)
			// 进度条视觉到 75% 立刻切「正在结束扫描」
			if m.display75At.IsZero() && v >= int(float64(total)*0.75) {
				m.display75At = time.Now()
				m.showFinishing = true
			}
			done := t >= 1
			m.mu.Unlock()
			m.flush()
			if done {
				m.mu.Lock()
				m.displayTickerOn = false
				m.mu.Unlock()
				return
			}
			time.Sleep(16 * time.Millisecond)
		}
	}()
}

// finishScanProgress 扫描真结束：剩余进度按"整条 2 秒"的节奏补完（减速），
// 100% 停留 0.25 秒再收起。保证视觉上永远是完整的 2 秒过程。
func (m *Model) finishScanProgress() {
	m.mu.Lock()
	m.displayTickerOn = false
	m.progressFilling = true
	m.scanStage = "finishing"
	total := m.scanTotalUI
	if total <= 0 {
		total = 254
	}
	cur := m.scanShown
	elapsed := time.Since(m.scanStartAt).Seconds()
	m.mu.Unlock()

	// 0.25 秒停留后收尾
	holdThenDone := func() {
		time.Sleep(250 * time.Millisecond)
		m.mu.Lock()
		m.scanShown = total
		m.scan.Progress = 1
		m.mu.Unlock()
		m.flush()
	}

	if cur >= total {
		holdThenDone()
		return
	}

	remainTime := 2.0 - elapsed
	if remainTime < 0.15 {
		remainTime = 0.15
	}
	steps := int(remainTime / (1.0 / 60.0))
	if steps < 6 {
		steps = 6
	}
	for i := 1; i <= steps; i++ {
		f := float64(i) / float64(steps)
		eased := 1 - (1-f)*(1-f)
		v := cur + int(float64(total-cur)*eased)
		m.mu.Lock()
		m.scanShown = v
		m.scan.Progress = float64(v) / float64(total)
		m.mu.Unlock()
		m.flush()
		time.Sleep(time.Second / 60)
	}
	holdThenDone()
}

// friendlyScrcpyLine 从 scrcpy 输出里只提取两条对用户有用的信息，其余一律丢弃。
// （scrcpy 的日志绝大多数是程序员向的，不该出现在用户界面）
func friendlyScrcpyLine(raw string) (string, bool) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return "", false
	}
	// 投屏服务已起来 → 设备名 + Android 版本
	if i := strings.Index(line, "[server] INFO: Device: "); i >= 0 {
		return "✅ 投屏已启动：" + line[i+len("[server] INFO: Device: "):], true
	}
	// 画面尺寸
	if i := strings.Index(line, "INFO: Texture: "); i >= 0 {
		return "📺 画面尺寸 " + line[i+len("INFO: Texture: "):], true
	}
	// 致命错误才提示
	if strings.Contains(line, "ERROR:") {
		return "❌ " + strings.ReplaceAll(line, "ERROR: ", ""), true
	}
	return "", false
}
