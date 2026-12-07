package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"scrcpydesk/internal/adb"
	"scrcpydesk/internal/scrcpy"
	"scrcpydesk/internal/store"
)

const appVersion = "0.1.4"

// ---------- 发给前端的状态 ----------

type QualityState struct {
	MaxSize   string   `json:"maxSize"`
	Bitrate   string   `json:"bitrate"`
	Codec     string   `json:"codec"`
	FPS       string   `json:"fps"`
	NoAudio   bool     `json:"noAudio"`
	Full      bool     `json:"fullscreen"`
	Wake      bool     `json:"stayAwake"`
	ScreenOff bool     `json:"turnScreenOff"`
	Summary   string   `json:"summary"`
	Bitrates  []string `json:"bitrates"`
}

type StatusState struct {
	Connected     bool   `json:"connected"`
	Title         string `json:"title"` // 1号卡顶部状态："即将投屏的设备"/"多台设备在线"/"暂无设备"
	Addr          string `json:"addr"`
	Name          string `json:"name"` // 选中设备显示名
	Model         string `json:"model"`
	SN            string `json:"sn"`
	Android       string `json:"android"`
	IsUSB         bool   `json:"isUsb"`     // 选中设备是否走 USB
	HasDevice     bool   `json:"hasDevice"` // 是否已选中一台设备
	Undecided     bool   `json:"undecided"` // 多台在线但未选定
	Dot           string `json:"dot"`       // ok/warn/none
	CanConnect    bool   `json:"canConnect"`
	CanDisconnect bool   `json:"canDisconnect"`
}

type USBState struct {
	Present bool   `json:"present"`
	Label   string `json:"label"`
	Serial  string `json:"serial"`
	Busy    bool   `json:"busy"`
}

type RowState struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Sub     string `json:"sub"`
	Addr    string `json:"addr"`
	USB     bool   `json:"usb"`
	WiFi    bool   `json:"wifi"`
	Online  bool   `json:"online"`
	State   string `json:"state"`
	Picked  bool   `json:"picked"`
	CanPick bool   `json:"canPick"`
}

type ScanState struct {
	Phase    string  `json:"phase"`
	Running  bool    `json:"running"`
	Progress float64 `json:"progress"`
}

type Snapshot struct {
	Version  string       `json:"version"`
	Status   StatusState  `json:"status"`
	USB      USBState     `json:"usb"`
	Quality  QualityState `json:"quality"`
	Rows     []RowState   `json:"rows"`
	Scan     ScanState    `json:"scan"`
	Running  bool         `json:"running"`
	USBWire  bool         `json:"usbMirror"` // 本次投屏走的是有线
	Hint     string       `json:"hint"`
	HintTone string       `json:"hintTone"`
	Log      []string     `json:"log"`
	Busy     bool         `json:"busy"`
	Record   string       `json:"record"`
	LanRows  []LanRow     `json:"lanRows"` // 局域网分组：纯无线设备列表（在线 + 扫描）
}

// LanRow 局域网分组的一行（纯无线设备）
type LanRow struct {
	Addr    string `json:"addr"`
	SN      string `json:"sn"`
	Title   string `json:"title"`
	Sub     string `json:"sub"`
	Current bool   `json:"current"` // 是否是当前投屏目标（绿字"当前选定"）
	State   string `json:"state"`
	Online  bool   `json:"online"`
}

// ---------- 模型 ----------

type merged struct {
	key   string
	usb   *adb.Device
	wifi  *adb.Device
	other *adb.Device
}

type Model struct {
	mu  sync.Mutex
	adb adb.Client
	st  *store.Store

	exeDir    string
	scrcpyExe string
	runner    *scrcpy.Runner

	prefs  store.Settings
	record *store.DeviceRecord
	known  map[string]store.KnownDevice

	devices   []adb.Device
	merged    []merged
	log       []string
	scan      ScanState
	busy      bool
	running   bool
	usbMir    bool
	stopReq   bool // 用户主动停止：用来区分「手动停」和「意外中断」
	paused    bool // 重置后为 true：暂停轮询 / 自动切无线 / 自动重连，直到用户手动操作或重启
	hint      string
	hintTone  string
	notice    string
	noticeAt  time.Time
	scanFound int    // -1 = 还没扫过
	active    string // 当前选中的 serial

	hwnd unsafe.Pointer // 主窗口句柄（自适应高度用）
	demoN int           // >0：演示模式
	animSeq int         // 窗口高度动画序号（防并发动画打架）
	initW, initH int32  // 初始窗口总尺寸（像素），fitWindow 以此为准

	emit     func(string)
	emitMu   sync.Mutex
	stopCh   chan struct{}
	stopOnce sync.Once
}

