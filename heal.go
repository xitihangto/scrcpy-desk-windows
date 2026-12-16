package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"scrcpydesk/internal/adb"
)

// ---------- adb server 健康探测与自愈（2026-12-14 与 macOS 对齐）----------

// knownDev 自愈时要重连的一台已知无线设备
type knownDev struct{ addr, sn string }

// serverStuckOwnGuide 僵死的是**我们自己**的 adb server 时给用户看的一句话。
// 这种情况下用户重启 app 就能恢复（退出时 ShutdownServer 会把它清掉）。
//
// ⚠️ **自己的 server 绝不出长文案**：长文案是给「别人的 server」准备的，
// 那种情况 app 无权动手、才需要用户开命令行。
const serverStuckOwnGuide = "❗ adb 服务重启失败，请重启本 app 以恢复正常"

// serverStuckOwnWhileProjecting 投屏进行中 + 自己的 server 僵死：**没有尝试过重启**
// （投屏中不自愈），所以不能说「重启失败」。投屏结束后下一轮才会尝试自愈。
//
// ⚠️ 2026-12-16 用户定：文案必须和实际行为对上。
const serverStuckOwnWhileProjecting = "❗ adb服务端口无响应，投屏结束后将尝试重启服务"

// serverStuckGuide 僵死的是**别人的** server（或查不到占用者）时的长文案。
//
// ⚠️ win 版是按 win 的实际情况重拟的（mac 那段是 pkill + ⌘+空格开终端，
// 照搬会误导用户）。逻辑与 mac 完全一致：app 不越界动手，给一段命令让用户自己清。
//
// ⚠️ **命令必须按实测到的进程号给**（2026-12-14 用户定 / 真机实测踩到）：
// 原来给的是 `taskkill /F /IM adb.exe` —— 只杀进程名叫 adb.exe 的东西。
// 占用者只要不是 adb（实测是用户自己用 PowerShell 起的假服务），
// 用户照做完全无效、端口一直被占、app 每轮都判僵死并跳过 → 表现为「界面在、设备栏永远不更新」。
// app 其实**已经查到了**进程号和完整路径，文案里却没带上，白白浪费。
// ⚠️ **最后一句不能说「重开本 App」**（2026-12-14 真机实测推翻）：
// 用户手打那条命令之后**什么都没做** —— 轮询自己发现服务活了，两台设备自动重连回来
// （还核对了序列号），投屏 / 取消 / 重新探测全部正常。日志印证：
//
//	[健康] 5037 占用者：查不到        ← 用户清掉了占用者
//	[健康] adb server 已恢复响应
//	[自动重连] 192.168.1.21:5555 成功，SN 核对通过
//	[自动重连] 192.168.1.12:5555 成功，SN 核对通过
//
// 所以写「执行完不用重开本 App —— 服务一恢复，设备会自动连回来」，
// 免得用户白重启一次（重启会丢掉设备栏的选择状态）。
func serverStuckGuide(pid int, path string) string {
	if pid > 0 {
		who := path
		if who == "" {
			who = "未知程序"
		}
		return fmt.Sprintf(`❗ adb 服务卡死了，无法连接设备，需清理后台。
5037 端口被「%s」占用（进程号 %d）。
请用「命令提示符」执行如下代码：  taskkill /F /PID %d
方法：按 Win + R，输入「cmd」，按回车打开命令提示符
然后粘贴代码：按 Ctrl + V，再按回车执行。
⚠️ 代价：所有连着的安卓设备都会断开，别的正在用 adb 的程序也会断线。
执行完不用重开本 App —— 服务一恢复，设备会自动连回来。`, who, pid, pid)
	}
	// 查不到占用者（netstat 超时 / 没有 LISTENING 那一条）→ 没进程号可给，只能给通用命令
	return `❗ adb 服务卡死了，无法连接设备，需清理后台。
没查到是哪个程序占着 5037 端口。
请用「命令提示符」执行如下代码：  taskkill /F /IM adb.exe
方法：按 Win + R，输入「cmd」，按回车打开命令提示符
然后粘贴代码：按 Ctrl + V，再按回车执行。
⚠️ 代价：所有连着的安卓设备都会断开，别的正在用 adb 的程序也会断线。
执行完不用重开本 App —— 服务一恢复，设备会自动连回来。`
}

// healingOrGrace 自愈是否进行中 / 是否还在自愈成功后的宽限期内。
// **在途轮询丢弃用**（SELF_HEAL.md 踩坑 5 第三条）：读完设备列表、写设备栏之前查一次。
func (m *Model) healingOrGrace() (healing bool, inGrace bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.healing, time.Now().Before(m.healGraceUntil)
}

