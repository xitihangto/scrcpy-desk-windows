package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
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

// probeNewUSBFn 新插上的 USB 设备探测一次它的 Wi-Fi（读 IP → tcpip → connect）。
// 每台设备只做一次：记录在 usbWifiProbeAt 里，绝不重试、绝不循环。
// nameFor 按 SN 实时取显示名：优先 known 里最新的 market，其次 brand+model。
// 避免"识别 market 之前就把 ABR-AL00 固化下来"。
// nameFor 按 SN 实时取显示名：优先 known 里最新的 market，其次 brand+model。
// 结果会剔除方括号——前端用 [[TV]] / [[PHONE]] 做图标占位，名字里带方括号会被误判。
func (m *Model) nameFor(serial, fallback string) string {
	raw := m.nameForRaw(serial, fallback)
	// 剔除方括号，避免和设备类别的占位符冲突
	return strings.NewReplacer("[", "", "]", "").Replace(raw)
}

func (m *Model) nameForRaw(serial, fallback string) string {
	if kd, ok := m.known[serial]; ok {
		if kd.Market != "" {
			if strings.HasPrefix(strings.ToLower(kd.Market), strings.ToLower(kd.Brand)) {
				return kd.Market
			}
			return strings.TrimSpace(kd.Brand + " " + kd.Market)
		}
		if n := strings.TrimSpace(kd.Brand + " " + kd.Model); n != "" {
			return n
		}
	}
	if fallback == "" {
		return "有一台设备"
	}
	return fallback
}