// NewModel 创建并加载持久化状态
func NewModel(st *store.Store, emit func(string)) *Model {
	m := &Model{
		st:       st,
		prefs:    st.LoadSettings(),
		record:   st.LoadRecord(),
		known:    st.LoadKnown(),
		hint:     "软件正在初始化",
		stopCh:   make(chan struct{}),
		hintTone: "warn",
		emit:     emit,
	}
	exe, err := os.Executable()
	if err == nil {
		m.exeDir = filepath.Dir(exe)
	}
	m.adb = adb.Client{Bin: filepath.Join(m.exeDir, "bin", "adb.exe")}
	m.scrcpyExe = filepath.Join(m.exeDir, "bin", "scrcpy.exe")
	if _, err := os.Stat(m.adb.Bin); err != nil {
		// 开发时回落到 PATH
		m.adb = adb.Client{Bin: "adb"}
	}
	return m
}

// Run 主循环：每 2 秒刷新一次
func (m *Model) Run() {
	m.logf("Scrcpy Desk %s 启动（%s）", appVersion, runtime.GOARCH)
	if m.demoN > 0 {
		m.runDemo(m.demoN)
		return
	}
	m.logDiagnostics()
	m.refreshDevices(true)
	m.flush()

	// 启动后如果一台在线设备都没有，自动扫一次局域网（和 macOS 版行为一致）
	if !m.hasOnlineDevice() {
		m.logf("启动时没找到在线设备，自动探测局域网…")
		go m.scanLAN()
	}
	t := time.NewTicker(2 * time.Second)
	for {
		select {
		case <-m.stopCh:
			return
		case <-t.C:
			m.refreshDevices(false)
			m.flush()
		}
	}
}

// logDiagnostics 把关键路径是否就绪写进日志，方便用户第一时间定位"缺文件"
func (m *Model) logDiagnostics() {
	type item struct{ name, path string }
	items := []item{
		{"adb", m.adb.Bin},
		{"scrcpy", m.scrcpyExe},
		{"scrcpy-server", m.serverPath()},
		{"icon", m.iconPath()},
	}
	for _, it := range items {
		if _, err := os.Stat(it.path); err != nil {
			m.logf("⚠️ 缺少 %s：%s", it.name, it.path)
		}
	}
	if _, err := os.Stat(m.adb.Bin); err == nil {
		m.logf("✅ 环境就绪")
		m.logf("   数据目录：%s", store.Dir())
		m.logf("   日志文件：%s", m.st.LogPath())
	} else {
		m.logf("⚠️ 找不到内嵌 adb，尝试使用 PATH 里的 adb")
	}
}

func (m *Model) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	m.mu.Lock()
	m.log = append(m.log, line)
	if len(m.log) > 400 {
		m.log = m.log[len(m.log)-400:]
	}
	m.mu.Unlock()
	m.st.Log(line)
}

// ---------- 设备刷新 ----------

