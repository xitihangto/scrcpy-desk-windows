package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"scrcpydesk/internal/adb"
)

// StuckState 僵死修复弹窗的状态（别人的 server，2026-12-16 用户定，设计稿 v0.10）。
//
// ⛔ 三条红线：绝不无感自发执行 / 授权只对本次生效（勾选不落盘、不记忆）/
// 先摆事实（进程名 + 进程号 + 路径 + 完整命令）再让用户勾。
type StuckState struct {
	Shown       bool   `json:"shown"`
	Phase       string `json:"phase"` // stuck / cleaning / failed / recovered
	PID         int    `json:"pid"`
	Path        string `json:"path"`        // 完整路径；空 = 拿不到
	Name        string `json:"name"`        // 进程名（路径末段）；拿不到路径 → 未知程序
	Cmd         string `json:"cmd"`         // ① 复制 / ③ 执行的同一条命令
	CanClean    bool   `json:"canClean"`    // ③ 可不可用（没进程号就没得杀）
	DetectedAt  string `json:"detectedAt"`  // HH:mm
	RecoveredAt string `json:"recoveredAt"` // HH:mm
	Countdown   int    `json:"countdown"`
	CanReopen   bool   `json:"canReopen"` // 1 号卡第三行入口能不能点（投屏中禁用）
	// Active 是否处于「别人的 server 僵死」期间（不管弹窗开没开、投不投屏）。
	// 1 号卡用它决定：第三行换文案 + 「重新探测」临时变成「尝试恢复」。
	// ⚠️ 2026-12-16 用户定：第三行文字太小、不宜加按钮，原来的 `›` 可点入口太难点中，
	//    改成箭头指向右上角按钮，由按钮来重开弹窗。
	Active bool `json:"active"`
	// CleanedByApp ③「帮我清理」是否由 app 代执行过。
	// 用来区分「③ 成功恢复」（按钮变绿「清理成功」）与「① 用户自己清理后恢复」（按钮保持「帮我清理」）。
	// ⚠️ 任何恢复都要出绿色胶囊「已恢复端口响应」—— 不限于 ③（2026-12-16 用户定）。
	CleanedByApp bool `json:"cleanedByApp"`
}

// stuckProcessNameLocked 进程名（路径末段）。拿不到路径 → 「未知程序」（**兜底**，不是固定文案）。
// 路径过长被省略号截掉时，至少这一行还是全的。
func stuckProcessNameLocked(path string) string {
	if path == "" {
		return "未知程序"
	}
	base := filepath.Base(path)
	if base == "." || base == string(filepath.Separator) {
		return "未知程序"
	}
	return base
}

// stuckCommandLocked ① 复制 / ③ 执行的同一条命令（按实测进程号给；查不到退回通用命令）
func stuckCommandLocked(pid int) string {
	if pid <= 0 {
		return "taskkill /F /IM adb.exe"
	}
	return fmt.Sprintf("taskkill /F /PID %d", pid)
}

// ── 弹出 / 关闭 / 重开 ──

// presentStuckDialogIfNeeded 确诊「别人的 server」僵死 → 弹窗。每次僵死只弹一次；投屏中不弹。
func (m *Model) presentStuckDialogIfNeeded(pid int, path string, ok bool) {
	m.mu.Lock()
	if m.vpnWarnActive { // VPN 提示最高优先级：不再弹别人的 server 弹窗
		m.mu.Unlock()
		return
	}
	running := m.running
	done := m.stuckRoundDone
	m.mu.Unlock()
	if running || done {
		return
	}
	m.mu.Lock()
	m.stuckRoundDone = true
	m.stuckReleaseGaveUp = false // 新一轮僵死：允许再次收口
	m.stuckPID = pid
	if ok {
		m.stuckPath = path
	} else {
		m.stuckPath = ""
	}
	m.stuckPhase = "stuck"
	m.stuckCleanedByApp = false
	m.stuckDetectedAt = time.Now()
	m.stuckRecoveredAt = time.Time{}
	m.stuckCountdown = 3
	m.stuckDialogShown = true
	m.mu.Unlock()
	m.debugf("[弹窗] 别人的 server 僵死 → 弹出修复弹窗（pid=%d path=%s）", pid, pathOrUnknown(path, ok))
	m.flush()
}

// closeStuckDialog 用户手动关闭：本轮不再自动弹，只留 1 号卡红色入口常驻可点
func (m *Model) closeStuckDialog() {
	m.mu.Lock()
	m.stuckDialogShown = false
	m.mu.Unlock()
	m.debugf("[弹窗] 用户关闭（本轮不再自动弹，1 号卡入口仍可重开）")
	m.flush()
}

