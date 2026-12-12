package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"scrcpydesk/internal/adb"
	"scrcpydesk/internal/netprobe"
	"scrcpydesk/internal/scrcpy"
	"scrcpydesk/internal/store"
)

const appVersion = "0.2.7"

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
	IsTV    bool   `json:"isTV"` // 电视/显示器等非手机大屏设备
}

type ScanState struct {
	Phase       string  `json:"phase"`
	Running     bool    `json:"running"`
	Progress    float64 `json:"progress"`
	Filling     bool    `json:"filling"`     // 扫描结束、进度条还在补到 100%
	Redetect    bool    `json:"redetect"`    // 探测中（不显示缓存设备）
	Pending     bool    `json:"pending"`     // 还没扫过（启动初期），避免闪"未检测到设备"
	Stage       string  `json:"stage"`       // scanning / finishing / identifying / ""
	Identifying bool    `json:"identifying"` // 识别阶段：进度条改为彩色流动
	Warmup      bool    `json:"warmup"`      // 初始化预热阶段：固定 3.5 秒，只显示"正在预热" + 橙色渐变条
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

// DevicePresence 设备栏的"总状态"：有没有 USB、有没有 WiFi 绿字、这一轮是否已探测过
// DevicePresence 是设备栏的总参数。**这台设备的一切已知信息都在这里**，
// 界面与提示一律从这里读，不要再去 known / record / 局部变量里另取一份。
type DevicePresence struct {
	// ——— 链路状态 ———
	HasUSB   bool
	HasWifi  bool
	IsOnline bool // 当前是否在线（state=device），一切"在不在"的判断都看它

	// ——— 设备参数（识别到的就一次性写全，不分批） ———
	Serial  string
	Brand   string
	Model   string
	Market  string
	Android string
	LastIP  string
	Name    string
	IsTV    bool

	// ——— 交互/流程状态 ———
	Probed   bool // 这一轮插着期间是否已探测过 WiFi
	IsPicked bool // 用户是否已选定这台（选中状态也属于总参数）
}

// seedPresence 用当前设备列表把总参数建起来（链路状态 + 已知参数），
// 让界面一显示设备就能立刻响应「选用」，不必等下一次轮询。调用方需已持锁。
func (m *Model) seedPresence(list []adb.Device) {
	if m.presence == nil {
		m.presence = map[string]*DevicePresence{}
	}
	if m.announcedKeys == nil {
		m.announcedKeys = map[string]bool{}
	}
	usbKeys := map[string]bool{}
	wifiKeys := map[string]bool{}
	ipByKey := map[string]string{}
	for _, d := range list {
		if !d.Online() {
			continue
		}
		key := m.snOf(d.Serial)
		if d.IsUSB {
			usbKeys[key] = true
		} else {
			wifiKeys[key] = true
			if ip := strings.SplitN(d.Serial, ":", 2)[0]; ip != "" {
				ipByKey[key] = ip
			}
		}
	}
	seen := map[string]bool{}
	for key := range usbKeys {
		seen[key] = true
	}
	for key := range wifiKeys {
		seen[key] = true
	}
	for key := range seen {
		isNew := !m.announcedKeys[key] // 只看"这一轮报过没"，与 presence 是否存在无关
		st := m.presence[key]
		if st == nil {
			st = &DevicePresence{}
			m.presence[key] = st
		}
		st.HasUSB = usbKeys[key]
		st.HasWifi = wifiKeys[key]
		st.IsOnline = true
		if ip := ipByKey[key]; ip != "" {
			st.LastIP = ip
		}
		if st.Name == "" {
			// 与 macOS 的 seedPresence 一致：用这台设备本身去取显示名（mac 是 displayName(for: d)）。
			// 以前这里传的是空 KnownDevice，displayNameFromKey 必然落到 return key，
			// 于是名字退化成裸 SN 或 ip:port。
			named := false
			for i := range list {
				if !list[i].Online() || m.snOf(list[i].Serial) != key {
					continue
				}
				st.Name = m.displayName(list[i])
				named = true
				break
			}
			if !named {
				st.Name = m.displayNameFromKey(key, store.KnownDevice{})
			}
		}
		if isNew {
			m.announcedKeys[key] = true
			icon := "[[PHONE]]"
			kind := "手机/平板"
			if st.IsTV {
				icon = "[[TV]]"
				kind = "电视/盒子"
			}
			// 先暂存，调用方解锁后统一输出（logf 不能持锁调用）
			m.pendingPresenceLogs = append(m.pendingPresenceLogs,
				icon+" 列表加入已识别设备（"+kind+"）："+st.Name)
		}
	}
	// 掉线的不删行，只标离线（设备栏只增不减）
	for key, st := range m.presence {
		if !seen[key] && st != nil {
			st.IsOnline = false
			st.HasUSB = false
			st.HasWifi = false
		}
	}
}

// composeDisplayName 统一的显示名拼法，与 macOS 版 rememberMeta / displayName(for:) 完全一致：
//   - market 非空：market 已带品牌（"HUAWEI P50"）就直接用；不带品牌（"P50"）则补上 brand
//   - market 为空：退回 brand + model
//   - 全空：返回 fallback
//
// 单一实现是刻意的：以前 actions.go / model.go 里有四套各拼各的写法，
// 有的 market 独占、有的会补 brand，导致同一台设备在不同路径下名字不一样，
// 双端也对不齐。现在所有调用点都走这里。
// displayAddr 是界面展示用的地址：只留 IP，去掉冒号和端口。
// 2026-12-12 用户要求：本 App 给普通人用，端口号看不懂，而且 IP 末位和 5555 连在一起容易看错。
// 与 macOS 端 displayAddr 同规则。只用于「给人看的字」，
// 内部逻辑（adb connect / 字典 key / 前端 data-pick）一律继续用完整 ip:port。
func displayAddr(raw string) string {
	s := strings.TrimSpace(raw)
	host, port, ok := strings.Cut(s, ":")
	if !ok || host == "" || port == "" || strings.Contains(port, ":") {
		return s
	}
	if len(strings.Split(host, ".")) != 4 {
		return s
	}
	for _, c := range port {
		if c < '0' || c > '9' {
			return s
		}
	}
	return host
}

func composeDisplayName(brand, model, market, fallback string) string {
	br := strings.TrimSpace(brand)
	mk := strings.TrimSpace(market)
	if mk != "" {
		// market 一般已经带品牌，品牌重复就别再拼一次
		if br == "" || strings.HasPrefix(strings.ToLower(mk), strings.ToLower(br)) {
			return mk
		}
		return br + " " + mk
	}
	parts := make([]string, 0, 2)
	if br != "" {
		parts = append(parts, br)
	}
	if md := strings.TrimSpace(model); md != "" {
		parts = append(parts, md)
	}
	if len(parts) == 0 {
		return fallback
	}
	return strings.Join(parts, " ")
}

// displayNameFromKey 按 key 取显示名（market 优先，brand+model 兜底）
func (m *Model) displayNameFromKey(key string, kd store.KnownDevice) string {
	return composeDisplayName(kd.Brand, kd.Model, kd.Market, key)
}

// flushPresenceLogs 把 seedPresence 暂存的日志输出（必须在释放锁之后调用）
func (m *Model) flushPresenceLogs() {
	m.mu.Lock()
	logs := m.pendingPresenceLogs
	m.pendingPresenceLogs = nil
	m.mu.Unlock()
	for _, l := range logs {
		m.logf("%s", l)
	}
}

// apply 把一份识别结果整块灌进来（一次性写完，避免"分批写入→界面先看到半截"）
func (st *DevicePresence) apply(kd store.KnownDevice, displayName string) {
	if kd.Serial != "" {
		st.Serial = kd.Serial
	}
	if kd.Brand != "" {
		st.Brand = kd.Brand
	}
	if kd.Model != "" {
		st.Model = kd.Model
	}
	if kd.Market != "" {
		st.Market = kd.Market
	}
	if kd.Android != "" {
		st.Android = kd.Android
	}
	if kd.LastIP != "" {
		st.LastIP = kd.LastIP
	}
	if kd.IsTV {
		st.IsTV = true
	}
	if displayName != "" {
		st.Name = displayName
	}
}

// mergeFrom 把另一条记录并进来（用于「地址 key 的旧记录 → SN key」的收敛）。
// 参数只补空、不覆盖已有值；交互状态（已选用 / 已探测）缺了才继承，
// 链路状态取或 —— 合并只是过渡，下一轮 probeNewUSBFn 会按 adb 实时状态重算。
func (st *DevicePresence) mergeFrom(other *DevicePresence) {
	if other == nil || other == st {
		return
	}
	if st.Serial == "" {
		st.Serial = other.Serial
	}
	if st.Brand == "" {
		st.Brand = other.Brand
	}
	if st.Model == "" {
		st.Model = other.Model
	}
	if st.Market == "" {
		st.Market = other.Market
	}
	if st.Android == "" {
		st.Android = other.Android
	}
	if st.LastIP == "" {
		st.LastIP = other.LastIP
	}
	if st.Name == "" {
		st.Name = other.Name
	}
	if other.IsTV {
		st.IsTV = true
	}
	if other.IsPicked {
		st.IsPicked = true
	}
	if other.Probed {
		st.Probed = true
	}
	st.HasUSB = st.HasUSB || other.HasUSB
	st.HasWifi = st.HasWifi || other.HasWifi
	st.IsOnline = st.IsOnline || other.IsOnline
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

	devices      []adb.Device
	merged       []merged
	log          []string
	scan         ScanState
	busy         bool
	running      bool
	usbMir       bool
	mirrorSerial string                     // 投屏启动时用的 serial（用于 Wi-Fi/USB 自动切换判断）
	switching    bool                       // 正在做链路自动切换，防重复触发
	userPicked   string                     // 用户手动选的 serial（优先级最高，轮询不覆盖）
	presence     map[string]*DevicePresence // 设备栏总状态（一切判断以它为准）
	serialAlias  map[string]string          // 地址(ip:port) → SN 映射，只在连接设备读到 SN 时写入
	// 地址（ip:port 或 USB 序列号）→ 上次识别到的「是不是电视/盒子」。
	// 只在内存、**不落盘**；扫描清 presence / serialAlias 时不清它，
	// 这样「上次认得出、这次连不上」的设备，提示文案还能说对话。重置 App 时清空。
	lastKnownIsTV map[string]bool
	// 本轮扫描里「端口通但 adb 连不上 / 读不到 SN」的地址，供收尾提示用。
	pendingUnreachable  []string
	announcedKeys       map[string]bool // 本轮已打过「列表加入」的设备 key
	dropGraceUntil      time.Time       // 设备栏上屏后的宽限期，这段时间不判掉线
	codecFallbackTried  bool            // 本次投屏是否已因编码不支持自动降级过
	lastErrorWasCodec   bool            // 最近一条错误是否来自编码器创建失败
	pendingPresenceLogs []string        // seedPresence 暂存的日志，解锁后统一输出
	stopReq             bool            // 用户主动停止：用来区分「手动停」和「意外中断」
	paused              bool            // 重置后为 true：暂停轮询 / 自动切无线 / 自动重连，直到用户手动操作或重启
	hint                string
	hintTone            string
	notice              string
	noticeAt            time.Time
	scanFound           int // -1 = 还没扫过
	// 探测进度显示（UI 用）：真实进度写 rawScanned，显示值 scanShown 平滑追赶
	rawScanned      int
	scanShown       int
	scanTotalUI     int
	scanStartAt     time.Time
	display75At     time.Time
	displayTickerOn bool
	progressFilling bool   // 扫描已结束、进度条还在补到 100%
	showFinishing   bool   // 补间后才显示「正在结束扫描…」
	debugfOn        bool   // 临时详细 debug
	scanStage       string // 扫描阶段：scanning / finishing / identifying / ""（完成）
	redetecting     bool   // 扫描期间：不 prune、不显示缓存设备、不自动重连

	// 「发现 N 台设备」的 N：真实计数与显示计数分离（与 macOS 一致）。
	// 真实计数 scanDeviceCount 只增不减；显示计数 scanShownCount 按半秒一拍追上去，
	// 绝不一次跳多台、绝不加速闪现、绝不回退。
	scanDeviceCount   int
	scanShownCount    int
	shownTickerOn     bool
	shownLastChangeAt time.Time
	shownTextLocked   bool // 进入「正在识别」后锁定文案，显示计数不再改它
	scanEpoch         int  // 扫描轮次号：新一轮扫描顶掉上一轮残留的 ticker

	// 验证用：--fake-usb-six 在扫描阶段额外注入 6 台假 USB 设备（不去真跑 adb）。
	// 真实设备照常扫描、照常轮询；假设备只在扫描期存在，上屏后轮询会把它们判掉线。
	// 用途只有一个：验证「开场就有好几台 USB」时 N 的逐台显示节奏。正式使用不要带这个参数。
	fakeUSBCount int
	active       string // 当前选中的 serial

	hwnd         unsafe.Pointer // 主窗口句柄（自适应高度用）
	animSeq      int            // 窗口高度动画序号（防并发动画打架）
	initW, initH int32          // 初始窗口总尺寸（像素），fitWindow 以此为准

	emit     func(string)
	emitMu   sync.Mutex
	stopCh   chan struct{}
	stopOnce sync.Once
}

// NewModel 创建并加载持久化状态
// doRedetect 是「重新探测」的唯一实现。启动初始化也直接调它，
// 保证初始化与重新探测永远不会走成两套逻辑。
func (m *Model) doRedetect() {
	// 投屏期间不做重新探测：本函数会先清空 devices / presence，
	// 而后续 scanLAN 又被 running 拦下 —— 会卡在"探测中却没扫描"的死状态。
	// UI 已经把它置灰，这里再兜一道，防止将来新增入口时忘了。
	m.mu.Lock()
	isRunning := m.running
	m.mu.Unlock()
	if isRunning {
		m.logf("⚠️ 投屏中不能重新探测，先点「停止投屏」")
		m.debugf("[重新探测] 投屏中，忽略本次请求")
		return
	}
	// 从零开始：先断开遗留的无线 adb 连接
	m.dropStaleWireless("重新探测")
	m.refreshDevices(false)
	m.logf("🔍 正在扫描局域网和 USB 设备…")
	m.scanLAN(nil)
}

func NewModel(st *store.Store, emit func(string)) *Model {
	m := &Model{
		st:        st,
		prefs:     st.LoadSettings(),
		record:    st.LoadRecord(),
		hint:      "软件正在初始化",
		stopCh:    make(chan struct{}),
		hintTone:  "warn",
		emit:      emit,
		scanFound: -1,
		debugfOn:  true, // 临时详细 debug

		lastKnownIsTV: map[string]bool{},
	}
	exe, err := os.Executable()
	if err == nil {
		m.exeDir = filepath.Dir(exe)
	}
	// 让 netprobe 的扫描细节也写进 debug.log
	netprobe.Debugf = func(format string, args ...any) { m.debugf(format, args...) }
	m.adb = adb.Client{Bin: filepath.Join(m.exeDir, "bin", "adb.exe")}
	m.scrcpyExe = filepath.Join(m.exeDir, "bin", "scrcpy.exe")
	if _, err := os.Stat(m.adb.Bin); err != nil {
		// 开发时回落到 PATH
		m.adb = adb.Client{Bin: "adb"}
	}
	return m
}

// 假 USB 设备的固定档案（与 macOS 逐字一致）。序列号故意用 FAKE 开头，
// 绝不会和真实设备撞 SN。按台数取前缀。
var fakeUSBProfiles = []adb.Meta{
	{SN: "FAKEUSB00000001", Brand: "Google", Model: "GVF6C", Market: "Pixel 7", Android: "14"},
	{SN: "FAKEUSB00000002", Brand: "samsung", Model: "SM-S918B", Market: "Galaxy S23 Ultra", Android: "14"},
	{SN: "FAKEUSB00000003", Brand: "Xiaomi", Model: "23127PN0CC", Market: "Xiaomi 14", Android: "14"},
	{SN: "FAKEUSB00000004", Brand: "HUAWEI", Model: "ALN-AL00", Market: "HUAWEI Mate 60 Pro", Android: "12"},
	{SN: "FAKEUSB00000005", Brand: "OPPO", Model: "PHZ110", Market: "OPPO Find X7", Android: "14"},
	{SN: "FAKEUSB00000006", Brand: "vivo", Model: "V2309A", Market: "vivo X100 Pro", Android: "14"},
}

// fakeUSBDevices 本轮要注入的假 USB（按 fakeUSBCount 取前缀）。
func (m *Model) fakeUSBDevices() []adb.Meta {
	if m.fakeUSBCount <= 0 {
		return nil
	}
	n := m.fakeUSBCount
	if n > len(fakeUSBProfiles) {
		n = len(fakeUSBProfiles)
	}
	return fakeUSBProfiles[:n]
}

// fakeUSBMeta 某个 serial 是不是假 USB 设备；是的话直接给预设档案，不去真跑 adb。
func (m *Model) fakeUSBMeta(serial string) (adb.Meta, bool) {
	for _, f := range m.fakeUSBDevices() {
		if f.SN == serial {
			return f, true
		}
	}
	return adb.Meta{}, false
}

// fetchMeta 读设备参数；假 USB 设备直接返回预设档案。
func (m *Model) fetchMeta(serial string, timeout time.Duration) adb.Meta {
	if f, ok := m.fakeUSBMeta(serial); ok {
		return f
	}
	return m.adb.FetchMetaTimeout(serial, timeout)
}

// Run 主循环：每 2 秒刷新一次
func (m *Model) Run() {
	m.logf("Scrcpy Desk %s 启动（%s）", appVersion, runtime.GOARCH)
	m.debugf("[启动] 参数=%v 实验模式=%v", os.Args, netprobe.BypassAllFilters)
	m.logDiagnostics()
	m.flush()

	// 初始化直接复用「重新探测」的流程（与按钮完全一致），不再单独拼一套
	go func() {
		// 预热 UI 状态先设好（在 Sleep 之前），保证 WebView 首帧就是"正在预热 + 橙色渐变条"，
		// 不会先闪 0.5~1 秒的默认蓝底空条。
		m.mu.Lock()
		m.scan.Warmup = true
		m.scan.Phase = "正在预热，请稍后"
		m.scan.Redetect = true
		m.scan.Pending = true
		m.mu.Unlock()
		m.flush()

		// 先等 1 秒让 WebView 完成首帧渲染，否则 255 个并发探测会和渲染抢 CPU 导致白屏
		time.Sleep(1000 * time.Millisecond)
		// 初始化 = 重置：清空 IP 记录与机型缓存（只保留 log）。
		// 记录文件只应该在"多设备选择"时起作用，单设备时一概不看。
		m.mu.Lock()
		m.record = nil
		m.active = ""
		m.mu.Unlock()
		m.st.ClearRecord() // 删磁盘上的记录，避免下次启动又读回来
		// 初始化时强制重启 adb server：上次退出可能留下卡死的 server，
		// 实测会导致 disconnect 卡 3 秒、connect 全部失败（两台设备都认不出来）。
		// 重新探测时 server 是健康的，所以没这问题。
		m.logf("🚀 启动初始化，正在启动 adb server …")
		// 预热阶段（固定 3.5 秒）：kill + start server + TCP 扫网段排僵尸。
		// 全程只动后台，界面就是死的"正在预热，请稍后"（橙色渐变条占位），不参与总参数。
		warmT0 := time.Now()
		// 启动时用"硬清理"：kill-server 偶尔杀不掉僵死的 server，会一直占着 5037
		// 导致之后所有 connect 都失败（真机上表现为"扫得到却连不上"）。
		m.adb.KillServerHard()
		ifaces := netprobe.LocalIPv4s()
		prefixes := make([]string, 0, len(ifaces))
		for _, ifc := range ifaces {
			prefixes = append(prefixes, ifc.Prefix)
		}
		port := 5555
		if m.record != nil && m.record.Port != 0 {
			port = m.record.Port
		}
		warmHits := m.warmupScan(prefixes, port, false)
		m.debugf("[预热] kill+start+TCP 用时 %.2fs，去僵尸后 %d 个候选", time.Since(warmT0).Seconds(), len(warmHits))

		// 补足到 3.5 秒（异步等待，不阻塞）
		if remain := 3.5 - time.Since(warmT0).Seconds(); remain > 0 {
			time.Sleep(time.Duration(remain * float64(time.Second)))
		}

		// 预热 → 扫描：一次性切换
		m.mu.Lock()
		m.scan.Warmup = false
		m.scan.Phase = "正在扫描，发现 0 台设备…"
		m.mu.Unlock()
		m.flush()
		m.scanLAN(warmHits)
	}()
	t := time.NewTicker(2 * time.Second)
	for {
		select {
		case <-m.stopCh:
			return
		case <-t.C:
			// 初始化阶段（含首次扫描、识别、出列表）绝对禁止轮询：
			// 轮询会往里塞 adb 的实时状态，把扫描结果覆盖掉（幽灵设备 / 少设备 / 重复识别）。
			// 等设备列表加载完（booted 且不在探测中）才恢复。
			m.mu.Lock()
			// 扫描 / 识别 / 补满进度 / 重新探测期间都跳过轮询：
			// 这段时间设备栏必须保持空，presence 还在整理，不能让轮询覆盖 devices。
			skip := m.redetecting || m.scan.Running || m.progressFilling ||
				m.scanStage == "identifying" || m.scanFound == -1
			m.mu.Unlock()
			if skip {
				continue
			}
			m.refreshDevices(false)
			m.probeNewUSBFn()        // 新插的 USB：探测一次 Wi-Fi，不重试
			m.retryOfflineWireless() // 掉线的无线设备：每轮自动重连一次
			m.flush()
		}
	}
}

// dropStaleWireless 断开所有非 USB 的 adb 连接（重新探测/启动初始化时"从零开始"）。
// 不断开的话 adb 里的残留连接会被后续列表合并进来，出现"扫到 N 台却显示更多"的不一致。
func (m *Model) dropStaleWireless(reason string) {
	list, err := m.adb.Devices()
	if err != nil {
		return
	}
	var stale []string
	for _, d := range list {
		if !d.IsUSB {
			stale = append(stale, d.Serial)
		}
	}
	if len(stale) == 0 {
		return
	}
	m.logf("🔌 清空已有设备，断开旧的连接，准备开始…")
	for _, addr := range stale {
		m.adb.Disconnect(addr)
	}
	m.flush()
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
	} else {
		m.logf("⚠️ 找不到内嵌 adb，尝试使用 PATH 里的 adb")
	}
}