func (m *Model) refreshDevices(first bool) {
	m.mu.Lock()
	paused := m.paused
	m.mu.Unlock()
	if paused {
		return // 重置后暂停自动轮询，等用户手动扫描/连接
	}
	list, err := m.adb.Devices()
	if err != nil {
		m.setHint("adb 调用失败："+err.Error(), "bad")
		return
	}
	// 过滤模拟器 / 回环 / QEMU 用户态
	var clean []adb.Device
	for _, d := range list {
		s := strings.ToLower(d.Serial)
		if strings.HasPrefix(s, "emulator-") || strings.HasPrefix(s, "127.0.0.1:") ||
			strings.HasPrefix(s, "10.0.2.") || strings.HasPrefix(s, "localhost") {
			continue
		}
		clean = append(clean, d)
	}

	// 新出现的设备读一次机型（TCP 设备优先按 IP 命中缓存）
	changed := false
	for _, d := range clean {
		if !d.Online() {
			continue
		}
		if _, ok := m.known[d.Serial]; ok {
			continue
		}
		if d.TCP() {
			ip := strings.SplitN(d.Serial, ":", 2)[0]
			if kd, ok := m.knownByIP(ip); ok {
				m.known[d.Serial] = kd
				changed = true
				continue
			}
		}
		meta := m.adb.FetchMeta(d.Serial)
		if meta.SN == "" {
			continue
		}
		m.known[d.Serial] = store.KnownDevice{
			Serial: meta.SN, Brand: meta.Brand, Model: meta.Model,
			Market: meta.Market, Android: meta.Android,
		}
		changed = true
		if meta.Model != "" || meta.Market != "" {
			m.logf("🏷 已识别 %s（%s） · Android %s", m.displayName(d), meta.Model, meta.Android)
		} else {
			m.logf("🏷 已识别 %s（读不到机型属性）", d.Serial)
		}
	}
	if changed {
		m.st.SaveKnown(m.known)
	}

	m.mu.Lock()
	m.devices = clean
	m.merged = m.buildMerged(clean)
	// 目标选择：**无线优先，USB 兜底**
	// 只要有任何一台无线在线，就把 active 指向它；
	// 只有完全没有无线时，才用 USB 的序列号。
	var wifiSerial, usbSerial string
	for _, d := range clean {
		if !d.Online() {
			continue
		}
		if !d.IsUSB && wifiSerial == "" {
			wifiSerial = d.Serial
		}
		if d.IsUSB && usbSerial == "" {
			usbSerial = d.Serial
		}
	}
	// 当前 active 是否还处于"在线"状态（关键：断网/拔线后必须失效）
	activeAlive := false
	if m.active != "" {
		for _, d := range clean {
			if d.Online() && d.Serial == m.active {
				activeAlive = true
				break
			}
		}
	}
	switch {
	case wifiSerial != "":
		// 无线在线就用无线；除非用户手动选过某一台无线
		if m.active == "" || !strings.Contains(m.active, ":") {
			m.active = wifiSerial
		}
	case usbSerial != "":
		// 无线全没了：若 active 还停在一个已经掉线的地址上，必须切成 USB，
		// 否则会出现"双在线时断开 WiFi，投屏按钮能点却投不出画面"
		if m.active == "" || !activeAlive {
			m.active = usbSerial
		}
	case m.active != "" && !activeAlive:
		// 一个在线的都没有，active 也失效了 → 清掉，避免拿旧地址去投屏
		m.active = ""
	}
	running := m.running
	m.mu.Unlock()

	// 握手状态
	if !running {
		if up := m.onlineWireless(); up != "" {
			if m.record == nil || m.record.IP != strings.SplitN(up, ":", 2)[0] {
				ip := strings.SplitN(up, ":", 2)[0]
				rec := store.DeviceRecord{IP: ip, Port: 5555, Source: "wifi",
					Model: m.modelOf(up), SerialUSB: m.snOf(up)}
				m.mu.Lock()
				m.record = &rec
				m.mu.Unlock()
				m.st.SaveRecord(rec)
			}
		}
	}
	if first {
		m.setHint("已就绪 · 可投屏", "ok")
	}
	m.autoUSBCheck()
}

func (m *Model) hasOnlineDevice() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.devices {
		if d.Online() {
			return true
		}
	}
	return false
}

func (m *Model) knownByIP(ip string) (store.KnownDevice, bool) {
	for _, kd := range m.known {
		if kd.LastIP == ip && kd.Serial != "" {
			return kd, true
		}
	}
	return store.KnownDevice{}, false
}

func (m *Model) modelOf(serial string) string {
	if kd, ok := m.known[serial]; ok {
		return kd.Model
	}
	return ""
}

func (m *Model) snOf(serial string) string {
	if kd, ok := m.known[serial]; ok {
		return kd.Serial
	}
	if !strings.Contains(serial, ":") {
		return serial
	}
	return ""
}

// displayName 市场名优先，代号兜底（与 macOS 版一致）
func (m *Model) displayName(d adb.Device) string {
	if kd, ok := m.known[d.Serial]; ok {
		if kd.Market != "" {
			return kd.Market
		}
		name := strings.TrimSpace(kd.Brand + " " + kd.Model)
		if name != "" {
			return name
		}
	}
	if ip := strings.SplitN(d.Serial, ":", 2)[0]; strings.Contains(d.Serial, ":") {
		if kd, ok := m.knownByIP(ip); ok {
			if kd.Market != "" {
				return kd.Market
			}
			if name := strings.TrimSpace(kd.Brand + " " + kd.Model); name != "" {
				return name
			}
		}
	}
	if d.Model != "" {
		return strings.ReplaceAll(d.Model, "_", "-")
	}
	return d.Serial
}