// reopenStuckDialog 1 号卡入口：随时重开（投屏中禁用；已恢复后自然失效）
func (m *Model) reopenStuckDialog() {
	m.mu.Lock()
	if !m.stuckRoundDone || m.running || m.stuckPhase == "recovered" || m.vpnWarnActive {
		m.mu.Unlock()
		return
	}
	m.stuckDialogShown = true
	m.mu.Unlock()
	m.flush()
}

// ── ① 的两个按钮（都不越界）──

// copyStuckCommand 只写剪贴板（clip.exe），不执行任何东西
func (m *Model) copyStuckCommand() {
	m.mu.Lock()
	text := stuckCommandLocked(m.stuckPID)
	m.mu.Unlock()

	c := exec.Command("clip.exe")
	c.Stdin = strings.NewReader(text)
	hideChildWindow(c) // 隐藏窗口，别闪黑框
	if err := c.Run(); err != nil {
		m.logf("⚠️ 复制失败：%v", err)
		m.flush()
		return
	}
	m.debugf("[弹窗] 已复制命令：%s", text)
}

// openCommandPrompt 打开一个**新的命令行窗口**，新标签兜底；始终**不送任何字符进去**（不预填、不执行）。
//
// ⚠️ 2026-12-16 真机踩坑：原来直接 `exec.Command(cmd.exe).Start()`，Go 在没给 Stdin 时
// 默认接 os.DevNull → cmd 读到 EOF 立刻退出 → **只闪一下黑窗口**（用户实测：已有 PowerShell 开着时更明显）。
// 现在用 `cmd /c start "" cmd.exe`：start 起的进程有自己独立的控制台和 stdin，不会被父进程句柄带崩。
// 启动器那个 `cmd /c` 自己必须隐藏（hideChildWindow），否则会多闪一个黑框 —— 真正可见的是 start 出来的窗口。
//
// 兜底：新窗口起不来时，尝试在已有 Windows Terminal 窗口里开新标签（`wt.exe -w 0 new-tab`）。
// ⛔ 红线不变：**绝不预填命令、绝不替用户回车**。
func (m *Model) openCommandPrompt() {
	launcher := exec.Command(`C:\Windows\System32\cmd.exe`, "/c", "start", "",
		`C:\Windows\System32\cmd.exe`)
	hideChildWindow(launcher) // 启动器本身别闪黑框
	if err := launcher.Run(); err == nil {
		m.debugf("[弹窗] 已打开命令行新窗口（不预填、不执行）")
		m.flush()
		return
	} else {
		m.debugf("[弹窗] 开新窗口失败：%v", err)
	}

	// 兜底：已有 Windows Terminal 窗口里开新标签
	tab := exec.Command("wt.exe", "-w", "0", "new-tab")
	if err := tab.Start(); err != nil {
		m.logf("⚠️ 打开命令行失败：%v", err)
		m.flush()
		return
	}
	m.debugf("[弹窗] 已打开命令行新标签（不预填、不执行）")
	m.flush()
}

// ── ③ 帮我清理（用户当场授权，app 代执行一次）──

// startAuthorizedClean ⚠️ 不占用「自己的 server 最多 2 次」的额度（healAttempts 不动）；
// ⚠️ 失败不循环重试；⚠️ 授权不落盘、不记忆（勾选框是前端弹窗里的局部状态）。
func (m *Model) startAuthorizedClean() {
	m.mu.Lock()
	if m.stuckPhase != "stuck" || m.stuckPID <= 0 || m.vpnWarnActive {
		m.mu.Unlock()
		return
	}
	pid := m.stuckPID
	m.stuckPhase = "cleaning"
	m.stuckCleanedByApp = true
	m.healing = true // 复用现有遮罩 + 全员让路
	m.logMuteUntil = time.Now().Add(40 * time.Second)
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

	m.snapshotPickForStuck() // 强杀会断设备，先记住选择
	m.logfForce("⚠️ 已按授权结束占用进程 %d，正在重启 adb 服务", pid)
	m.flush()
	go m.healServer(0, pid, known, true)
}

// failAuthorizedClean ③ 失败：弹窗留着让用户自己关（② 仍可用）
func (m *Model) failAuthorizedClean() {
	m.mu.Lock()
	m.stuckPhase = "failed"
	m.logMuteUntil = time.Time{}
	m.mu.Unlock()
	m.logfForce("❗ 结束占用进程后 adb 服务未能恢复，请重启电脑")
	m.debugf("[弹窗] ③ 失败，弹窗保留，等用户自己关")
	m.flush()
}

