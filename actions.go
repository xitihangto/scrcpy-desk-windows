package main

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"scrcpydesk/internal/adb"
	"scrcpydesk/internal/netprobe"
	"scrcpydesk/internal/scrcpy"
	"scrcpydesk/internal/store"
)

// ---------- 无线连接 ----------

// ---------- 插线自动探测 ----------

// probeNewUSBFn 新插上的 USB 设备探测一次它的 Wi-Fi（读 IP → tcpip → connect）。
// 每台设备只做一次：记录在 usbWifiProbeAt 里，绝不重试、绝不循环。
// nameFor 按 SN 实时取显示名：优先总参数 presence 里的 market，其次 brand+model。
// 避免"识别 market 之前就把 ABR-AL00 固化下来"。
// nameFor 按 SN 实时取显示名：优先总参数 presence 里的 market，其次 brand+model。
// 结果会剔除方括号——前端用 [[TV]] / [[PHONE]] 做图标占位，名字里带方括号会被误判。
// releasePendingIdentifyLocked 放行「待识别」的新设备：识别完（或识别失败）就和设备行
// **同一帧**一起上屏（「列表加入」日志统一由 snapshot 的上屏行差异生成，不在这里打）。
// 这一轮不在线（还在握手）的先不放，等它真正在线、被识别过再说。
//
// 调用方必须已持有 m.mu。
func (m *Model) releasePendingIdentifyLocked(list []adb.Device) {
	if len(m.pendingIdentify) == 0 {
		return
	}
	online := map[string]bool{}
	for _, d := range list {
		if d.Online() {
			online[m.snOf(d.Serial)] = true
		}
	}
	for key := range m.pendingIdentify {
		if !online[key] {
			continue
		}
		delete(m.pendingIdentify, key)
		st := m.presence[key]
		fallback := key
		if st != nil {
			fallback = st.Name
		}
		name := m.nameFor(key, fallback)
		m.debugf("[上屏] %s 识别完成，放行上屏：%s", key, name)
	}
}

func (m *Model) nameFor(serial, fallback string) string {
	raw := m.nameForRaw(serial, fallback)
	// 剔除方括号，避免和设备类别的占位符冲突
	return strings.NewReplacer("[", "", "]", "").Replace(raw)
}

func (m *Model) nameForRaw(serial, fallback string) string {
	if pst, ok := m.presence[m.snOf(serial)]; ok && pst != nil {
		if n := composeDisplayName(pst.Brand, pst.Model, pst.Market, ""); n != "" {
			return n
		}
	}
	if fallback == "" {
		return "有一台设备"
	}
	return fallback
}

// pinAliasLocked 只固化「地址 → SN」映射，不动总参数。**调用方必须已持有 m.mu。**
// 返回是否真的写入了新映射（已有相同映射时返回 false，不重复打日志）。
//
// ⛔ 映射只在「连接设备并读到序列号」时写入，绝不由 IP 反查序列号。
// ⛔ addr == sn 时不写：自己映射自己等于没映射，反而让 snOf 以为学到了 SN。
func (m *Model) pinAliasLocked(sn, addr string) bool {
	if sn == "" || addr == "" || addr == sn {
		return false
	}
	if m.serialAlias == nil {
		m.serialAlias = map[string]string{}
	}
	if m.serialAlias[addr] == sn {
		return false
	}
	m.serialAlias[addr] = sn
	return true
}

// pinAlias 只固化映射，**任意线程可调** —— 映射必须当场生效：
// 下一轮轮询马上会看到这条无线地址，映射晚一步，就会用「地址」当身份
// 新建一条空记录（名字退化成型号代号、设备栏多一行）。
func (m *Model) pinAlias(sn, addr string) {
	if sn == "" || addr == "" {
		return
	}
	m.mu.Lock()
	changed := m.pinAliasLocked(sn, addr)
	m.mu.Unlock()
	if changed {
		m.debugf("[身份] 固化地址→SN：%s → %s", addr, sn)
	}
}

// rememberAlias 与 rememberAliasLocked 等价，但**自己加锁**（给不持锁的调用点用）。
func (m *Model) rememberAlias(sn, serial, ip string) {
	if sn == "" {
		return
	}
	m.mu.Lock()
	m.rememberAliasLocked(sn, serial, ip)
	m.mu.Unlock()
}

// rememberAliasLocked 识别结果写入的**公共兜底**（与 macOS rememberMeta 对齐，2026-12-14）：
// 除了按调用方给的 serial 固化，还必须**按 IP 再固化一次**。
//
// 原因（mac 上踩过两轮）：很多调用点传进来的 serial 已经是 SN 了，
// 只写 serialAlias[serial] 等于「SN 映射自己」，无线地址永远查不到 ——
// 同一台设备就会裂成两条记录（序列号那条被判离线、地址那条是空记录），
// 界面上名字退化成型号代号（ABR-AL00）、设备栏还多出一行。
//
// ⛔ 仍然只在「连接设备并读到序列号」时调用，绝不由 IP 反查序列号。
func (m *Model) rememberAliasLocked(sn, serial, ip string) {
	if sn == "" {
		return
	}
	changed := m.pinAliasLocked(sn, serial)
	if ip != "" && m.pinAliasLocked(sn, ip+":5555") {
		changed = true
	}
	if changed {
		m.debugf("[身份] 固化地址→SN：serial=%s ip=%s → %s", serial, ip, sn)
	}
}

// markWifiOnline 无线链路连上后：把总参数里这台设备标成「有无线 + 在线」，
// 并把同一地址的重复记录（地址 key）合并进序列号那条再删掉。
//
// ⚠️ 只按「地址 key 与这台设备的地址完全相同」精确匹配，⛔ 不做任何由 IP 反查 SN 的推断。
func (m *Model) markWifiOnline(sn, addr string) {
	if sn == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.presence == nil {
		m.presence = map[string]*DevicePresence{}
	}
	m.pinAliasLocked(sn, addr)
	st := m.presence[sn]
	if st == nil {
		st = &DevicePresence{}
		m.presence[sn] = st
	}
	st.HasWifi = true
	st.IsOnline = true
	// 恢复第一拍立即生效：清掉两拍 pending 与探测失败退避（与 mac markWifiOnline 对齐）
	st.OfflinePending = false
	st.WifiDropPending = false
	st.UsbDropPending = false
	st.ProbeFailCount = 0
	st.ProbeBlockedUntil = time.Time{}
	if st.Serial == "" {
		st.Serial = sn
	}
	if addr != "" && st.LastIP == "" {
		if ip := strings.SplitN(addr, ":", 2)[0]; ip != "" {
			st.LastIP = ip
		}
	}
	// 合并删除重复的地址记录（它的信息补进序列号那条）
	if addr != "" && addr != sn {
		if old, ok := m.presence[addr]; ok && old != nil {
			if st.Brand == "" {
				st.Brand = old.Brand
			}
			if st.Model == "" {
				st.Model = old.Model
			}
			if st.Market == "" {
				st.Market = old.Market
			}
			if st.Android == "" {
				st.Android = old.Android
			}
			if st.Name == "" {
				st.Name = old.Name
			}
			if st.LastIP == "" {
				st.LastIP = old.LastIP
			}
			if old.IsTV {
				st.IsTV = true
			}
			delete(m.presence, addr)
			m.debugf("[总参数] %s 与 %s 是同一台设备，已合并删除", addr, sn)
		}
	}
	m.debugf("[总参数] %s 无线已连上（%s），标记为在线", sn, addr)
}

// retryOfflineWireless 掉线无线设备自动重连（与 macOS 一致）：
// 每轮 2 秒轮询把"已知地址但现在离线"的设备各 connect 一次；
// 连上后下一轮轮询看到它在 adb 里就会自动标回在线，不用用户手点「连接」。
func (m *Model) retryOfflineWireless() {
	m.mu.Lock()
	if m.paused || m.busy || m.running || m.redetecting || m.progressFilling ||
		m.scan.Running || m.scanStage == "identifying" || m.redetectRequested {
		m.mu.Unlock()
		return
	}
	// ⚠️ 服务僵死中别往队列里塞重连任务（mac 同）：僵死时每个 connect 都要白等满超时，
	// 一台设备一个任务，队列越积越长、界面点不动。服务都不回应了，重连必然失败，省掉。
	if m.serverStuckNotified {
		m.mu.Unlock()
		return
	}
	// ⚠️ 自愈期间不重连（2026-12-14 用户定的 A 方案）：自愈自己会连，
	// 这里再连一次就是和它抢 5037（adb 客户端还会顺手起 server）。
	if m.healing {
		m.mu.Unlock()
		return
	}
	type target struct{ addr, sn string }
	var addrs []target
	epoch := m.reconnectEpoch
	if m.reconnectInFlight == nil {
		m.reconnectInFlight = map[string]uint64{}
	}
	for key, st := range m.presence {
		// 与 mac 对齐：离线待确认期间（OfflinePending）也尝试重连，
		// 下一轮若恢复就能第一时间把状态保持回来。
		if st != nil && (!st.IsOnline || st.OfflinePending) && st.LastIP != "" {
			addr := st.LastIP + ":5555"
			// 同地址在途去重：2 秒轮询 × 1.5 秒 connect 超时不再叠出一堆 goroutine。
			// 用户点重新探测会递增 epoch 并清空在途表。
			if prev, ok := m.reconnectInFlight[addr]; ok && prev == epoch {
				continue
			}
			sn := st.Serial
			if sn == "" {
				sn = key
			}
			addrs = append(addrs, target{addr, sn})
		}
	}
	for _, t := range addrs {
		m.reconnectInFlight[t.addr] = epoch
	}
	m.mu.Unlock()
	for _, t := range addrs {
		m.debugf("[自动重连] 尝试 %s（期望 SN %s）", t.addr, t.sn)
		go func(a, expected string, ep uint64) {
			defer func() {
				m.mu.Lock()
				if cur, ok := m.reconnectInFlight[a]; ok && cur == ep {
					delete(m.reconnectInFlight, a)
				}
				m.mu.Unlock()
			}()
			// 已点重新探测（epoch 变了）：旧任务直接作废，不跑任何 adb 命令/状态变更。
			if !m.reconnectEpochValid(ep) {
				return
			}
			if !m.adb.ConnectTimeout(a, 1500*time.Millisecond) {
				if !m.reconnectEpochValid(ep) {
					return
				}
				m.debugf("[自动重连] %s 失败", a)
				return
			}
			if !m.reconnectEpochValid(ep) {
				return
			}
			// 连上了先核对 SN：对不上说明这个 IP 已经归别的设备，必须忽略它。
			// ⚠️ 只有**真读到了 SN**（meta.SNReal）才能比。FetchMeta 读失败时 SN 会被兜底成
			// 地址本身，旧代码只判 `meta.SN != "" && meta.SN != expected`，于是「读失败」
			// 被误判成「IP 换设备了」→ 删 serialAlias + 主动 Disconnect。
			// 电视/盒子的 adb 时好时坏（connect 成功但 getprop 返回空），
			// 实测被这一条连续误判 12 次、反复踢下线 —— 越帮越忙。
			meta := m.adb.FetchMetaTimeout(a, 1800*time.Millisecond)
			if !m.reconnectEpochValid(ep) {
				return
			}
			if !meta.SNReal {
				m.debugf("[自动重连] %s 连上了但读不到 SN，本轮不核对（保留原映射，不断开）", a)
				return
			}
			if meta.SN != expected {
				if !m.reconnectEpochValid(ep) {
					return
				}
				m.debugf("[自动重连] %s 的 SN 变成了 %s（原为 %s），IP 已被别的设备占用，忽略", a, meta.SN, expected)
				m.mu.Lock()
				delete(m.serialAlias, a)
				m.mu.Unlock()
				m.adb.Disconnect(a)
				return
			}
			if !m.reconnectEpochValid(ep) {
				return
			}
			m.debugf("[自动重连] %s 成功，SN 核对通过", a)
			// 2026-12-14 与 mac 对齐：连上并核对通过后**当场**固化映射 + 标回在线，
			// 不能再干等下一轮轮询 —— 映射没固化时下一轮认的是地址，序列号那条永远离线，
			// 结果就是每秒重连一次空转。
			m.pinAlias(meta.SN, a)
			if !m.reconnectEpochValid(ep) {
				return
			}
			m.markWifiOnline(meta.SN, a)
		}(t.addr, t.sn, epoch)
	}
}

// reconnectEpochValid 自动重连任务代次校验（与 mac 对齐）。
func (m *Model) reconnectEpochValid(epoch uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reconnectEpoch == epoch
}

