package main

import (
	"path/filepath"
	"strings"
	"time"

	"scrcpydesk/internal/adb"
)

// ---------- adb server 健康探测与自愈（2026-12-14 与 macOS 对齐）----------

// knownDev 自愈时要重连的一台已知无线设备
type knownDev struct{ addr, sn string }

// serverStuckOwnGuide 僵死的是**我们自己**的 adb server 时给用户看的一句话。
// 这种情况下用户重启 app 就能恢复（退出时 KillServerHard 会把它清掉）。
//
// ⚠️ **自己的 server 绝不出长文案**：长文案是给「别人的 server」准备的，
// 那种情况 app 无权动手、才需要用户开命令行。
const serverStuckOwnGuide = "❗ adb 服务重启失败，请重启本 app 以恢复正常"

// serverStuckGuide 僵死的是**别人的** server（或查不到占用者）时的长文案。
//
// ⚠️ win 版是按 win 的实际情况重拟的（mac 那段是 pkill + ⌘+空格开终端，
// 照搬会误导用户）。逻辑与 mac 完全一致：app 不越界动手，给一段通用命令让用户自己清。
const serverStuckGuide = `❗ adb 服务卡死了，无法连接设备，需清理后台。
请用「命令提示符」执行如下代码：  taskkill /F /IM adb.exe
方法：按 Win + R，输入「cmd」，按回车打开命令提示符
然后粘贴代码：按 Ctrl + V，再按回车执行。
⚠️ 代价：所有连着的安卓设备都会断开，别的正在用 adb 的程序也会断线。
执行完重开本 App 就能恢复。`

// healMaxDuration 自愈最长持续时间。超过它一律视为「流程卡住了」，
// 所有让路判定失效、轮询照常恢复 —— 界面不会永久冻结在「正在恢复」。
// 正常流程实测 2~5 秒；给 90 秒是极宽松的兜底（start-server 12 秒 + 重连等待 5 秒都算进去）。
const healMaxDuration = 90 * time.Second

// healingActive 自愈是否**真的**在进行中（带兜底超时）。
//
// ⚠️ **所有「自愈让路」的判定都必须走这里，不要直接读 m.healing** ——
// 直接读的话，一旦自愈流程卡死（某个 adb 调用挂住），设备栏就永久冻结了。
//
// 调用方不需要持锁。
func (m *Model) healingActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.healingActiveLocked()
}

// healingActiveLocked 同上，但调用方**已经持有 m.mu**。
func (m *Model) healingActiveLocked() bool {
	if !m.healing {
		return false
	}
	if !m.healStartedAt.IsZero() && time.Since(m.healStartedAt) > healMaxDuration {
		return false // 卡住了，让路失效，轮询照常恢复
	}
	return true
}

// blockedByHealing 自愈期间的拦截：返回 true = 被拦下。
//
// ⚠️ **按钮外观不变、不禁用** —— 用户不操作的话界面完全无感地过去；
// 万一点了，只在日志说一声，不会撞上正在重启的 server。
// 投屏参数（画质 / 码率 / 帧率）不碰 adb，不走这里，照常可用。
func (m *Model) blockedByHealing() bool {
	if !m.healingActive() {
		return false
	}
	m.noteHealingBlocked()
	return true
}

// noteHealingBlocked 任何一次"被拦下的点击"都走这里：统一文案，黄色倒三角开头。
func (m *Model) noteHealingBlocked() {
	m.logfForce("⚠️ 正在恢复 adb 服务，请稍候")
}