func (m *Model) buildMerged(list []adb.Device) []merged {
	var rows []merged
	idx := map[string]int{}
	keyOf := func(d adb.Device) string {
		if sn := m.snOf(d.Serial); sn != "" {
			return sn
		}
		return d.Serial
	}
	for _, d := range list {
		k := keyOf(d)
		i, ok := idx[k]
		if !ok {
			rows = append(rows, merged{key: k})
			i = len(rows) - 1
			idx[k] = i
		}
		dd := d
		switch {
		case d.IsUSB && d.Online():
			rows[i].usb = &dd
		case !d.IsUSB && d.Online():
			rows[i].wifi = &dd
		default:
			rows[i].other = &dd
		}
	}
	// 兜底：拿不到 SN 时按机型合并（方向互补、候选唯一）
	var out []merged
	used := map[int]bool{}
	for i, r := range rows {
		if used[i] {
			continue
		}
		if r.usb == nil || r.wifi == nil {
			anchor := r.wifi
			if anchor == nil {
				anchor = r.usb
			}
			if anchor != nil && anchor.Model != "" {
				cands := []int{}
				for j, o := range rows {
					if j == i || used[j] {
						continue
					}
					other := o.wifi
					if other == nil {
						other = o.usb
					}
					if other == nil || !strings.EqualFold(other.Model, anchor.Model) {
						continue
					}
					complement := (r.wifi != nil && r.usb == nil && o.usb != nil && o.wifi == nil) ||
						(r.usb != nil && r.wifi == nil && o.wifi != nil && o.usb == nil)
					if complement {
						cands = append(cands, j)
					}
				}
				if len(cands) == 1 {
					o := rows[cands[0]]
					r.wifi = firstNonNil(r.wifi, o.wifi)
					r.usb = firstNonNil(r.usb, o.usb)
					r.other = firstNonNil(r.other, o.other)
					used[cands[0]] = true
				}
			}
		}
		out = append(out, r)
	}
	return out
}

func firstNonNil(a, b *adb.Device) *adb.Device {
	if a != nil {
		return a
	}
	return b
}

func (m *Model) onlineWireless() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.devices {
		if !d.IsUSB && d.Online() {
			return d.Serial
		}
	}
	return ""
}

// ---------- 命令 ----------

// Handle 处理前端命令，返回给前端的 JSON（同步结果）
func (m *Model) Handle(raw string) string {
	var req struct {
		Cmd    string `json:"cmd"`
		Serial string `json:"serial"`
		Key    string `json:"key"`
		Value  any    `json:"value"`
	}
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		return errJSON("命令格式错误")
	}
	switch req.Cmd {
	case "snapshot":
		// 前端主动拉一次状态：不依赖 Eval 推送，首屏更可靠
		return m.snapshotJSON()
	case "jsError":
		if msg, _ := req.Value.(string); msg != "" {
			m.logf("⚠️ 前端错误：%s", msg)
		}
		return `{"ok":true}`
	case "connect":
		m.unpause()
		go m.connectWireless()
	case "disconnect":
		go m.disconnectWireless()
	case "detectUSB":
		m.unpause()
		go m.detectUSB()
	case "scan":
		m.unpause()
		go m.scanLAN()
	case "fitWindow":
		m.fitWindow()
	case "redetect":
		// 三合一总探测：刷新设备 + 扫描局域网（1 号卡「重新探测」按钮）
		m.unpause()
		m.logf("🔄 重新探测（设备 + 局域网 + USB）…")
		go func() {
			m.refreshDevices(false)
			m.scanLAN()
		}()
	case "start":
		go m.startMirror()
	case "stop":
		go m.stopMirror()
	case "choose":
		m.mu.Lock()
		m.active = req.Serial
		m.mu.Unlock()
		m.flush()
	case "setPref":
		m.setPref(req.Key, req.Value)
		m.flush()
	case "reset":
		m.resetAll()
	case "openRepo":
		openURL("https://github.com/xitihangto/scrcpy-desk-windows")
	case "openLog":
		m.openLog()
	case "keyevent":
		go m.sendKey(req.Key, req.Value)
	case "rotate":
		go m.toggleRotation()
	}
	return `{"ok":true}`
}

func errJSON(msg string) string {
	b, _ := json.Marshal(map[string]string{"error": msg})
	return string(b)
}