// healingNow 自愈是否进行中（调用方不持锁）。
//
// ⚠️ **确诊僵死那一刻起，app 内部所有会跑 adb 的后台动作都必须从这里让路**
// （2026-12-14 用户定的 A 方案）。理由：自愈要强杀 server 再起新的，
// 这中间 5037 是空的 / 半死的，任何一条漏网的 adb 命令都会：
//
//	① 读到空设备列表 → 设备栏全标离线（实测闪屏）；
//	② adb 客户端发现没有 server 会**自己抢着起一个** → 和自愈的 start-server 撞车。
//
// 自愈排在这些动作后面的话，前面每一个都要白等满超时，界面就一直冻着（mac 实测 17 秒）。
func (m *Model) healingNow() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.healing
}

// blockedByHealing 自愈期间的拦截：返回 true = 被拦下。
//
// ⚠️ **按钮外观不变、不禁用** —— 用户不操作的话界面完全无感地过去；
// 万一点了，只在日志说一声，不会撞上正在重启的 server。
// 投屏参数（画质 / 码率 / 帧率）不碰 adb，不走这里，照常可用。
func (m *Model) blockedByHealing() bool {
	if !m.healingNow() {
		return false
	}
	m.noteHealingBlocked()
	return true
}

// noteHealingBlocked 任何一次"被拦下的点击"都走这里：统一文案（2026-12-14 用户定，不带三角）。
func (m *Model) noteHealingBlocked() {
	m.logfForce("正在恢复 adb 服务，请稍后再尝试点击")
}

// ——— 僵死期间记住设备栏选择（2026-12-14 用户定）———

// stuckPickHoldDuration 服务恢复后多久之内仍然不判掉线。
//
// 要盖住「服务刚活、设备还在重连」那一小段：实测服务恢复后 0.3 秒内两台就自动重连回来了，
// 但那是设备本来就在线的情况；设备要重新握手时会慢一些。给 8 秒足够宽裕。
const stuckPickHoldDuration = 8 * time.Second

// snapshotPickForStuck 真自愈开始那一刻拍一张选择快照。
//
// ⚠️ **只有真自愈才拍**（2026-12-14 用户定）：真自愈要尽量无打扰 ——
// app 自己就能恢复，不该让用户重选设备。「别人的 server」和「投屏中」不在此列：
// 前者本来就要用户自己开终端清理（用户干预型操作，做完再选一次没关系），
// 后者投屏已经被掐断、用户必然要重新操作。
//
// 已有快照时不覆盖（自愈期间每 2 秒都会再确诊一次，不能把用户期间的手动改选冲掉）。
func (m *Model) snapshotPickForStuck() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stuckPickValid {
		return // 已经有快照了，别覆盖
	}
	if m.userPicked == "" {
		// 本来就没人被选中 —— 记一个「有效但为空」的快照，
		// 免得僵死期间用户手选了一台、恢复后又被当成「僵死前的选择」覆盖掉。
		m.stuckPickSN = ""
		m.stuckPickValid = true
		m.debugf("[选择] 僵死确诊：当时无人被选中，记空快照")
		return
	}
	m.stuckPickSN = m.userPicked
	m.stuckPickValid = true
	m.debugf("[选择] 僵死确诊：记住选择 %s", m.userPicked)
}

// invalidateStuckPick 用户手动改选 / 取消 / 重置 / 重新探测时调用：快照作废。
//
// 僵死期间用户自己动了选择，就以用户最新操作为准，恢复时**不许**再拿旧快照覆盖回去。
func (m *Model) invalidateStuckPickLocked(why string) {
	if !m.stuckPickValid && m.stuckPickSN == "" {
		return
	}
	m.stuckPickValid = false
	m.stuckPickSN = ""
	m.stuckPickHoldUntil = time.Time{}
	m.debugf("[选择] 僵死快照作废（%s）", why)
}

// pickHoldLocked 自愈中 / 恢复宽限内 → 不判掉线（选择对账要跳过）。
// **调用方必须已持有 m.mu。**
//
// ⚠️ **只保护真自愈**（2026-12-14 用户定）：
// 「别人的 server」僵死**不在保护范围内** —— 那种情况本来就要用户自己开终端清理，
// 属于用户干预型操作，做完让他再选一次设备也没关系。
// 真自愈则要尽量无打扰：app 自己就能恢复，用户不该被要求重选。
func (m *Model) pickHoldLocked() bool {
	if m.healing {
		return true
	}
	return !m.stuckPickHoldUntil.IsZero() && time.Now().Before(m.stuckPickHoldUntil)
}