func (m *Model) probeNewUSBFn() {
	m.mu.Lock()
	if m.busy || m.running {
		m.mu.Unlock()
		return
	}
	if m.presence == nil {
		m.presence = map[string]*DevicePresence{}
	}

	// ① 刷新"总状态"：先把这一轮的 USB / 无线分别收集，再整体更新，才能正确判断 hasWifi 翻转
	usbKeys := map[string]bool{}
	wifiKeys := map[string]bool{}
	wifiIPs := map[string]string{}
	for _, d := range m.devices {
		if !d.Online() {
			continue
		}
		key := m.snOf(d.Serial)
		if d.IsUSB {
			usbKeys[key] = true
		} else {
			wifiKeys[key] = true
			if ip := strings.SplitN(d.Serial, ":", 2)[0]; ip != "" {
				wifiIPs[key] = ip
			}
		}
	}
	oldPresence := map[string]DevicePresence{}
	for k, v := range m.presence {
		oldPresence[k] = *v
	}
	seen := map[string]bool{}
	allowProbe := false
	for key := range usbKeys {
		seen[key] = true
	}
	for key := range wifiKeys {
		seen[key] = true
	}
	for key := range seen {
		st := m.presence[key]
		if st == nil {
			st = &DevicePresence{}
			m.presence[key] = st
		}
		hadWifi := st.HasWifi
		st.HasUSB = usbKeys[key]
		st.HasWifi = wifiKeys[key]
		// 设备参数一次性整块灌进总参数（型号/market/Android/SN/电视标记）
		for _, d := range m.devices {
			if m.snOf(d.Serial) != key {
				continue
			}
			if kd, ok := m.known[key]; ok {
				st.apply(kd, m.displayName(d))
			} else if kd, ok := m.known[d.Serial]; ok {
				st.apply(kd, m.displayName(d))
			} else {
				st.Name = m.displayName(d)
			}
			break
		}
		if ip, ok := wifiIPs[key]; ok {
			st.LastIP = ip
		}
		// 无线掉了（原本有、现在没有）→ 清掉"已探测"标记，允许下一轮重新探测重连
		if hadWifi && !st.HasWifi {
			st.Probed = false
			m.debugf("[USB状态] %s 无线掉线，允许重新探测", key)
		}
		// 值得探测：有 USB、没有绿字、这一轮没探测过
		if st.HasUSB && !st.HasWifi && !st.Probed {
			allowProbe = true
		}
	}
	// 拔掉的设备清空状态（插回来重新判断）
	for key := range m.presence {
		if !seen[key] {
			delete(m.presence, key)
		}
	}
	// 找一台可以探测的 USB 设备
	target := ""
	if allowProbe {
		for _, d := range m.devices {
			if !d.IsUSB || !d.Online() {
				continue
			}
			key := m.snOf(d.Serial)
			st := m.presence[key]
			if st != nil && st.HasUSB && !st.HasWifi && !st.Probed {
				target = d.Serial
				break
			}
		}
	}
	var notices []string
	for key, old := range oldPresence {
		if now, ok := m.presence[key]; !ok || now == nil {
			notices = append(notices, "📴 "+m.nameFor(key, old.Name)+" 掉线了")
			continue
		} else if old.HasWifi && !now.HasWifi && now.HasUSB {
			notices = append(notices, "📴 "+m.nameFor(key, now.Name)+" 的无线连接断开，已切换为 USB 有线连接")
		} else if old.HasUSB && !now.HasUSB && now.HasWifi {
			// 双在线时拔掉 USB：无线还在，只是少了一条链路
			notices = append(notices, "🔌 "+m.nameFor(key, now.Name)+" 的 USB 已断开，已切换为无线连接")
		}
	}
	for key, now := range m.presence {
		if _, ok := oldPresence[key]; !ok {
			// 用占位符让前端换成黑色 SVG 图标（emoji 在 Windows 上造型不可控）
			icon := "[[PHONE]]"
			if kd, ok := m.known[key]; ok && kd.IsTV {
				icon = "[[TV]]"
			}
			kind := "手机/平板"
			if kd, ok := m.known[key]; ok && kd.IsTV {
				kind = "电视/盒子"
			}
			notices = append(notices, icon+" 列表加入已识别设备（"+kind+"）："+m.nameFor(key, now.Name))
		}
	}
	m.mu.Unlock()

	for _, n := range notices {
		m.logf("%s", n)
	}

	if target == "" {
		return
	}

	// ② 先确认手机"真的连上了 WiFi"（纯流量的 wlan0 会有运营商内网地址，不能拿 IP 判断）
	status := m.adb.Shell(target, "cmd wifi status", 3*time.Second)
	if !strings.Contains(status, "Wifi is enabled") || !strings.Contains(status, "Wifi is connected to") {
		m.debugf("[USB检测] %s 未连接 WiFi，放过", target)
		return
	}

	ip := m.adb.WifiIPv4(target)
	m.debugf("[USB检测] %s 已连 WiFi，wlan0 IP → 「%s」", target, ip)
	if ip == "" {
		return
	}
	if !m.sameSubnet(ip) {
		m.mu.Lock()
		if st := m.presence[m.snOf(target)]; st != nil {
			st.Probed = true
		}
		m.mu.Unlock()
		m.debugf("[USB检测] %s 的 %s 不同网段，标记跳过", target, ip)
		return
	}

	m.mu.Lock()
	if st := m.presence[m.snOf(target)]; st != nil {
		st.Probed = true
		st.LastIP = ip
	}
	m.mu.Unlock()
	m.debugf("[USB检测] %s 有可用 WiFi %s，开始 tcpip+connect", target, ip)
	m.logf("📶 检测到设备已连接 WiFi(%s)，切换到无线…", ip)
	go m.detectUSBFor(target)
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

	m.logf("🔌 探测 %s 的 Wi-Fi 地址…", serial)
	ip := m.adb.WifiIPv4(serial)
	if ip == "" {
		// 读不到 Wi-Fi IP 很常见（手机没连 Wi-Fi）：不打日志，避免刷屏。
		m.setHint("手机未连 Wi-Fi，当前走 USB 有线投屏", "warn")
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
		m.debugf("[连接] 成功 %s", addr)
		m.setHint("无线已连接，可以拔线了 · "+addr, "ok")
		m.debugf("[连接] 已切到无线 %s", addr)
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
	rec := store.DeviceRecord{IP: ip, Port: 5555}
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
	m.debugf("[扫描] 开始")
	m.scan = ScanState{Phase: "扫描中 …", Running: true}
	m.scanStage = "scanning"
	m.scanStartAt = time.Now()
	// 进探测态：清空设备列表、禁止 prune/自动重连（与 macOS 一致）
	m.redetecting = true
	m.progressFilling = false
	m.devices = nil
	m.presence = map[string]*DevicePresence{} // 总状态同步清空（重新探测/扫描期间）
	m.announcedKeys = map[string]bool{}       // 本轮已报集合一起清空
	m.active = ""                             // 1 号卡也清空，扫描期间显示默认状态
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
	labels := make([]string, 0, len(ifaces))
	for _, i := range ifaces {
		labels = append(labels, fmt.Sprintf("%s.0/24（%s %s）", i.Prefix, i.Name, i.IP))
	}
	m.logf("🌐 网段：%s", strings.Join(labels, "、"))

	port := 5555
	if m.record != nil && m.record.Port != 0 {
		port = m.record.Port
	}
	m.mu.Lock()
	m.scanTotalUI = 254
	m.mu.Unlock()
	// 文案与 macOS 一致：无命中时"扫描 x.x.x.1-254 的 5555 …"，有命中时"发现 N 个 adb 端口，继续扫…"
	m.mu.Lock()
	// 扫描期间实时报 N（含 USB 已识别台数），识别阶段直接沿用这个 N，绝不重算
	m.scan.Phase = "正在扫描，发现 0 台设备"
	m.mu.Unlock()
	m.flush()

	// ---- 阶段一：先扫 USB（不参与端口扫描），信息当场读齐 ----
	type devInfo struct {
		serial string
		isUSB  bool
		meta   store.KnownDevice
	}
	var lived []devInfo
	usbBySN := map[string]int{}
	usbSNs := map[string]bool{}
	if list, err := m.adb.Devices(); err == nil {
		for _, d := range list {
			if d.IsUSB && d.Online() {
				meta := m.adb.FetchMetaTimeout(d.Serial, 2*time.Second)
				sn := meta.SN
				if sn == "" {
					sn = d.Serial
				}
				kd := store.KnownDevice{Serial: sn, Brand: meta.Brand, Model: meta.Model,
					Market: meta.Market, Android: meta.Android, IsTV: meta.IsTV}
				usbBySN[sn] = len(lived)
				usbSNs[sn] = true
				lived = append(lived, devInfo{serial: d.Serial, isUSB: true, meta: kd})
				// 先把信息写进缓存，displayName 才能拿到 Market（P50 而不是 AL00）
				m.mu.Lock()
				m.known[d.Serial] = kd
				m.known[sn] = kd
				// 注意：这里**不写 presence**。总参数统一由 seedPresence（设备上屏时）
				// 和 probeNewUSBFn（每轮轮询）负责，避免识别过程抢先写入导致
				// "设备已经算存在、seedPresence 就不再打『列表加入』日志"的不一致。
				m.mu.Unlock()
				m.debugf("[识别] USB %s → %s（%s）", sn, m.displayName(d), kd.Model)
			}
		}
	}

	countMu := sync.Mutex{}
	wifiSNs := map[string]bool{}
	usbMerged := map[string]bool{}

	// ---- 阶段二：先纯 TCP 扫一遍，判定是不是僵尸网段 ----
	// 僵尸网段（VPN 隧道 / 防火墙全端口回 SYN-ACK）里每个 IP 都"端口开放"，
	// 逐个 adb connect 会往列表里塞几百行"设备离线"，必须整段跳过识别。
	// 所有网段合并成一个大列表，一次性并发扫完（与 macOS 一致）。
	// 好处：progress 回调里的 hits 天然是全局命中总数，"发现 N 台"能随扫描实时增长。
	prefixes := make([]string, 0, len(ifaces))
	for _, ifc := range ifaces {
		prefixes = append(prefixes, ifc.Prefix)
	}
	// 扫描期间 N 固定为"已确认设备数"（此时只有 USB，通常是 0）。
	// 不用 TCP 命中数 —— 那会把僵尸算进去，之后回落，用户会看到 2→1 的跳变。
	hitMap := netprobe.ScanAll(prefixes, port, func(done, total, hits int) {
		m.mu.Lock()
		m.rawScanned = done
		m.scanTotalUI = total
		m.scan.Phase = fmt.Sprintf("正在扫描，发现 %d 台设备…", len(lived))
		m.mu.Unlock()
		m.flush()
	})

	// 按网段聚合，逐段做僵尸判定
	byPrefix := map[string][]string{}
	for ip, pfx := range hitMap {
		byPrefix[pfx] = append(byPrefix[pfx], ip)
	}
	var preHits []string
	for pfx, hits := range byPrefix {
		// [实验专用] 只有带 --bypass-all-filters 时才放行 192.168.1.x 里的已知设备
		if netprobe.BypassAllFilters && strings.HasPrefix(pfx, "192.168.1") {
			var keep []string
			for _, ip := range hits {
				if ip == "192.168.1.12" || ip == "192.168.1.21" {
					keep = append(keep, ip)
				}
			}
			m.debugf("[实验放行] %s 命中 %d 个，只保留已知设备 %v", pfx, len(hits), keep)
			preHits = append(preHits, keep...)
			continue
		}
		if len(hits) > netprobe.ZombieThreshold {
			m.debugf("[僵尸网段] %s.0/24 命中 %d/254，已跳过 adb 验证", pfx, len(hits))
			continue
		}
		preHits = append(preHits, hits...)
	}

	// 僵尸判定完成。N 保持"已确认设备数"（= USB 台数），
	// 之后每确认一台 WiFi 新设备再 +1 —— 绝不回退。
	m.debugf("[N] 僵尸判定完成：USB=%d 候选=%d，N 从 %d 开始", len(lived), len(preHits), len(lived))
	m.mu.Lock()
	m.scan.Phase = fmt.Sprintf("正在扫描，发现 %d 台设备…", len(lived))
	m.mu.Unlock()
	m.flush()

	// ---- 逐个确认候选：按 n / u 规则实时维护"发现 N 台" ----
	// n = 设备总数；u = 其中"靠 USB 认识"的台数。
	//   WiFi 的 SN 与 USB 一致 → 同一台，n 不动、u-1（合并）
	//   SN 不一致 / 没有 USB  → 新设备，n+1、u 不动
	n := len(lived) // 起点：USB 已确认的台数（无 USB 时就是 0）
	for _, ip := range preHits {
		countMu.Lock()
		addr := fmt.Sprintf("%s:%d", ip, port)
		connected := m.adb.ConnectTimeout(addr, 1500*time.Millisecond)
		var meta adb.Meta
		if connected {
			meta = m.adb.FetchMetaTimeout(addr, 1800*time.Millisecond)
		}
		sn := meta.SN
		switch {
		case sn != "" && usbSNs[sn] && !usbMerged[sn]:
			// 与 USB 是同一台：N 不动（已单独统计过）
			usbMerged[sn] = true
			if i, ok := usbBySN[sn]; ok {
				lived[i].meta.LastIP = ip
				m.logf("🔗 %s 与 USB 是同一台设备（SN %s），已合并", addr, sn)
			}
		case sn != "" && wifiSNs[sn]:
			m.logf("🔁 %s 与已扫到的设备 SN 相同，忽略", addr)
		default:
			if sn != "" {
				wifiSNs[sn] = true
			}
			kd := store.KnownDevice{Serial: sn, Brand: meta.Brand, Model: meta.Model,
				Market: meta.Market, Android: meta.Android, LastIP: ip, IsTV: meta.IsTV}
			lived = append(lived, devInfo{serial: addr, isUSB: false, meta: kd})
			n++
			m.debugf("[识别] 无线 %s → %s %s / %s", addr, meta.Brand, meta.Model, meta.Market)
		}
		countMu.Unlock()
		m.mu.Lock()
		m.scan.Phase = fmt.Sprintf("正在扫描，发现 %d 台设备…", n)
		m.mu.Unlock()
		m.flush()
	}
	// 扫描结束：文案改成"发现 N 台设备，正在结束扫描…"（追加，不覆盖 N），
	// 然后补完进度条（2 秒打底 + 100% 停留 0.5 秒）
	// 只置标记，文案拼接统一由 model.go 的 Snapshot 负责（避免拼两次）
	m.mu.Lock()
	m.scan.Running = false
	m.showFinishing = true
	m.mu.Unlock()
	m.flush()
	m.finishScanProgress()

	// ---- 阶段三：识别阶段只做"假进度"（信息在扫描时已全部拿到）----
	var targets []string
	countMu.Lock()
	for _, d := range lived {
		targets = append(targets, d.serial)
		kd := d.meta
		if kd.Serial == "" {
			kd.Serial = d.serial
		}
		m.mu.Lock()
		m.known[d.serial] = kd
		if kd.Serial != "" {
			m.known[kd.Serial] = kd
		}
		m.mu.Unlock()
	}
	countMu.Unlock()

	var found []string
	if len(targets) > 0 {
		m.mu.Lock()
		m.scan.Phase = fmt.Sprintf("正在识别 %d 台设备", len(targets))
		m.showFinishing = false
		m.scanStage = "identifying"
		m.mu.Unlock()
		m.flush()
	}
	identifyStart := time.Now()
	for _, addr := range targets {
		found = append(found, addr)
		kind := "device"
		if !strings.Contains(addr, ":") {
			kind = "usb"
		}
		m.logf("→ %s（%s）", m.displayName(adb.Device{Serial: addr, State: "device"}), kind)
	}

	// 快判据没认出电视的，趁"正在识别"这段补查一次 features（命中任一条即判定电视）
	tvStart := time.Now()
	for _, d := range lived {
		sn := d.meta.Serial
		if sn == "" {
			sn = d.serial
		}
		if kd, ok := m.known[sn]; ok && kd.IsTV {
			// 快判据（getprop 里的 hdmi/characteristics）已经认出来了，不用补查
			m.debugf("[电视判定] %s 快判据命中 → TV（无需 features）", d.serial)
			continue
		}
		t0 := time.Now()
		out := m.adb.Shell(d.serial, "pm list features | grep -E 'leanback|live_tv|television'", 3*time.Second)
		cost := time.Since(t0).Seconds()
		m.debugf("[电视判定] %s features 补查耗时 %.3fs → %s", d.serial, cost,
			strings.TrimSpace(strings.ReplaceAll(out, "\n", " ")))
		if strings.TrimSpace(out) == "" {
			continue
		}
		if kd, ok := m.known[sn]; ok {
			kd.IsTV = true
			m.known[sn] = kd
			m.known[d.serial] = kd
			m.debugf("[电视判定] %s 判定为电视（features）", d.serial)
		}
	}

	m.debugf("[电视判定] 全部完成，共耗时 %.3fs", time.Since(tvStart).Seconds())
	m.st.SaveKnown(m.known)

	// 「正在识别 N 台设备」固定停留 1 秒（假识别：信息在扫描阶段已全部拿到）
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
	// found 里既有 ip:port（无线）也有纯序列号（USB），按是否带冒号区分。
	m.debugf("[扫描] 结束，命中 %d 台：%s", len(found), strings.Join(found, ", "))
	devs := make([]adb.Device, 0, len(found))
	for _, addr := range found {
		isUSB := !strings.Contains(addr, ":")
		devs = append(devs, adb.Device{Serial: addr, State: "device", IsUSB: isUSB})
	}
	m.devices = devs
	m.merged = m.buildMerged(devs)
	// 同一帧把总参数也建好：否则设备刚显示、presence 还是空的，
	// 这一瞬间点「选用」会无效（要等下一次轮询才生效）。
	m.seedPresence(devs)
	// 同一帧里把 active 也定好，否则 1 号卡要等下一次 refreshDevices（最多 2 秒）才更新。
	// 规则必须与 refreshDevices 完全一致：presence 里被标记的那台 → 只有一台在线时才自动选。
	onlineCount := 0
	onlySerial := ""
	pickedSerial := ""
	for _, d := range devs {
		if !d.Online() {
			continue
		}
		onlineCount++
		onlySerial = d.Serial
		if st, ok := m.presence[m.snOf(d.Serial)]; ok && st != nil && st.IsPicked {
			pickedSerial = d.Serial
		}
	}
	switch {
	case pickedSerial != "":
		m.active = pickedSerial
	case onlineCount == 1:
		m.active = onlySerial
	default:
		m.active = ""
	}
	m.redetecting = false
	m.progressFilling = false
	m.scanStage = ""
	m.mu.Unlock()
	m.flushPresenceLogs()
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
	// 后端兜底：必须"已选定一台"才允许投屏（多台时 m.active 为空就拒绝）
	if m.active == "" && m.pickableCount() > 1 {
		m.mu.Unlock()
		m.logf("⚠️ 请先在设备栏选一台再投屏")
		m.setHint("多台设备，请点击「选用」选定一台", "warn")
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
	m.mirrorSerial = serial // 记住这次用的链路，供 Wi-Fi/USB 自动切换判断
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

	// scrcpy 只会报型号代号（ABR-AL00），先算出已知市场名，供日志替换用
	pn := ""
	if kd, ok := m.known[serial]; ok {
		if kd.Market != "" {
			if strings.HasPrefix(strings.ToLower(kd.Market), strings.ToLower(kd.Brand)) {
				pn = kd.Market
			} else {
				pn = strings.TrimSpace(kd.Brand + " " + kd.Market)
			}
		}
	}
	if pn == "" {
		if sn := m.snOf(serial); sn != "" {
			if kd, ok := m.known[sn]; ok && kd.Market != "" {
				if strings.HasPrefix(strings.ToLower(kd.Market), strings.ToLower(kd.Brand)) {
					pn = kd.Market
				} else {
					pn = strings.TrimSpace(kd.Brand + " " + kd.Market)
				}
			}
		}
	}

	r, err := scrcpy.Start(m.scrcpyExe, args, env,
		func(line string) {
			if friendly, ok := friendlyScrcpyLine(line, pn); ok {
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

// restartMirror 链路变化（Wi-Fi 掉线 / 回来）时自动重启投屏，切到另一条链路。
func (m *Model) restartMirror() {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return
	}
	if m.switching {
		m.mu.Unlock()
		return
	}
	m.switching = true
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.switching = false
		m.mu.Unlock()
	}()

	m.stopMirror()
	for i := 0; i < 50; i++ {
		m.mu.Lock()
		still := m.running
		m.mu.Unlock()
		if !still {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	m.startMirror()
}

func (m *Model) onMirrorExit(code int) {
	m.debugf("[投屏] 进程退出 code=%d", code)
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
			// 进度条固定按 2 秒走完（不跟真实扫描进度）：
			// 前 50% 线性、后 50% 二次缓出（尾部减速明显）。
			// 简单可预测，不做"跟随真实进度"那套（会出现回弹）。
			t := time.Since(startAt).Seconds() / 2.0
			if t > 1 {
				t = 1
			}
			var eased float64
			if t < 0.5 {
				eased = t
			} else {
				u := (t - 0.5) / 0.5
				eased = 0.5 + 0.5*(1-(1-u)*(1-u))
			}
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
			// ticker 只在扫描期间负责把进度推到"当前该到的位置"；
			// 真正结束由 finishScanProgress 接管（那时会补满到 100%）
			done := false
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

	// 先把进度条刷到 100%，再停留 1 秒让用户看清"已满"，然后收尾。
	// （顺序很重要：先 sleep 再刷新的话，用户根本看不到 100% 的停留）
	holdThenDone := func() {
		m.mu.Lock()
		m.scanShown = total
		m.scan.Progress = 1
		m.mu.Unlock()
		m.flush()
		time.Sleep(800 * time.Millisecond)
	}

	if cur >= total {
		holdThenDone()
		return
	}

	base := 2.0
	if elapsed > base {
		base = elapsed // 真实扫描超过 2 秒时，进度条本来就该更久
	}
	remainTime := base - elapsed
	if remainTime < 0.15 {
		remainTime = 0.15
	}
	steps := int(remainTime / (1.0 / 60.0))
	if steps < 6 {
		steps = 6
	}
	for i := 1; i <= steps; i++ {
		f := float64(i) / float64(steps)
		var eased float64
		if f < 0.5 {
			eased = f
		} else {
			u := (f - 0.5) / 0.5
			eased = 0.5 + 0.5*(1-(1-u)*(1-u))
		}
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
func friendlyScrcpyLine(raw, preferredName string) (string, bool) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return "", false
	}
	// 投屏服务已起来 → 设备名 + Android 版本
	if i := strings.Index(line, "[server] INFO: Device: "); i >= 0 {
		if preferredName != "" {
			// scrcpy 给的是型号代号（ABR-AL00），已知市场名就用市场名，只留 Android 版本
			android := ""
			if a := strings.Index(line, "(Android "); a >= 0 {
				rest := line[a+len("(Android "):]
				if c := strings.Index(rest, ")"); c >= 0 {
					android = rest[:c]
				}
			}
			if android == "" {
				return "✅ 投屏已启动：" + preferredName, true
			}
			return "✅ 投屏已启动：" + preferredName + "（Android " + android + "）", true
		}
		return "✅ 投屏已启动：" + line[i+len("[server] INFO: Device: "):], true
	}
	// 画面尺寸：scrcpy 的 stdout 不是终端时是块缓冲，这条日志会憋到进程退出才出来，
	// 显示出来就是"投屏结束才有尺寸"，纯属误导。直接丢弃。
	// 致命错误才提示
	if strings.Contains(line, "ERROR:") {
		return "❌ " + strings.ReplaceAll(line, "ERROR: ", ""), true
	}
	return "", false
}