func (m *Model) setPref(key string, v any) {
	m.mu.Lock()
	switch key {
	case "maxSize":
		m.prefs.MaxSize = v.(string)
	case "bitrate":
		m.prefs.Bitrate = v.(string)
	case "codec":
		m.prefs.Codec = v.(string)
	case "fps":
		m.prefs.FPS = v.(string)
	case "noAudio":
		m.prefs.NoAudio = v.(bool)
	case "fullscreen":
		m.prefs.Fullscreen = v.(bool)
	case "stayAwake":
		m.prefs.StayAwake = v.(bool)
	case "turnScreenOff":
		m.prefs.TurnScreenOff = v.(bool)
	}
	prefs := m.prefs
	m.mu.Unlock()
	m.st.SaveSettings(prefs)
}

func (m *Model) setHint(text, tone string) {
	m.mu.Lock()
	m.notice = text
	m.noticeAt = time.Now()
	m.mu.Unlock()
}

// deriveHint 按优先级推导底部文案（与 macOS 版的 updateHint 保持一致）
func (m *Model) deriveHint() (string, string) {
	if m.running {
		return "投屏中，关闭投屏窗口即结束", "accent"
	}
	if m.busy {
		return "正在处理…", "warn"
	}
	if m.paused {
		return "已重置，点「重新探测」重新开始", "warn"
	}
	if m.notice != "" && time.Since(m.noticeAt) < 6*time.Second {
		return m.notice, m.hintTone
	}
	connected, usbPresent, wifiCount, total := false, false, 0, len(m.merged)
	for _, d := range m.devices {
		if !d.Online() {
			continue
		}
		if d.IsUSB {
			usbPresent = true
		} else {
			connected = true
			wifiCount++
		}
	}
	switch {
	case connected && usbPresent:
		return "无线已连通，可以拔线了", "ok"
	case usbPresent && !connected:
		return "检测到 USB 设备，正在准备切无线", "warn"
	case wifiCount > 1:
		return fmt.Sprintf("%d 台在线，请选一台", wifiCount), "ok"
	case connected:
		return "已就绪 · 可投屏", "ok"
	case total > 0:
		return "设备离线，点「连接」重连", "warn"
	default:
		return "未检测到设备，插线或点「开始探测」", "warn"
	}
}

func (m *Model) resetAll() {
	// ① 断开一切连接：停投屏、断开所有无线 adb 连接
	m.mu.Lock()
	r := m.runner
	var addrs []string
	for _, d := range m.devices {
		if d.Online() && !d.IsUSB {
			addrs = append(addrs, d.Serial)
		}
	}
	if m.record != nil {
		a := fmt.Sprintf("%s:%d", m.record.IP, m.record.Port)
		found := false
		for _, x := range addrs {
			if x == a {
				found = true
				break
			}
		}
		if !found {
			addrs = append(addrs, a)
		}
	}
	m.paused = true // 先暂停，避免清理过程中轮询又把设备拉回来
	m.running = false
	m.usbMir = false
	m.runner = nil
	m.stopReq = false
	m.record = nil
	m.known = map[string]store.KnownDevice{}
	m.prefs = store.DefaultSettings()
	m.active = ""
	m.devices = nil
	m.merged = nil
	m.scan = ScanState{}
	m.scanFound = -1
	m.notice = ""
	m.mu.Unlock()

	if r != nil {
		r.Stop()
	}
	for _, a := range addrs {
		m.adb.Disconnect(a)
		m.logf("已断开 %s", a)
	}

	// ② 持久化归零（设置 / 记录 / 机型缓存 / 日志）
	m.st.Reset()
	m.st.ClearLog()
	m.mu.Lock()
	m.log = nil
	m.mu.Unlock()

	// ③ 窗口恢复初始尺寸（重置 = 回到刚安装的大小，用记录的初始总尺寸）
	m.mu.Lock()
	hwnd := m.hwnd
	iw, ih := m.initW, m.initH
	m.mu.Unlock()
	if hwnd != nil {
		if iw <= 0 || ih <= 0 {
			w, h := windowRectPhysical(hwnd)
			iw, ih = int32(w), int32(h)
		}
		if iw > 0 && ih > 0 {
			resizeWindowSize(hwnd, int(iw), int(ih))
		}
	}

	// ④ 停止自动行为，直到用户手动恢复
	m.logf("🧹 已重置：连接已断开，记录 / 机型缓存 / 画质设置已清空")
	m.logf("⏸ 自动探测已暂停：点「开始探测」或重启 App 才会重新开始")
	m.flush()
}