// handleServerStuck 确诊僵死后的分流：
//   - 僵死的是**别人的** server / 查不到 → 不动粗（那是越界），出长文案
//   - 僵死的是**自己的** server：
//   - 投屏进行中 → **不自愈**（自愈要重启 server，会掐断投屏），出一行提示
//   - 否则 → 自动治愈，最多 2 次
func (m *Model) handleServerStuck() {
	pid, path, ok := adb.PortServerOwner()
	own := ok && samePath(path, m.adb.Bin)
	m.debugf("[健康] 5037 占用者：%s（%s）", pathOrUnknown(path, ok), ownWord(own))

	m.mu.Lock()
	running := m.running
	attempts := m.healAttempts
	// 已经在自愈中就别再触发一次（自愈期间 5037 本来就是半死的，
	// 探测到「僵死」是意料之中，不是新情况）。
	alreadyHealing := m.healingActiveLocked()
	m.mu.Unlock()

	if alreadyHealing {
		return
	}
	// 投屏中不自愈（自愈会掐断投屏，用户会以为是 app 抽风）
	if running {
		m.notifyStuck(own, "投屏中，不自愈")
		return
	}
	// 别人的 server / 查不到 → 不碰，出长文案
	if !own {
		m.notifyStuck(false, "别人的 server，不越界")
		return
	}
	// 自愈上限 2 次（防止 server 起来又僵死时无限循环重启）
	if attempts >= 2 {
		// 试满 2 次还僵死 → 说明不是「重启一下就好」，给短文案
		m.mu.Lock()
		m.serverStuckNotified = false
		m.logMuteUntil = time.Time{}
		m.mu.Unlock()
		m.notifyStuck(true, "自愈已试满 2 次，放弃")
		return
	}

	m.mu.Lock()
	m.healAttempts++
	attempt := m.healAttempts
	m.healing = true
	m.healStartedAt = time.Now()
	// 静默整个恢复过程（含随后的重连与下一轮轮询）的常规日志
	m.logMuteUntil = time.Now().Add(40 * time.Second)
	m.mu.Unlock()
	m.logfForce("检测到 adb server 异常，开始重启服务并尝试恢复…")
	m.flush()

	// 抓一份"已知无线设备"快照
	m.mu.Lock()
	var known []knownDev
	for key, st := range m.presence {
		if st == nil || st.LastIP == "" {
			continue
		}
		sn := st.Serial
		if sn == "" {
			sn = key
		}
		known = append(known, knownDev{st.LastIP + ":5555", sn})
	}
	m.mu.Unlock()

	go m.healServer(attempt, pid, known)
}