// adoptWirelessBySN adb 列表里出现**不认识**的无线地址 → 读一次序列号核对，
// 对得上总参数里某台「已认识但当前不在场」的设备 → 认领，让它用 WiFi 重新上线。
//
// 2026-12-14 与 mac 对齐。**为什么需要**：纯 USB 设备拔线后，总参数里没有它的 IP：
//
//	① 自动重连要求「记着 IP」→ 永远轮不到它；
//	② 就算 adb 里出现了它的无线地址，轮询的 C 规则也会当成「不认识的新设备」丢掉。
//
// ⛔ 这是「连上设备读到序列号再核对」，**不是由 IP 反查身份** —— 合法途径。
// ⛔ 认不出来的地址**什么都不做**（不删映射、不断开）—— 那是别人的设备或别的 app 的连接。
//
// 必须在轮询里、C 规则过滤**之前**调用。
func (m *Model) adoptWirelessBySN(list []adb.Device) {
	m.mu.Lock()
	// ⚠️ 自愈期间不认领（2026-12-14 用户定的 A 方案）：认领要读序列号 = 打 adb。
	if m.healing {
		m.mu.Unlock()
		return
	}
	var candidates []string
	for _, d := range list {
		if d.IsUSB || !d.Online() || !strings.Contains(d.Serial, ":") {
			continue
		}
		if m.snVerifiedAddrs[d.Serial] {
			continue
		}
		if m.isKnownSerialLocked(d.Serial, false) {
			continue
		}
		candidates = append(candidates, d.Serial)
	}
	m.mu.Unlock()
	if len(candidates) == 0 {
		return
	}

	for _, addr := range candidates {
		meta := m.adb.FetchMetaTimeout(addr, 1800*time.Millisecond)
		// ⚠️ 「有没有真读到 SN」必须看 SNReal —— FetchMeta 读失败时 SN 会被兜底成地址本身，
		//    判 `SN == ""` 是死代码（这条坑 2026-12-13 踩过）。
		if !meta.SNReal {
			// 读不到序列号多半是 adb 抽风，**不记表**，下一轮还能再试
			m.debugf("[WiFi认领] %s 读不到序列号，下一轮再试（保留原状，不断开）", addr)
			continue
		}
		// 拿到明确结论了，记一笔，别每 2 秒重读一遍
		m.mu.Lock()
		m.snVerifiedAddrs[addr] = true
		st := m.presence[meta.SN]
		m.mu.Unlock()
		if st == nil {
			m.debugf("[WiFi认领] %s 的序列号 %s 不在总参数里 → 是别的设备，不认领", addr, meta.SN)
			continue
		}
		m.mu.Lock()
		online := st.IsOnline
		m.mu.Unlock()
		if online {
			// 这台此刻在线（多半是同台的另一条链路），交给既有逻辑处理，不抢
			m.debugf("[WiFi认领] %s 的序列号 %s 当前在线，不认领", addr, meta.SN)
			continue
		}
		m.debugf("[WiFi认领] %s 的序列号 %s 与已认识但离线的设备一致 → 认领，用 WiFi 重新上线", addr, meta.SN)
		m.pinAlias(meta.SN, addr)
		m.markWifiOnline(meta.SN, addr)
	}
}

// reviveOfflineByScan 纯 USB 识别的设备掉线后，主动扫网段找 5555 端口，
// 连上后核对序列号，对得上就认领 —— 让它用 WiFi 形式重新上线。
//
// 2026-12-14 与 mac 对齐（mac `3e22469`）。**只靠轮询，不靠 mDNS**。
//
// **为什么 adoptWirelessBySN 不够**：它只能覆盖「adb 列表里已经出现」的情况；
// 而纯 USB 设备拔线后，adb 列表里压根不会有它的无线地址 —— adb 不会凭空去连一台设备，
// 必须有人发 connect。所以必须轮询里主动扫网段去连。
//
// **做法（流式）**：并发探本机网段的 5555 端口，**哪个地址一有响应就立刻**
// connect → 读序列号核对 → 对得上总参数里某台「已认识但当前不在场」的设备 → 认领上屏。
// 不等整轮扫完 —— 实测有响应的地址 5~50 毫秒就回来了，
// 而没人应答的地址要等满超时，等它们纯属浪费。
//
// ⛔ 这是「连上设备读到序列号再核对」，**不是由 IP 反查身份** —— 合法途径。
// ⛔ 认不出来的地址**什么都不做**（不删映射、不断开）。
//
// **负担（2026-12-14 mac 实测）**：整轮 253 个地址 0.41 秒、CPU 33 毫秒（占单核 8%），
// 内存不涨、连接用完即关不泄漏。挂在 2 秒轮询里，CPU 占比约 1.6%。
//   - 只在「确实有设备掉线、且它没有 IP 记录」时才扫；都在线时零开销；
//   - 投屏期间绝不跑（最高优先级原则）；
//   - 扫描不阻塞轮询（探测在 goroutine 上跑，本函数立刻返回）。
func (m *Model) reviveOfflineByScan() {
	m.mu.Lock()
	// 投屏期间绝不碰网络；探测期间总参数正在重建，也不跑
	if m.paused || m.busy || m.running || m.redetecting || m.progressFilling ||
		m.scan.Running || m.scanStage == "identifying" {
		m.mu.Unlock()
		return
	}
	// ⚠️ 服务僵死时别白等（mac 同）
	if m.serverStuckNotified {
		m.mu.Unlock()
		return
	}
	// ⚠️ 自愈期间不扫（2026-12-14 用户定的 A 方案）：扫到地址就会去 connect，
	// 等于和自愈抢 5037。
	if m.healing {
		m.mu.Unlock()
		return
	}
	// 上一轮探测还没全部结束就别再起一轮（流式改造后不再等，所以要自己挡）
	if m.reviveScanInFlight {
		m.mu.Unlock()
		return
	}
	// 只为「已认识、当前不在场、且没有 IP 记录」的设备跑 —— 有 IP 的交给自动重连
	var orphanKeys []string
	for key, st := range m.presence {
		if st != nil && !st.IsOnline && st.LastIP == "" {
			orphanKeys = append(orphanKeys, key)
		}
	}
	if len(orphanKeys) == 0 {
		m.mu.Unlock()
		return
	}
	// 节流：两次扫描至少隔 2 秒（与轮询同频）
	if !m.lastReviveScanAt.IsZero() && time.Since(m.lastReviveScanAt) < m.reviveScanInterval {
		m.mu.Unlock()
		return
	}
	m.lastReviveScanAt = time.Now()
	port := 5555
	if m.record != nil && m.record.Port != 0 {
		port = m.record.Port
	}
	m.reviveScanInFlight = true
	m.mu.Unlock()

	// ⚠️ 下面两件事都要做 I/O（读僵尸清单文件 / 枚举网卡），**必须在锁外**做 ——
	// 界面读状态也要抢这把锁，持锁做 I/O 会让界面卡顿。
	zombies := map[string]bool{}
	for _, z := range m.st.LoadZombiePrefixes() {
		zombies[z] = true
	}
	var hosts []string
	for _, ifc := range netprobe.LocalIPv4s() {
		if zombies[ifc.Prefix] {
			continue // VPN 伪造端口全开的网段，扫了也是白扫
		}
		for i := 1; i <= 254; i++ {
			ip := fmt.Sprintf("%s.%d", ifc.Prefix, i)
			if ip == ifc.IP.String() {
				continue // 自己不用探
			}
			hosts = append(hosts, ip)
		}
	}

	// 「开始扫描」只在掉线设备集合变化时打一次，否则 2 秒一轮会把 debug.log 刷满
	sort.Strings(orphanKeys)
	orphanKey := strings.Join(orphanKeys, ",")
	m.mu.Lock()
	if orphanKey != m.lastReviveOrphanKey {
		m.lastReviveOrphanKey = orphanKey
		m.debugf("[复活扫描] %d 台掉线设备没有 IP 记录（%s），扫 %d 个地址找 %d",
			len(orphanKeys), orphanKey, len(hosts), port)
	}
	m.mu.Unlock()

	if len(hosts) == 0 {
		m.mu.Lock()
		m.reviveScanInFlight = false
		m.mu.Unlock()
		return
	}

	var wg sync.WaitGroup
	for _, ip := range hosts {
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			if !netprobe.PortOpen(ip, port, 400*time.Millisecond) {
				return
			}
			// ⚠️ 有响应就**立刻**处理，不等整轮扫完。
			// 处理动作（connect / getprop）要跑 adb，放进串行 channel 排队，
			// 多个地址同时响应时不会并发打 adb。
			//
			// ⚠️ **队列满就丢弃、绝不能阻塞**：这里阻塞会让 wg 永远等不到 Done，
			// reviveScanInFlight 永远放不回来 → 复活扫描整个卡死。
			// 丢弃是安全的：这个地址没记进 snVerifiedAddrs，下一轮还能再试。
			select {
			case m.reviveQueue <- reviveTask{ip: ip, port: port}:
			default:
				m.debugf("[复活扫描] %s:%d 队列已满，本轮跳过（下一轮再试）", ip, port)
			}
		}(ip)
	}
	go func() {
		wg.Wait()
		m.mu.Lock()
		m.reviveScanInFlight = false
		m.mu.Unlock()
	}()
}

// reviveTask 复活扫描里「有响应、待处理」的一个地址
type reviveTask struct {
	ip   string
	port int
}