// unpause 用户手动操作时恢复自动探测
func (m *Model) unpause() {
	m.mu.Lock()
	was := m.paused
	m.paused = false
	m.mu.Unlock()
	if was {
		m.logf("▶️ 已恢复自动探测")
	}
	go m.refreshDevices(false)
}

func (m *Model) openLog() {
	openFile(m.st.LogPath())
}

// ---------- 快照 ----------

// SetEmit 由 main 在 webview 就绪后调用（线程安全地替换推送回调）
func (m *Model) SetEmit(fn func(string)) {
	m.emitMu.Lock()
	m.emit = fn
	m.emitMu.Unlock()
}

func (m *Model) flush() {
	m.emitMu.Lock()
	defer m.emitMu.Unlock()
	if m.emit != nil {
		m.emit(m.snapshotJSON())
	}
}

func (m *Model) snapshotJSON() string {
	s := m.snapshot()
	b, _ := json.Marshal(s)
	return string(b)
}

// setHWND 保存主窗口句柄（main 里窗口建好后调用）
func (m *Model) setHWND(h unsafe.Pointer) {
	m.mu.Lock()
	m.hwnd = h
	m.mu.Unlock()
}

// captureInitSize 在窗口布局稳定后记录初始总尺寸（作为 fitWindow 基准）
func (m *Model) captureInitSize() {
	m.mu.Lock()
	hwnd := m.hwnd
	m.mu.Unlock()
	if hwnd == nil {
		return
	}
	w, h := windowRectPhysical(hwnd)
	if w <= 0 || h <= 0 {
		return
	}
	m.mu.Lock()
	m.initW, m.initH = int32(w), int32(h)
	m.mu.Unlock()
	m.logf("📏 记录初始窗口总尺寸 = %dx%d", w, h)
}

// fitWindow 按设备行/局域网行数量调整窗口高度（行数 >1 时增高，叠加）。
// 与 macOS 的 fitWindowToRows 逻辑一致。
func (m *Model) fitWindow() {
	m.mu.Lock()
	if m.hwnd == nil {
		m.mu.Unlock()
		return
	}
	devRows := len(m.merged)
	hwnd := m.hwnd
	initW, initH := m.initW, m.initH
	m.mu.Unlock()

	if hwnd == nil {
		return
	}
	if initW == 0 || initH == 0 {
		// 还没 capture 到稳定尺寸 → 用当前窗口尺寸兜底并锁定
		w, h := windowRectPhysical(hwnd)
		initW, initH = int32(w), int32(h)
		m.mu.Lock()
		m.initW, m.initH = initW, initH
		m.mu.Unlock()
	}
	// 前 3 行 = 初始尺寸；≥4 行起在初始总高上加行（每行 72 物理）
	extra := max0(devRows - 3)
	targetH := int(initH) + extra*72
	m.logf("📐 fitWindow: 设备行=%d extra=%d 初始=%dx%d 目标总高=%d", devRows, extra, initW, initH, targetH)
	m.animateWindowHeight(hwnd, int(initW), targetH)
}

// animateWindowHeight 把窗口高度从当前值平滑过渡到 targetH（约 220ms、每帧几像素）
func (m *Model) animateWindowHeight(hwnd unsafe.Pointer, totalW, targetH int) {
	_, curH := windowRectPhysical(hwnd)
	if curH == targetH {
		resizeWindowSize(hwnd, totalW, targetH)
		return
	}
	// 记录本次动画的 token，期间有新动画则中止旧的
	m.mu.Lock()
	m.animSeq++
	seq := m.animSeq
	m.mu.Unlock()

	go func() {
		const frames = 30   // 帧数
		const tick = 17     // ms/帧（约 500ms 总时长）
		startH := curH
		for i := 1; i <= frames; i++ {
			m.mu.Lock()
			if seq != m.animSeq || m.hwnd == nil {   // 有新动画或窗口没了 → 中止
				m.mu.Unlock()
				return
			}
			m.mu.Unlock()
			// easeOutCubic 缓动
			t := float64(i) / float64(frames)
			eased := 1 - pow3(1-t)
			h := startH + int(float64(targetH-startH)*eased)
			resizeWindowSize(hwnd, totalW, h)
			time.Sleep(tick * time.Millisecond)
		}
		resizeWindowSize(hwnd, totalW, targetH)
	}()
}

func pow3(x float64) float64 { return x * x * x }