// healServer 自动治愈自己的 server（后台跑，不阻塞界面）。
//
// 流程：强杀自己的 server → 等端口释放 → 起新 server → 等 USB 重新枚举 → 立即重连设备。
// **设备栏全程冻结**（轮询已 return），所以用户看不到中间态，界面完全无感。
func (m *Model) healServer(attempt int, pid int, known []knownDev) {
	m.debugf("[自愈] 第 %d 次：强杀自己的 server + 重启", attempt)

	// ⚠️ **不能用进程名杀**（会波及 Android Studio 等其它工具）——
	// 按 netstat 查到的进程号强杀，路径已核对过是我们自己的。
	if pid > 0 {
		if adb.KillProcess(pid) {
			m.debugf("[自愈] 已强杀进程 %d", pid)
		} else {
			m.debugf("[自愈] 强杀进程 %d 失败", pid)
		}
	} else {
		m.debugf("[自愈] 没拿到进程号，跳过强杀")
	}

	// ⚠️ **必须等 5037 彻底释放**（macOS 上实测踩过）：
	// 强杀之后立刻 start-server 会报连接被重置，端口上的残留连接还没散干净。
	// 最多等 2 秒，每 0.2 秒查一次。
	for i := 0; i < 10; i++ {
		if !adb.PortServerListening() {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	// ⚠️ **超时必须给够**（macOS 上实测）：3 秒会超时 ——
	// 新 server 要清理残留连接、重建设备通道，实测要 5~10 秒。
	// 期间按钮点击被 healing 拦截、设备栏冻结，用户看到的是「正在恢复 adb 服务」。
	r := m.adb.StartServerTimeout(12 * time.Second)
	if r != nil {
		// ⚠️ **报错不等于服务没起来**（2026-12-14 真机实测踩到）：
		// 强杀之后、端口还没散干净的那一小段时间里，任何一个 adb 客户端命令
		// 都会「顺手」自己拉起一个新 server。于是自愈的 start-server 和它撞车 ——
		// 自愈这边报 `failed to start daemon`，但服务其实已经被对方拉起来了。
		// 实测表现：日志出「重启失败，请重启 app」，设备却随后正常重连、投屏也正常。
		//
		// 所以**必须复核一次**：服务已经能正常应答就按成功继续，绝不误报失败。
		if adb.ProbeServerHealth(2*time.Second) == adb.ServerAlive {
			m.debugf("[自愈] start-server 报错（%v），但复核探测显示服务已活，按成功继续", r)
		} else {
			m.debugf("[自愈] start-server 失败：%v，复核确认服务确实没起，放弃自愈", r)
			m.mu.Lock()
			m.healing = false
			m.healStartedAt = time.Time{}
			// ⚠️ 必须重置再提示：之前出过的提示是「正在恢复」，
			// 现在情况变成「自愈失败」，不能因为发过一次就静默（用户会看不到任何说明）。
			m.serverStuckNotified = false
			m.logMuteUntil = time.Time{}
			m.mu.Unlock()
			// ⚠️ 自己的 server 一律短文案 —— 重启 app 时退出流程会把它清掉，
			// 比让用户开命令行跑命令省事得多。
			m.notifyStuck(true, "自愈失败")
			m.flush()
			return
		}
	}
	m.debugf("[自愈] start-server 成功，等 USB 重新枚举")

	// ⚠️ 等 USB 重新枚举：server 重启后 USB 设备要时间才回来，
	// 查早了会读到空、设备栏闪一下。取保守值 2 秒（mac 上未在真机 USB 实测过）。
	time.Sleep(2 * time.Second)

	// ⚠️ 关键：**先把设备连回来，再解除 healing**。
	// 否则解除的那几秒里轮询读到空列表，会把两台都标成离线（实测闪 2~7 秒）。
	for _, k := range known {
		m.adb.ConnectTimeout(k.addr, 3*time.Second)
	}
	for i := 0; i < 10; i++ { // 最多等 5 秒，看到设备回来就立刻继续
		if list, err := m.adb.Devices(); err == nil && len(list) > 0 {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}

	m.mu.Lock()
	m.healing = false
	m.healStartedAt = time.Time{}
	m.serverStuckNotified = false
	m.healGraceUntil = time.Now().Add(2 * time.Second)
	m.mu.Unlock()
	m.logfForce("adb server 成功重启，已恢复")
	// 静默再延 15 秒：盖住随后的重连与下一轮轮询（它们会重复报
	// 「检测到 WiFi / 检测到 USB / 有线兜底」，用户看着像出问题了）
	m.mu.Lock()
	m.logMuteUntil = time.Now().Add(15 * time.Second)
	m.mu.Unlock()
	// 立刻主动重连已知无线设备（复用自动重连逻辑，带 SN 核对），
	// 不等下一轮轮询 —— 这样设备栏不会出现空窗。
	m.retryOfflineWireless()
	m.flush()
}

// notifyStuck 出僵死提示（每次僵死只出一次，服务恢复后重置）
func (m *Model) notifyStuck(own bool, reason string) {
	m.mu.Lock()
	if m.serverStuckNotified {
		m.mu.Unlock()
		return
	}
	m.serverStuckNotified = true
	m.mu.Unlock()
	m.debugf("[健康] 出提示（%s）", reason)
	if own {
		m.logfForce("%s", serverStuckOwnGuide)
	} else {
		m.logfForce("%s", serverStuckGuide)
	}
	m.flush()
}

// samePath 判断两个路径是不是同一个可执行文件（大小写不敏感 + 分隔符归一）
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	na := strings.ToLower(filepath.Clean(a))
	nb := strings.ToLower(filepath.Clean(b))
	return na == nb
}

func pathOrUnknown(p string, ok bool) string {
	if !ok || p == "" {
		return "查不到"
	}
	return p
}

func ownWord(own bool) string {
	if own {
		return "我们自己的"
	}
	return "别人的"
}