// adoptRevivedAddr 复活扫描里某个地址**有响应** → 立刻连接 + 核对序列号 + 对得上就认领。
// 由 reviveWorker 串行调用（要跑 adb 命令）。
func (m *Model) adoptRevivedAddr(ip string, port int) {
	addr := fmt.Sprintf("%s:%d", ip, port)

	m.mu.Lock()
	// 探测是异步的，此刻状态可能已经变了（开始投屏 / 开始探测 / 已经没有掉线设备）→ 重查一遍
	if m.paused || m.busy || m.running || m.redetecting || m.progressFilling ||
		m.scan.Running || m.scanStage == "identifying" {
		m.mu.Unlock()
		return
	}
	// ⚠️ 服务僵死时别白等（mac 同）
	if m.serverStuckNotified {
		m.mu.Unlock()
		return
	}
	// ⚠️ 自愈期间不处理（2026-12-14 用户定的 A 方案）：
	// 这个 worker 是常驻的，扫描交上来的地址可能在自愈开始前就排进队列了，
	// 自愈期间照做就是 connect + getprop，和自愈抢 5037。
	if m.healing {
		m.mu.Unlock()
		return
	}
	stillOrphan := false
	for _, st := range m.presence {
		if st != nil && !st.IsOnline && st.LastIP == "" {
			stillOrphan = true
			break
		}
	}
	if !stillOrphan {
		m.mu.Unlock()
		return
	}
	// 已经核对出结果的地址不再试
	if m.snVerifiedAddrs[addr] {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()

	if !m.adb.ConnectTimeout(addr, 1500*time.Millisecond) {
		// ⚠️ **连接失败不记进 snVerifiedAddrs**（2026-12-14 用户定）：
		// 设备刚开 WiFi 调试时 adb 可能还没准备好，这次失败不代表下次也失败。
		// 记了就等于永久放弃这个地址 —— 2 秒一轮的扫描频率下尤其可惜。
		m.debugf("[复活扫描] %s 连接失败，下一轮再试", addr)
		return
	}
	meta := m.adb.FetchMetaTimeout(addr, 1800*time.Millisecond)
	// ⚠️ 「有没有真读到 SN」必须看 SNReal —— 读失败时 SN 会被兜底成地址本身。
	if !meta.SNReal {
		// 同上：读不到序列号可能是 adb 抽风，不记表，下一轮再试
		m.debugf("[复活扫描] %s 连上了但读不到序列号，下一轮再试（保留原状，不断开）", addr)
		return
	}
	// 到这里已经拿到明确结论了，记一笔，别每 2 秒重读一遍
	m.mu.Lock()
	m.snVerifiedAddrs[addr] = true
	st := m.presence[meta.SN]
	m.mu.Unlock()
	if st == nil {
		m.debugf("[复活扫描] %s 的序列号 %s 不在总参数里 → 是别的设备，不认领", addr, meta.SN)
		return
	}
	m.mu.Lock()
	online := st.IsOnline
	m.mu.Unlock()
	if online {
		m.debugf("[复活扫描] %s 的序列号 %s 当前在线，不认领", addr, meta.SN)
		return
	}
	m.debugf("[复活扫描] %s 的序列号 %s 与已认识但掉线的设备一致 → 认领，用 WiFi 重新上线", addr, meta.SN)
	m.pinAlias(meta.SN, addr)
	m.markWifiOnline(meta.SN, addr)
}

// reviveWorker 串行消费复活扫描交上来的地址（要跑 adb，不能并发打）。
func (m *Model) reviveWorker() {
	for {
		select {
		case <-m.stopCh:
			return
		case t := <-m.reviveQueue:
			m.adoptRevivedAddr(t.ip, t.port)
		}
	}
}

// probeNewUSBFn 新插上的 USB 设备探测一次它的 Wi-Fi（读 IP → tcpip → connect）。
//
// 2026-12-17 总原则对齐：
//   - 状态更新 / 两拍确认 / 占位 全部已由 refreshDevicesObserved 在同一观察周期内完成，
//     这里不再修改总参数在线状态，也不再重复读 adb devices；
//   - 只消费同周期传入的 observed 原始列表，跳过 Placeholder 记录；
//   - 探测失败由 detectUSBFor 回滚 Probed 并按 2/5/10/20 秒退避（ProbeBlockedUntil）。
func (m *Model) probeNewUSBFn(observed []adb.Device) {
	m.mu.Lock()
	// 扫描 / 识别 / 重新探测期间不跑变化检测（那时设备状态还没确定）
	if m.busy || m.running || m.redetecting || m.progressFilling || m.scan.Running || m.scanStage == "identifying" {
		m.mu.Unlock()
		return
	}
	// ⚠️ 自愈期间不跑（2026-12-14 用户定的 A 方案）：它会读 adb 列表，
	// 半死的 server 会让所有设备被标离线。
	if m.healing {
		m.mu.Unlock()
		return
	}
	// 找一台可以探测的 USB 设备（只认真实 adb 观察，绝不拿占位记录当目标）
	now := time.Now()
	target := ""
	for _, d := range observed {
		if d.Placeholder || !d.IsUSB || !d.Online() {
			continue
		}
		key := m.snOf(d.Serial)
		if m.pendingIdentify[key] {
			continue
		}
		st := m.presence[key]
		if st == nil || !st.HasUSB || st.HasWifi || st.Probed {
			continue
		}
		if !st.ProbeBlockedUntil.IsZero() && now.Before(st.ProbeBlockedUntil) {
			continue
		}
		target = d.Serial
		break
	}
	m.mu.Unlock()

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
	// ip 已经在这里读过并比过网段，直接传下去（2026-12-17 与 mac 对齐：删掉第二次读 WifiIPv4）
	// ⚠️ 2026-12-17 与 mac 对齐：三要素（WiFi 已连路由器 + 同网段）未满足时界面完全静默，
	//    不打「检测到设备已连接 WiFi…切换到无线…」预日志，结果由 detectUSBFor 打一条。
	go m.detectUSBFor(target, ip)
}

// prefetchProbeMeta：切无线探测前若这台设备还没识别过，先用 USB 读一次机型并记入总参数。
//
// ⚠️ 2026-12-17 与 mac 对齐：极端时序（重新探测拿到空列表后插线瞬间开 WiFi）下，
// 探测可能跑在识别之前，presence 里只有型号代号（ABR-AL00），
// 结果日志会打出型号代号。tcpip 会重启手机 adbd，之后就读不到了，
// 所以必须赶在 tcpip 之前、USB 还稳定在线时补识别。
func (m *Model) prefetchProbeMeta(serial, ip string) {
	oldKey := m.snOf(serial)
	m.mu.Lock()
	st := m.presence[oldKey]
	need := st == nil || (st.Brand == "" && st.Market == "")
	m.mu.Unlock()
	if !need {
		return
	}
	meta := m.fetchMeta(serial, 2*time.Second)
	if meta.Brand == "" && meta.Model == "" && meta.Market == "" {
		return
	}
	kd := store.KnownDevice{Serial: meta.SN, Brand: meta.Brand, Model: meta.Model,
		Market: meta.Market, Android: meta.Android}
	dn := composeDisplayName(meta.Brand, meta.Model, meta.Market, "")
	key := oldKey
	if meta.SNReal && meta.SN != "" {
		m.rememberAlias(meta.SN, serial, ip)
		key = meta.SN
	}
	m.mu.Lock()
	if m.presence == nil {
		m.presence = map[string]*DevicePresence{}
	}
	st = m.presence[key]
	if st == nil {
		st = &DevicePresence{}
		m.presence[key] = st
	}
	if key != oldKey {
		if old, ok := m.presence[oldKey]; ok && old != nil {
			st.mergeFrom(old)
			delete(m.presence, oldKey)
		}
	}
	st.apply(kd, dn)
	st.IsOnline = true
	if st.LastIP == "" {
		st.LastIP = ip
	}
	m.mu.Unlock()
	m.debugf("[USB检测] %s 探测前补识别 → %s", serial, dn)
}

// usbProbeBackoff USB→WiFi 探测失败后的退避：2 / 5 / 10 / 20 秒（封顶 20 秒）。
func usbProbeBackoff(failCount int) time.Duration {
	switch {
	case failCount <= 1:
		return 2 * time.Second
	case failCount == 2:
		return 5 * time.Second
	case failCount == 3:
		return 10 * time.Second
	default:
		return 20 * time.Second
	}
}

// resetProbedOnly 只回滚 Probed 标记（不进失败计数、不打日志）。
func (m *Model) resetProbedOnly(serial string) {
	key := m.snOf(serial)
	m.mu.Lock()
	if st := m.presence[key]; st != nil && !st.HasWifi {
		st.Probed = false
	}
	m.mu.Unlock()
}

// usbProbeFailed 探测失败：回滚 Probed=false、失败次数+1、设置退避；仅首次失败提示界面。
func (m *Model) usbProbeFailed(serial, name, ip, reason string, notify bool) {
	key := m.snOf(serial)
	m.mu.Lock()
	st := m.presence[key]
	first := false
	count := 0
	wait := 20 * time.Second
	if st != nil {
		st.Probed = false
		st.ProbeFailCount++
		if st.ProbeFailCount > 4 {
			st.ProbeFailCount = 4
		}
		count = st.ProbeFailCount
		first = count == 1
		wait = usbProbeBackoff(count)
		st.ProbeBlockedUntil = time.Now().Add(wait)
	}
	m.mu.Unlock()
	if st == nil {
		return
	}
	if notify && first {
		m.debugf("[连接] connect %s 失败（%s），保持 USB 有线", ip, reason)
		// 探测失败告警也只进 debug.log，不进显式日志（显式日志只认设备栏上屏变化）
		return
	}
	m.debugf("[USB检测] %s 探测失败（%s，连续第 %d 次），%.0fs 后重试", key, reason, count, wait.Seconds())
}

// detectUSBFor：tcpip → connect → 写记录（ip 由 probeNewUSBFn 传入）
func (m *Model) detectUSBFor(serial, ip string) {
	m.mu.Lock()
	if m.busy || m.running {
		m.mu.Unlock()
		m.resetProbedOnly(serial)
		return
	}
	// ⚠️ 自愈期间不跑（2026-12-14 用户定的 A 方案）：tcpip + connect 都要打 adb。
	if m.healing {
		m.mu.Unlock()
		m.resetProbedOnly(serial)
		return
	}
	m.busy = true
	m.mu.Unlock()
	defer m.setBusy(false)

	if ip == "" {
		m.resetProbedOnly(serial)
		return
	}

	// 兜底（正常走不到，探测阶段已比过网段）：万一期间网络变了也安静走有线
	// （2026-12-17 与 mac 对齐：三要素不满足不记日志、不上屏）
	if !m.sameSubnet(ip) {
		m.usbProbeFailed(serial, m.nameFor(m.snOf(serial), serial), ip, "当前不在同一网段", false)
		return
	}

	// 极端时序下探测可能跑在识别前：tcpip 前先补识别，结果日志才用真名
	m.prefetchProbeMeta(serial, ip)

	// ⚠️ 过程细节只进 debug.log，界面日志只留一条结果（2026-12-17 与 mac 对齐）
	out, tcpOK := m.adb.TCPIP(serial, 5555)
	if tcpOK {
		m.debugf("[连接] adb tcpip 5555 → %s", strings.TrimSpace(out))
	} else {
		m.debugf("[连接] adb tcpip 返回异常：%s", strings.TrimSpace(out))
	}
	// ⚠️ 与 mac 对齐：tcpip 会重启手机 adbd，固定 sleep 1.2s 在华为上端口还没就绪，
	//    connect 被拒；改为等 5555 端口真正就绪再 connect，并核对连接结果。
	opened := false
	for i := 0; i < 25; i++ {
		if netprobe.PortOpen(ip, 5555, 800*time.Millisecond) {
			opened = true
			break
		}
		time.Sleep(400 * time.Millisecond)
	}
	if opened {
		m.debugf("[连接] 端口 5555 已就绪")
	} else {
		m.debugf("[连接] 端口 5555 等待超时，仍尝试连接")
	}
	addr := ip + ":5555"
	sn := m.snOf(serial)
	name := m.nameFor(sn, serial)
	if m.adb.Connect(addr) {
		m.debugf("[连接] 成功 %s", addr)
		// 等 adb 真正进入 device 再标在线（与扫描识别同一铁律）
		if !m.waitAdbOnline(addr, 1200*time.Millisecond) {
			m.debugf("[连接] %s connect 成功但 adb 尚未进入 device，仍标无线已连接", addr)
		}
		m.setHint("无线已连接，可以拔线了 · "+displayAddr(addr), "ok")
		m.debugf("[连接] 无线已连接 %s", addr)
		// 可见日志不在这里直接打：设备栏行变化后由 snapshot 同帧输出「检测到 ... 的 Wi-Fi 已连接」
		// 2026-12-14 与 mac 对齐：切无线成功后必须固化「地址 → SN」并标在线，
		// 否则下一轮轮询会用地址当身份新建空记录 → 名字退化成型号代号、多出一行。
		// SN 用的是这台 USB 设备自己的序列号（serial 参数），不是由 IP 反查。
		m.pinAlias(sn, addr)
		m.markWifiOnline(sn, addr)
	} else {
		m.usbProbeFailed(serial, name, ip, "connect 失败", true)
	}
	m.saveRecord(ip, serial)
	// 总原则 1：这里不再额外 refreshDevices 全量刷新（那会绕过两拍状态机）；
	// 成功/失败后的状态交给下一轮正常 2 秒轮询统一收敛。
	m.flush()
}

func (m *Model) saveRecord(ip, usbSerial string) {
	rec := store.DeviceRecord{IP: ip, Port: 5555}
	m.mu.Lock()
	m.record = &rec
	m.mu.Unlock()
	m.st.SaveRecord(rec)
	// 顺手把 SN → IP 写进缓存，后续 TCP 设备能凭 IP 认出是谁
	if pst, ok := m.presence[m.snOf(usbSerial)]; ok && pst != nil {
		kd := store.KnownDevice{Serial: pst.Serial, Brand: pst.Brand, Model: pst.Model, Market: pst.Market, Android: pst.Android, LastIP: pst.LastIP, IsTV: pst.IsTV}
		kd.LastIP = ip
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

// warmupScan 纯 TCP 扫所有网段 + 僵尸网段判定（不做任何 adb 确认）。
// 返回去掉僵尸后的候选 IP 列表。命中的僵尸 /24 前缀会落盘（下次启动直接跳过）。
// report=true 时才更新界面进度（预热阶段传 false，界面必须纹丝不动）。
// 僵尸判定每次都做（幂等）：已落盘的 /24 上面已跳过，判不到东西；万一新装 VPN 出现新僵尸段能兜住。
func (m *Model) warmupScan(prefixes []string, port int, report bool) []string {
	// 跳过已记录的僵尸 /24
	saved := m.st.LoadZombiePrefixes()
	skip := map[string]bool{}
	for _, p := range saved {
		skip[p] = true
	}
	active := make([]string, 0, len(prefixes))
	for _, p := range prefixes {
		if skip[p] {
			continue
		}
		active = append(active, p)
	}
	if len(active) < len(prefixes) {
		m.debugf("[僵尸清单] 跳过 %d 个已记录的 /24，只扫真网段", len(prefixes)-len(active))
	}

	hitMap := netprobe.ScanAll(active, port, func(done, total, hits int) {
		if !report {
			return
		}
		m.mu.Lock()
		m.rawScanned = done
		m.scanTotalUI = total
		m.mu.Unlock()
		m.flush()
	})

	byPrefix := map[string][]string{}
	for ip, pfx := range hitMap {
		byPrefix[pfx] = append(byPrefix[pfx], ip)
	}
	var preHits []string
	changed := false
	for pfx, hits := range byPrefix {
		// [实验专用] 只有带 --bypass-all-filters 时才放行 192.168.1.x 里的已知设备
		if netprobe.BypassAllFilters && strings.HasPrefix(pfx, "192.168.1") {
			white := m.experimentWhitelist()
			var keep []string
			for _, ip := range hits {
				if white[ip] {
					keep = append(keep, ip)
				}
			}
			m.debugf("[实验放行] %s 命中 %d 个，只保留已知设备 %v", pfx, len(hits), keep)
			preHits = append(preHits, keep...)
			continue
		}
		if len(hits) > netprobe.ZombieThreshold {
			m.debugf("[僵尸网段] %s.0/24 命中 %d/254，整段跳过", pfx, len(hits))
			if !skip[pfx] {
				skip[pfx] = true
				changed = true
			}
			continue
		}
		preHits = append(preHits, hits...)
	}
	if changed {
		all := make([]string, 0, len(skip))
		for p := range skip {
			all = append(all, p)
		}
		sort.Strings(all)
		m.st.SaveZombiePrefixes(all)
		m.debugf("[僵尸清单] 已保存 %d 个 /24：%v", len(all), all)
	}
	return preHits
}

func (m *Model) scanLAN(warmHits []string) {
	m.mu.Lock()
	if m.running {
		m.redetectRequested = false
		m.mu.Unlock()
		m.logf("⏸ 投屏进行中，禁止扫描（会干扰正在用的传输）")
		m.flush()
		return
	}
	if m.scan.Running {
		m.redetectRequested = false
		m.mu.Unlock()
		return
	}
	m.debugf("[扫描] 开始")
	m.scan = ScanState{Phase: "扫描中 …", Running: true}
	m.scanStage = "scanning"
	m.scanStartAt = time.Now()
	// 进探测态：清空设备列表、禁止 prune/自动重连（与 macOS 一致）
	m.redetecting = true
	m.redetectRequested = false // scanLAN 已接管：此后由 redetecting 挡住自动重连
	m.progressFilling = false
	m.devices = nil
	// 清空之前先留个底：识别失败的地址（扫到端口但读不到 SN）不能因此从设备栏消失，
	// 否则「重新探测」会让电视这类 adb 时好时坏的设备反复消失 / 出现。
	m.prevPresence = m.presence
	m.prevAlias = m.serialAlias
	m.presence = map[string]*DevicePresence{} // 总状态同步清空（重新探测/扫描期间）
	m.serialAlias = map[string]string{}       // 地址→SN 映射同步清空（重新探测 = 从零开始）
	// 行序记忆表一并清空：重新探测 = 一切重来，按新一轮上屏顺序重新排
	m.rowOrder = map[string]int{}
	m.rowOrderNext = 0
	// 复活扫描的「已核对地址」与节流一并清空：重新探测 = 一切重来
	m.snVerifiedAddrs = map[string]bool{}
	// 补识别的重试计数与定案一并清空：重新探测 = 给设备一次重新来过的机会
	m.metaMissStreak = map[string][3]int{}
	m.snMissStreak = map[string]int{}
	m.metaSettled = map[string]bool{}
	m.pendingIdentify = map[string]bool{} // 待识别的新设备也归零：重新探测 = 一切重来
	m.lastReviveScanAt = time.Time{}
	m.lastReviveOrphanKey = ""
	m.pendingUnreachable = nil   // 本轮「扫到端口但连不上」的地址重新收集
	m.specialPollPending = false // 上屏第一帧后的保护轮询标记：新一轮扫描从零开始
	m.rowLogPrev = nil           // 设备栏变化日志基线归零：探测阶段视作 0 行
	m.active = ""                // 1 号卡也清空，扫描期间显示默认状态
	m.userPicked = ""            // 「最后选的那台」跟着清：标记已随总参数一起没了
	// 重新探测 = 一切重来，僵死快照也作废（2026-12-14 用户定）
	m.invalidateStuckPickLocked("重新探测")
	m.merged = nil
	m.rawScanned = 0
	m.scanShown = 0
	m.scanStartAt = time.Now()
	m.display75At = time.Time{}
	// 新一轮扫描：轮次号 +1，上一轮残留的显示计数 ticker 全部作废
	m.scanEpoch++
	epoch := m.scanEpoch
	m.scanDeviceCount = 0
	m.scanShownCount = 0
	m.shownTickerOn = false
	m.shownTextLocked = false
	m.shownLastChangeAt = time.Time{}
	m.mu.Unlock()
	m.startScanDisplayTicker()
	m.flush()

	ifaces := netprobe.LocalIPv4s()
	if len(ifaces) == 0 {
		m.debugf("[扫描] 没有可扫描的真实局域网网卡")
		m.mu.Lock()
		m.scan = ScanState{Phase: "没有可用的局域网"}
		m.mu.Unlock()
		m.setHint("只找到虚拟网卡（VPN / 虚拟机），没有可用局域网", "warn")
		m.flush()
		return
	}
	if skipped := netprobe.Skipped(); len(skipped) > 0 {
		m.debugf("[扫描] 已忽略虚拟网卡：%s", strings.Join(sortStrings(skipped), ", "))
	}
	labels := make([]string, 0, len(ifaces))
	for _, i := range ifaces {
		labels = append(labels, fmt.Sprintf("%s.0/24（%s %s）", i.Prefix, i.Name, i.IP))
	}
	m.debugf("[扫描] 网段：%s", strings.Join(labels, "、"))

	port := 5555
	if m.record != nil && m.record.Port != 0 {
		port = m.record.Port
	}
	m.mu.Lock()
	m.scanTotalUI = 254
	m.mu.Unlock()
	// 文案与 macOS 一致：无命中时"扫描 x.x.x.1-254 的 5555 …"，有命中时"发现 N 个 adb 端口，继续扫…"
	// USB 台数在扫描开始前就已全部确定：N 从**第一帧**起就是 USB 台数。
	// （以前开场报 0、等 TCP 扫完再一次性改成 USB 数，阶段切换时 N 会一次跳好几台。）
	usbList, _ := m.adb.Devices()
	// 验证用：追加假 USB 设备（只影响本轮扫描的统计与设备栏，不碰真实 adb）
	for _, f := range m.fakeUSBDevices() {
		usbList = append(usbList, adb.Device{Serial: f.SN, State: "device", IsUSB: true, Model: f.Model})
	}
	usbOnline := 0
	for _, d := range usbList {
		if d.IsUSB && d.Online() {
			usbOnline++
		}
	}
	m.mu.Lock()
	// 真实计数从第一帧起就是 USB 台数；界面上的显示计数从 1 起步，一拍一拍追上去。
	m.scanDeviceCount = usbOnline
	m.scanShownCount = 0
	if usbOnline >= 1 {
		m.scanShownCount = 1
	}
	m.shownLastChangeAt = time.Now() // 开场这个数也算一次变化，第一拍要等满半秒
	m.scan.Phase = fmt.Sprintf("正在扫描，发现 %d 台设备…", m.scanShownCount)
	m.mu.Unlock()
	m.debugf("[N] 扫描开场 N=%d（USB 台数，真实值；显示从 %d 起步，之后只 +1）", usbOnline, 1)
	m.kickShownTicker(epoch)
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
	for _, d := range usbList {
		if d.IsUSB && d.Online() {
			meta := m.fetchMeta(d.Serial, 2*time.Second)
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
			// 注意：这里**不写 presence**。总参数统一由 seedPresence（设备上屏时）
			// 和 probeNewUSBFn（每轮轮询）负责，避免识别过程抢先写入导致
			// "设备已经算存在、seedPresence 就不再打『列表加入』日志"的不一致。
			m.lastKnownIsTV[d.Serial] = meta.IsTV
			m.mu.Unlock()
			m.debugf("[识别] USB %s → %s（%s）", sn, m.displayName(d), kd.Model)
		}
	}

	// USB WiFi 预检（2026-12-19 与 mac ca657f9 对齐，用户定）：对每台插着 USB 的设备做一次
	// 「WiFi 已开且已连 + wlan0 有 IP + 与电脑同网段」三要素检查。满足 → 记住 IP（后续串行
	// WiFi 确认跳过该 IP），先乐观标记 WiFi 在线，并在扫描期尝试 connect 一次（失败不重试，
	// 假识别阶段再试一次；无论成败只要三要素满足照样乐观上屏，由保护轮询兜底）。
	type usbWifiCandidate struct {
		sn, usbSerial, ip string
		port              int
	}
	usbCount := len(lived)
	usbWifiSkipIPs := map[string]bool{}
	var usbWifiRetry []usbWifiCandidate
	countMu := sync.Mutex{}
	wifiSNs := map[string]bool{}
	usbMerged := map[string]bool{}
	if usbCount > 0 {
		for i := 0; i < usbCount; i++ {
			u := lived[i]
			serial := u.serial
			sn := u.meta.Serial
			if sn == "" {
				sn = serial
			}
			status := m.adb.Shell(serial, "cmd wifi status", 3*time.Second)
			if !strings.Contains(status, "Wifi is enabled") || !strings.Contains(status, "Wifi is connected to") {
				m.debugf("[扫描USB-WiFi] %s 未连接 WiFi，跳过", serial)
				continue
			}
			ip := m.adb.WifiIPv4(serial)
			if ip == "" {
				m.debugf("[扫描USB-WiFi] %s 已连 WiFi 但 wlan0 没 IP，跳过", serial)
				continue
			}
			if !m.sameSubnet(ip) {
				m.debugf("[扫描USB-WiFi] %s 的 %s 与本机不同网段，跳过", serial, ip)
				continue
			}
			addr := fmt.Sprintf("%s:%d", ip, port)
			t0 := time.Now()
			usbWifiSkipIPs[ip] = true
			usbMerged[sn] = true // 同 SN 后续若再从别的地址扫到，不再重复合并/计数
			wifiSNs[sn] = true
			m.mu.Lock()
			m.pinAliasLocked(sn, addr)
			m.lastKnownIsTV[addr] = u.meta.IsTV
			m.mu.Unlock()
			// 端口未开就先 tcpip 再等端口就绪（上限 2.5s），然后只 connect 一次
			opened := netprobe.PortOpen(ip, port, 300*time.Millisecond)
			didTcpip := false
			if !opened {
				didTcpip = true
				_, _ = m.adb.TCPIP(serial, port)
				deadline := time.Now().Add(2500 * time.Millisecond)
				for time.Now().Before(deadline) {
					if netprobe.PortOpen(ip, port, 300*time.Millisecond) {
						opened = true
						break
					}
					time.Sleep(150 * time.Millisecond)
				}
			}
			connected := m.adb.ConnectTimeout(addr, 2*time.Second) && m.waitAdbOnline(addr, 1*time.Second)
			costMs := float64(time.Since(t0).Microseconds()) / 1000
			portText := "未通"
			if opened {
				portText = "已通"
			}
			tcpText := ""
			if didTcpip {
				tcpText = "，已发 tcpip"
			}
			connText := "失败，先乐观上屏"
			if connected {
				connText = "成功"
			}
			m.debugf("[扫描USB-WiFi] %s 三要素满足 → %s（端口%s%s），扫描期 connect %s（%.0fms）",
				serial, addr, portText, tcpText, connText, costMs)
			// 只要拿到 IP + 三要素，connect 成功与否都乐观加入上屏列表
			lived = append(lived, devInfo{serial: addr, isUSB: false, meta: store.KnownDevice{
				Serial: sn, Brand: u.meta.Brand, Model: u.meta.Model, Market: u.meta.Market,
				Android: u.meta.Android, LastIP: ip, IsTV: u.meta.IsTV}})
			m.debugf("[N] USB 设备 %s 的 WiFi %s 预检命中（connect %s）→ 直接加入上屏列表", serial, addr, connText)
			if !connected {
				usbWifiRetry = append(usbWifiRetry, usbWifiCandidate{sn: sn, usbSerial: serial, ip: ip, port: port})
			}
		}
	}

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
	// 初始化：预热阶段已经扫好并判过僵尸 → 直接复用，不再重扫。
	var preHits []string
	if warmHits != nil {
		preHits = warmHits
		m.debugf("[扫描] 复用预热结果：%d 个候选（不重扫）", len(preHits))
	} else {
		preHits = m.warmupScan(prefixes, port, true)
	}

	// 僵尸判定完成。N 保持"已确认设备数"（= USB 台数），
	// 之后每确认一台 WiFi 新设备再 +1 —— 绝不回退。
	liveN := usbCount // 只算 USB 台数；乐观 WiFi 候选与 USB 是同一台，不能计入 N
	m.debugf("[N] 僵尸判定完成：USB=%d 候选=%d，N 从 %d 开始", usbCount, len(preHits), liveN)
	m.mu.Lock()
	m.scanDeviceCount = liveN
	m.scan.Phase = fmt.Sprintf("正在扫描，发现 %d 台设备…", m.scanShownCount)
	m.mu.Unlock()
	m.kickShownTicker(epoch)
	m.flush()

	// ---- 逐个确认候选：按 n / u 规则实时维护"发现 N 台" ----
	// n = 设备总数；u = 其中"靠 USB 认识"的台数。
	//   WiFi 的 SN 与 USB 一致 → 同一台，n 不动、u-1（合并）
	//   SN 不一致 / 没有 USB  → 新设备，n+1、u 不动
	n := usbCount
	// 本轮「端口通但 adb 连不上 / 读不到 SN」的地址：不算一台，收尾时给一句按设备类型说的提示。
	var unreachable []string
	// 毫秒耗时换算（2026-12-19 与 mac 对齐：connect/等online/getprop 分步写到 debug.log）
	ms := func(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }
	for _, ip := range preHits {
		if usbWifiSkipIPs[ip] {
			m.debugf("[扫描] %s 已由 USB 预检处理，跳过串行 WiFi 确认", ip)
			continue
		}
		countMu.Lock()
		addr := fmt.Sprintf("%s:%d", ip, port)
		t0 := time.Now()
		tc := time.Now()
		connected := m.adb.ConnectTimeout(addr, 2000*time.Millisecond)
		connectMs := ms(tc)
		var meta adb.Meta
		var waitMs, metaMs float64
		if connected {
			// 与 mac 第 11 节对齐：connect 成功 ≠ 已可读，先等 adb 列表进入 device 再 getprop
			tw := time.Now()
			if !m.waitAdbOnline(addr, 1200*time.Millisecond) {
				m.debugf("[识别] %s connect 成功但 adb 尚未进入 device，仍尝试读取（connect %.0fms、等online %.0fms）", addr, connectMs, ms(tw))
			}
			waitMs = ms(tw)
			tm := time.Now()
			meta = m.adb.FetchMetaTimeout(addr, 1800*time.Millisecond)
			metaMs = ms(tm)
		}
		if meta.SN != "" && meta.SN != addr {
			m.debugf("[扫描确认] %s 第 1 次成功：connect %.0fms、等online %.0fms、getprop %.0fms，合计 %.0fms（SN=%s model=%s market=%s android=%s isTV=%v）",
				addr, connectMs, waitMs, metaMs, ms(t0), meta.SN, meta.Model, meta.Market, meta.Android, meta.IsTV)
		} else if !connected {
			m.debugf("[识别] %s 第 1 次未进入 device 状态（connect %.0fms，connected=false）", addr, connectMs)
		} else {
			m.debugf("[识别] %s 第 1 次已在线但读不到 SN（connect %.0fms、等online %.0fms、getprop %.0fms）", addr, connectMs, waitMs, metaMs)
		}
		// SN 必然存在。没读到真实 SN 时会被默认成 serial(ip:port) 本身，
		// 所以要判断"SN 仍然等于地址"（而不是空）—— 等价于 !meta.SNReal。
		// adbd 刚连上时 getprop 常常返回空，要耐心多试几次（递增等待）。
		if meta.SN == "" || meta.SN == addr {
			// 实测：第一次 connect 常失败，第二次就 already connected。
			// 扫描期是唯一机会（识别阶段不再兜底），所以这里最多**再试 1 次**（共 2 次尝试，
			// 与 macOS 一致，2026-12-19 用户定：重试 3→2 次、每次 3→2 秒）；
			// 真锁屏/休眠时连多少次都没用，多试只是白等。
			for attempt := 1; attempt <= 1; attempt++ {
				tc := time.Now()
				ok := m.adb.ConnectTimeout(addr, 2000*time.Millisecond)
				connectMs = ms(tc)
				m.debugf("[识别] %s 第 %d 次 connect=%v（%.0fms）", addr, attempt, ok, connectMs)
				waitMs, metaMs = 0, 0
				if ok {
					tw := time.Now()
					if !m.waitAdbOnline(addr, 1200*time.Millisecond) {
						m.debugf("[识别] %s 第 %d 次 connect 后 adb 尚未进入 device，仍尝试读取（connect %.0fms、等online %.0fms）", addr, attempt, connectMs, ms(tw))
					}
					waitMs = ms(tw)
					tm := time.Now()
					meta = m.adb.FetchMetaTimeout(addr, 2500*time.Millisecond)
					metaMs = ms(tm)
					m.debugf("[识别] %s 第 %d 次读到 SN=%q model=%q（connect %.0fms、等online %.0fms、getprop %.0fms）", addr, attempt, meta.SN, meta.Model, connectMs, waitMs, metaMs)
					if meta.SN != "" && meta.SN != addr {
						m.debugf("[扫描确认] %s 第 2 次成功：connect %.0fms、等online %.0fms、getprop %.0fms，合计 %.0fms（SN=%s model=%s market=%s android=%s isTV=%v）",
							addr, connectMs, waitMs, metaMs, ms(t0), meta.SN, meta.Model, meta.Market, meta.Android, meta.IsTV)
						break
					}
					// 连上了但 getprop 还空：断开清一下再试
					td := time.Now()
					m.adb.Disconnect(addr)
					m.debugf("[扫描清理] %s disconnect %.0fms", addr, ms(td))
					time.Sleep(300 * time.Millisecond)
				} else {
					m.debugf("[识别] %s 第 %d 次未进入 device 状态（connect %.0fms，connected=false）", addr, attempt, connectMs)
					time.Sleep(300 * time.Millisecond)
				}
			}
		}
		sn := meta.SN
		switch {
		case sn != "" && usbSNs[sn] && !usbMerged[sn]:
			// 与 USB 是同一台：N 不动（已单独统计过）
			usbMerged[sn] = true
			m.mu.Lock()
			m.lastKnownIsTV[addr] = meta.IsTV
			// ⚠️ **必须固化「地址 → SN」映射**（2026-12-13 与 macOS 对齐补上）：
			// 少了这句，这条无线地址之后 snOf() 查不到 SN，会退化成 ip:port 作 key，
			// 同一台机器在设备栏里出现两行（在线 ip:port 行 + 离线 SN 行）。
			// 2026-12-14：改走公共兜底 rememberAliasLocked —— 地址与 IP 两个形式都固化，
			// 免得将来某个调用点传进来的 serial 已经是 SN（等于自己映射自己）。
			m.rememberAliasLocked(sn, addr, ip)
			m.mu.Unlock()
			m.debugf("[N] %s 的 SN %s 已在 USB 集合里，不计入 N；但已加入上屏列表并固化地址映射", addr, sn)
			if i, ok := usbBySN[sn]; ok {
				lived[i].meta.LastIP = ip
			}
			// ⚠️ **必须也进 lived**（2026-12-13 与 macOS 对齐补上）：
			// 上屏那一帧的数据源是 targets（来自 lived）→ found → devs。
			// 不加的话，USB 已插线的设备上屏时只有 USB 一条，WiFi 要等 2 秒后
			// 下一轮轮询才被带进来 —— 用户看到「WiFi 慢半拍才出现」，
			// 违反「设备栏与卡片同一帧出现」的铁律。
			// N 不计它（usbMerged 已标记），所以计数不受影响。
			lived = append(lived, devInfo{serial: addr, isUSB: false, meta: store.KnownDevice{
				Serial: sn, Brand: meta.Brand, Model: meta.Model, Market: meta.Market,
				Android: meta.Android, LastIP: ip, IsTV: meta.IsTV}})
			// 「与 USB 是同一台设备，已合并」不进显式日志（已有 debugf 记录），
			// 显式日志只认设备栏上屏变化。
		case sn != "" && wifiSNs[sn]:
			m.debugf("[识别] %s 的 SN %s 在扫描阶段已确认过，跳过", addr, sn)
		default:
			// SN 必然存在，重试后仍是地址本身（没读到真 SN）→ 这一轮状态不好，
			// 不带它进 lived（否则 key 会退化成 ip:port，造成重复行/误判离线）。
			if sn == "" || sn == addr {
				unreachable = append(unreachable, addr)
				m.debugf("[识别] %s 重试后仍拿不到 SN，本轮跳过（下次再识别）", addr)
				if st := m.adbStateOf(addr); st == "unauthorized" {
					m.logf("%s 未授权：需要在手机上点「允许 USB 调试」", displayAddr(addr))
				}
				countMu.Unlock()
				continue
			}
			wifiSNs[sn] = true
			kd := store.KnownDevice{Serial: sn, Brand: meta.Brand, Model: meta.Model,
				Market: meta.Market, Android: meta.Android, LastIP: ip, IsTV: meta.IsTV}
			lived = append(lived, devInfo{serial: addr, isUSB: false, meta: kd})
			m.mu.Lock()
			m.lastKnownIsTV[addr] = meta.IsTV
			m.mu.Unlock()
			n++
			m.debugf("[N] 确认新设备 %s SN=%s → N=%d", addr, sn, n)
			m.debugf("[识别] 无线 %s → %s %s / %s", addr, meta.Brand, meta.Model, meta.Market)
		}
		countMu.Unlock()
		m.mu.Lock()
		m.scanDeviceCount = n // 真实计数只增不减；界面数字由显示计数按半秒一拍放出来
		m.scan.Phase = fmt.Sprintf("正在扫描，发现 %d 台设备…", m.scanShownCount)
		m.mu.Unlock()
		m.kickShownTicker(epoch)
		m.flush()
	}
	// 扫描结束：只停掉"扫描中"标记，然后补完进度条。
	// ⚠️ 这里**不**设 showFinishing —— 文案只认进度条的视觉位置（75%），
	// 后台多快扫完与界面节奏无关（与 macOS 版一致，见 UI_FLOW.md）。
	// 文案拼接统一由 model.go 的 Snapshot 负责。
	m.mu.Lock()
	m.scan.Running = false
	m.pendingUnreachable = unreachable
	m.restoreUnreachablePresence(unreachable)
	m.mu.Unlock()
	m.flush()
	// 串行编排（与 macOS 一致）：
	//   ① 进度条补满到 100%（不自带停留）
	//   ② 显示计数按半秒一拍追平真实值（绝不加速、绝不跳；没追平就顺延）
	//   ③ 进度条停在 100% 满 1.25 秒（文案「正在结束扫描」）
	//   ④ 「正在识别 N 台设备」按固定停留下限走一遍（假识别）
	//   ⑤ 设备栏 + 1号卡/2号卡 同一帧更新
	// ② 与 ③ 串行：以前两者并行，进度条先收、数字还在跳，界面会露出一段空白。
	m.finishScanProgress()
	m.waitShownCaughtUp(epoch)
	m.mu.Lock()
	m.shownTextLocked = true
	m.mu.Unlock()
	m.holdAtFull(epoch)

	// ---- 阶段三：识别阶段只做"假进度"（信息在扫描时已全部拿到）----
	var targets []string
	hasWifi := false
	countMu.Lock()
	for _, d := range lived {
		if !d.isUSB {
			hasWifi = true
		}
		targets = append(targets, d.serial)
		kd := d.meta
		if kd.Serial == "" {
			kd.Serial = d.serial
		}
		// 识别阶段拿到的参数直接进总参数（一个都不丢），
		// SN 和 ip:port 两个 key 都写，保证 seedPresence 能查到真 SN。
		m.mu.Lock()
		if m.presence == nil {
			m.presence = map[string]*DevicePresence{}
		}
		// 拼法统一走 composeDisplayName（与 macOS rememberMeta 一致）：
		// market 优先，不带品牌时补 brand。空串交给 apply 守卫处理（不写空名）。
		name := composeDisplayName(kd.Brand, kd.Model, kd.Market, "")
		writeKey := kd.Serial
		if writeKey == "" {
			writeKey = d.serial
		}
		st := m.presence[writeKey]
		if st == nil {
			st = &DevicePresence{}
			m.presence[writeKey] = st
		}
		st.apply(kd, name)
		st.IsOnline = true
		if d.isUSB {
			st.HasUSB = true
		} else {
			st.HasWifi = true
		}
		if d.meta.LastIP != "" {
			st.LastIP = d.meta.LastIP
		}
		// 固化「地址 → SN」映射：这是唯一允许的"从地址得到 SN"的途径（连接设备读到的）。
		// 2026-12-14：改走公共兜底 rememberAliasLocked —— 除了 serial 本身，
		// 还按 LastIP 再固化一次（mac 上就是漏了这一层，害我补了两轮）。
		if kd.Serial != "" && !d.isUSB {
			m.rememberAliasLocked(kd.Serial, d.serial, d.meta.LastIP)
		}
		// 只用 SN 作为 key（设备身份一律认 SN），不再额外写一份 ip:port key ——
		// 否则同一台设备会有两条记录，界面上重复显示。
		m.mu.Unlock()
	}
	countMu.Unlock()

	var found []string
	if len(targets) > 0 {
		m.mu.Lock()
		m.shownTextLocked = true // 进了识别就锁定文案，显示计数不再改它
		// ⚠️ **按 SN 去重**（2026-12-13）：targets 里同一台设备可能同时有 USB 和无线
		// 两条地址（判重分支已把同台的无线地址加进 lived），直接 len(targets) 会把
		// 一台算成两台 —— 扫描阶段显示「发现 1 台」、识别阶段却变成「正在识别 2 台」。
		// macOS 用的是 scanDeviceCount（按 SN 去重），两端口径必须一致。
		identifySNs := map[string]bool{}
		for _, addr := range targets {
			identifySNs[m.snOf(addr)] = true
		}
		m.scan.Phase = fmt.Sprintf("正在识别 %d 台设备", len(identifySNs))
		m.showFinishing = false
		m.scanStage = "identifying"
		m.mu.Unlock()
		m.flush()
	}
	identifyStart := time.Now()
	found = append(found, targets...)

	// USB 预检候选：扫描期 connect 失败的在假识别阶段再试一次（仅一次，不重试）
	failedRetryAddrs := map[string]bool{}
	for _, c := range usbWifiRetry {
		addr := fmt.Sprintf("%s:%d", c.ip, c.port)
		t0 := time.Now()
		ok := m.adb.ConnectTimeout(addr, 1500*time.Millisecond) && m.waitAdbOnline(addr, 600*time.Millisecond)
		costMs := float64(time.Since(t0).Microseconds()) / 1000
		if ok {
			m.pinAlias(c.sn, addr)
			m.debugf("[扫描USB-WiFi] %s 假识别阶段第 2 次 connect 成功（%.0fms）", addr, costMs)
		} else {
			failedRetryAddrs[addr] = true
			m.debugf("[扫描USB-WiFi] %s 假识别阶段第 2 次 connect 失败（%.0fms）→ 无线仍乐观上屏，交给保护轮询", addr, costMs)
		}
	}

	// 快判据没认出电视的，趁"正在识别"这段补查一次 features（命中任一条即判定电视）
	tvStart := time.Now()
	// ⚠️ **同一台设备只查一次**（2026-12-13）：与 USB 同台的无线地址也会进 lived，
	// 不去重的话同一台机器会查两遍 features，每遍最多 3 秒 —— 假识别的 1.5 秒
	// 停留会被白白撑长。按 SN 去重，与 macOS 的「已有结论就跳过」同构。
	tvChecked := map[string]bool{}
	for _, d := range lived {
		// 乐观上屏但两次 connect 都没连上的无线地址：跳过 features 补查，
		// 否则白等满 3s 超时会拖慢上屏第一帧
		if failedRetryAddrs[d.serial] {
			m.debugf("[电视判定] %s WiFi 尚未连上，跳过 features 补查（保持乐观上屏）", d.serial)
			continue
		}
		sn := d.meta.Serial
		if sn == "" {
			sn = d.serial
		}
		if tvChecked[sn] {
			m.debugf("[电视判定] %s 与已查过的设备同 SN（%s），跳过", d.serial, sn)
			continue
		}
		if _, fake := m.fakeUSBMeta(d.serial); fake {
			// 验证用的假设备：不去真跑 adb shell
			continue
		}
		if ps, ok := m.presence[sn]; ok && ps != nil && ps.IsTV {
			// 快判据（getprop 里的 hdmi/characteristics）已经认出来了，不用补查
			m.debugf("[电视判定] %s 快判据命中 → TV（无需 features，0ms）", d.serial)
			tvChecked[sn] = true
			continue
		}
		tvChecked[sn] = true
		t0 := time.Now()
		out := m.adb.Shell(d.serial, "pm list features | grep -E 'leanback|live_tv|television'", 3*time.Second)
		costMs := float64(time.Since(t0).Microseconds()) / 1000
		m.debugf("[电视判定] %s features 补查耗时 %.0fms → %s", d.serial, costMs,
			strings.TrimSpace(strings.ReplaceAll(out, "\n", " ")))
		if strings.TrimSpace(out) == "" {
			continue
		}
		if pst, ok := m.presence[m.snOf(sn)]; ok && pst != nil {
			kd := store.KnownDevice{Serial: pst.Serial, Brand: pst.Brand, Model: pst.Model, Market: pst.Market, Android: pst.Android, LastIP: pst.LastIP, IsTV: pst.IsTV}
			kd.IsTV = true
			m.debugf("[电视判定] %s 判定为电视（features）", d.serial)
		}
	}

	m.debugf("[电视判定] 全部完成，共耗时 %.0fms", float64(time.Since(tvStart).Microseconds())/1000)

	// 【预填充】假识别阶段就把设备栏该有的内容全部准备好，
	// 这样停留结束时那一帧直接呈现最终状态，不会再出现"识别完先闪一下无设备"。
	if len(found) > 0 {
		preDevs := make([]adb.Device, 0, len(found))
		for _, addr := range found {
			preDevs = append(preDevs, adb.Device{Serial: addr, State: "device", IsUSB: !strings.Contains(addr, ":")})
		}
		m.mu.Lock()
		// 只建总参数（数据层），**不动 devices/merged**（显示层）——
		// 否则设备栏一有内容，探测行就被收掉，假识别这 1 秒会露出空白。
		m.seedPresence(preDevs)
		// scanFound 先不设：它一变成正数，界面就会认为"设备已就绪"把探测行收掉，
		// 而假识别还在跑，会露出空白。留到收尾时再设。
		// active 的选择也在这里一并做掉（规则与 refreshDevices 一致，2026-12-14 与 mac 对齐）：
		//   ① 只认「用户最后选的那台」+ 标记；② 没有手选且只有一台在线 → 自动选它；③ 其余清空
		onlineCount := 0
		onlySerial := ""
		pickedSerial := ""
		for _, d := range preDevs {
			if !d.Online() {
				continue
			}
			onlineCount++
			onlySerial = d.Serial
			key := m.snOf(d.Serial)
			if m.userPicked != "" && key == m.userPicked {
				if st, ok := m.presence[key]; ok && st != nil && st.IsPicked {
					pickedSerial = d.Serial
				}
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
		m.mu.Unlock()
		m.flush()
	}

	// 兜底：上面的识别代码（含电视判定）全部串行跑完才会走到这里，
	// 再按 ≥1.5 秒补足停留，然后才进 UI。
	m.debugf("[识别完成] 识别代码已全部执行完毕，耗时 %.2fs，补足到 1.5s 后进 UI",
		time.Since(identifyStart).Seconds())
	if el := time.Since(identifyStart).Seconds(); el < 1.5 {
		time.Sleep(time.Duration((1.5 - el) * float64(time.Second)))
	}
	if len(found) == 0 {
		unreach := m.unreachableList()
		m.mu.Lock()
		m.scanFound = 0
		m.redetecting = false
		m.progressFilling = false
		m.scanStage = ""
		m.mu.Unlock()
		if len(unreach) > 0 {
			// 扫到了端口、但一台都连不上：不算"没发现设备"，给一句按类型说的提示
			hint, phase, tip := m.unreachableTexts(unreach)
			m.mu.Lock()
			m.scan.Phase = phase
			m.mu.Unlock()
			m.setHint(hint, "warn")
			m.debugf("[扫描] 探测结束：0 台（扫到端口但连不上）：%s", tip)
		} else {
			m.mu.Lock()
			m.scan.Phase = "没发现设备"
			m.mu.Unlock()
			m.setHint("未检测到设备，插线或点「重新探测」", "warn")
			// 真·无设备：收尾同一帧补可见终态日志，避免最后一行停在「正在扫描…」；
			// 与 mac 一致，仅 all.isEmpty && unreachable 为空时输出一次。
			m.logfForce("😐 暂未探测到设备")
			m.debugf("[扫描] 探测结束：0 台")
		}
		m.flush()
		return
	}
	// 有 USB 兜底、但无线候选一个都连不上：照样给提示，只是不再判成"没发现设备"
	if unreach := m.unreachableList(); len(unreach) > 0 && !hasWifi {
		_, _, tip := m.unreachableTexts(unreach)
		m.debugf("[扫描] %s", tip)
	}
	// ⚠️ **按 SN 去重**（2026-12-13）：与 USB 同台的无线地址也进了 found，
	// 直接取长度会把同一台机器算成 2 台。与 macOS 的 scanResultCount() 同构。
	// （界面只用 scanFound 判断"扫过了 / 有没有设备"，不显示台数，但口径必须两端一致。）
	foundSNs := map[string]bool{}
	for _, addr := range found {
		foundSNs[m.snOf(addr)] = true
	}
	// 调试日志也按 SN 去重报台数（与界面口径一致，避免日志里一台报成两台）
	m.debugf("[扫描] 结束，命中 %d 台（地址 %d 条）：%s", len(foundSNs), len(found), strings.Join(found, ", "))
	// 设备栏 / 总参数 / scanFound / active 已在假识别阶段预填充好，这里什么都不用补。
	// 收尾这一帧同时做三件事：填设备栏 → 解除探测态 → 输出「列表加入」日志，
	// 保证 UI 与日志严格同步（预填充只建了 presence，没动显示层）。
	devs := make([]adb.Device, 0, len(found))
	for _, addr := range found {
		devs = append(devs, adb.Device{Serial: addr, State: "device", IsUSB: !strings.Contains(addr, ":")})
	}
	// 行序对齐 adb devices 的顺序：上屏第一帧若按扫描序、2 秒后轮询按 adb 序，
	// 用户会看到两行互换一次才稳定（与 macOS 同一问题）。
	if cur, err := m.adb.Devices(); err == nil {
		order := map[string]int{}
		for i, d := range cur {
			order[d.Serial] = i
		}
		sort.SliceStable(devs, func(a, b int) bool {
			ra, oka := order[devs[a].Serial]
			rb, okb := order[devs[b].Serial]
			if !oka {
				ra = 1 << 30
			}
			if !okb {
				rb = 1 << 30
			}
			return ra < rb
		})
	}
	m.mu.Lock()
	m.devices = devs
	m.merged = m.buildMerged(devs)
	m.scanFound = len(foundSNs)
	m.redetecting = false
	m.progressFilling = false
	m.scanStage = ""
	// 上屏第一帧后的第一轮完整轮询走特殊保护（只消费一次）
	m.specialPollPending = true
	m.mu.Unlock()
	// 扫描结果为准：不再 refreshDevices，否则 adb 里的残留 transport 会把
	// 刚扫描为空的结果又填回来（"幽灵设备"）。设备列表已由识别阶段写入。
	m.flush()
}

// adbStateOf 查某个地址当前在 adb 里的状态（device / offline / unauthorized / 不在列表里）
func (m *Model) adbStateOf(addr string) string {
	list, err := m.adb.Devices()
	if err != nil {
		return ""
	}
	for _, d := range list {
		if d.Serial == addr {
			return d.State
		}
	}
	return ""
}

// waitAdbOnline 等某个地址在 adb 列表里真正进入 state=device（总预算看表算，不在固定 sleep 上赌）。
// 扫描/探测 connect 成功后先等它 device 再读 getprop，避免刚连上立刻读空/超时（PORTING 第 11 节）。
func (m *Model) waitAdbOnline(addr string, budget time.Duration) bool {
	deadline := time.Now().Add(budget)
	for {
		if m.adbStateOf(addr) == "device" {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// unreachableList 取本轮「扫到端口但连不上」的地址（拷贝一份，避免持锁外泄）
func (m *Model) unreachableList() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.pendingUnreachable...)
}

// restoreUnreachablePresence 把「扫到端口、但这一轮读不到 SN」的地址，
// 按上一轮的总参数恢复成**离线记录**。调用方需已持锁。
//
// 为什么需要：scanLAN 开头会把 presence / serialAlias 整个清空（重新探测 = 从零开始）。
// 设备 adb 时好时坏时（电视/盒子很常见：connect 成功但 getprop 返回空），识别阶段会把它
// 判成 unreachable → 这一轮既不进 presence、也不进 found。于是设备栏里这一行直接消失，
// 下次重新探测又可能识别成功再出现 —— 就是用户看到的「反复消失并加入的横跳」。
//
// 端口还开着说明设备还在网上，只是这一下没读到参数；
// 按「设备栏只增不减，掉线只是状态变离线」的原则，保留离线行。
// 上一轮根本没有记录的地址不动（那是真·新设备，不该凭端口就进设备栏）。
//
// ⛔ 只走两条合法路径，**不许用 LastIP 遍历反查 SN**（见 UI_FLOW「地址 → SN 的映射」）：
//
//	① prevAlias[addr] → SN → prevPresence[SN]（上一轮已固化的地址→SN 映射）
//	② prevPresence[addr]（这台设备的 presence key 本身就是地址，即一直没学到 SN）
func (m *Model) restoreUnreachablePresence(unreachable []string) {
	if len(unreachable) == 0 || len(m.prevPresence) == 0 {
		return
	}
	for _, addr := range unreachable {
		key, st := addr, m.prevPresence[addr]
		if sn := m.prevAlias[addr]; sn != "" {
			if p := m.prevPresence[sn]; p != nil {
				key, st = sn, p
			}
		}
		if st == nil {
			continue // 上一轮不认识它：不凭端口就往设备栏里塞
		}
		if m.presence[key] != nil {
			continue // 这一轮已经重新识别出来了，别覆盖
		}
		// ⚠️ **同一台设备本轮已用 SN 认出来了 → 这条地址记录必须丢弃**（2026-12-13 修）：
		// 之前某轮读不到 SN 时留下的「地址 key」记录，会在这一轮被恢复成离线行；
		// 而同一台机器本轮已经用真 SN 重新识别成在线行 —— 两行并存，
		// 表现就是截图里那样：一行 HUAWEI P50 在线、一行 192.168.1.12:5555 离线。
		// ⛔ 判据只用「上一轮的地址→SN 映射」与「上一轮 presence 的 LastIP」，
		//    **绝不用 IP 反查 SN**（铁律）—— 这里查的是本轮 presence 里已有的 key，
		//    且只比对上一轮记录下来的 LastIP，不做新的地址→身份推断。
		ip := strings.SplitN(addr, ":", 2)[0]
		dupOfSN := ""
		for k, cur := range m.presence {
			if cur == nil || k == key {
				continue
			}
			// 本轮已存在的记录里，LastIP 与这个地址相同 → 同一台机器
			if ip != "" && cur.LastIP == ip {
				dupOfSN = k
				break
			}
		}
		if dupOfSN != "" {
			m.debugf("[总参数] %s 与本轮已识别的 %s 同 IP（%s），旧地址记录丢弃，不恢复离线行", key, dupOfSN, ip)
			continue
		}
		cp := *st
		cp.IsOnline = false
		cp.HasUSB = false
		cp.HasWifi = false
		cp.Probed = false
		// ⛔ 「已选」标记不跟着恢复（2026-12-14）：标记只属于用户手点、且与 userPicked 成对。
		//    恢复离线行时带上旧标记，会在用户没选的情况下冒出一个「已选」胶囊。
		cp.IsPicked = false
		m.presence[key] = &cp
		// 地址→SN 映射一并恢复：否则下一轮轮询 snOf(addr) 退化成地址本身，
		// 会给同一台设备再造一条 ip:port 的 presence 记录 → 设备栏出现两行。
		// ⚠️ key 本身就是地址时**不能写**（自己映射自己等于没映射）—— pinAliasLocked 内部已挡。
		m.rememberAliasLocked(key, addr, st.LastIP)
		m.debugf("[总参数] %s 本轮读不到 SN，保留上一轮的离线行", key)
	}
	m.prevPresence = nil
	m.prevAlias = nil
}

// unreachableTexts 「扫到端口但连不上」的提示文案，按**能确定的设备类型**说话（与 macOS 一致）：
// 认得出是手机 → 说锁屏；认得出是电视/盒子 → 说休眠；都认不出 → 不预设类型。
// 类型只来自本次运行里识别过的记录（设备信息不落盘），所以"认不出"是常态，
// 这时宁可说通用话，也不要对着电视盒子喊"解锁手机"。
func (m *Model) unreachableTexts(addrs []string) (hint, phase, tip string) {
	sawTV, sawPhone := false, false
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range addrs {
		isTV, ok := m.lastKnownIsTV[a]
		if !ok {
			if sn, has := m.serialAlias[a]; has {
				if ps, ok2 := m.presence[sn]; ok2 && ps != nil {
					isTV, ok = ps.IsTV, true
				}
			}
		}
		if !ok {
			continue
		}
		if isTV {
			sawTV = true
		} else {
			sawPhone = true
		}
	}
	switch {
	case sawTV && !sawPhone:
		return "扫到端口但连不上，设备可能休眠",
			"找到设备但连不上（可能休眠）",
			"💡 提示：端口能扫到但连不上，设备大概休眠了 —— 唤醒后再试"
	case sawPhone && !sawTV:
		return "扫到端口但连不上，手机可能锁屏",
			"找到设备但连不上（可能锁屏）",
			"💡 提示：端口能扫到但连不上，手机大概锁屏了 —— 解锁后再试"
	default:
		return "扫到端口但连不上，设备可能息屏或休眠",
			"找到设备但连不上（可能休眠）",
			"💡 提示：端口能扫到但连不上，设备可能息屏或休眠了 —— 唤醒后再试"
	}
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
		// 退出只关不起（与启动的 ResetServer 区别就在最后那步 start-server）
		for _, line := range m.adb.ShutdownServer() {
			m.debugf("[清理] %s", line)
		}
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

// experimentWhitelist 读取 exe 同级目录下的 experiment_whitelist.txt（本地文件，不进 git）。
// 带 --bypass-all-filters 时，192.168.1.x 段只保留这些 IP（闪连会劫持整段，真设备也会被误判成僵尸）。
func (m *Model) experimentWhitelist() map[string]bool {
	out := map[string]bool{}
	data, err := os.ReadFile(joinPath(m.exeDir, "experiment_whitelist.txt"))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out[line] = true
	}
	return out
}

// startMirror 启动投屏。isRetry = 由编码兜底链自动重投（不是用户点的）。
func (m *Model) startMirror(isRetry bool) {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return
	}
	// 后端兜底：必须"已选定一台"才允许投屏（多台时 m.active 为空就拒绝）
	// 多台在线且用户还没选 → 拒绝
	// 只有一台在线时 active 会被自动设上，走不到这里；
	// 一台都没有也不该走到投屏。
	if m.active == "" && m.pickableCount() > 1 {
		m.mu.Unlock()
		m.logf("⚠️ 请先在设备栏选一台再投屏")
		m.setHint("多台设备，请点击「选用」选定一台", "warn")
		return
	}
	// ⛔ 投屏目标只有一种来源：用户最后选的那台（m.active，由 refreshDevices 按 userPicked 推导）。
	//    2026-12-14 用户定：原来那三层兜底（第一台无线 → 第一台 USB → 上次记录的 IP）全部删掉 ——
	//    「选 A 投 B」正是这么来的。没有就直说，绝不临时换一台投。
	serial := ""
	for _, d := range m.devices {
		if d.Online() && d.Serial == m.active {
			serial = m.active
			break
		}
	}
	prefs := m.prefs
	noPick := m.userPicked == ""
	activeSerial := m.active

	// —— 本轮编码档怎么定（2026-12-16 用户定，与 mac 逐条对齐）——
	// ① 该设备落盘过「只能用某兜底编码」→ 直接用它，不再白等一次失败；
	// ② 兜底链给过一次性覆盖 → 用它；
	// ③ 否则按用户偏好（界面只有 H.264 / H.265 两档）。
	sn := m.snOf(serial)
	if !isRetry {
		// 新的投屏链：失败记录与覆盖全部归零
		m.failedCodecs = map[string]bool{}
		m.codecOverride = ""
	}
	m.listedCodecs = map[string]bool{}
	m.lastErrorWasCodec = false
	m.runFromRecord = false
	m.runToken++
	m.runStartedAt = time.Now()
	m.runSN = sn
	runCodec := prefs.Codec
	pinned := ""
	if sn != "" {
		pinned = m.codecPins[sn]
	}
	if pinned != "" {
		runCodec = pinned
		m.runFromRecord = true
	} else if m.codecOverride != "" {
		runCodec = m.codecOverride
	}
	m.runCodec = runCodec
	retryMode := len(m.failedCodecs) > 0
	m.mu.Unlock()
	if pinned != "" {
		m.logf("该设备仅支持%s编码，已自动切换，可能造成CPU占用较高", codecLabel(pinned))
	}
	if serial == "" {
		if noPick {
			m.setHint("还没有选定设备，请先点「选用」", "warn")
			m.logf("⚠️ 还没选定设备，请先在设备栏点「选用」")
		} else {
			m.setHint("选定的设备当前不可用，无法投屏", "warn")
			m.logf("⚠️ 选定的设备当前不可用，无法投屏（不会改投其他设备）")
		}
		m.debugf("[投屏] 启动被拒：m.active=%q 不在线（userPicked 为空=%v）", activeSerial, noPick)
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
	// 窗口标题用设备市场名（HUAWEI P50），scrcpy 默认给的是型号代号（ABR-AL00）
	if title := m.nameFor(m.snOf(serial), m.displayName(adb.Device{Serial: serial, State: "device"})); title != "" {
		args = append(args, "--window-title", title)
	}
	if prefs.MaxSize != "0" {
		args = append(args, "-m", prefs.MaxSize)
	}
	args = append(args, "-b", prefs.Bitrate)
	if prefs.FPS != "0" {
		args = append(args, "--max-fps", prefs.FPS)
	}
	if runCodec != "h264" {
		args = append(args, "--video-codec", runCodec)
	}
	// 编码降级重试时附带（scrcpy v4.1 新增）：忽略设备上报的编码器约束。
	// 有些设备上报的约束不准，会让投屏「首次就失败」—— 降级重试时多这一层兜底。
	// ⛔ 只在降级重试时加，不影响正常投屏路径。
	if retryMode {
		args = append(args, "--ignore-video-encoder-constraints")
	}
	if prefs.NoAudio {
		args = append(args, "--no-audio")
	}
	if prefs.Fullscreen {
		args = append(args, "-f")
	}
	if prefs.StayAwake {
		// 2026-12-16 用户定（与 mac 对齐）：后台参数从 `--stay-awake` 换成 `--keep-active`
		// （scrcpy v4.0 新增），**UI 选项名「保持唤醒」不变**，只换传给 scrcpy 的参数。
		// 区别：--stay-awake 改设备全局设置、且只在插线时有效；
		//      --keep-active 定期发用户活动信号，不改任何设置、插不插线都有效 —— 更干净、0 损失。
		args = append(args, "--keep-active")
	}
	if prefs.TurnScreenOff {
		args = append(args, "-S")
	}

	isUSB := !strings.Contains(serial, ":")
	env := append(os.Environ(),
		"ADB="+m.adb.Bin,
		"SCRCPY_SERVER_PATH="+m.serverPath(),
		"SCRCPY_ICON_DIR="+m.iconDir(),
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
	paramParts = append(paramParts, "🎞 "+codecLabel(runCodec))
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
	m.logf("🚀 开始投屏（%s %s）", via, displayAddr(serial))
	m.logf("   %s", strings.Join(paramParts, " · "))
	m.flush()

	// scrcpy 只会报型号代号（ABR-AL00），先算出已知市场名，供日志替换用。
	// 只在有 market 时才替换（没有就留空，别把代号换成光秃秃的品牌）。
	pn := ""
	if pst, ok := m.presence[m.snOf(serial)]; ok && pst != nil && pst.Market != "" {
		pn = composeDisplayName(pst.Brand, "", pst.Market, "")
	}
	if pn == "" {
		if sn := m.snOf(serial); sn != "" {
			if ps, ok := m.presence[sn]; ok && ps != nil && ps.Market != "" {
				pn = composeDisplayName(ps.Brand, "", ps.Market, "")
			}
		}
	}

	r, err := scrcpy.Start(m.scrcpyExe, args, env,
		func(line string) {
			// 先记下"这条错误是不是编码器问题"，收尾时用它区分「不支持编码」和「真掉线」
			if isCodecFailure(line) {
				m.mu.Lock()
				m.lastErrorWasCodec = true
				m.mu.Unlock()
			}
			// scrcpy 失败时会打「List of video encoders」，逐行形如：
			//     --video-codec=h264 --video-encoder=OMX.hisi.video.encoder.avc
			// 解析出设备**自报**支持哪些编码，换档时直接照着挑，不用瞎试。
			// ⚠️ 实测这批行和错误行同一秒就到（实时），不是退出时才 flush。
			if i := strings.Index(line, "--video-codec="); i >= 0 {
				rest := line[i+len("--video-codec="):]
				name := rest
				if j := strings.IndexAny(rest, " \t\r"); j >= 0 {
					name = rest[:j]
				}
				if name != "" {
					m.mu.Lock()
					m.listedCodecs[name] = true
					m.mu.Unlock()
				}
			}
			// scrcpy 原文一律只进技术日志，绝不上界面（2026-12-14 用户定）
			m.debugf("[scrcpy] %s", line)
			if friendly, ok := friendlyScrcpyLine(line, pn); ok {
				if strings.Contains(line, "[server] INFO: Device: ") {
					// ⏳ 「✅ 投屏已启动」延后 1 秒再打（2026-12-16 用户定，与 mac 对齐）：
					// 实测编码器错误就在 Device 行后几百毫秒到，立刻打勾会先报「启动成功」
					// 再报「不支持」，误导用户。真投成功才出这一行，失败则永远不出。
					m.mu.Lock()
					token := m.runToken
					m.mu.Unlock()
					go func(msg string, tk int) {
						time.Sleep(time.Second)
						m.mu.Lock()
						ok := m.runToken == tk && m.running && !m.lastErrorWasCodec
						m.mu.Unlock()
						if ok {
							m.logf("%s", msg)
							m.flush()
						}
					}(friendly, token)
				} else {
					m.logf("%s", friendly)
				}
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

// ⛔ restartMirror 已删除（2026-12-14 用户定）：
// 投屏中链路变化（Wi-Fi 掉线 / 回来）不再自动重启投屏 —— 那是旧 agent 的残留行为。
// 投屏中掉线就如实提示「投屏意外中断」，由用户自己重点。

func (m *Model) onMirrorExit(code int) {
	m.debugf("[投屏] 进程退出 code=%d", code)
	m.mu.Lock()
	m.running = false
	m.usbMir = false
	m.runner = nil
	manual := m.stopReq
	m.stopReq = false
	codecFailed := m.lastErrorWasCodec
	m.lastErrorWasCodec = false
	failedCodec := m.runCodec
	runSN := m.runSN
	fromRecord := m.runFromRecord
	ranLongEnough := time.Since(m.runStartedAt) >= 3*time.Second
	// 候选 = 清单 ∩ appCodecs − 本次已失败，按 appCodecs 顺序（h265 > h264 > vp8 > vp9 > av1）挑第一个。
	// 走了落盘记录的设备只认那一档，不再往下降（保留记录，等用户重置 App）。
	var candidates []string
	if !fromRecord {
		for _, c := range appCodecs {
			if m.failedCodecs[c] {
				continue
			}
			if len(m.listedCodecs) > 0 && !m.listedCodecs[c] {
				continue
			}
			candidates = append(candidates, c)
		}
	}
	listed := make([]string, 0, len(m.listedCodecs))
	for k := range m.listedCodecs {
		listed = append(listed, k)
	}
	sort.Strings(listed)
	failed := make([]string, 0, len(m.failedCodecs))
	for k := range m.failedCodecs {
		failed = append(failed, k)
	}
	sort.Strings(failed)
	token := m.runToken
	m.mu.Unlock()

	// ① 编码器创建失败：不是掉线，换一档重试（2026-12-16 用户定的新逻辑，与 mac 对齐）
	if !manual && code != 0 && codecFailed {
		m.mu.Lock()
		m.failedCodecs[failedCodec] = true
		m.mu.Unlock()
		if len(candidates) > 0 {
			next := candidates[0]
			m.debugf("[编码] %s 不被支持 → 3 秒后改用 %s（已失败=%v 清单=%v）",
				codecLabel(failedCodec), codecLabel(next), failed, listed)
			m.retryWithCodec(failedCodec, next, 3, token)
			return
		}
		m.debugf("[编码] 已试完 %v 仍失败，清单=%v → 无法投屏", failed, listed)
		m.logf("⚠️ 这台设备不支持本 app 提供的任何编码方式，无法投屏")
		m.setHint("该设备不支持本 app 提供的任何编码方式", "warn")
		m.mu.Lock()
		m.failedCodecs = map[string]bool{}
		m.codecOverride = ""
		m.mu.Unlock()
		m.flush()
		go m.refreshDevices(false)
		return
	}

	// ② 真的投成功过（跑满 3 秒且全程无编码器错误）→ 最终落在**兜底编码**才落盘。
	//    ⛔ H.265→H.264 的常态兜底**不记**（几乎所有设备都支持 H.264，记了没意义还污染数据）；
	//    全不支持也不记（记了也没用）。
	if !codecFailed && ranLongEnough && failedCodec != "h264" && failedCodec != "h265" && runSN != "" {
		m.mu.Lock()
		needPin := m.codecPins[runSN] == ""
		if needPin {
			m.codecPins[runSN] = failedCodec
		}
		pins := m.codecPins
		m.mu.Unlock()
		if needPin {
			m.st.SaveCodecPins(pins)
			m.debugf("[编码] 记住 %s 只能用 %s（下次直接用，不再试错）", runSN, codecLabel(failedCodec))
		}
	}
	m.mu.Lock()
	m.failedCodecs = map[string]bool{}
	m.codecOverride = ""
	m.mu.Unlock()

	if manual {
		m.logf("已停止投屏")
	} else if code == 0 {
		m.logf("⏹ 投屏已结束")
	} else {
		// 2026-12-14 用户定：原因不写死（adb push 失败这类情况未必是掉线）
		m.logf("⚠️ 投屏意外中断，请检查设备连接状况")
		m.setHint("投屏意外中断，请检查设备连接状况", "warn")
	}
	m.flush()
	go m.refreshDevices(false)
}

// retryWithCodec 换编码重试：**只打一行**，3 秒后自动重投（2026-12-16 用户定，与 mac 对齐）。
// （原版每秒刷一行 + 等 5 秒，太啰嗦。）
func (m *Model) retryWithCodec(failed, next string, seconds int, token int) {
	m.logf("⚠️ 这台设备不支持 %s 编码，%d 秒后改用 %s 重试",
		codecLabel(failed), seconds, codecLabel(next))
	m.mu.Lock()
	m.codecOverride = next
	// ── 界面自动转移（2026-12-16 用户定，测试报告；与 mac 逐条对齐）──
	// 兜底落到界面有的那两档（h264 / h265）时，**偏好跟着改过去并落盘**：
	// 否则界面显示的编码和实际投的不一致，下次启动还要白等一次失败。
	// vp8 / vp9 / av1 界面没有对应档位，**不动 UI** —— 那三档只走 codecOverride + codecPins。
	needSave := false
	if next == "h264" || next == "h265" {
		if m.prefs.Codec != next {
			m.prefs.Codec = next
			needSave = true
		}
	}
	prefs := m.prefs
	m.mu.Unlock()
	if needSave {
		m.st.SaveSettings(prefs)
	}
	m.flush()
	go func() {
		time.Sleep(time.Duration(seconds) * time.Second)
		m.mu.Lock()
		// 期间用户又点了一次投屏 / 已经在投了 → 这次重试作废
		stale := m.runToken != token || m.running
		m.mu.Unlock()
		if stale {
			return
		}
		m.startMirror(true)
	}()
}

func (m *Model) serverPath() string {
	return joinPath(m.exeDir, "bin", "scrcpy-server")
}

// iconDir 投屏窗口图标**目录**（scrcpy 5.0.1 起改名，2026-12-16）。
//
// ⚠️ 3.3.3 用的是 SCRCPY_ICON_PATH（单个 PNG）；**5.0.1 改成 SCRCPY_ICON_DIR（目录）**，
// 目录里按约定放 scrcpy.png（程序图标）+ disconnected.png（断线时显示的图标）。
// 不改这个变量名的话，图标会**静默失效**、退回 scrcpy 自带的安卓机器人。
//
// 2026-12-18：指向 bin/ —— Windows 实测投屏窗口取的是 scrcpy.exe 同目录的 scrcpy.png；
// 打包时 bin/scrcpy.png 统一用 app 图标覆盖官方包自带的安卓机器人，不再另外维护一份 Resources。
func (m *Model) iconDir() string {
	return joinPath(m.exeDir, "bin")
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

// finishScanProgress 扫描真结束：剩余进度按"整条 2 秒"的节奏补完（减速），补满到 100%。
// **不含 100% 停留** —— 停留必须排在「显示计数追平」之后，由调用方串行编排
// （waitShownCaughtUp → holdAtFull），否则会出现进度条没了、数字还在跳的空窗。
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

	// 把进度条刷到 100% 并显示「正在结束扫描」，停留交给 holdAtFull。
	fillToFull := func() {
		m.mu.Lock()
		m.scanShown = total
		m.scan.Progress = 1
		// 进度条已经满（视觉 ≥75%）→ 必须显示「正在结束扫描」
		if !m.showFinishing {
			m.display75At = time.Now()
			m.showFinishing = true
		}
		m.mu.Unlock()
		m.flush()
	}

	if cur >= total {
		fillToFull()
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
		// 视觉到 75% 就切「正在结束扫描」——与后台快慢无关，只认进度条位置
		if !m.showFinishing && v >= int(float64(total)*0.75) {
			m.display75At = time.Now()
			m.showFinishing = true
		}
		m.mu.Unlock()
		m.flush()
		time.Sleep(time.Second / 60)
	}
	fillToFull()
}

// holdAtFull 串行第三步：进度条停在 100% 满 1.25 秒（文案「正在结束扫描」）。
// 这一段里数字已经追平、不再变化，进度条也还在 —— 全程没有空窗。
func (m *Model) holdAtFull(epoch int) {
	m.mu.Lock()
	if m.scanEpoch != epoch {
		m.mu.Unlock()
		return
	}
	m.showFinishing = true
	m.mu.Unlock()
	m.flush()
	time.Sleep(1250 * time.Millisecond)
	m.mu.Lock()
	if m.scanEpoch != epoch {
		m.mu.Unlock()
		return
	}
	m.progressFilling = false
	m.showFinishing = false
	m.mu.Unlock()
	m.flush()
}

// ---------- 显示计数（把真实台数按看得见的节奏放出来，与 macOS 一致） ----------

// minShownHold 相邻两拍之间的最短间隔：任何一次数字变化之后，至少半秒内
// 既不许再变，也不许被「正在识别」顶掉。约束的是相邻两拍，不是每拍都必须先等半秒。
const minShownHold = 500 * time.Millisecond

// kickShownTicker 显示计数开始追真实计数（已经在追就不重复启动）。
func (m *Model) kickShownTicker(epoch int) {
	m.mu.Lock()
	if m.shownTickerOn || m.scanShownCount >= m.scanDeviceCount {
		m.mu.Unlock()
		return
	}
	m.shownTickerOn = true
	m.mu.Unlock()
	go m.shownStepLoop(epoch)
}

func (m *Model) shownStepLoop(epoch int) {
	for {
		m.mu.Lock()
		// 被新一轮扫描顶掉：本轮残留的 ticker 直接作废，不能动新一轮的开关
		if m.scanEpoch != epoch || m.running || !m.shownTickerOn {
			m.shownTickerOn = false
			m.mu.Unlock()
			return
		}
		if m.scanShownCount >= m.scanDeviceCount {
			m.shownTickerOn = false
			m.mu.Unlock()
			return
		}
		// 等到「距上一次数字变化 ≥ 半秒」再加 —— 数字必须真的停在屏幕上，不能一帧就跳走
		delay := minShownHold - time.Since(m.shownLastChangeAt)
		m.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}

		m.mu.Lock()
		if m.scanEpoch != epoch || m.running || !m.shownTickerOn {
			m.shownTickerOn = false
			m.mu.Unlock()
			return
		}
		if m.scanShownCount >= m.scanDeviceCount {
			m.shownTickerOn = false
			m.mu.Unlock()
			return
		}
		m.scanShownCount++
		m.shownLastChangeAt = time.Now()
		if !m.shownTextLocked {
			m.scan.Phase = fmt.Sprintf("正在扫描，发现 %d 台设备…", m.scanShownCount)
		}
		shown, real := m.scanShownCount, m.scanDeviceCount
		done := shown >= real
		if done {
			m.shownTickerOn = false
		}
		m.mu.Unlock()
		m.debugf("[N] 显示计数 → %d（真实 %d）", shown, real)
		m.flush()
		if done {
			return
		}
	}
}

// waitShownCaughtUp 串行第二步：等显示计数追上真实值。
// 绝不加速、绝不跳 —— 没追平就顺延；追平后**不再额外等最后一拍的半秒**，
// 直接进 1.25 秒停留期（最后一个数字会在停留期里显示满 1.25 秒）。
func (m *Model) waitShownCaughtUp(epoch int) {
	began := time.Now()
	logged := false
	for {
		m.mu.Lock()
		if m.scanEpoch != epoch {
			m.mu.Unlock()
			return
		}
		caughtUp := m.scanShownCount >= m.scanDeviceCount
		shown, real := m.scanShownCount, m.scanDeviceCount
		tickerOn := m.shownTickerOn
		m.mu.Unlock()
		if caughtUp {
			m.debugf("[N] 数字已追平（本段等待 %.2fs）", time.Since(began).Seconds())
			return
		}
		if !tickerOn {
			m.kickShownTicker(epoch)
		}
		if !logged && time.Since(began) >= minShownHold {
			logged = true
			m.debugf("[N] 数字还没追平，固有流程顺延（显示 %d / 真实 %d）", shown, real)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// isCodecFailure 这条输出是不是"编码器创建失败"（设备不支持该编码）。
// 只认 scrcpy 明确说的这两类，避免把真断线误判成编码问题。
func isCodecFailure(line string) bool {
	return strings.Contains(line, "Could not create default video encoder") ||
		strings.Contains(line, "Failed to initialize video/")
}

// friendlyScrcpyLine 从 scrcpy 输出里只提取对用户有用的一条信息，其余一律丢弃。
// （scrcpy 的日志绝大多数是程序员向的，不该出现在用户界面）
//
// ⛔ 2026-12-14 用户定：**连带 ERROR 的原文也不许上界面**（与 mac 同步）。
//
//	以前这里有条兜底会把 `"adb push" returned with value 1`、`Server connection failed`
//	这类原文加个 ❌ 搬上界面，用户看到的却是天书。
//	投屏失败时用户只需要知道「投屏意外中断，请检查设备连接状况」（收尾时统一给），
//	具体原因一律进 debug.log。
func friendlyScrcpyLine(raw, preferredName string) (string, bool) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return "", false
	}
	// 投屏服务已起来 → 设备名 + Android 版本（唯一一条会上界面的信息）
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
	// 其余一律不显示：
	// - 编码器不支持 → 统一由 retryWithCodec / onMirrorExit 说明
	// - 画面尺寸 / 解码器连带报错 / 任何 ERROR → 对用户没有意义，全部丢弃
	return "", false
}