func max0(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

func (m *Model) snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	// ---- 1 号卡：当前选中设备的具象化 ----
	st := StatusState{}
	// 找 active 对应的在线设备（USB 或 无线）
	var selDev *adb.Device
	if m.active != "" {
		for i := range m.devices {
			if m.devices[i].Serial == m.active && m.devices[i].Online() {
				selDev = &m.devices[i]
				break
			}
		}
	}
	if selDev != nil {
		st.HasDevice = true
		st.Connected = true
		st.Name = m.displayName(*selDev)
		st.IsUSB = selDev.IsUSB
		st.Addr = selDev.Serial
		if kd, ok := m.known[selDev.Serial]; ok {
			st.Model, st.SN, st.Android = kd.Model, kd.Serial, kd.Android
		} else if ip := strings.SplitN(selDev.Serial, ":", 2)[0]; strings.Contains(selDev.Serial, ":") {
			if kd, ok := m.knownByIP(ip); ok {
				st.Model, st.SN, st.Android = kd.Model, kd.Serial, kd.Android
			}
		}
		st.Title = "即将投屏的设备"
		st.Dot = "ok"
		st.CanDisconnect = !m.busy && !m.running
	} else {
		// 没有选中设备
		if m.wifiCount() > 1 {
			st.Undecided = true
			st.Title = "多台设备在线"
			st.Dot = "warn"
		} else {
			st.Title = "暂无设备"
			st.Dot = "none"
		}
		st.CanConnect = !m.busy && !m.running && !m.devicesOnline()
	}

	usb := USBState{Busy: m.busy, Present: false}
	for _, d := range m.devices {
		if d.IsUSB && d.Online() {
			usb.Present = true
			usb.Serial = d.Serial
			usb.Label = m.displayName(d)
			break
		}
	}

	rec := ""
	if m.record != nil {
		rec = fmt.Sprintf("上次记录 %s:%d", m.record.IP, m.record.Port)
	}

	hint, tone := m.deriveHint()

	// 探测区文案同样由状态推导，避免和设备列表打架
	scan := m.scan
	switch {
	case scan.Running:
		scan.Phase = fmt.Sprintf("扫描中 %d%%", int(scan.Progress*100))
	case st.Connected:
		scan.Phase = "已连上 " + st.Addr
	case m.scanFound == 0:
		scan.Phase = "没发现设备"
	default:
		scan.Phase = "暂无设备"
	}

	rows := make([]RowState, 0, len(m.merged))
	for _, r := range m.merged {
		row := RowState{Key: r.key}
		var d *adb.Device
		if r.wifi != nil {
			d = r.wifi
		} else if r.usb != nil {
			d = r.usb
		} else {
			d = r.other
		}
		if d == nil {
			continue
		}
		row.Title = m.displayName(*d)
		row.USB = r.usb != nil
		row.WiFi = r.wifi != nil
		row.Online = d.Online()
		row.State = d.State
		if r.wifi != nil {
			row.Addr = r.wifi.Serial
		}
		sub := []string{}
		if kd, ok := m.known[d.Serial]; ok {
			if kd.Model != "" {
				sub = append(sub, kd.Model)
			}
			if kd.Serial != "" {
				sub = append(sub, "SN "+kd.Serial)
			}
			if kd.Android != "" {
				sub = append(sub, "Android "+kd.Android)
			}
		}
		row.Sub = strings.Join(sub, " · ")
		row.Picked = r.wifi != nil && r.wifi.Serial == m.active
		row.CanPick = r.wifi != nil && len(m.wifiRows()) > 1 && !row.Picked
		rows = append(rows, row)
	}

	// ---- 局域网分组：纯无线设备列表（在线优先） ----
	var lanRows []LanRow
	for _, r := range m.merged {
		if r.wifi == nil {
			continue
		}
		w := r.wifi
		lr := LanRow{
			Addr:    w.Serial,
			Online:  w.Online(),
			State:   w.State,
			Title:   m.displayName(*w),
			Current: w.Serial == m.active && w.Online(), // 当前投屏目标才绿字
		}
		sub := []string{}
		if kd, ok := m.known[w.Serial]; ok {
			lr.SN = kd.Serial
			if kd.Model != "" {
				sub = append(sub, kd.Model)
			}
			if kd.Serial != "" {
				sub = append(sub, "SN "+kd.Serial)
			}
			if kd.Android != "" {
				sub = append(sub, "Android "+kd.Android)
			}
		} else if ip := strings.SplitN(w.Serial, ":", 2)[0]; strings.Contains(w.Serial, ":") {
			if kd, ok := m.knownByIP(ip); ok {
				lr.SN = kd.Serial
				if kd.Model != "" {
					sub = append(sub, kd.Model)
				}
				if kd.Serial != "" {
					sub = append(sub, "SN "+kd.Serial)
				}
				if kd.Android != "" {
					sub = append(sub, "Android "+kd.Android)
				}
			}
		}
		lr.Sub = strings.Join(sub, " · ")
		lanRows = append(lanRows, lr)
	}

	return Snapshot{
		Version: appVersion,
		Status:  st,
		LanRows: lanRows,
		USB:     usb,
		Quality: QualityState{
			MaxSize: m.prefs.MaxSize, Bitrate: m.prefs.Bitrate, Codec: m.prefs.Codec,
			FPS: m.prefs.FPS, NoAudio: m.prefs.NoAudio, Full: m.prefs.Fullscreen,
			Wake: m.prefs.StayAwake, ScreenOff: m.prefs.TurnScreenOff,
			Summary:  qualitySummary(m.prefs),
			Bitrates: store.BitrateOptions,
		},
		Rows:     rows,
		Scan:     scan,
		Running:  m.running,
		USBWire:  m.usbMir,
		Hint:     hint,
		HintTone: tone,
		Log:      append([]string{}, m.log...),
		Busy:     m.busy,
		Record:   rec,
	}
}