// releaseStuckPick 服务恢复后调用：给一段宽限，宽限内不判掉线；宽限过后照旧。
//
// ⚠️ **不主动把选择写回去** —— 僵死期间选择根本没被清（对账被跳过了），
// 快照只是「万一被清掉了，恢复时能还原」用的。设备回来就自然还是选中状态；
// 设备真的没回来，宽限期过了照旧清掉，不留孤儿标记。
func (m *Model) releaseStuckPick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.stuckPickValid {
		return
	}
	sn := m.stuckPickSN
	// 僵死期间选择被清掉了（正常不会发生，兜底还原）
	if sn != "" && m.userPicked == "" {
		if st, ok := m.presence[sn]; ok && st != nil {
			m.userPicked = sn
			for k, s := range m.presence {
				if s != nil {
					s.IsPicked = (k == sn)
				}
			}
			m.debugf("[选择] 服务恢复：还原僵死前的选择 %s", sn)
		}
	}
	m.stuckPickValid = false
	m.stuckPickSN = ""
	m.stuckPickHoldUntil = time.Now().Add(stuckPickHoldDuration)
	m.debugf("[选择] 服务恢复：%.0f 秒内不判掉线，等设备重连", stuckPickHoldDuration.Seconds())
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
	m.mu.Unlock()

	// 投屏中不自愈（自愈会掐断投屏，用户会以为是 app 抽风）
	if running {
		// ⚠️ 投屏中**不弹窗**（会盖住画面），所以文案不能说「已弹出处理窗口」。
		m.notifyStuck(own, "投屏中，不自愈", pid, path, true)
		return
	}
	// 别人的 server / 查不到 → 不碰，弹修复弹窗（log 只留一行）
	if !own {
		m.notifyStuck(false, "别人的 server，不越界", pid, path, false)
		m.presentStuckDialogIfNeeded(pid, path, ok)
		return
	}
	// 自愈上限 2 次（防止 server 起来又僵死时无限循环重启）
	if attempts >= 2 {
		// 试满 2 次还僵死 → 说明不是「重启一下就好」，给短文案
		m.mu.Lock()
		m.serverStuckNotified = false
		m.logMuteUntil = time.Time{}
		m.mu.Unlock()
		m.notifyStuck(true, "自愈已试满 2 次，放弃", pid, path, false)
		return
	}

	// ⚠️ **只有真自愈才拍选择快照**（2026-12-14 用户定）：
	// 真自愈要尽量无打扰 —— app 自己就能恢复，不该让用户重选设备。
	// 「别人的 server」和「投屏中」不在此列：前者本来就要用户自己开终端清理
	// （用户干预型操作，做完再选一次没关系），后者投屏已经被掐断、用户必然要重新操作。
	m.snapshotPickForStuck()

	m.mu.Lock()
	m.healAttempts++
	attempt := m.healAttempts
	m.healing = true
	// 静默整个恢复过程的常规日志（自愈自己的三句话走 logfForce，不受影响）。
	// 40 秒是「万一流程卡住，静默也能自己到期」的兜底 —— 用时间戳不用开关就是为这个。
	m.logMuteUntil = time.Now().Add(40 * time.Second)
	m.mu.Unlock()
	m.logfForce("⚠️ 检测到 adb server 异常，开始重启服务并尝试恢复…")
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

	go m.healServer(attempt, pid, known, false)
}