// debugf 隐式调试日志：只写 exe 同级 debug.log，不进界面。临时排查用。
func (m *Model) debugf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	ts := time.Now().Format("15:04:05.000")
	path := joinPath(m.exeDir, "debug.log")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "[%s] %s\n", ts, line)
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

// isKnownSerialLocked 判断这条 adb 记录能不能进设备栏（C 规则：非扫描时段只更新、不新增）。
// 允许：① USB ② 已认识的无线地址（地址本身或地址→SN 映射已在总参数里）③ 该 IP 与某条记录的 LastIP 相同。
// 调用方必须已持有 m.mu。
func (m *Model) isKnownSerialLocked(serial string, usb bool) bool {
	if usb {
		return true
	}
	if m.presence[serial] != nil {
		return true
	}
	if sn := m.snOf(serial); m.presence[sn] != nil {
		return true
	}
	if strings.Contains(serial, ":") {
		ip := strings.SplitN(serial, ":", 2)[0]
		if ip != "" {
			for _, st := range m.presence {
				if st != nil && st.LastIP == ip {
					return true
				}
			}
		}
	}
	return false
}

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

	// C 规则（与 macOS 一致）：非扫描时段设备栏绝不新增行，只有 USB 插入可以。
	// 认不出来的新地址直接丢掉（要发现新设备请点「重新探测」）。
	m.mu.Lock()
	var known []adb.Device
	for _, d := range clean {
		if m.isKnownSerialLocked(d.Serial, d.IsUSB) {
			known = append(known, d)
		} else {
			m.debugf("[轮询] 忽略未认识的新设备 %s（非扫描时段不新增，请点重新探测）", d.Serial)
		}
	}
	m.mu.Unlock()
	clean = known

	// 掉线快速探测（与 macOS 一致）：无线设备直接 TCP 探一下端口。
	// adb 自己发现 TCP 断开要 5 秒以上（socket 保活），主动探测能把它压到 1 秒内：
	// 关 Wi-Fi 后下一轮轮询就发现端口不通 → 立刻 disconnect → 下一轮轮询就判离线。
	if !m.running && !m.redetecting {
		var alive []adb.Device
		for _, d := range clean {
			if d.IsUSB || !d.Online() {
				alive = append(alive, d)
				continue
			}
			host, portStr, ok := strings.Cut(d.Serial, ":")
			if !ok || host == "" {
				alive = append(alive, d)
				continue
			}
			port := 5555
			if n, err := strconv.Atoi(portStr); err == nil && n > 0 {
				port = n
			}
			if netprobe.PortOpen(host, port, 600*time.Millisecond) {
				alive = append(alive, d)
				continue
			}
			m.adb.Disconnect(d.Serial)
			m.debugf("[掉线探测] %s 端口不通，已断开", d.Serial)
		}
		clean = alive
	}

	// 新出现的设备读一次机型（TCP 设备优先按 IP 命中缓存）
	changed := false
	for _, d := range clean {
		if !d.Online() {
			continue
		}
		if st, ok := m.presence[m.snOf(d.Serial)]; ok && st != nil && st.Model != "" {
			continue // 总参数里已经有参数了，不用再读
		}
		meta := m.adb.FetchMeta(d.Serial)
		if meta.SN == "" {
			continue
		}
		kd := store.KnownDevice{
			Serial: meta.SN, Brand: meta.Brand, Model: meta.Model,
			Market: meta.Market, Android: meta.Android,
		}
		// 读到了真 SN（不是地址兜底）就固化「地址 → SN」映射 —— 连接设备读到 SN，
		// 是唯一合法的「从地址得到 SN」途径（与 scanLAN、macOS rememberMeta 一致）。
		// 固化之后 snOf 归一到 SN，总参数只用 SN 一个 key。
		if meta.SN != d.Serial && strings.Contains(d.Serial, ":") {
			if m.serialAlias == nil {
				m.serialAlias = map[string]string{}
			}
			m.serialAlias[d.Serial] = meta.SN
		}
		// key 一律走 snOf：无线归一到刚固化的 SN；USB 的 serial 本身就是 SN。
		key := m.snOf(d.Serial)
		if m.presence == nil {
			m.presence = map[string]*DevicePresence{}
		}
		// 拼法统一走 composeDisplayName（与 macOS rememberMeta 一致）
		dn := composeDisplayName(kd.Brand, kd.Model, kd.Market, "")
		st := m.presence[key]
		if st == nil {
			st = &DevicePresence{}
			m.presence[key] = st
		}
		// 以前这里还会额外写一份 ip:port key（SN 和地址两个 key 都写）。
		// 同一台设备留两条记录，两份原始数据可能不同步 —— 现场拼名字时会拼出两个不同的名字。
		// 现在把地址 key 的旧记录并进 SN 再删掉，总参数只留一条。
		if d.Serial != key {
			if old, ok := m.presence[d.Serial]; ok && old != nil {
				st.mergeFrom(old)
				delete(m.presence, d.Serial)
			}
		}
		st.apply(kd, dn)
		st.IsOnline = true
		changed = true
		if meta.Model != "" || meta.Market != "" {
			m.logf("🏷 已识别 %s（%s） · Android %s", m.displayName(d), meta.Model, meta.Android)
		} else {
			m.logf("🏷 已识别 %s（读不到机型属性）", d.Serial)
		}
	}
	if changed {
	}

	m.mu.Lock()
	// 对比旧列表：按 SN 归并后判断，避免"双在线设备重连 WiFi"被误报成发现新设备
	beforeSNs := map[string]bool{}
	for _, d := range m.devices {
		beforeSNs[m.snOf(d.Serial)] = true
	}
	if m.debugfOn {
		var b []string
		for _, d := range clean {
			b = append(b, fmt.Sprintf("%s=%s", d.Serial, d.State))
		}
		m.debugf("[设备] 列表更新：%s", strings.Join(b, ", "))
	}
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
	// 选中规则（两端统一，一切以总参数 presence 为准）：
	//   ① presence 里标了 IsPicked 且仍在线 → 用它
	//   ② 只有一台在线 → 自动选它
	//   ③ 多台且没人被标记 → 清空（界面显示「请选择」）
	// 先按 presence 刷新在线状态（原始 adb 记录）
	for _, d := range m.devices {
		key := m.snOf(d.Serial)
		if st := m.presence[key]; st != nil {
			st.IsOnline = d.Online()
		}
	}
	// 关键：按**合并后的设备行**统计在线数，而不是原始 adb 记录。
	// 双在线（USB+WiFi 同一台机器）在 devices 里是两条，若按条数算会误判成"多台"，
	// 导致唯一一台机器也不自动选中。
	onlineCount := 0
	onlySerial := ""
	pickedSerial := ""
	for _, r := range m.merged {
		var d *adb.Device
		switch {
		case r.wifi != nil && r.wifi.Online():
			d = r.wifi
		case r.usb != nil && r.usb.Online():
			d = r.usb
		case r.other != nil:
			d = r.other
		}
		if d == nil || !d.Online() {
			continue
		}
		onlineCount++
		// 双在线优先取无线那条（与 1 号卡的 primary 一致）
		onlySerial = d.Serial
		if st, ok := m.presence[m.snOf(d.Serial)]; ok && st != nil && st.IsPicked {
			pickedSerial = d.Serial
		}
	}
	switch {
	case pickedSerial != "":
		m.active = pickedSerial
	case onlineCount == 1:
		// 只有一台在线 → 自动选它。
		//   - 设备栏 2 行及以上：这是"多设备里挑一台"，属于真正的选择 → 显示彩色圈
		//   - 只有 1 行：根本没有可选对象，内部选中即可，不显示选择圈
		m.active = onlySerial
		if len(m.merged) > 1 {
			if st, ok := m.presence[m.snOf(onlySerial)]; ok && st != nil {
				st.IsPicked = true
			}
		}
	default:
		m.active = ""
	}
	running := m.running
	prevActive := m.active
	m.mu.Unlock()
	_ = prevActive

	// 握手状态
	if running {
		// 投屏中：Wi-Fi 掉线由 USB 兜底、Wi-Fi 回来再切回去。
		// active 已在上面的 switch 里按"无线优先、USB 兜底"更新过，
		// 这里只判断它是否跟投屏启动时用的设备不一致 —— 不一致就自动重启投屏。
		m.mu.Lock()
		cur := m.active
		used := m.mirrorSerial
		m.mu.Unlock()
		if cur != "" && used != "" && cur != used {
			via := "USB"
			if strings.Contains(cur, ":") {
				via = "Wi-Fi"
			}
			m.logf("🔀 链路变化，自动切到 %s（%s）", via, displayAddr(cur))
			go m.restartMirror()
		}
	}
	if !running {
		if up := m.onlineWireless(); up != "" {
			if m.record == nil || m.record.IP != strings.SplitN(up, ":", 2)[0] {
				ip := strings.SplitN(up, ":", 2)[0]
				rec := store.DeviceRecord{IP: ip, Port: 5555}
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

func (m *Model) presenceByIP(ip string) (store.KnownDevice, bool) {
	for _, st := range m.presence {
		if st != nil && st.LastIP == ip && st.Serial != "" {
			return store.KnownDevice{Serial: st.Serial, Brand: st.Brand, Model: st.Model,
				Market: st.Market, Android: st.Android, LastIP: st.LastIP, IsTV: st.IsTV}, true
		}
	}
	return store.KnownDevice{}, false
}

// snOf 求设备的唯一身份 = SN。
// 只认「连接设备读到 SN 后固化的 serialAlias 映射」，**绝不通过 IP 反查 SN**。
// （IP 只用于投屏连接，不参与任何身份判断。）
func (m *Model) snOf(serial string) string {
	// ① USB 设备的 serial 本身就是 SN
	if !strings.Contains(serial, ":") {
		return serial
	}
	// ② 已固化过映射：连接读到 SN 时写入的
	if sn, ok := m.serialAlias[serial]; ok && sn != "" {
		return sn
	}
	// ③ 还没读到 SN —— 暂时用地址本身（识别阶段会读到 SN 并固化，之后不再用地址）
	return serial
}

// displayName 市场名优先，代号兜底（与 macOS 版一致）
func (m *Model) displayName(d adb.Device) string {
	// 总参数 presence 里已经有的名字最权威（扫描阶段拿到的 market 就在这儿）
	if st, ok := m.presence[m.snOf(d.Serial)]; ok && st != nil && st.Name != "" {
		return st.Name
	}
	// 只认总参数 presence；拼法统一走 composeDisplayName
	if st, ok := m.presence[m.snOf(d.Serial)]; ok && st != nil {
		if n := composeDisplayName(st.Brand, st.Model, st.Market, ""); n != "" {
			return n
		}
	}
	if st, ok := m.presence[d.Serial]; ok && st != nil {
		if n := composeDisplayName(st.Brand, st.Model, st.Market, ""); n != "" {
			return n
		}
	}
	if ip := strings.SplitN(d.Serial, ":", 2)[0]; strings.Contains(d.Serial, ":") {
		if kd, ok := m.presenceByIP(ip); ok {
			if n := composeDisplayName(kd.Brand, kd.Model, kd.Market, ""); n != "" {
				return n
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
		go m.scanLAN(nil)
	case "fitWindow":
		m.fitWindow()
	case "redetect":
		// 投屏期间禁止重新探测：会先清空设备与总参数，但 scanLAN 又被 running 拦下，
		// 结果卡在"探测中却没有扫描"的死状态（界面 0% 不动、发现不了设备）。
		m.mu.Lock()
		busyRunning := m.running
		m.mu.Unlock()
		if busyRunning {
			m.logf("⚠️ 投屏中不能重新探测，先点「停止投屏」")
			m.setHint("投屏中不能重新探测，先停止投屏", "warn")
			m.flush()
			break
		}
		// 三合一总探测：刷新设备 + 扫描局域网（1 号卡「重新探测」按钮）
		m.unpause()
		m.logf("🔄 重新探测（设备 + 局域网 + USB）…")
		go m.doRedetect()
	case "start":
		go m.startMirror()
	case "stop":
		go m.stopMirror()
	case "choose":
		// 人工选定：写进总参数 presence 的 IsPicked（单一真相源），
		// active 由 refreshDevices 从 presence 推导，不再各自维护。
		m.mu.Lock()
		key := m.snOf(req.Serial)
		for k, st := range m.presence {
			if st != nil {
				st.IsPicked = (k == key)
			}
		}
		m.userPicked = req.Serial
		m.active = req.Serial
		m.mu.Unlock()
		// 日志里用设备名（market 优先，代号兜底），别让用户看到 IP / 序列号
		m.logf("👆 手动选用 %s", m.nameFor(key, ""))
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
	// 探测中：设备列表还没填好，别走"未检测到设备"分支闪一下
	if m.redetecting || m.scan.Running || m.progressFilling {
		return "正在探测设备…", "warn"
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
	// 绿点（"ok"）只给"已选定一台可用设备"这一种情况，其余一律 warn（黄点）。
	picked := m.active != ""
	switch {
	case connected && usbPresent && picked:
		return "无线已连通，可以拔线了", "ok"
	case connected && usbPresent:
		return "无线已连通，可以拔线了", "warn"
	case usbPresent && !connected:
		return "检测到 USB 设备，正在准备切无线", "warn"
	case wifiCount > 1 && !picked:
		return fmt.Sprintf("%d 台在线，请点击「选用」", wifiCount), "warn"
	case wifiCount > 1 && picked:
		return "已选定 · 可投屏", "ok"
	case connected && picked:
		return "已就绪 · 可投屏", "ok"
	case connected:
		return "已就绪 · 可投屏", "warn"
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
	m.prefs = store.DefaultSettings()
	m.active = ""
	m.devices = nil
	m.presence = map[string]*DevicePresence{} // 总状态同步清空，否则新设备会被当成"已存在"
	m.lastKnownIsTV = map[string]bool{}       // 设备类型记忆也归零（提示文案退回不预设类型）
	m.pendingUnreachable = nil
	m.merged = nil
	m.scan = ScanState{}
	m.scanFound = -1
	m.scanDeviceCount = 0
	m.scanShownCount = 0
	m.shownTickerOn = false
	m.shownTextLocked = false
	m.scanEpoch++ // 轮次号 +1：上一轮残留的显示计数 ticker 全部作废
	m.notice = ""
	m.mu.Unlock()

	if r != nil {
		r.Stop()
	}
	for _, a := range addrs {
		m.adb.Disconnect(a)
		m.logf("已断开 %s", displayAddr(a))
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
		const frames = 30 // 帧数
		const tick = 17   // ms/帧（约 500ms 总时长）
		startH := curH
		for i := 1; i <= frames; i++ {
			m.mu.Lock()
			if seq != m.animSeq || m.hwnd == nil { // 有新动画或窗口没了 → 中止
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
	// 探测期间（scanning/finishing/identifying）1 号卡保持默认态，等列表一起出现
	scanningNow := m.scanStage == "scanning" || m.scanStage == "finishing" || m.scanStage == "identifying"
	// 找 active 对应的在线设备（USB 或 无线）
	var selDev *adb.Device
	if !scanningNow && m.active != "" {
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
		if ps, ok := m.presence[m.snOf(selDev.Serial)]; ok && ps != nil {
			st.Model, st.SN, st.Android = ps.Model, ps.Serial, ps.Android
		} else if ps, ok := m.presence[selDev.Serial]; ok && ps != nil {
			st.Model, st.SN, st.Android = ps.Model, ps.Serial, ps.Android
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
	// 扫描/识别/初始化期间不上报"已插入"：那段时间设备会反复出现又消失，
	// 界面上的胶囊会连续闪。等设备列表真正加载完（scanFound != -1 且不在探测中）再说。
	settled := m.scanFound != -1 && !m.redetecting && !m.scan.Running && !m.progressFilling
	if settled {
		for _, d := range m.devices {
			if d.IsUSB && d.Online() {
				usb.Present = true
				usb.Serial = d.Serial
				usb.Label = m.displayName(d)
				break
			}
		}
	}

	rec := ""
	if m.record != nil {
		rec = fmt.Sprintf("上次记录 %s:%d", m.record.IP, m.record.Port)
	}

	hint, tone := m.deriveHint()

	// 探测区文案（与 macOS 一致）：扫描中显示过程文案，补间阶段"正在结束扫描…"
	scan := m.scan
	scan.Filling = m.progressFilling
	scan.Redetect = m.redetecting
	// pending = 启动初始化还没跑完（那时确实要显示探测行）。
	// 重置后 paused=true 且 scanFound 也是 -1，但界面应是"无设备"默认态，不算 pending。
	scan.Pending = m.scanFound == -1 && !scan.Running && !m.progressFilling && !m.paused
	scan.Stage = m.scanStage
	scan.Identifying = m.scanStage == "identifying"
	switch {
	case scan.Running, m.progressFilling:
		// 扫描中和补满中走同一套：showFinishing 只由"进度条视觉到 75%"置位，
		// 这里只管把文案拼上去，不掺任何其他条件。
		if scan.Phase == "" {
			scan.Phase = "探测中…"
		}
		if m.showFinishing {
			if strings.Contains(scan.Phase, "发现") {
				base := strings.TrimSuffix(scan.Phase, "…")
				scan.Phase = base + "，正在结束扫描…"
			} else {
				scan.Phase = "正在结束扫描…"
			}
		}
	case m.scanFound == 0 && scan.Phase == "":
		// 收尾时已经给过结论（「没发现设备」或「找到设备但连不上」），这里只兜底空文案，
		// 不能无脑覆盖 —— 否则连不上的提示会被这一句顶掉。
		scan.Phase = "没发现设备"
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
		// Addr 是这一行"代表哪个 serial"，前端「选用」按钮就是拿它去 choose。
		// 之前只填了 wifi，纯 USB 设备的 Addr 是空的 → 点了按钮发空 serial，选不中。
		// 优先级：当前 active 用的那条 > 无线 > USB
		switch {
		case r.wifi != nil && r.wifi.Serial == m.active:
			row.Addr = r.wifi.Serial
		case r.usb != nil && r.usb.Serial == m.active:
			row.Addr = r.usb.Serial
		case r.wifi != nil:
			row.Addr = r.wifi.Serial
		case r.usb != nil:
			row.Addr = r.usb.Serial
		}
		sub := []string{}
		if ps, ok := m.presence[m.snOf(d.Serial)]; ok && ps != nil {
			if ps.Model != "" {
				sub = append(sub, ps.Model)
			}
			if ps.Serial != "" {
				sub = append(sub, "SN "+ps.Serial)
			}
			if ps.Android != "" {
				sub = append(sub, "Android "+ps.Android)
			}
		}
		row.Sub = strings.Join(sub, " · ")
		// 一台设备可能 USB 连着、也可能无线连着：只要 active 命中了它的任意一条链路，
		// 这行就算"已选"。之前只比 rowSerial（优先 USB），在 active 指向 WiFi 时
		// 会判成未选，表现为"点了选用没反应"。
		// 选中状态只认总参数里的 IsPicked（由用户点「选用」写入），与 mac 一致。
		// 不要用 m.active 判断 —— 那是"投屏目标"，可能被"只有一台就自动选"改掉，
		// 会把自动选择显示成"用户选中了"。
		pickedHit := func(d *adb.Device) bool {
			if d == nil || !d.Online() {
				return false
			}
			if st, ok := m.presence[m.snOf(d.Serial)]; ok && st != nil {
				return st.IsPicked
			}
			return false
		}
		row.Picked = pickedHit(r.usb) || pickedHit(r.wifi)
		// 与 mac 一致：只有"在线设备 ≥2 台"才出现「选用」按钮。
		// 1 台在线（哪怕设备栏有 2 行、另一行离线）时，内部自动选中即可，不显示选择控件。
		rowOnline := (r.usb != nil && r.usb.Online()) || (r.wifi != nil && r.wifi.Online())
		row.CanPick = m.pickableCount() > 1 && rowOnline && !row.Picked
		// 电视判定：只认总参数。设备掉线后 key 可能对不上，
		// 再按 serial / IP 兜一次，保证掉线后图标仍是掉线前的类型（不会变回手机）。
		// 电视标记：snOf 已把 serial 归一成 SN，直接用（设备身份一律认 SN，不用 IP）
		if ps, ok := m.presence[m.snOf(d.Serial)]; ok && ps != nil {
			row.IsTV = ps.IsTV
		}
		rows = append(rows, row)
	}

	// 补上「已离线但仍在总参数里」的设备行：设备栏只增不减，掉线不能消失，只是状态变离线。
	// ⛔ 但扫描 / 识别期间绝不显示（固定流程：设备栏只在上屏那一刻出现），
	//    否则会出现"还在扫描，设备栏已经有离线设备"的错位。
	// 查重要按 SN，不能只看 key —— 同一台设备可能同时存在
	// "SN 作为 key 的在线行" 和 "ip:port 作为 key 的旧离线行"，按 key 比会重复显示。
	onlineSNs := map[string]bool{}
	for _, r := range m.merged {
		if r.usb != nil {
			onlineSNs[m.snOf(r.usb.Serial)] = true
		}
		if r.wifi != nil {
			onlineSNs[m.snOf(r.wifi.Serial)] = true
		}
	}
	scanBusy := m.redetecting || m.progressFilling || m.scan.Running || m.scanStage == "identifying"
	// 离线行之间也要按 SN 去重：同一台设备可能同时留下 "SN 作 key" 和 "ip:port 作 key"
	// 两条离线记录，只跟在线行比会重复显示两行离线。
	// 先遍历 key==SN 的（信息最全），再遍历其余，保证留下的是完整那条。
	seenSN := map[string]bool{}
	for sn := range onlineSNs {
		seenSN[sn] = true
	}
	// 已有行里出现过的"地址"（ip:port）：兜住"一行是 ip:port、一行是 SN"却因
	// serialAlias 缺失关联不上的情况，避免同一台设备显示两行离线。
	coveredAddr := map[string]bool{}
	for _, r := range m.merged {
		if r.wifi != nil {
			coveredAddr[r.wifi.Serial] = true
		}
		if r.usb != nil {
			coveredAddr[r.usb.Serial] = true
		}
		if r.other != nil {
			coveredAddr[r.other.Serial] = true
		}
	}
	appendOffline := func(key string, st *DevicePresence) {
		if scanBusy || st == nil || onlineSNs[key] {
			return
		}
		if st.Serial != "" && seenSN[st.Serial] {
			return
		}
		if st.LastIP != "" && coveredAddr[st.LastIP+":5555"] {
			return
		}
		if st.Serial == "" && st.Name == "" && st.Model == "" {
			return
		}
		if st.Serial != "" {
			seenSN[st.Serial] = true
		}
		addr := st.Serial
		if addr == "" && st.LastIP != "" {
			addr = st.LastIP + ":5555"
		}
		coveredAddr[addr] = true
		// 离线行与在线行展示同一套信息（与 macOS 一致）：
		// 标题下仍是「型号 · SN · Android」正常位置；地址位（IP）留空 —— 掉线后 IP 不再显示。
		var sub []string
		if st.Model != "" {
			sub = append(sub, st.Model)
		}
		if st.Serial != "" {
			sub = append(sub, "SN "+st.Serial)
		}
		if st.Android != "" {
			sub = append(sub, "Android "+st.Android)
		}
		rows = append(rows, RowState{
			Key:    key,
			Title:  m.displayNameFromKey(key, store.KnownDevice{Serial: st.Serial, Brand: st.Brand, Model: st.Model, Market: st.Market}),
			Sub:    strings.Join(sub, " · "),
			Addr:   "",
			Online: false,
			State:  "offline",
			IsTV:   st.IsTV,
		})
	}
	for key, st := range m.presence {
		if st != nil && key == st.Serial {
			appendOffline(key, st)
		}
	}
	for key, st := range m.presence {
		if st != nil && key != st.Serial {
			appendOffline(key, st)
		}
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
		if ps, ok := m.presence[m.snOf(w.Serial)]; ok && ps != nil {
			lr.SN = ps.Serial
			if ps.Model != "" {
				sub = append(sub, ps.Model)
			}
			if ps.Serial != "" {
				sub = append(sub, "SN "+ps.Serial)
			}
			if ps.Android != "" {
				sub = append(sub, "Android "+ps.Android)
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

// pickableCount 可投屏的设备行数（在线的 USB 或 无线都算）
func (m *Model) pickableCount() int {
	n := 0
	for _, r := range m.merged {
		if (r.usb != nil && r.usb.Online()) || (r.wifi != nil && r.wifi.Online()) {
			n++
		}
	}
	return n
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