// markStuckRecovered 服务恢复（① 用户自己清掉 / ③ 代执行成功）→ 头部变绿 + 3 秒倒计时自动关闭。
//
// releasedOnly = true 表示**端口已释放但服务还没起来**（占用进程被结束了）——
// 这在僵死弹窗里就算「僵死已解除」，补做初始化时 ResetServer 会把服务起起来。
// ⚠️ 2026-12-16 真机踩坑：原来只认 ServerAlive，用户自己 taskkill 完端口空着，
//
//	永远等不到恢复 → **初始化卡死不动**。
func (m *Model) markStuckRecovered(releasedOnly bool) {
	m.mu.Lock()
	hadRound := m.stuckRoundDone
	shown := m.stuckDialogShown
	m.stuckRoundDone = false // 下一轮僵死可以再弹
	// ⚠️ **僵死标志必须一起复位**（2026-12-16 用户定）：
	// 原来只有「探到 ServerAlive」那条分支复位 serverStuckNotified，端口释放这条**漏了** ——
	// 结果 1 号卡红点常驻（读 serverStuckNotified）、但箭头入口和「尝试恢复」已经没了
	// （读 stuckRoundDone），而且轮询网段扫描 /
	// 复活 worker 开头都有 `if m.serverStuckNotified { return }`，设备永远回不来。
	// 这里复位是安全的：调用方只有「探到 alive / 探到端口已释放 / healServer 成功」三种，
	// 都意味着僵死确实解除了；若之后又僵死，下一轮会重新确诊并弹新一轮弹窗。
	if hadRound {
		m.serverStuckNotified = false
		m.healAttempts = 0
	}
	m.mu.Unlock()
	if !hadRound {
		return // 本轮没弹过窗（自己的 server 自愈）→ 不出这条
	}
	if releasedOnly {
		m.logfForce("✅ adb 服务端口已恢复")
	} else {
		m.logfForce("✅ adb 服务端口已恢复响应，设备将自动重新连接")
	}
	if !shown {
		m.flush()
		return
	}
	m.mu.Lock()
	m.stuckPhase = "recovered"
	m.stuckRecoveredAt = time.Now()
	m.stuckCountdown = 3
	m.mu.Unlock()
	m.flush()
	go func() {
		for i := 3; i >= 1; i-- {
			m.mu.Lock()
			m.stuckCountdown = i
			m.mu.Unlock()
			m.flush()
			time.Sleep(1 * time.Second)
		}
		m.mu.Lock()
		m.stuckDialogShown = false
		m.mu.Unlock()
		m.debugf("[弹窗] 恢复后倒计时结束，自动关闭")
		m.flush()
	}()
}

// ── 固定流程前的一次性健康闸门（2026-12-16 用户定）──

// preflightForeignStuck 别人的 server 占着 5037 且不回应时，初始化注定完不成
// （预热里的 kill/start 都会白等满超时、扫描也读不到设备）—— 所以先探一次，
// 不通过就只弹修复弹窗、**不开始预热与扫描**。返回 true = 拦下。
// ⚠️ 只拦「别人的」：自己的 server 不健康**不拦**，预热里的 kill+start 本来就能治好它。
func (m *Model) preflightForeignStuck() bool {
	if m.vpnFrozen() {
		return false // 已进入 VPN 提示冻结态：不再走 stuck 闸门
	}
	if adb.ProbeServerHealth(1*time.Second) == adb.ServerAlive {
		return false
	}
	pid, path, ok := adb.PortServerOwner()
	if !ok {
		return false // 没人占 → 正常冷启动
	}
	if samePath(path, m.adb.Bin) {
		return false // 自己的 → 照旧走预热
	}
	m.debugf("[闸门] 5037 被别人的进程占着且不回应：%s（pid %d）→ 不开始初始化，直接弹修复弹窗",
		pathOrUnknown(path, ok), pid)
	m.mu.Lock()
	m.initBlockedByForeign = true
	m.mu.Unlock()
	m.notifyStuck(false, "初始化前闸门：别人的 server 占着 5037 且不回应", pid, path, false)
	m.presentStuckDialogIfNeeded(pid, path, ok)
	return true
}

// watchBlockedInit 闸门拦下期间每 2 秒探一次：服务恢复 → 弹窗变绿倒计时 → 补做初始化。
// （初始化没开始时轮询是跳过的，所以必须单独盯。）
func (m *Model) watchBlockedInit() {
	for {
		time.Sleep(2 * time.Second)
		m.mu.Lock()
		blocked := m.initBlockedByForeign
		healing := m.healing
		frozen := m.vpnWarnActive
		m.mu.Unlock()
		if !blocked || frozen {
			return
		}
		// ③ 正在代执行 → 收口交给 healServer 自己走，别抢在它前面判恢复
		if healing {
			continue
		}
		switch adb.ProbeServerHealth(1 * time.Second) {
		case adb.ServerAlive:
			m.markStuckRecovered(false)
			m.resumeInitAfterStuck()
			return
		case adb.ServerNotRunning:
			// ⚠️ 端口已释放 = 占用进程被结束了（用户自己 taskkill，或 ③ 杀掉了）。
			// 僵死已经解除，必须收口 + 补做初始化 —— runDetect(true) 里的 ResetServer 会把服务起起来。
			// （原来只认 ServerAlive，用户自己杀完进程后端口空着，永远等不到恢复，初始化就卡死。）
			m.debugf("[闸门] 5037 已释放（占用进程已结束）→ 僵死解除，补做初始化")
			m.markStuckRecovered(true)
			m.resumeInitAfterStuck()
			return
		}
	}
}