// wifiCount 在线无线设备数（=有 wifi 且 online 的行数）
func (m *Model) wifiCount() int {
	n := 0
	for _, r := range m.merged {
		if r.wifi != nil && r.wifi.Online() {
			n++
		}
	}
	return n
}

// devicesOnline 是否有任何在线设备
func (m *Model) devicesOnline() bool {
	for _, d := range m.devices {
		if d.Online() {
			return true
		}
	}
	return false
}

func (m *Model) wifiRows() []merged {
	var out []merged
	for _, r := range m.merged {
		if r.wifi != nil {
			out = append(out, r)
		}
	}
	return out
}

func qualitySummary(p store.Settings) string {
	size := p.MaxSize
	if size == "0" {
		size = "原生"
	}
	fps := p.FPS
	if fps == "0" {
		fps = "不限"
	}
	codec := strings.ToUpper(p.Codec)
	if len(codec) == 4 {
		codec = codec[:1] + "." + codec[1:]
	}
	return fmt.Sprintf("%s · %s · %s · %sFPS", size, p.Bitrate, codec, fps)
}

// sortStrings 便于日志稳定输出
func sortStrings(in []string) []string {
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}


// runDemo 演示：造 N 台在线无线设备
func (m *Model) runDemo(n int) {
	type fixture struct{ sn, brand, model, android, ip, market string }
	pool := []fixture{
		{"FPP0221914004477", "HUAWEI", "ABR-AL00", "12", "192.168.1.34", "HUAWEI P50"},
		{"8f3a2b1c", "Xiaomi", "23013RK75C", "14", "192.168.1.51", "Xiaomi 13"},
		{"8048701117040", "SHARP", "LCD-xxDEM6A", "7.0.0", "192.168.1.62", "SHARP LCD-xxDEM6A"},
		{"ZY22abcxyz", "motorola", "XT2243-2", "13", "192.168.1.73", "moto X40"},
		{"R58NABCDEFG", "samsung", "SM-S918B", "14", "192.168.1.84", "Galaxy S23 Ultra"},
	}
	if n > len(pool) { n = len(pool) }
	m.mu.Lock()
	m.devices = nil
	m.known = map[string]store.KnownDevice{}
	for i := 0; i < n; i++ {
		f := pool[i]
		m.devices = append(m.devices, adb.Device{Serial: f.ip + ":5555", State: "device", IsUSB: false, Model: f.model, Product: f.model})
		m.known[f.sn] = store.KnownDevice{Serial: f.sn, Brand: f.brand, Model: f.model, Market: f.market, Android: f.android, LastIP: f.ip}
	}
	m.merged = m.buildMerged(m.devices)
	if len(m.devices) > 0 { m.active = m.devices[0].Serial }
	m.mu.Unlock()
	m.logf("🧪 DEMO：模拟 %d 台在线设备", n)
	m.flush()
	time.AfterFunc(1500*time.Millisecond, func() { m.fitWindow() })
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-m.stopCh: return
		case <-t.C: m.flush()
		}
	}
}