// healServer 自动治愈自己的 server（后台跑，不阻塞界面）。
//
// 流程：强杀自己的 server → 等端口释放 → 起新 server → 等 USB 重新枚举 → 立即重连设备。
// **设备栏全程冻结**（轮询已 return），所以用户看不到中间态，界面完全无感。
func (m *Model) healServer(attempt int, pid int, known []knownDev, authorized bool) {
	if authorized {
		m.debugf("[弹窗③] 用户当场授权，代执行一次：强杀占用进程 + 重启服务")
	} else {
		m.debugf("[自愈] 第 %d 次：强杀自己的 server + 重启", attempt)
	}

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
	// ⚠️ **总预算 2 秒，看表算时间、不数次数**（2026-12-14 用户定）：
	// 原来是「最多 10 次 × 每次 netstat + 0.2 秒」，netstat 一变慢，
	// 单次 2 秒超时 × 10 次最坏就是 20 多秒，远超「等 2 秒」的本意。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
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
		// ⚠️ **报错不等于服务没起来**（2026-12-14 真机实测踩到，用户定必须做）：
		// 强杀之后、端口还没散干净的那一小段时间里，任何一个 adb 客户端命令
		// 都会「顺手」自己拉起一个新 server —— 自愈的 start-server 和它撞车，
		// 自愈这边报 `failed to start daemon`，但服务其实已经被对方拉起来了。
		// 实测表现：界面出「重启失败，请重启 app」，设备却随后正常重连、投屏也正常。
		//
		// 这一条兜的是 **app 外部**的干扰（用户开着 Android Studio、在终端敲了 adb）——
		// app 内部的漏网动作已经被 healingNow 全面挡住了。
		// 代价：只在报错时才多探测一次（1~2 秒），正常路径零开销。
		if adb.ProbeServerHealth(2*time.Second) != adb.ServerAlive {
			m.debugf("[自愈] start-server 失败：%v，复核确认服务确实没起，放弃自愈", r)
			m.mu.Lock()
			m.healing = false
			m.mu.Unlock()
			if authorized {
				// ③ 失败：弹窗留着让用户自己关（② 仍可用），不循环重试
				m.failAuthorizedClean()
				return
			}
			m.mu.Lock()
			// ⚠️ 必须重置再提示：之前出过的提示是「正在恢复」，
			// 现在情况变成「自愈失败」，不能因为发过一次就静默（用户会看不到任何说明）。
			m.serverStuckNotified = false
			m.logMuteUntil = time.Time{}
			m.mu.Unlock()
			// ⚠️ 自己的 server 一律短文案 —— 重启 app 时退出流程会把它清掉，
			// 比让用户开命令行跑命令省事得多。
			m.notifyStuck(true, "自愈失败", pid, "", false)
			m.flush()
			return
		}
		m.debugf("[自愈] start-server 报错（%v），但复核探测显示服务已活，按成功继续", r)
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
	m.serverStuckNotified = false
	m.healGraceUntil = time.Now().Add(2 * time.Second)
	// ⚠️ **恢复提示一出，静默立刻清零**（2026-12-14 用户定）：
	// 恢复后不再静默任何东西 —— 投屏日志、任何 log 都必须直接恢复显示。
	// 恢复后那 2 秒宽限（轮询跳过、设备栏保持上一帧）负责兜住闪屏，不是靠静默。
	m.logMuteUntil = time.Time{}
	m.mu.Unlock()
	// ③（用户授权代执行）的成功提示由 markStuckRecovered 统一出；
	// 自己的 server 自愈沿用原来那句，一字不动。
	if !authorized {
		m.logfForce("⚠️ adb server 成功重启，已恢复")
	}
	m.markStuckRecovered(false)
	if authorized {
		m.resumeInitAfterStuck()
	}
	// ⚠️ **解除 healing 之后必须立刻推一次快照**（2026-12-14 真机实测踩到）：
	// 前端那层透明遮罩是靠快照里的 `healing` 字段撤掉的。
	// 原来这里没有立刻 flush，要等下面的 retryOfflineWireless() 跑完才推 ——
	// 而重连每台设备最多等 1.5 秒，于是出现「提示已恢复、但点击仍被遮罩吞掉」的窗口。
	// 实测界面日志同一秒两行：
	//   [20:56:23] ⚠️ adb server 成功重启，已恢复
	//   [20:56:23] 正在恢复 adb 服务，请稍后再尝试点击   ← 用户点了，被遮罩吞了
	// 现在提示与撤遮罩是同一帧：用户看到「已恢复」就能点。
	m.flush()
	// 选择快照：给一段宽限不判掉线，等设备重连回来（2026-12-14 用户定）
	m.releaseStuckPick()
	// 立刻主动重连已知无线设备（复用自动重连逻辑，带 SN 核对），
	// 不等下一轮轮询 —— 这样设备栏不会出现空窗。
	m.retryOfflineWireless()
	// 重连有结果了再推一次，设备栏补上最新状态
	m.flush()
}

// notifyStuck 出僵死提示（每次僵死只出一次，服务恢复后重置）
//
// whileProjecting = true 表示**投屏进行中**：这一路既不弹窗也不重启服务，
// 所以文案必须和实际行为对上（2026-12-16 用户定）。
func (m *Model) notifyStuck(own bool, reason string, ownerPID int, ownerPath string, whileProjecting bool) {
	m.mu.Lock()
	if m.serverStuckNotified {
		m.mu.Unlock()
		return
	}
	m.serverStuckNotified = true
	m.mu.Unlock()
	m.debugf("[健康] 出提示（%s）", reason)
	if own {
		if whileProjecting {
			m.logfForce("%s", serverStuckOwnWhileProjecting)
		} else {
			m.logfForce("%s", serverStuckOwnGuide)
		}
	} else {
		// 2026-12-16 用户定：别人的 server 改成弹窗，log 框只留一行；
		// 完整长文案只进 debug.log（排查时还能捞到原文）。
		m.debugf("[健康] 完整长文案（已改为弹窗，仅进 debug.log）：\n%s", serverStuckGuide(ownerPID, ownerPath))
		// ⚠️ 投屏中**不弹窗**（presentStuckDialogIfNeeded 里有 running 闸门），
		//    这时绝不能说「已弹出处理窗口」—— 投屏结束后下一轮才会弹。
		if whileProjecting {
			m.logfForce("❗ adb服务端口无响应，投屏结束后将弹出处理窗口")
		} else {
			m.logfForce("❗ adb服务端口无响应，已弹出处理窗口")
		}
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