// resumeInitAfterStuck 闸门拦下过、现在服务恢复了 → 补做初始化
// （等弹窗 3 秒倒计时关完再开始，免得盖着弹窗跑预热）
func (m *Model) resumeInitAfterStuck() {
	m.mu.Lock()
	blocked := m.initBlockedByForeign
	m.initBlockedByForeign = false
	m.mu.Unlock()
	if !blocked {
		return
	}
	time.AfterFunc(3400*time.Millisecond, func() {
		if m.vpnFrozen() {
			return
		}
		m.debugf("[闸门] 服务已恢复，补做初始化")
		go m.runDetect(true)
	})
}

// ensureServerAfterRelease 端口已释放、但**不需要补做初始化**时（僵死发生在初始化完成之后，
// initBlockedByForeign = false），没有任何流程会去起 adb server —— 5037 会一直空着，
// 设备栏永远回不来。2026-12-16 用户定：这里补 start-server。
//
// ⚠️ 2026-12-16 真机踩坑（必须回退）：第一版「只起一次、失败只写日志」是错的 ——
//
//	实测 start-server 失败（`could not read ok from ADB Server / failed to start daemon`，
//	典型是端口在起服务的瞬间又被别的进程占了），而收口时已经把僵死标志复位了，
//	结果 1 号卡**绿点骗人**、弹窗也没了、设备栏空着，永远没人再管。
//	所以现在：重试 3 次；每次先看端口是不是又被**别人**占了（是就不越界，直接回退）；
//	全部失败 → revertStuckAfterRelease 把状态如实还原成僵死。
//
// ⚠️ 只起服务，**不杀任何进程**。
// ⚠️ 只在「刚收口」那一轮调用一次：收口后 stuckRoundDone / initBlockedByForeign 都已置 false，
//
//	下一轮轮询不会再进这个分支，所以不会每 2 秒重复起服务。
func (m *Model) ensureServerAfterRelease() {
	go func() {
		for i := 1; i <= 3; i++ {
			time.Sleep(1 * time.Second) // 让端口状态稳定一下，别和轮询的 adb 命令抢
			// 端口又被别人的进程占了 → 不越界碰它，直接回退状态
			if pid, path, ok := adb.PortServerOwner(); ok && !samePath(path, m.adb.Bin) {
				m.debugf("[健康] 端口释放后补起 adb server：5037 又被别人的进程占了（pid=%d path=%s）→ 不越界，状态回退为僵死",
					pid, pathOrUnknown(path, ok))
				m.revertStuckAfterRelease()
				return
			}
			if err := m.adb.StartServerTimeout(12 * time.Second); err != nil {
				m.debugf("[健康] 端口释放后补起 adb server 第 %d 次失败：%v", i, err)
				continue
			}
			m.debugf("[健康] 端口释放后已补起 adb server（第 %d 次成功）", i)
			return
		}
		m.debugf("[健康] 端口释放后补起 adb server 三次都失败 → 状态回退为僵死")
		m.revertStuckAfterRelease()
	}()
}

// revertStuckAfterRelease 补起服务失败 → 把收口时复位的僵死标志**如实还原**。
//
// 收口（markStuckRecovered）已经复位了 serverStuckNotified / stuckRoundDone，
// 如果服务最终没起来，界面会停在「绿点 + 无设备 + 弹窗打不开」这种骗人的状态。
// 这里还原成僵死态：1 号卡红点回来、箭头入口和「尝试恢复」按钮回来，用户能重新打开弹窗。
//
// ⚠️ 只还原标志，**不弹窗**（presentStuckDialogIfNeeded 只在确诊僵死时调用，这里不触发）。
// ⚠️ 之后服务若被别的 adb 客户端拉起来，轮询探到 alive 会照常复位，不会永久卡住。
func (m *Model) revertStuckAfterRelease() {
	m.mu.Lock()
	m.serverStuckNotified = true
	m.stuckRoundDone = true
	m.stuckPhase = "stuck"
	m.stuckReleaseGaveUp = true // 本轮不再自动收口，防死循环
	m.mu.Unlock()
	m.debugf("[健康] 服务没起来：僵死标志已还原（1 号卡恢复红色入口，可点「尝试恢复」重开弹窗）")
	m.flush()
}
