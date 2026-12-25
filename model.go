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
	"scrcpydesk/internal/sysinfo"
	"scrcpydesk/internal/usbprobe"
)

const appVersion = "0.9.3"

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

// StatusState 1 号卡「系统信息」（2026-12-15 用户定的文案大洗盘，与 mac 对齐）。
//
// 原来这里装的是「即将投屏的设备」——设备名 / 型号 / SN / Android / 地址。
// 设备名和序列号与 2 号卡重复，型号与 Android 在设备栏已有完整信息，
// 用户定「2 号卡只做摘要，不重复太多信息反而更好」，所以 1 号卡改成纯系统信息。
//
// 四行恒定（不随选没选设备跳变）：
//
//	① 「系统信息」+「重新探测」按钮（无圆点）
//	② 系统版本
//	③ 圆点 + adb server 状态（ok 绿 / healing 橙黄 / stuck 红）
//	④ 当前在线设备数量（2026-12-15 用户定：原「显示器」已删）
type StatusState struct {
	OS      string `json:"os"`      // 系统版本，如 Windows 11 24H2 26100
	Server  string `json:"server"`  // ok / healing / stuck
	Label   string `json:"label"`   // adb server 那一行的文案
	Devices int    `json:"devices"` // 当前在线设备数量（以上屏为准，离线行不算）
}

type USBState struct {
	Present bool   `json:"present"`
	Label   string `json:"label"`
	Serial  string `json:"serial"`
	Busy    bool   `json:"busy"`
}

// LinkState 2 号卡「投屏方式」（2026-12-15 与 mac 对齐，替代原 USBState 的展示用途）
type LinkState struct {
	Mode    string `json:"mode"`    // "usb" / "wifi" —— 开关当前在哪一档
	Support string `json:"support"` // none / usbOnly / wifiOnly / both
	HasDev  bool   `json:"hasDev"`  // 有没有选中设备
	Name    string `json:"name"`    // 设备显示名
	Addr    string `json:"addr"`    // 第二行右侧那串：有线 = 序列号，无线 = IP（已去端口）
	IsUSB   bool   `json:"isUsb"`   // 当前开关那条链路是不是有线
	Tip     string `json:"tip"`     // 「无法切换」提示，1 秒后自动清空
	TipSeq  int    `json:"tipSeq"`  // 每次冒提示 +1，前端据此判断是不是新提示
}

type RowState struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Sub   string `json:"sub"`
	Addr  string `json:"addr"`
	// ShowAddr 设备栏**右侧那串显示用的地址**（2026-12-15 用户定）：
	// 有无线 → 无线 IP（前端去端口）；纯 USB → 空（不显示）。
	// ⛔ 不能复用 Addr —— Addr 是「选用」按钮要发的 serial，优先级跟着 active 走，
	//    双在线且 active 是 USB 时它会变成 SN，和第二行的「SN xxx」**自己和自己重复**。
	//    显示只认无线这条，和 mac 的 mergedRow 同一判据（mac 本来就只在有无线时显示）。
	ShowAddr string `json:"showAddr"`
	USB      bool   `json:"usb"`
	WiFi     bool   `json:"wifi"`
	Online   bool   `json:"online"`
	State    string `json:"state"`
	Picked   bool   `json:"picked"`
	CanPick  bool   `json:"canPick"`
	IsTV     bool   `json:"isTV"` // 电视/显示器等非手机大屏设备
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
	Scrcpy   string       `json:"scrcpy"` // 内置 scrcpy 的版本号（关于卡底部那行）
	Status   StatusState  `json:"status"`
	USB      USBState     `json:"usb"`
	Link     LinkState    `json:"link"`
	Quality  QualityState `json:"quality"`
	Rows     []RowState   `json:"rows"`
	Scan     ScanState    `json:"scan"`
	Running  bool         `json:"running"`
	Healing  bool         `json:"healing"`   // 自愈进行中：前端盖透明遮罩吞掉所有点击
	VPNWarn  bool         `json:"vpnWarn"`   // 真实局域网疑似被 VPN 干扰：最高优先级弹窗，点击后正常关闭 App
	USBOnly  bool         `json:"usbOnly"`   // 本次运行仅 USB 模式（不落盘）：关闭全部 WiFi 相关功能
	USBWire  bool         `json:"usbMirror"` // 本次投屏走的是有线
	Hint     string       `json:"hint"`
	HintTone string       `json:"hintTone"`
	Log      []string     `json:"log"`
	Busy     bool         `json:"busy"`
	Record   string       `json:"record"`
	Stuck    StuckState   `json:"stuck"`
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

	// ——— 两拍确认（2026-12-17 总原则 3）———
	// USB 与 WiFi 分开 pending；第一次异常只挂起并保持在线，下一轮仍异常才提交掉线。
	OfflinePending  bool // 整台设备本轮两条链路都没观察到，等下一轮确认
	UsbDropPending  bool // USB 本轮不满足「总线 + adb 可见」双条件，等下一轮确认
	WifiDropPending bool // WiFi 本轮未观察到，等下一轮确认

	// ——— 交互/流程状态 ———
	// 新上屏锁定（2026-12-21 与 mac 对齐）：本轮新上屏的 USB / WiFi 状态本轮不做待确认，
	// 下一次状态机观察才开始两拍确认。每拍由状态机消费（清掉）。
	UsbFresh  bool
	WifiFresh bool
	// 本次 USB 插着期间是否已尝试过 USB→WiFi（tcpip + connect）：
	// 每次插线只试一次，失败不重试（2026-12-21 用户定）。确认 USB 断开 / 重新插线时复位。
	WifiProbeTried bool
	IsPicked       bool // 用户是否已选定这台（选中状态也属于总参数）
}

// seedPresence 用当前设备列表把总参数建起来（链路状态 + 已知参数），
// 让界面一显示设备就能立刻响应「选用」，不必等下一次轮询。调用方需已持锁。
// keepRowOrder 让新列表沿用当前设备栏的行序（已存在的按原位置，新设备追加到末尾）。
// 设备栏行序完全由 m.devices 的顺序决定，而来源不同顺序不同：
//
//	扫描/识别 → 按 IP 扫到的顺序；轮询 → adb devices 的顺序。
//
// 不统一就会"上屏第一帧一个顺序，2 秒后互换，之后才稳定"。
// 调用方必须持有 m.mu。
func (m *Model) keepRowOrder(list []adb.Device) []adb.Device {
	if len(m.devices) == 0 {
		return list
	}
	idx := map[string]int{}
	for i, d := range m.devices {
		idx[d.Serial] = i
		if k := m.snOf(d.Serial); k != "" {
			if _, ok := idx[k]; !ok {
				idx[k] = i
			}
		}
	}
	rank := func(d adb.Device) int {
		if i, ok := idx[d.Serial]; ok {
			return i
		}
		if k := m.snOf(d.Serial); k != "" {
			if i, ok := idx[k]; ok {
				return i
			}
		}
		return 1 << 30
	}
	out := make([]adb.Device, len(list))
	copy(out, list)
	sort.SliceStable(out, func(a, b int) bool { return rank(out[a]) < rank(out[b]) })
	return out
}

func (m *Model) seedPresence(list []adb.Device) {
	if m.presence == nil {
		m.presence = map[string]*DevicePresence{}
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
		st := m.presence[key]
		if st == nil {
			st = &DevicePresence{}
			m.presence[key] = st
		}
		st.HasUSB = usbKeys[key]
		st.HasWifi = wifiKeys[key]
		st.IsOnline = true
		st.OfflinePending = false
		st.UsbDropPending = false
		st.WifiDropPending = false
		st.UsbFresh = false
		st.WifiFresh = false
		st.WifiProbeTried = false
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
	}
	// 掉线的不删行，只标离线（设备栏只增不减）
	for key, st := range m.presence {
		if !seen[key] && st != nil {
			st.IsOnline = false
			st.HasUSB = false
			st.HasWifi = false
			st.OfflinePending = false
			st.UsbDropPending = false
			st.WifiDropPending = false
			st.UsbFresh = false
			st.WifiFresh = false
			st.WifiProbeTried = false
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
// codecLabel 编码档的展示名（2026-12-16 与 mac 对齐）。
//
// scrcpy 5.0.1 的 --video-codec 支持 h264 / h265 / av1 / vp8 / vp9，本 app 五个都能兜底。
// ⚠️ 但**界面只给 H.264 / H.265 两档**（用户定：选择过多不是好事），
// 其余三档只在日志里出现。
func codecLabel(raw string) string {
	switch raw {
	case "h265":
		return "H.265"
	case "vp8":
		return "VP8"
	case "vp9":
		return "VP9"
	case "av1":
		return "AV1"
	}
	return "H.264"
}

// appCodecs 本 app 提供给 scrcpy 的编码档，按**换档优先级**排列（2026-12-16 用户定，与 mac 逐条对齐）。
//
// ⚠️ 界面只给 H.264 / H.265 两档；其余三档**纯后台兜底**，只有前面全都不行时才会用到。
//
// 顺序理由：
//
//	h265  效率最高，用户偏好里就有它；
//	h264  兼容性之王，设备端硬编 + 电脑端硬解都有（实测电视上它才是最优解）；
//	vp8   老设备 / 盒子友好，用户原定顺序里它是第一个兜底；
//	vp9   效率接近 H.265，但电脑端硬解不如 H.264/H.265 普遍；
//	av1   效率最好但设备端硬编极罕见、软编极慢 —— 只当最后一道保险。
var appCodecs = []string{"h265", "h264", "vp8", "vp9", "av1"}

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
// 链路状态取或 —— 合并只是过渡，下一轮状态机会按 adb 实时状态重算。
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
	// ⛔ **不继承 IsPicked**（2026-12-14）：「已选」标记只属于用户手点，
	// 且与 userPicked 成对出现。旧记录合并过来时带上标记，会在用户没选的情况下
	// 复活一个「已选」胶囊 —— 而投屏目标只认 userPicked，就会变成「有胶囊却投不了」。
	if other.WifiProbeTried {
		st.WifiProbeTried = true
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

	devices     []adb.Device
	merged      []merged
	log         []string
	scan        ScanState
	busy        bool
	running     bool
	usbMir      bool
	userPicked  string                     // 用户最后手选的那台，**按 SN 记**；投屏目标只认它（2026-12-14 与 mac 对齐）
	presence    map[string]*DevicePresence // 设备栏总状态（一切判断以它为准）
	serialAlias map[string]string          // 地址(ip:port) → SN 映射，只在连接设备读到 SN 时写入
	// 地址（ip:port 或 USB 序列号）→ 上次识别到的「是不是电视/盒子」。
	// 只在内存、**不落盘**；扫描清 presence / serialAlias 时不清它，
	// 这样「上次认得出、这次连不上」的设备，提示文案还能说对话。重置 App 时清空。
	lastKnownIsTV map[string]bool
	// 本轮扫描里「端口通但 adb 连不上 / 读不到 SN」的地址，供收尾提示用。
	pendingUnreachable []string
	// 上一轮的总参数快照（scanLAN 清空 presence / serialAlias 之前留底）。
	// 只用来把「扫到端口但这一轮读不到 SN」的设备恢复成离线行 —— 见 restoreUnreachablePresence。
	prevPresence map[string]*DevicePresence
	prevAlias    map[string]string
	// 上一帧设备栏的行状态快照：所有设备栏变化日志只在 snapshot 提交处
	// 比较「上一帧 vs 本帧」生成，与后台 presence/pending 完全切断。
	rowLogPrev []rowLogSnap
	// —— 编码兜底（2026-12-16 用户定，与 mac 逐条对齐）——
	// 本轮投屏（从点「启动投屏」起，含自动换编码重试）里**已经失败过**的编码档。
	// 换档时排除它们 —— 设备可能「清单里列了但实际不可用」，不排除就会无限重试同一个。
	failedCodecs map[string]bool
	// 本轮失败时 scrcpy 打出的「List of video encoders」解析结果（空 = 没解析到 → 退回固定优先级）。
	listedCodecs map[string]bool
	// 兜底链给的**一次性**编码覆盖（不落盘）。"" = 按用户偏好 prefs.Codec 投。
	// ⚠️ 2026-12-16 用户定（测试报告）：兜底落到 **h264 / h265**（界面有的那两档）时，
	//    **界面选中态要自动转移过去并落盘** —— 否则界面显示的编码和实际投的不一致。
	//    vp8 / vp9 / av1 界面没有对应档位，**不写回偏好**，仍然只走这里。
	codecOverride string
	// 本轮实际用的编码档 / 设备 SN / 起始时间 —— 收尾时判断「是否真的投成功了」
	runCodec      string
	runSN         string
	runStartedAt  time.Time
	runFromRecord bool // 本轮是否走了「该设备只能用某兜底编码」的落盘记录（走了就不再往下降）
	runToken      int  // 每次 startMirror 自增：延迟 1 秒的「✅ 投屏已启动」靠它确认还属于本轮
	// 落盘记录：**只能用兜底编码的设备**（SN → 编码档）。下次投屏直接用它，不用再白等一次失败。
	codecPins map[string]string
	// 内置 scrcpy 的版本号（关于卡底部那行）。启动时探一次、之后只读缓存。
	// ⚠️ 原来这里是硬编码的「3.3.3」，升到 5.0.1 后就过期了 —— 改成实探。
	scrcpyVer string

	lastErrorWasCodec bool   // 最近一条错误是否来自编码器创建失败
	pendingPickLog    string // reconcileUserPickLocked 暂存的日志，解锁后统一输出

	// ——— 补识别的重试封顶（2026-12-14 与 mac 对齐）———
	// 判「有没有识别过」只认品牌 / 市场名（⛔ 不能认 Name：seedPresence 会先塞一个退化的型号代号，
	// 认它等于拿 bug 当判据）。收紧判据后补识别会每轮重试，所以必须封顶：
	//   · 品牌 / 内部机型 / 市场名任一项**连续 2 次**读不到 → 定案，不再补识别；
	//   · 整条读取全空（连 SN 都读不到）**连续 2 次** → 同样定案。
	// 某一项读到了就把那一项清零（必须是「连续」）。重新探测 / 重置 App / 新一轮扫描都清空。
	metaMissStreak map[string][3]int // key → {品牌, 内部机型, 市场名} 连续读不到的次数
	snMissStreak   map[string]int    // key → 连 SN 都读不到的连续次数
	metaSettled    map[string]bool   // 已定案：之后不再补识别

	// 本轮新出现、**还没识别完**的设备（按总参数 key 记）。
	// 新设备必须等机型信息拿全了再一起上屏 —— 先上屏一个退化的型号代号、识别完再变成真名字，
	// 界面上就是一次「信息闪」（mac 2026-12-14 用户复测抓到）。识别完（或识别失败）就放行，
	// 放行那一刻行与「列表加入」日志同一帧出。
	pendingIdentify map[string]bool

	// 设备栏信息快照（调试用）：行内容变了才打一行，避免每 2 秒刷屏。
	lastRowSignature string
	// 行序记忆表：身份（SN）→ 这台设备**第一次出现在设备栏**时拿到的序号。
	// 2026-12-14 用户定：设备一旦上屏就固定位置 —— 掉线、恢复都不许换位，
	// 界面上只是右侧状态变「离线」。原来掉线的设备会被补到末尾，恢复后也回不去原位。
	// 记忆表里没有的（真正的新设备，如新插的纯 USB）→ 追加到最后。
	// **重新探测 / 重置 App 时清空**（一切重来）；不落盘，重启 App 自然按当次扫描顺序排。
	rowOrder     map[string]int
	rowOrderNext int

	// ——— 轮询网段扫描（2026-12-21 与 mac 对齐）———
	// 每轮 2 秒全量扫一遍本机网段 5555；命中 SN 与设备栏匹配就补 WiFi 状态，不认识的就当新设备自动上屏。
	//
	// 僵尸网段：**只在内存、仅本次运行有效**，绝不落盘（2026-12-24 用户定）。
	// VPN 期间可能把真实 LAN 段（如 192.168.1.0/24）误判为僵尸，一旦持久化，
	// 关掉 VPN / 重启 App 后仍会被永久跳过。关闭 App 即释放，重置 App 也清空。
	zombiePrefixes   map[string]bool
	pollScanInFlight bool
	// ——— VPN 干扰提示（2026-12-24 用户定）———
	// 真实局域网 /24 命中僵尸阈值 → 弹窗并冻结全部流程；
	// 用户可选「使用USB」进入本次运行仅 USB 模式，或「关闭程序」正常退出。
	vpnWarnActive  bool
	vpnWarnClosing bool
	// ——— 本次运行仅 USB 模式（2026-12-25 用户定）———
	// VPN 弹窗点「使用USB」后置真：关闭全部 WiFi 相关功能，只允许 USB 设备进入设备栏。
	// ⛔ 仅本次运行有效，绝不落盘、绝不跨启动（没有主动入口，重启 App 即恢复）。
	usbOnly bool
	// 「开始扫描」日志去重键（目标数量没变就不重复打）
	lastPollScanSig string
	// 网段扫描交上来、待处理的地址（要跑 adb，必须串行）。
	pollScanQueue chan pollScanTask
	// 本轮 USB 分支三要素满足、待排队尝试一次 tcpip+connect 的清单（持锁写，解锁后 kick 取走）
	pendingUSBWifiAttempts []usbWifiAttempt

	// ——— adb server 健康探测与自愈（2026-12-14 与 mac 对齐）———
	// adb server 僵死的提示已经发过了（避免每 2 秒刷一次屏）。服务恢复后重置，
	// 下次再僵死还能再提示。
	serverStuckNotified bool
	// ——— 僵死修复弹窗（别人的 server，2026-12-16 用户定）———
	stuckDialogShown  bool
	stuckPhase        string // stuck / cleaning / failed / recovered
	stuckPID          int
	stuckPath         string
	stuckDetectedAt   time.Time
	stuckRecoveredAt  time.Time
	stuckCountdown    int
	stuckCleanedByApp bool // ③ 是否由 app 代执行过
	stuckRoundDone    bool // 本轮僵死是否已弹过 / 已被用户关掉（防频繁弹起，恢复后才重置）
	// 端口释放后补起 adb server 失败、已把僵死标志还原过一次。
	// ⚠️ 必须有这道闸：还原会把 stuckRoundDone 重新置真，下一轮轮询探到端口还是空的
	//    就会**再收口一次 → 再补起 → 再失败 → 再还原**，变成每 2 秒一圈的死循环。
	//    置真后本轮不再自动收口；服务若被别的 adb 客户端拉起来，探到 alive 照常复位。
	//    新一轮僵死弹窗时也会清掉。
	stuckReleaseGaveUp   bool
	initBlockedByForeign bool // 初始化前闸门拦下过 → 恢复后补做初始化
	// 自愈进行中。期间**拦截功能类按钮的点击，但按钮不禁用** ——
	// 用户不操作的话界面完全无感地过去；万一点了，日志说一声即可。
	// 投屏参数（画质 / 码率 / 帧率）不碰 adb，照常可用。
	healing bool
	// 自愈已尝试次数。上限 2 次：第 3 次还僵死就放弃、改出短文案，
	// 免得 server 起来又僵死时无限循环重启。
	healAttempts int
	// 自愈期间静默常规日志：恢复过程中会重复跑「检测到 WiFi / 检测到 USB /
	// 有线兜底 / 列表加入设备」这些常规流程，同一件事在日志里出现两三遍，
	// 看着像出问题了。恢复期间一律不写，只留自愈自己的两句话。
	// ⚠️ 用**时间戳**而不是布尔值 —— 万一恢复流程卡住，静默也会自己到期，
	// 不会永久闭嘴。被静默的行仍进 debug.log，排查不受影响。
	logMuteUntil time.Time
	// 自愈成功后的重连宽限：这段时间轮询直接跳过，设备栏保持自愈前那一帧（仍显示在线）。
	// 不加的话会出现「自愈成功后瞬间两台全离线」—— 新 server 刚起、无线连接还没重建，
	// 轮询读到空列表就把设备全标离线，1~2 秒后才连回来（闪一下）。
	healGraceUntil time.Time

	// ——— 僵死期间记住设备栏选择（2026-12-14 用户定，改了「掉线就清选择」的铁律）———
	//
	// **背景**：僵死时服务根本不回应，设备被判「离线」是**假的** ——
	// 不是设备真的走了，是 app 看不见它了。原来 `reconcileUserPickLocked` 一看手选那台
	// 离线就清空全部标记与「最后选的那台」，等服务恢复设备回来，用户得重新选一遍。
	// 真机实测日志：`[选择] 手选设备 FPP0221914004477 已掉线 → 清空已选标记与「最后选的那台」`。
	//
	// **规则**：
	//   ① 确诊僵死那一刻（自己的 / 别人的 / 投屏中，**全都算**）拍一张选择快照
	//   ② 僵死期间 + 恢复后宽限内**不判掉线** —— 选择对账直接跳过
	//   ③ 服务恢复后设备回来 → 自动恢复标记与投屏目标
	//   ④ 设备真的没回来 → 宽限期过了照旧清掉，不留孤儿标记
	//   ⑤ 用户期间手动改选 / 取消 → 快照作废，尊重用户最新操作
	//   ⑥ 快照**只在内存**，不落盘 —— app 重启就没了（僵死横跨重启不恢复）
	//
	// 快照里记的是身份（SN），与 userPicked 同一个口径。
	stuckPickSN string
	// 僵死快照是否还有效。用户手动改选 / 取消 / 重置 / 重新探测都会让它作废。
	stuckPickValid bool
	// 僵死恢复后的宽限截止时刻：这段时间内仍然不判掉线，等设备重连回来。
	// 用时间戳不用布尔 —— 万一恢复流程卡住，宽限也会自己到期，不会永久不判掉线。
	stuckPickHoldUntil time.Time

	stopReq   bool // 用户主动停止：用来区分「手动停」和「意外中断」
	paused    bool // 重置后为 true：暂停轮询 / 自动切无线 / 自动重连，直到用户手动操作或重启
	hint      string
	hintTone  string
	notice    string
	noticeAt  time.Time
	scanFound int // -1 = 还没扫过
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
	// 上屏第一帧后的第一轮完整轮询：特殊保护（只消费一次，与 mac ca657f9 的 specialPollPending 对齐）——
	// 单个在线状态一律不踢、待确认照记，本轮 UI 设备栏日志静音（debug 照常）。
	specialPollPending bool
	// 保护轮询那一帧的 UI 设备栏日志静音只生效一次（由 syncDeviceRowLogsLocked 消费）
	rowLogSilentOnce bool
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

	// ---- 2 号卡「投屏方式」开关（2026-12-15 与 mac 对齐）----
	// linkMode 决定投屏走哪条链路。**默认无线、不落盘**：每次开 app 都从无线起步
	// （本 app 以无线投屏为初衷）。用户明确要求的，不要加持久化。
	linkMode string // "usb" / "wifi"
	// 开关「无法切换」时的提示，1 秒后自动消失（与 mac 的 linkTip 同规格）
	linkTip    string
	linkTipSeq int // 每次冒提示 +1，前端据此判断是不是新提示（避免重复播放动效）

	hwnd unsafe.Pointer // 主窗口句柄（锁最小尺寸用；窗口不再按行数自适应）

	emit     func(string)
	emitMu   sync.Mutex
	stopCh   chan struct{}
	stopOnce sync.Once
}

// NewModel 创建并加载持久化状态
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

		lastKnownIsTV:   map[string]bool{},
		zombiePrefixes:  map[string]bool{},
		metaMissStreak:  map[string][3]int{},
		snMissStreak:    map[string]int{},
		metaSettled:     map[string]bool{},
		pendingIdentify: map[string]bool{},
		pollScanQueue:   make(chan pollScanTask, 64),

		// 2 号卡开关：默认无线、**不落盘**（2026-12-15 用户定，与 mac 对齐）
		linkMode: "wifi",

		// 编码兜底（2026-12-16，与 mac 对齐）
		failedCodecs: map[string]bool{},
		listedCodecs: map[string]bool{},
		codecPins:    st.LoadCodecPins(),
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

// probeScrcpyVersion 实探内置 scrcpy 的版本号（与 mac 的 Tools.scrcpyVersion 同一思路）。
//
// ⛔ **必须走 scrcpy.Version**（内部用 newCmd → 带 CREATE_NO_WINDOW）：
// scrcpy.exe 是控制台子系统，裸 exec.Command 起它会**闪一下黑框**。
// 2026-12-16 第一版就是直接 exec.Command，真机一开 app 就闪 cmd 窗口 —— 已修。
//
// `--version` 纯打印后退出，不起 adb server、不连设备。
// ⚠️ 只在启动时跑一次，结果缓存进 m.scrcpyVer —— 绝不能放进快照路径（那会每 2 秒起一个进程）。
func (m *Model) probeScrcpyVersion() {
	v := scrcpy.Version(m.scrcpyExe)
	if v == "" {
		m.debugf("[关于] 探测 scrcpy 版本失败")
		return
	}
	m.mu.Lock()
	m.scrcpyVer = v
	m.mu.Unlock()
	m.debugf("[关于] 内置 scrcpy 版本 = %s", v)
	m.flush()
}

// archLabel 架构的展示名（2026-12-16 用户定）。
//
// ⚠️ **amd64 特殊处理成 x64**：`amd64` 和 `arm64` 只差开头一个字母，
// 日志里一眼扫过去分不清，得凑近仔细看才知道跑的是哪个包 —— 而这恰恰是最需要一眼确认的东西
// （跑错包 = scrcpy / libusb 架构不匹配，启动即 `0xC0000135`）。
// arm64 保持原样：本身就够短，也不会和别的撞。
//
// ⚠️ **前面带 `windows `**（2026-12-16 用户定）：和 mac 端的 `启动（macOS Apple silicon）` 对齐，
// 一眼看出是哪个平台的包，而不是只有一个光秃秃的架构代号。
//
// 取值仍是 `runtime.GOARCH`（**当前进程自己的架构**，不是机器架构），
// 所以 ARM 机器上跑 amd64 包（走转译）照样打 `x64` —— 正好暴露「跑错包」。
func archLabel() string {
	if runtime.GOARCH == "amd64" {
		return "windows x64"
	}
	return "windows " + runtime.GOARCH
}

// Run 主循环：每 2 秒刷新一次
func (m *Model) Run() {
	m.logf("Scrcpy Desk %s 启动（%s）", appVersion, archLabel())
	m.debugf("[启动] 参数=%v 实验模式=%v", os.Args, netprobe.BypassAllFilters)
	m.logDiagnostics()
	go m.probeScrcpyVersion() // 关于卡底部那行用；只探一次
	// 轮询网段扫描交上来的地址要跑 adb，必须串行消费 —— 起一个常驻 worker。
	go m.pollScanWorker()
	m.flush()

	// 初始化与「重新探测」统一走唯一总流程 runDetect（2026-12-17 与 mac 对齐）：
	// 公共健康闸门、扫描入口全部复用，仅初始化预热与重新探测准备通过 initial 分支表达。
	go m.runDetect(true)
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
			if m.vpnWarnActive {
				m.mu.Unlock()
				continue // VPN 提示冻结态：暂停所有自动行为，等用户点「使用USB」或关闭程序
			}
			// 扫描 / 识别 / 补满进度 / 重新探测期间都跳过轮询：
			// 这段时间设备栏必须保持空，presence 还在整理，不能让轮询覆盖 devices。
			skip := m.redetecting || m.scan.Running || m.progressFilling ||
				m.scanStage == "identifying" || m.scanFound == -1
			m.mu.Unlock()
			if skip {
				continue
			}
			// ⚠️ **自愈期间整轮让路**（2026-12-14 用户定的 A 方案）：
			// 确诊僵死那一刻起，app 内部所有会跑 adb 的动作一律停掉，只做自愈。
			// 健康探测本身不是 adb 命令（直连 socket），但自愈期间跑它没意义，
			// 而且后面每一句都是 adb —— 直接整轮跳过，设备栏保持上一帧。
			if m.healingNow() {
				continue
			}
			// adb server 健康探测**放在最前面**（SELF_HEAL.md 第二节，mac 同）：
			// 服务僵死时下面的 adb devices 要白等满 5 秒超时，探测放后面就得多等 5 秒。
			// 放最前面，僵死后 1~3 秒就能确诊并提示（轮询间隔 0~2 秒 + 探测 1 秒）。
			// 平时零感知：一次本地连接、一问一答几个字节。
			switch adb.ProbeServerHealth(1 * time.Second) {
			case adb.ServerAlive:
				m.mu.Lock()
				needReset := m.serverStuckNotified || m.healAttempts > 0 || m.stuckReleaseGaveUp
				if needReset {
					m.serverStuckNotified = false
					m.healAttempts = 0
					m.stuckReleaseGaveUp = false
				}
				m.mu.Unlock()
				if needReset {
					m.debugf("[健康] adb server 已恢复响应")
					// 服务活了：给一段宽限不判掉线，等设备重连回来（选择不会丢）
					m.releaseStuckPick()
					m.markStuckRecovered(false)
					m.resumeInitAfterStuck()
				}
			case adb.ServerUnresponsive:
				m.debugf("[健康] adb server 僵死（5037 连得上但不回应 host:version）")
				// 自愈进行中别重复触发；本轮也绝不再跑 adb devices（服务都不回应了，
				// 白等 5 秒还会把队列堵住）—— 设备栏保持上一轮的样子。
				m.mu.Lock()
				healing := m.healing
				m.mu.Unlock()
				if healing {
					continue
				}
				m.handleServerStuck()
				continue
			case adb.ServerNotRunning:
				// 服务没起不算僵死（启动时本来就会起；扫描 / 重新探测流程自己会处理）
				// ⚠️ 但「别人的 server 僵死」弹窗期间端口释放 = 占用进程已被结束 → 必须收口。
				//    原来只认 ServerAlive，用户自己 taskkill 完端口空着，弹窗一直红着、初始化也卡死。
				m.mu.Lock()
				hadRound := m.stuckRoundDone
				blocked := m.initBlockedByForeign
				healingNow := m.healing
				gaveUp := m.stuckReleaseGaveUp
				m.mu.Unlock()
				// gaveUp：补起服务已失败过一次并还原了僵死标志，本轮**不再自动收口**
				//（否则会「收口 → 补起 → 失败 → 还原」每 2 秒循环一圈）。
				if (hadRound || blocked) && !gaveUp {
					if healingNow {
						continue // ③ 正在代执行，收口交给 healServer
					}
					m.debugf("[健康] 5037 已释放（占用进程已结束）→ 僵死解除")
					m.markStuckRecovered(true)
					m.resumeInitAfterStuck()
					// ⚠️ 初始化已完成（没被闸门拦下过）时 resumeInitAfterStuck 什么都不做，
					//    没有任何人会去起 adb server → 5037 一直空着、设备栏永远回不来。
					//    2026-12-16 用户定：这种情况补一次 start-server（只起服务，不杀进程）。
					if !blocked {
						m.ensureServerAfterRelease()
					}
				}
			}

			// 自愈成功后的宽限：这段时间不轮询，等无线连接重建完，避免设备栏闪「全离线」
			m.mu.Lock()
			inGrace := time.Now().Before(m.healGraceUntil)
			m.mu.Unlock()
			if inGrace {
				continue
			}

			// 总原则 1：同一 tick 内所有 adb 子查询只算一次观察。
			// 本周期只读一次 adb devices，adopt / 状态机 / USB 探测全部消费这一份列表，
			// 不再各自重复调用 adb devices 形成多个观察拍。
			list, listErr := m.adb.Devices()
			if listErr == nil {
				// adb 列表里出现**不认识**的无线地址 → 读序列号核对，对得上离线的已知设备就认领
				//（2026-12-14 与 mac 对齐）。必须在 refreshDevices 的 C 规则过滤**之前**跑，
				// 否则那个地址会被当成「不认识的新设备」丢掉。
				m.adoptWirelessBySN(list)
			}
			// 轮询一条串联管线（2026-12-21 与 mac 对齐）：
			// ① adb devices（上面）→ ② USB 分支（refreshDevicesObserved 内：必然上屏、三要素乐观双上屏、本轮锁定）
			// → ③ presence 状态机 → ④ 每轮全量网段扫描（在后，排除 USB 在管/在线 WiFi/本机 IP；
			//   认识的就补状态，不认识且有真实 SN 的就当新设备自动上屏）。
			_ = m.refreshDevicesObserved(false, list, listErr)
			if listErr == nil && !m.isUsbOnly() {
				// 读取失败跳过本轮（不扫网段），与 mac 「adb devices 读取失败本轮跳过」一致
				m.pollScanLAN()
			}
			m.flush()
		}
	}
}

// runDetect 初始化与「重新探测」的唯一总流程入口（2026-12-17 与 mac 对齐，禁止两头各写一套）。
//
// 公共顺序：投屏守卫 → 自愈/健康闸门 → 进入扫描（🔍 + scanLAN）。
// 差异只能通过 initial 分支表达：
//   - 仅初始化：预热 UI、首帧等待 1s、清记录、ResetServer + TCP 预热排僵尸、补足 3.5s；
//   - 仅重新探测：unpause、🔄 提示、断开旧无线、刷新设备。
//
// 平台固有时长（1s / 3.5s）与并发模型保持不变；任何修复都要同时检查初始化与重新探测两条路径。
func (m *Model) runDetect(initial bool) {
	// 投屏期间不做探测：本流程会先清空 devices / presence，
	// 而后续 scanLAN 又被 running 拦下 —— 会卡在"探测中却没扫描"的死状态。
	// UI 已经把它置灰，这里再兜一道，防止将来新增入口时忘了。
	m.mu.Lock()
	isRunning := m.running
	m.mu.Unlock()
	if isRunning {
		m.logf("⚠️ 投屏中不能重新探测，先点「停止投屏」")
		m.debugf("[重新探测] 投屏中，忽略本次请求")
		m.setHint("投屏中不能重新探测，先停止投屏", "warn")
		m.flush()
		return
	}
	if m.vpnFrozen() {
		return
	}

	// ⚠️ 固定流程之前的**一次性健康闸门**（2026-12-16 用户定）：
	// 别人的 server 占着 5037 且不回应 → 不开始预热与扫描，直接弹修复弹窗；
	// 自己的 server 不健康**不拦**（预热里的 kill+start 本来就能治好它）。
	// 必须放在任何 🔄/🔍 日志与状态变更之前：闸门拦下时不误报"正在扫描"。
	if m.healingNow() {
		return
	}
	if m.preflightForeignStuck() {
		go m.watchBlockedInit()
		return
	}

	// 仅 USB 模式（本次运行有效）：跳过全部局域网扫描，只刷新 USB 设备
	if m.isUsbOnly() {
		m.mu.Lock()
		m.redetecting = false
		m.progressFilling = false
		m.scan = ScanState{}
		m.scanStage = ""
		m.scanFound = 0
		m.mu.Unlock()
		m.unpause()
		m.logf("🔌 仅 USB 模式：跳过局域网扫描，刷新 USB 设备…")
		m.dropStaleWireless("重新探测")
		m.refreshDevices(false)
		m.flush()
		return
	}

	var warmHits []string
	if initial {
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
		// 启动时用"重置"：kill-server 偶尔杀不掉僵死的 server，会一直占着 5037
		// 导致之后所有 connect 都失败（真机上表现为"扫得到却连不上"）。
		// ⚠️ **顺序必须是「杀 → 查残留 → 强杀 → 最后起服务」**（见 ResetServer 注释）：
		// 上一版是先起服务再强杀，等于自己把刚起的服务干掉，启动结束时一个服务都没有。
		for _, line := range m.adb.ResetServer() {
			m.debugf("[清理] %s", line)
		}
		ifaces := netprobe.LocalIPv4s()
		prefixes := make([]string, 0, len(ifaces))
		for _, ifc := range ifaces {
			prefixes = append(prefixes, ifc.Prefix)
		}
		port := 5555
		if m.record != nil && m.record.Port != 0 {
			port = m.record.Port
		}
		warmHits = m.warmupScan(prefixes, port, false)
		if m.vpnFrozen() {
			return
		}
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
	} else {
		// 仅重新探测：恢复自动探测 + 断开旧的无线连接 + 先刷新一次设备
		m.unpause()
		m.logf("🔄 重新探测（设备 + 局域网 + USB）…")
		m.dropStaleWireless("重新探测")
		m.refreshDevices(false)
	}

	// 公共扫描入口：初始化和重新探测共用 scanLAN（唯一差异是初始化复用预热候选 warmHits）
	if m.vpnFrozen() {
		return
	}
	m.logf("🔍 正在扫描局域网和 USB 设备…")
	m.scanLAN(warmHits)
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

// logDiagnostics 把关键路径是否就绪写进日志，方便用户第一时间定位"缺文件"。
// 只在**缺东西**时说话：一切正常就安静（与 macOS 一致 —— mac 没有「环境就绪」这条日志，
// 启动后第一行就是探测相关的话）。
func (m *Model) logDiagnostics() {
	type item struct{ name, path string }
	items := []item{
		{"adb", m.adb.Bin},
		{"scrcpy", m.scrcpyExe},
		{"scrcpy-server", m.serverPath()},
		{"icon", m.iconDir()},
	}
	for _, it := range items {
		if _, err := os.Stat(it.path); err != nil {
			m.logf("⚠️ 缺少 %s：%s", it.name, it.path)
		}
	}
	if _, err := os.Stat(m.adb.Bin); err != nil {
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
	// 自愈静默期：常规日志一律不写界面（仍进 debug.log，排查不受影响）
	m.mu.Lock()
	muted := false
	if !m.logMuteUntil.IsZero() {
		if time.Now().Before(m.logMuteUntil) {
			muted = true
		} else {
			m.logMuteUntil = time.Time{} // 到期自动闭嘴解除
		}
	}
	m.mu.Unlock()
	if muted {
		m.debugf("[静默] " + line)
		return
	}
	m.appendLog(line)
}

// logfForce 不受静默影响的日志 —— 只给自愈自己的两句话、以及「点击被拦截」的回应用。
func (m *Model) logfForce(format string, args ...any) {
	m.appendLog(fmt.Sprintf(format, args...))
}

func (m *Model) appendLog(line string) {
	m.mu.Lock()
	m.log = append(m.log, line)
	if len(m.log) > 400 {
		m.log = m.log[len(m.log)-400:]
	}
	m.mu.Unlock()
	m.st.Log(line)
}

// ---------- 设备刷新 ----------

// isKnownSerialLocked 判断这条 adb 记录能不能进设备栏（2026-12-21 新规则：正常轮询也能发现新设备）。
// 允许：① USB ② 已认识的无线地址（地址本身或地址→SN 映射已在总参数里）③ 该 IP 与某条记录的 LastIP 相同。
// 正常轮询发现的新设备由 adoptWirelessBySN / pollScanLAN 先建总参数与地址→SN 映射，再走到这里自然放行；
// 读不到真实 SN 的未知地址仍无法建记录，会被这里过滤掉。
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

// applyPresenceObservationLocked 用**同一份** adb 观察列表更新总参数（2026-12-21 与 mac 对齐的新总逻辑）。
//
// 顺序（串联）：
//   - ① USB 分支（应用 collectUSBBranch 的结果）：adb 里在线的 USB 拿到 SN 就必然上屏（新增/点亮 USB，本轮锁定），
//     三要素满足则同帧乐观上屏 WiFi 并锁定（连接尝试由解锁后的 kickPendingUSBWifiAttempts 起 goroutine）。
//   - ② presence 两拍状态机：任何本轮新上屏的 USB / WiFi 状态本轮锁定不做待确认，下一轮才开始两拍；
//     去掉旧 lockNewState 的 identityReady 门槛；投屏中照常只读更新状态（三要素/扫描/尝试在别处跳过）。
//   - ③ 保持期为 UI 生成占位记录，避免 snapshot 的离线行补齐把界面闪成离线；
//     USB 必须同时满足「系统 USB 总线查到 SN」+「adb 列表可见该 USB serial」，adb 在线直接视为总线成立。
//
// 调用方必须已持有 m.mu，且传入的 clean 已过滤模拟器并按 C 规则筛过。
// 返回带占位后的设备显示列表（设备栏日志统一在 snapshot 处按上屏行差异生成）。
func (m *Model) applyPresenceObservationLocked(clean []adb.Device, specialPoll bool, usbInfos []usbBranchInfo) []adb.Device {
	if m.presence == nil {
		m.presence = map[string]*DevicePresence{}
	}
	oldPresence := map[string]DevicePresence{}
	for k, v := range m.presence {
		if v != nil {
			oldPresence[k] = *v
		}
	}

	// ① USB 分支（在前）：与 mac checkUSBWifi 的 USB 分支逐条对应
	usbBranchKeys := map[string]bool{}
	for _, info := range usbInfos {
		sn := info.sn
		if sn == "" {
			continue
		}
		d := info.dev
		if sn != d.Serial {
			m.pinAliasLocked(sn, d.Serial)
		}
		st := m.presence[sn]
		if st == nil {
			st = &DevicePresence{}
			m.presence[sn] = st
		}
		if st.Serial == "" {
			st.Serial = sn
		}
		if info.haveMeta {
			meta := info.meta
			if meta.Brand != "" || meta.Model != "" || meta.Market != "" {
				kd := store.KnownDevice{Serial: sn, Brand: meta.Brand, Model: meta.Model,
					Market: meta.Market, Android: meta.Android}
				dn := composeDisplayName(meta.Brand, meta.Model, meta.Market, "")
				st.apply(kd, dn)
				if meta.IsTV {
					st.IsTV = true
				}
			}
			if m.lastKnownIsTV == nil {
				m.lastKnownIsTV = map[string]bool{}
			}
			if _, ok := m.lastKnownIsTV[d.Serial]; !ok {
				m.lastKnownIsTV[d.Serial] = meta.IsTV
			}
		}
		if st.Name == "" {
			if n := composeDisplayName(st.Brand, st.Model, st.Market, ""); n != "" {
				st.Name = n
			} else if d.Model != "" {
				st.Name = strings.ReplaceAll(d.Model, "_", "-")
			} else {
				st.Name = sn
			}
		}
		wasUsbOnline := oldPresence[sn].HasUSB && oldPresence[sn].IsOnline
		if !wasUsbOnline {
			st.UsbFresh = true
			st.WifiProbeTried = false
		}
		st.HasUSB = true
		st.IsOnline = true
		st.UsbDropPending = false
		st.OfflinePending = false
		delete(m.pendingIdentify, sn)
		usbBranchKeys[sn] = true
		if !m.usbOnly && info.wifiOK && !st.HasWifi && !st.WifiProbeTried {
			addr := fmt.Sprintf("%s:%d", info.ip, info.port)
			m.pinAliasLocked(sn, addr)
			if m.lastKnownIsTV == nil {
				m.lastKnownIsTV = map[string]bool{}
			}
			if _, ok := m.lastKnownIsTV[addr]; !ok {
				m.lastKnownIsTV[addr] = st.IsTV
			}
			st.LastIP = info.ip
			st.HasWifi = true
			st.IsOnline = true
			st.WifiDropPending = false
			st.WifiFresh = true      // 乐观上屏：本轮锁定
			st.WifiProbeTried = true // 本次插线只尝试一次 tcpip + connect
			st.HasUSB = true
			st.UsbDropPending = false
			m.pendingUSBWifiAttempts = append(m.pendingUSBWifiAttempts, usbWifiAttempt{
				sn: sn, usbSerial: d.Serial, ip: info.ip, port: info.port,
			})
			m.debugf("[USB检测] %s 三要素满足 → %s，USB+WiFi 同帧乐观上屏（锁定），尝试一次 tcpip+connect", d.Serial, addr)
		}
		m.presence[sn] = st
	}

	type rawLink struct {
		usb       *adb.Device
		usbOnline bool
		wifi      *adb.Device
		wifiIP    string
	}
	rawByKey := map[string]*rawLink{}
	seen := map[string]bool{}
	for i := range clean {
		d := clean[i]
		key := m.snOf(d.Serial)
		r := rawByKey[key]
		if r == nil {
			r = &rawLink{}
			rawByKey[key] = r
		}
		if d.IsUSB {
			cp := d
			r.usb = &cp
			if d.Online() {
				r.usbOnline = true
			}
			seen[key] = true
		} else if d.Online() {
			cp := d
			r.wifi = &cp
			if ip := strings.SplitN(d.Serial, ":", 2)[0]; ip != "" {
				r.wifiIP = ip
			}
			seen[key] = true
		}
	}

	usbBusCache := map[string]bool{}
	onUsbBusOnce := func(sn string) bool {
		if sn == "" || strings.Contains(sn, ":") {
			return false
		}
		if v, ok := usbBusCache[sn]; ok {
			return v
		}
		v := usbprobe.HasSerial(sn)
		usbBusCache[sn] = v
		return v
	}
	// 单条链路的“本轮没看到”处理（与 mac resolveLink 一致）：
	// keep → 在线并清 pending/fresh；fresh → 本轮新上屏锁定；specialPoll → 保护轮询；
	// lockNew → 本轮新增状态锁定（旧总原则 2，去掉 identityReady 门槛）；否则两拍确认。
	resolveLink := func(keep, had, isUSB, lockNew bool, pending, fresh *bool, key, reason string) bool {
		name := "WiFi"
		if isUSB {
			name = "USB"
		}
		if keep {
			*pending = false
			*fresh = false
			return true
		}
		if *fresh {
			*fresh = false
			*pending = false
			m.debugf("[%s状态] %s 本轮新上屏 → 锁定，不做待确认（%s）", name, key, reason)
			return true
		}
		if !had {
			*pending = false
			return false
		}
		if specialPoll {
			*pending = true
			m.debugf("[保护轮询] %s %s 本轮不满足在线条件（%s，待确认照记，不踢）", key, name, reason)
			return true
		}
		if lockNew {
			*pending = false
			m.debugf("[%s状态] %s 本轮新增状态锁定 → %s 暂不下线", name, key, name)
			return true
		}
		if *pending {
			*pending = false
			m.debugf("[%s状态] %s %s 连续两轮不满足在线条件（%s）→ 确认断开", name, key, name, reason)
			return false
		}
		*pending = true
		m.debugf("[%s状态] %s %s 本轮不满足在线条件（%s，第 1/2 轮）→ 暂保持 %s 状态", name, key, name, reason, name)
		return true
	}

	for key := range seen {
		r := rawByKey[key]
		if r == nil {
			continue
		}
		st := m.presence[key]
		if st == nil {
			st = &DevicePresence{}
			m.presence[key] = st
		}
		if st.Serial == "" && !strings.Contains(key, ":") {
			st.Serial = key
		}
		// 新出现且还没识别过：挂待识别（USB 分支已经上屏的不挂）
		if _, existed := oldPresence[key]; !existed && !usbBranchKeys[key] && st.Brand == "" && st.Market == "" {
			if m.pendingIdentify == nil {
				m.pendingIdentify = map[string]bool{}
			}
			m.pendingIdentify[key] = true
		}
		old := oldPresence[key]
		hadUSB, hadWifi := old.HasUSB, old.HasWifi
		usbRaw := r.usb != nil
		usbRawOnline := r.usbOnline
		wifiRaw := r.wifi != nil
		if r.wifiIP != "" {
			st.LastIP = r.wifiIP
		}
		// 总原则 2（2026-12-21：去掉 identityReady 门槛，只要本轮新增/恢复链路就锁定）
		lockNewState := (usbRaw && !hadUSB) || (wifiRaw && !hadWifi)

		usbKeep := false
		usbReason := "adb 列表无该 USB serial"
		if usbRaw {
			if usbRawOnline {
				usbKeep = true
			} else {
				sn := st.Serial
				if sn == "" && !strings.Contains(key, ":") {
					sn = key
				}
				if onUsbBusOnce(sn) {
					usbKeep = true
				} else {
					usbReason = "adb 握手可见但 USB 总线不在"
				}
			}
		}
		usbNow := resolveLink(usbKeep, hadUSB || st.HasUSB, true, lockNewState,
			&st.UsbDropPending, &st.UsbFresh, key, usbReason)
		wifiNow := resolveLink(wifiRaw, hadWifi || st.HasWifi, false, lockNewState,
			&st.WifiDropPending, &st.WifiFresh, key, "本轮 adb 未列出该无线地址")
		if hadUSB && !usbNow {
			st.WifiProbeTried = false
		}
		if hadWifi && !wifiNow {
			m.debugf("[WiFi状态] %s 无线掉线（保持纯 USB，不再自动探测）", key)
		}
		st.HasUSB = usbNow
		st.HasWifi = wifiNow
		st.IsOnline = usbNow || wifiNow
		st.OfflinePending = false
		m.presence[key] = st
	}

	// 这一轮没出现过的设备：不删行；mac 的额外复查已删除，直接两拍 + fresh 锁定。
	ipToSN := map[string]string{}
	for _, st := range m.presence {
		if st != nil && st.Serial != "" && st.LastIP != "" {
			ipToSN[st.LastIP] = st.Serial
		}
	}
	for key, st := range m.presence {
		if seen[key] || st == nil {
			continue
		}
		if st.Serial != "" && seen[st.Serial] {
			delete(m.presence, key)
			m.debugf("[总参数] %s 是 %s 的旧地址记录，已合并删除", key, st.Serial)
			continue
		}
		if st.Serial == "" {
			ip := st.LastIP
			if ip == "" && strings.Contains(key, ":") {
				ip = strings.SplitN(key, ":", 2)[0]
			}
			if ip != "" {
				if sn, ok := ipToSN[ip]; ok && sn != key {
					delete(m.presence, key)
					m.debugf("[总参数] %s 与 %s 同 IP，旧地址记录已合并删除", key, sn)
					continue
				}
			}
		}
		if !(st.IsOnline || st.HasUSB || st.HasWifi || st.OfflinePending) {
			continue
		}
		hadUSB := oldPresence[key].HasUSB
		usbNow := resolveLink(false, st.HasUSB, true, false,
			&st.UsbDropPending, &st.UsbFresh, key, "本轮 adb 里完全没这台设备")
		wifiNow := resolveLink(false, st.HasWifi, false, false,
			&st.WifiDropPending, &st.WifiFresh, key, "本轮 adb 里完全没这台设备")
		if hadUSB && !usbNow {
			st.WifiProbeTried = false
		}
		st.HasUSB = usbNow
		st.HasWifi = wifiNow
		st.IsOnline = usbNow || wifiNow
		if st.IsOnline {
			st.OfflinePending = true
		} else {
			st.OfflinePending = false
			st.WifiProbeTried = false
			delete(m.pendingIdentify, key)
			m.debugf("[总参数] %s 确认掉线（保留行）", key)
		}
	}

	// ---- 用「状态机结果」而不是原始 adb 列表生成显示层，保持期补占位 ----
	shown := make([]adb.Device, 0, len(clean))
	added := map[string]bool{}
	linkTag := func(key, kind string) string { return key + "\x00" + kind }
	for _, d := range clean {
		key := m.snOf(d.Serial)
		st := m.presence[key]
		if st == nil || m.pendingIdentify[key] {
			continue
		}
		if d.IsUSB {
			if st.HasUSB && !added[linkTag(key, "usb")] {
				shown = append(shown, d)
				added[linkTag(key, "usb")] = true
			}
			continue
		}
		if !d.Online() {
			continue
		}
		if st.HasWifi && !added[linkTag(key, "wifi")] {
			shown = append(shown, d)
			added[linkTag(key, "wifi")] = true
		}
	}
	presenceKeys := make([]string, 0, len(m.presence))
	for key := range m.presence {
		presenceKeys = append(presenceKeys, key)
	}
	sort.Strings(presenceKeys)
	for _, key := range presenceKeys {
		st := m.presence[key]
		if st == nil || m.pendingIdentify[key] {
			continue
		}
		if st.HasUSB && !added[linkTag(key, "usb")] {
			shown = append(shown, adb.Device{
				Serial: key, State: "device", IsUSB: true, Placeholder: true,
			})
			added[linkTag(key, "usb")] = true
		}
		if st.HasWifi && !added[linkTag(key, "wifi")] {
			serial := key
			if !strings.Contains(key, ":") && st.LastIP != "" {
				addr := st.LastIP + ":5555"
				m.pinAliasLocked(key, addr)
				if m.snOf(addr) == key {
					serial = addr
				}
			}
			shown = append(shown, adb.Device{
				Serial: serial, State: "device", IsUSB: false, Placeholder: true,
			})
			added[linkTag(key, "wifi")] = true
		}
	}
	return shown
}

func (m *Model) refreshDevices(first bool) {
	m.mu.Lock()
	paused := m.paused || m.vpnWarnActive
	m.mu.Unlock()
	if paused {
		return // 重置后暂停自动轮询，等用户手动扫描/连接；VPN 提示冻结态同样不跑
	}
	// ⚠️ 自愈期间绝不读 adb（2026-12-14 用户定的 A 方案）：
	// server 正在被强杀 / 刚起，读到的会是空列表 → 设备栏全离线闪一下。
	// 轮询已经整轮让路了，这里挡的是从别的入口漏进来的调用（投屏结束、恢复探测等）。
	if m.healingNow() {
		m.debugf("[设备] 自愈进行中，跳过本次刷新")
		return
	}
	list, err := m.adb.Devices()
	m.refreshDevicesObserved(first, list, err)
}

// refreshDevicesObserved 用一份已经读到的 adb 原始列表完成一次观察周期。
// 返回过滤后的有效观察列表（供同周期的 USB→WiFi 探测复用，保证同一 tick 只观察一次）。
func (m *Model) refreshDevicesObserved(first bool, list []adb.Device, err error) []adb.Device {
	m.mu.Lock()
	paused := m.paused || m.vpnWarnActive
	usbOnly := m.usbOnly
	m.mu.Unlock()
	if paused {
		return nil
	}
	if m.healingNow() {
		m.debugf("[设备] 自愈进行中，跳过本次刷新")
		return nil
	}
	if err != nil {
		// 总原则 3：adb 读取失败不算有效观察，不计确认拍、不改任何 pending。
		m.setHint("adb 调用失败："+err.Error(), "bad")
		return nil
	}
	// 过滤模拟器 / 回环 / QEMU 用户态；仅 USB 模式下无线设备一律不进设备栏
	var clean []adb.Device
	for _, d := range list {
		s := strings.ToLower(d.Serial)
		if strings.HasPrefix(s, "emulator-") || strings.HasPrefix(s, "127.0.0.1:") ||
			strings.HasPrefix(s, "10.0.2.") || strings.HasPrefix(s, "localhost") {
			continue
		}
		if usbOnly && !d.IsUSB {
			continue
		}
		clean = append(clean, d)
	}

	// 2026-12-21 新规则：正常轮询也允许新增 WiFi 设备（网段扫描命中新 SN / adb 列表未知无线地址读到真 SN
	// 都直接建立总参数并上屏，等效于轻量发现）；读不到真实 SN 的未知地址仍会被过滤掉。
	m.mu.Lock()
	var known []adb.Device
	for _, d := range clean {
		if m.isKnownSerialLocked(d.Serial, d.IsUSB) {
			known = append(known, d)
		} else {
			m.debugf("[轮询] 忽略未认识的新设备 %s（读不到真实 SN，下一轮再试）", d.Serial)
		}
	}
	m.mu.Unlock()
	clean = known

	// ⚠️ **在途轮询也要让路**（SELF_HEAL.md 踩坑 5 第三条，mac 同）：
	// 自愈成功那一刻，可能刚好有一个轮询已经发出去了，它拿到的还是
	// 「新 server 刚起、无线还没连回」的空列表；不拦就会把设备全标离线，
	// 界面上表现为「自愈成功后闪一下两台全离线」。
	// 位置很关键：必须在**读完列表之后、写设备栏之前** —— 只在开头拦是拦不住
	// 「读的时候正常、写的时候自愈已经开始」这种在途情况的。
	if healing, inGrace := m.healingOrGrace(); healing || inGrace {
		m.debugf("[轮询] 自愈宽限内，丢弃本轮结果（不写设备栏）")
		return nil
	}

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
		key := m.snOf(d.Serial)
		// ⚠️ 判「有没有识别过」**只认品牌 / 市场名**（2026-12-14 与 mac 对齐）：
		// ⛔ 不能认 Name / Model —— seedPresence 会先塞一个退化成型号代号（ABR-AL00）的名字，
		//    认它等于「拿 bug 当判据」，永远判定为已识别，再也不去读真机型。
		if st, ok := m.presence[key]; ok && st != nil && (st.Brand != "" || st.Market != "") {
			continue
		}
		// 已定案：某一项连续 2 次读不到，不再白跑 getprop
		if m.metaSettled[key] || m.metaSettled[d.Serial] {
			continue
		}
		meta := m.adb.FetchMeta(d.Serial)
		// 整条读取全空（连 SN 都读不到）→ 计数，连续 2 次定案（用户定：SN 也加 2 次上限）
		if meta.Brand == "" && meta.Model == "" && meta.Market == "" && !meta.SNReal {
			m.snMissStreak[d.Serial]++
			if m.snMissStreak[d.Serial] >= 2 {
				m.metaSettled[d.Serial] = true
				m.metaSettled[key] = true
				m.debugf("[识别] %s 连续 2 次什么都读不到（连 SN 都没有），不再补识别", d.Serial)
			} else {
				m.debugf("[识别] %s 型号读取失败，下一轮再试（连续 %d/2）", d.Serial, m.snMissStreak[d.Serial])
			}
			continue
		}
		// 读到东西了：SN 那一路的连续失败计数清零（必须是「连续」才算）
		m.snMissStreak[d.Serial] = 0
		// 数一数哪一项连续读不到（上限 2 次）；读到了就把那一项清零。
		// 有真 SN 就按 SN 记；SN 读不到时没有身份可用，按这台设备当前的 serial 记。
		streakKey := d.Serial
		if meta.SNReal {
			streakKey = meta.SN
		}
		s := m.metaMissStreak[streakKey]
		if meta.Brand == "" {
			s[0]++
		} else {
			s[0] = 0
		}
		if meta.Model == "" {
			s[1]++
		} else {
			s[1] = 0
		}
		if meta.Market == "" {
			s[2]++
		} else {
			s[2] = 0
		}
		m.metaMissStreak[streakKey] = s
		if s[0] >= 2 || s[1] >= 2 || s[2] >= 2 {
			m.metaSettled[streakKey] = true
			m.metaSettled[d.Serial] = true
			m.debugf("[识别] %s 连续 2 次读不到（品牌 %d / 内部机型 %d / 市场名 %d），不再补识别",
				streakKey, s[0], s[1], s[2])
		}
		// ⚠️ `meta.SN == ""` 永远不会成立 —— FetchMeta 读失败时会把 SN 兜底成 serial 本身
		// （adb.Meta{SN: serial}）。「有没有真读到 SN」要看 meta.SNReal。
		//
		// ⚠️ **读不到真 SN 时不能建记录**（2026-12-13 修）：
		// 无线设备读失败时 key 会退化成 ip:port，与同一台机器用真 SN 建的那条记录
		// 并存 → 设备栏出现两行（一行在线的 SN 行、一行离线的地址行，SN 显示成地址本身）。
		// C 规则那边另有 isKnownSerialLocked 按 LastIP 兜底认得它，不会被当新设备丢掉。
		if !meta.SNReal {
			if !d.IsUSB {
				m.debugf("[轮询] %s 读不到真 SN（SNReal=false），本轮不建记录，避免与 SN 行重复", d.Serial)
				continue
			}
			// USB：getprop 读不到 SN 时允许用 adb 序列号兜底（2026-12-21 用户定，mac 同）
		}
		kd := store.KnownDevice{
			Serial: meta.SN, Brand: meta.Brand, Model: meta.Model,
			Market: meta.Market, Android: meta.Android,
		}
		// 读到了真 SN（不是地址兜底）就固化「地址 → SN」映射 —— 连接设备读到 SN，
		// 是唯一合法的「从地址得到 SN」途径（与 scanLAN、macOS rememberMeta 一致）。
		// 固化之后 snOf 归一到 SN，总参数只用 SN 一个 key。
		//
		// ⚠️ 这一段**不持锁**（锁在上面的 C 规则之后已释放），所以必须用自己加锁的
		//    pinAlias，不能用 pinAliasLocked / rememberAliasLocked。
		// 2026-12-14：地址与 IP 两种形式都固化（走公共兜底，mac 上漏过这一层）。
		if meta.SNReal {
			ip := ""
			if strings.Contains(d.Serial, ":") {
				ip = strings.SplitN(d.Serial, ":", 2)[0]
			}
			m.rememberAlias(meta.SN, d.Serial, ip)
		}
		// key 一律走 snOf：无线归一到刚固化的 SN；USB 的 serial 本身就是 SN。
		key = m.snOf(d.Serial)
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
		hadInfo := st.Brand != "" || st.Model != "" || st.Market != ""
		st.apply(kd, dn)
		// 后续轮次补到品牌/型号 → 即刻上屏并锁定该设备现有链路状态（2026-12-21 用户定，mac 同）
		if !hadInfo && (meta.Brand != "" || meta.Model != "" || meta.Market != "") {
			if st.HasUSB {
				st.UsbFresh = true
			}
			if st.HasWifi {
				st.WifiFresh = true
			}
		}
		changed = true
		// ⚠️ 识别结果**只进隐式日志**（2026-12-14 与 mac 对齐）：
		// 判据收紧后补识别会重试，写进界面日志区就是刷屏；信息本身由「列表加入已识别设备」那一行体现。
		if meta.Model != "" || meta.Market != "" {
			m.debugf("[识别] %s → %s %s / %s / Android %s", key, meta.Brand, meta.Model, meta.Market, meta.Android)
		} else {
			m.debugf("[识别] %s 读不到机型属性", d.Serial)
		}
	}
	if changed {
	}
	// USB 分支的 adb I/O 部分（不持锁）：读 SN/补识别 + WiFi 三要素检查；
	// 状态写入交给 applyPresenceObservationLocked（同帧上屏），连接尝试在解锁后异步发起。
	usbInfos := m.collectUSBBranch(clean)

	m.mu.Lock()
	if m.debugfOn {
		var b []string
		for _, d := range clean {
			b = append(b, fmt.Sprintf("%s=%s", d.Serial, d.State))
		}
		m.debugf("[设备] 列表更新：%s", strings.Join(b, ", "))
	}
	// ⚠️ **新设备先识别、拿全信息再一起上屏**（2026-12-14 与 mac 对齐）：
	// 识别完成前不放进设备列表，否则会先闪一个退化的型号代号、识别完再变成真名字。
	m.releasePendingIdentifyLocked(clean)
	// 上屏第一帧后的第一轮完整轮询：特殊保护（消费一次后自动清除）
	isSpecialPoll := m.specialPollPending
	m.specialPollPending = false
	if isSpecialPoll {
		m.debugf("[保护轮询] 上屏第一帧后的第一轮轮询走特殊保护（不踢单个在线状态、UI 日志静音、照记待确认）")
	}
	// 总原则 1~4：先按本轮唯一一份 adb 观察统一更新 presence（含两拍确认 / 新增状态锁定 /
	// USB 双条件），再按 presence + 占位生成显示层；不再用原始列表直接覆盖。
	shown := m.applyPresenceObservationLocked(clean, isSpecialPoll, usbInfos)
	if isSpecialPoll {
		m.rowLogSilentOnce = true
	}
	m.devices = m.keepRowOrder(shown)
	m.merged = m.buildMerged(shown)
	m.logRowSnapshotLocked()
	// 选中规则（2026-12-14 与 mac 对齐）：
	//   ① 只认「用户最后选的那台」（userPicked，按 SN 记）+ 标记 + 在线 → 就是它，**绝不换人**
	//   ② 没有手选、且只有一台在线 → 自动选它（不写标记，只顺手清残留）
	//   ③ 其余一律清空（界面显示「请选择」，启动投屏被拒）
	//
	// ⛔ 没有任何「找不到就退回第一台带标记的 / 退回 USB」的兜底 —— 选 A 投 B 就是这么来的。
	// 关键：按**合并后的设备行**统计在线数，而不是原始 adb 记录。
	// 双在线（USB+WiFi 同一台机器）在 devices 里是两条，若按条数算会误判成"多台"，
	// 导致唯一一台机器也不自动选中。
	onlineCount := 0
	onlySerial := ""
	pickedSerial := ""
	for i := range m.merged {
		r := &m.merged[i]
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
		// 双在线时**按 2 号卡开关挑链路**（2026-12-15 用户定，与 mac 对齐）：
		// 开关拨在无线就返回无线那条、拨在 USB 就返回 USB 那条；该链路不在才退到另一条。
		// 原来这里写死「双在线优先取无线」，用户没得选。
		if s := m.linkSerialFor(r); s != "" {
			onlySerial = s
		}
		// ① 只认用户最后选的那台：身份（SN）与标记必须同时成立
		key := m.snOf(d.Serial)
		if m.userPicked != "" && key == m.userPicked {
			if st, ok := m.presence[key]; ok && st != nil && st.IsPicked {
				if s := m.linkSerialFor(r); s != "" {
					pickedSerial = s
				}
			}
		}
	}
	switch {
	case pickedSerial != "":
		m.active = pickedSerial
	case onlineCount == 1:
		// 只有一台在线 → 自动选它。
		// ⚠️ **不写「已选」标记**（标记只属于用户手点）：只剩一台时界面上本来就不出现选择控件；
		// 万一之后第二台上线，自动选中留下的标记会变成「有胶囊却投不了」的孤儿标记。
		// 顺手清掉其他设备残留的标记（掉线那台的标记不会自己消失）。
		//
		// ⚠️ **僵死期间与恢复宽限内不许清**（2026-12-14 用户定）：
		// 僵死时设备「离线」是假的，这里一清就把用户的选择抹掉了。
		// 只清「真正掉线那台」的残留标记 —— 僵死期间一律不清。
		holdPick := m.pickHoldLocked()
		for k, st := range m.presence {
			if st != nil && st.IsPicked {
				if holdPick {
					m.debugf("[选择] 僵死/宽限内，保留 %s 的已选标记（不清）", k)
					continue
				}
				st.IsPicked = false
				m.debugf("[选择] 只剩 %s 在线，清掉 %s 残留的已选标记", onlySerial, k)
			}
		}
		m.active = onlySerial
	default:
		m.active = ""
	}
	// 手选那台掉线了就在这里取消选择（判定只交给轮询，不主动问 adb）
	m.reconcileUserPickLocked()
	// 2 号卡开关自动拨档（2026-12-15 与 mac 对齐）：设备只支持一种方式时拨到那一档。
	// 放在轮询里，与 mac 的 syncLinkMode 同一位置。
	m.syncLinkModeLocked()
	running := m.running
	// logf 自己会加锁，持锁期间不能调 —— 把要发的日志取出来，解锁后再发
	pickLog := m.pendingPickLog
	m.pendingPickLog = ""
	m.mu.Unlock()
	if pickLog != "" {
		m.logf("%s", pickLog)
	}
	// 本轮 USB 分支三要素满足的设备：解锁后逐台尝试一次 tcpip+connect（不阻塞上屏/轮询）
	m.kickPendingUSBWifiAttempts()
	_ = running

	// ⛔ 2026-12-14 用户定：**投屏中链路变化不再自动重启投屏**（原为旧 agent 残留）。
	//    WiFi 掉线就如实提示「投屏意外中断」，由用户自己重点。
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
	return clean
}

// 探测期守卫（2026-12-14）：**严格照 macOS 的基准逐条对应**。
// **调用方必须已持有 m.mu。**
//
// macOS 那边本来就是**两组不同**的条件，win 也保持两组，不擅自"统一"：
//
//	① offlineRowBlockedLocked  ← mac `guard !redetecting, !identifying, !progressFilling`
//	   设备栏补离线行 + 行序分配共用（macOS 是一处提前 return 覆盖两件事）
//	② pickReconcileBlockedLocked ← mac `guard !scanRunning, !redetecting, !identifying, !progressFilling`
//	   掉线对账用，比 ① 多判一个「扫描中」
//
// 字段对应：mac scanRunning ↔ win m.scan.Running；mac identifying ↔ win m.scanStage == "identifying"。
// （win 的 scanStage == "scanning" / "finishing" 分别与 scan.Running / progressFilling 同时设置，
//   所以不需要单独判，行为与 macOS 等价。）

// offlineRowBlockedLocked 探测期间不补离线行、也不发行序号码。**调用方必须已持有 m.mu。**
func (m *Model) offlineRowBlockedLocked() bool {
	return m.redetecting || m.progressFilling || m.scanStage == "identifying"
}

// pickReconcileBlockedLocked 探测期间不做掉线对账（总参数正在重建，查不到不算掉线）。
// **调用方必须已持有 m.mu。**
func (m *Model) pickReconcileBlockedLocked() bool {
	return m.scan.Running || m.redetecting || m.progressFilling || m.scanStage == "identifying"
}

// reconcileUserPickLocked 对账：用户手选的那台如果已经掉线 →
// 清掉全部「已选」标记与「最后选的那台」，整体回到无人被选中的状态。
// **绝不允许标记或投屏目标落到别的设备上。**
//
// ⚠️ **例外：僵死期间与恢复宽限内不判掉线**（2026-12-14 用户定，改了这条铁律）——
// 僵死时服务根本不回应，设备「离线」是**假的**（app 看不见它，不是设备真的走了）。
// 这时清选择等于让用户白选一遍。详见 Model 的 stuckPickSN 字段注释。
//
// 调用方必须已持有 m.mu。掉线判定一律交给轮询，这里不主动问 adb。
func (m *Model) reconcileUserPickLocked() {
	if m.userPicked == "" {
		return
	}
	// 扫描 / 识别 / 重新探测期间总参数正在重建，这时的"查不到"不算掉线
	// （条件与 macOS reconcileUserPick 逐条对应：比设备栏那处多判一个「扫描中」）
	if m.pickReconcileBlockedLocked() {
		return
	}
	// 僵死期间 / 恢复宽限内不判掉线 —— 设备「离线」是假的
	if m.pickHoldLocked() {
		return
	}
	key := m.userPicked
	// 记录还在且仍在线 → 没事（presence 是唯一真相源）
	if st, ok := m.presence[key]; ok && st != nil && st.IsOnline {
		return
	}
	// 总参数里查不到 / 已标离线：再确认一次设备栏里确实没有它在线，
	// 防止总参数正在重建时误判成掉线、白白取消用户的选择
	for _, d := range m.devices {
		if d.Online() && m.snOf(d.Serial) == key {
			return
		}
	}
	for _, st := range m.presence {
		if st != nil {
			st.IsPicked = false
		}
	}
	m.userPicked = ""
	m.active = ""
	m.debugf("[选择] 手选设备 %s 已掉线 → 清空已选标记与「最后选的那台」", key)
	m.pendingPickLog = "📴 " + m.nameFor(key, key) + " 已掉线，已自动取消选择"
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
// 2026-12-21 与 mac deviceKey 对齐：USB 序列号与 getprop SN 不一致时，也以先固化的映射为准。
func (m *Model) snOf(serial string) string {
	// ① 已固化过映射（地址 → SN，或 USB 序列号 → 真实 SN）
	if sn, ok := m.serialAlias[serial]; ok && sn != "" {
		return sn
	}
	// ② USB 设备的 serial 通常本身就是 SN；无线地址没学到 SN 前暂时用地址本身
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

// logRowSnapshotLocked 设备栏信息快照（调试用，2026-12-14 用户要求加，与 mac 对齐）：
// 行内容变了才打一行，每行写清「身份 | 显示名 | adb 状态 | 名字来源」，
// 用来确认「上屏那一刻信息就是全的」，没有先出半成品再变。调用方必须已持有 m.mu。
func (m *Model) logRowSnapshotLocked() {
	var parts []string
	for _, r := range m.merged {
		var d *adb.Device
		switch {
		case r.wifi != nil:
			d = r.wifi
		case r.usb != nil:
			d = r.usb
		default:
			d = r.other
		}
		if d == nil {
			continue
		}
		src := "退化名字"
		if st, ok := m.presence[m.snOf(d.Serial)]; ok && st != nil && (st.Brand != "" || st.Market != "") {
			src = "已识别"
		}
		parts = append(parts, fmt.Sprintf("%s|%s|%s|%s", r.key, m.displayName(*d), d.State, src))
	}
	sig := strings.Join(parts, " ;; ")
	if sig == m.lastRowSignature {
		return
	}
	m.lastRowSignature = sig
	if sig == "" {
		m.debugf("[设备栏] 0 行")
		return
	}
	m.debugf("[设备栏] %d 行：%s", len(parts), sig)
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
		// 握手中的 USB 设备按「USB 在线」归位，不让它掉进 other 变成离线行（与 mac 对齐）
		case d.IsUSB && (d.Online() || d.Handshaking()):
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
	// VPN 提示冻结态：只接受快照 / 前端错误 / 弹窗两个按钮（使用USB、关闭程序），其余命令一律拦掉
	switch req.Cmd {
	case "snapshot", "jsError", "vpnWarnAck", "vpnUseUSB":
	default:
		if m.vpnFrozen() {
			return `{"ok":false,"vpnWarn":true}`
		}
	}
	// 自愈期间拦截功能类命令（2026-12-14 与 mac 对齐）：
	// 按钮外观不变、不禁用 —— 前端另有透明遮罩吞掉点击；这里是后端的第二道保险，
	// 万一有命令绕过前端（比如键盘快捷键），也不会撞上正在重启的 server。
	// 投屏参数（画质 / 码率 / 帧率 / 静音…）不碰 adb，照常可用。
	switch req.Cmd {
	case "snapshot", "jsError", "setPref", "openRepo", "healingBlocked", "vpnWarnAck", "vpnUseUSB",
		"stuckClose", "stuckReopen", "stuckCopy", "stuckOpenCmd", "stuckClean":
		// 这些不碰 adb，放行（healingBlocked 本身就是「点击被拦下」的回执）
	default:
		if m.blockedByHealing() {
			m.flush()
			return `{"ok":false,"healing":true}`
		}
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
	case "vpnWarnAck":
		m.ackVpnWarn()
		return `{"ok":true}`
	case "vpnUseUSB":
		m.useUSBOnly()
		return `{"ok":true}`
	case "healingBlocked":
		// 遮罩吞掉了一次点击：只在日志回一句提示（2026-12-14 与 mac 对齐）。
		//
		// ⚠️ **后端已经不在自愈了就别再喊「正在恢复」** —— 那是一句假话。
		// 自愈收尾已改成「解除 healing 立刻推快照」，正常不会走到这里；
		// 这一道兜住极小概率的竞态（比如点击正好落在撤遮罩那一帧）。
		if m.healingNow() {
			m.noteHealingBlocked()
		} else {
			m.debugf("[健康] 收到遮罩点击，但已不在自愈中（忽略，不出提示）")
		}
		m.flush()
		return `{"ok":true}`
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
		// 提示日志、unpause、健康闸门都收进唯一总流程 runDetect；
		// 闸门拦下时不误打 🔄 / 🔍，只弹修复弹窗。
		go m.runDetect(false)
	case "start":
		go m.startMirror(false)
	case "toggleLink":
		// 用户点 2 号卡开关（2026-12-15 与 mac 对齐）
		m.toggleLinkMode()
	case "stop":
		go m.stopMirror()
	case "choose":
		// 人工选定：写进总参数 presence 的 IsPicked（单一真相源），
		// 「最后选的那台」记身份（SN）—— 投屏目标只认它。
		// ⛔ 不在这里触发刷新：轮询本来就在跑，触发刷新只会让设备栏闪一下。
		m.mu.Lock()
		key := m.snOf(req.Serial)
		for k, st := range m.presence {
			if st != nil {
				st.IsPicked = (k == key)
			}
		}
		m.userPicked = key
		m.active = req.Serial
		// 用户手动选用 → 立刻按设备栏上屏状态比对一次（不等下一轮轮询，避免闪一下）
		// —— 与 mac 的 choose() 同一位置
		m.syncLinkModeLocked()
		// 僵死期间用户自己改选了 → 僵死快照作废，恢复时**不许**拿旧的覆盖回去
		m.invalidateStuckPickLocked("用户手动改选")
		m.mu.Unlock()
		// 日志里用设备名（market 优先，代号兜底），别让用户看到 IP / 序列号
		m.logf("👆 手动选用 %s", m.nameFor(key, ""))
		m.flush()
	case "unchoose":
		// 用户主动取消选择（点「已选」胶囊）→ 回到**无人被选中**的状态。
		// 标记与「最后选的那台」一起清掉，1 号卡 / 启动投屏按钮随之回到「请选择」。
		m.mu.Lock()
		key := m.userPicked
		for _, st := range m.presence {
			if st != nil {
				st.IsPicked = false
			}
		}
		m.userPicked = ""
		m.active = ""
		// 僵死期间用户自己取消了 → 僵死快照作废，恢复时**不许**把选择还原回去
		m.invalidateStuckPickLocked("用户手动取消")
		m.mu.Unlock()
		m.debugf("[操作] 点「已选」取消选择 → %s", key)
		m.logf("↩️ 已取消选择，请重新选用一台设备")
		m.flush()
	case "setPref":
		m.setPref(req.Key, req.Value)
		m.flush()
	case "reset":
		m.resetAll()
	case "openRepo":
		openURL("https://github.com/xitihangto/scrcpy-desk-windows")
	case "stuckClose":
		m.closeStuckDialog()
	case "stuckReopen":
		m.reopenStuckDialog()
	case "stuckCopy":
		m.copyStuckCommand()
	case "stuckOpenCmd":
		m.openCommandPrompt()
	case "stuckClean":
		m.startAuthorizedClean()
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
	// 仅 USB 模式：不提示"正在准备切无线"等 WiFi 文案
	if m.usbOnly {
		usbOnline, usbTotal := 0, 0
		for _, d := range m.devices {
			if !d.IsUSB {
				continue
			}
			usbTotal++
			if d.Online() {
				usbOnline++
			}
		}
		picked := m.active != ""
		switch {
		case usbOnline > 1 && !picked:
			return fmt.Sprintf("%d 台 USB 设备在线，请点击「选用」", usbOnline), "warn"
		case usbOnline > 0 && picked:
			return "已就绪 · 可投屏", "ok"
		case usbOnline > 0:
			return "已就绪 · 可投屏", "warn"
		case usbTotal > 0 || len(m.merged) > 0:
			return "设备离线，请重新插线或点「重新探测」", "warn"
		default:
			return "仅 USB 模式：请连接数据线", "warn"
		}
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
	m.userPicked = "" // 「最后选的那台」跟着清：标记已随总参数一起没了
	// 重置 = 一切归零，僵死快照也作废（2026-12-14 用户定）
	m.invalidateStuckPickLocked("重置 App")
	m.devices = nil
	m.specialPollPending = false
	m.rowLogSilentOnce = false
	m.rowLogPrev = nil                        // 设备栏变化日志基线归零：重置清屏不算离线
	m.presence = map[string]*DevicePresence{} // 总状态同步清空，否则新设备会被当成"已存在"
	m.rowOrder = map[string]int{}             // 行序记忆也归零（重置 = 从零开始）
	m.rowOrderNext = 0
	m.zombiePrefixes = map[string]bool{} // 僵尸网段只在内存里，重置 App = 一并清空
	m.pollScanInFlight = false
	m.lastPollScanSig = ""
	m.pendingUSBWifiAttempts = nil
	// 补识别的重试计数与定案也归零（重置 = 从零开始）
	m.metaMissStreak = map[string][3]int{}
	m.snMissStreak = map[string]int{}
	m.metaSettled = map[string]bool{}
	m.pendingIdentify = map[string]bool{}
	m.lastKnownIsTV = map[string]bool{} // 设备类型记忆也归零（提示文案退回不预设类型）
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
	// 编码兜底的落盘记录随重置一起清（文件已随 st.Reset 删除，这里清内存里的那份）
	m.codecPins = map[string]string{}
	m.failedCodecs = map[string]bool{}
	m.listedCodecs = map[string]bool{}
	m.codecOverride = ""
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

	// ③ 停止自动行为，直到用户手动恢复
	// （窗口尺寸不再参与：外框固定，重置不碰用户自己拉出来的窗口大小）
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

func (m *Model) snapshot() Snapshot {
	m.mu.Lock()

	// ---- 1 号卡：系统信息（2026-12-15 用户定的文案大洗盘，与 mac 对齐）----
	// 四行恒定，不随选没选设备跳变。
	st := StatusState{
		OS:      sysinfo.OSVersion(),
		Server:  m.adbServerStateLocked(),
		Devices: m.statusDeviceCount(),
	}
	st.Label = adbServerLabel(st.Server)

	usb := USBState{Busy: m.busy, Present: false}
	// 扫描/识别/初始化期间不上报"已插入"：那段时间设备会反复出现又消失，
	// 界面上的胶囊会连续闪。等设备列表真正加载完（scanFound != -1 且不在探测中）再说。
	settled := m.scanFound != -1 && !m.redetecting && !m.scan.Running && !m.progressFilling
	if settled {
		for _, d := range m.devices {
			// 握手中的 USB 设备也算「已插入」，胶囊不闪（与 mac 的 usbPresent 对齐）
			if d.IsUSB && (d.Online() || d.Handshaking()) {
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

	// ---- 2 号卡「投屏方式」（2026-12-15 与 mac 对齐）----
	// 第二行取**当前开关那条链路**的设备：拨在 USB 就显示 USB 序列号、拨在无线就显示 IP。
	link := LinkState{Mode: m.linkMode, Support: m.linkSupportLocked(), Tip: m.linkTip, TipSeq: m.linkTipSeq}
	if r := m.selectedRowLocked(); r != nil {
		link.HasDev = true
		// 开关那条链路不在（握手 / 掉线）时退到另一条，与 linkSerialFor 同一口径
		var d *adb.Device
		if m.linkMode == "usb" {
			if r.usb != nil {
				d = r.usb
			} else if r.wifi != nil {
				d = r.wifi
			} else {
				d = r.other
			}
		} else {
			if r.wifi != nil {
				d = r.wifi
			} else if r.usb != nil {
				d = r.usb
			} else {
				d = r.other
			}
		}
		if d != nil {
			link.Name = m.displayName(*d)
			link.IsUSB = d.IsUSB
			link.Addr = d.Serial // 前端自己调 displayAddr 去掉端口（与 1 号卡同一套）
		}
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
		// 握手中的设备按在线显示，不闪红色「设备离线」（与 mac 对齐）
		row.Online = d.Online() || d.Handshaking()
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
		// 右侧**显示**用的地址：只认无线这条（IP），纯 USB 不显示。
		// 2026-12-15 用户定：原来直接把 Addr 拿去显示，双在线且 active 是 USB 时
		// 右侧会变成 SN，和第二行的「SN xxx」自己和自己重复 —— 最忌讳。
		// 与 mac 的 mergedRow 同一判据（mac 本来就只在 `if let w = m.wireless` 时显示）。
		if r.wifi != nil {
			row.ShowAddr = r.wifi.Serial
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
			if d == nil || !(d.Online() || d.Handshaking()) {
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
		rowOnline := (r.usb != nil && (r.usb.Online() || r.usb.Handshaking())) ||
			(r.wifi != nil && r.wifi.Online())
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
	// 2026-12-14：条件与 macOS 设备栏那处逐条对应（redetecting / identifying / progressFilling）
	scanBusy := m.offlineRowBlockedLocked()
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
		// 待识别的新设备先不上屏：等机型信息拿全了再一起出现（否则会闪半成品名字）
		if m.pendingIdentify[key] {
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
	// presence 是 map，Go 的遍历顺序每次随机 → 离线行会每 2 秒重新洗牌：
	// 界面上看就是设备行"乱跳"，前端每帧都得重建 DOM，鼠标悬停和点「选用」还会被打断。
	// 先把 key 排好序再遍历，保证同一批设备的顺序永远一致。
	presenceKeys := make([]string, 0, len(m.presence))
	for key := range m.presence {
		presenceKeys = append(presenceKeys, key)
	}
	sort.Strings(presenceKeys)
	for _, key := range presenceKeys {
		st := m.presence[key]
		if st != nil && key == st.Serial {
			appendOffline(key, st)
		}
	}
	for _, key := range presenceKeys {
		st := m.presence[key]
		if st != nil && key != st.Serial {
			appendOffline(key, st)
		}
	}

	// ---- 行序固定：设备一旦上屏就不许换位（2026-12-14 用户定）----
	// 身份只认 SN；这里只是把总参数里这条记录自己记着的 Serial 读出来，
	// 好让「先用地址当身份、后学到真 SN」的同一台设备共用同一个序号 ——
	// ⛔ 不做任何「由地址反查 SN」的推断。
	rowIdentity := func(key string) string {
		if st, ok := m.presence[key]; ok && st != nil && st.Serial != "" {
			return st.Serial
		}
		return key
	}
	//
	// ⛔ **探测期间（扫描 / 补满进度 / 识别 / 重新探测）一律不发号码、也不排序**
	//    （2026-12-14 与 macOS 对齐）：macOS 的 mergedDevices 在这几个阶段会提前返回，
	//    压根不走行序分配；win 原来只有"补离线行"做了守卫，在线行照常走到底照常发号码。
	//    后果：点「重新探测」时 win 会先刷一次设备列表，这个窗口里设备可能已经领到号码，
	//    等扫描真正结束，顺序就可能与 macOS 不一致。
	if !m.offlineRowBlockedLocked() {
		for _, r := range rows {
			id := rowIdentity(r.Key)
			if _, ok := m.rowOrder[id]; !ok {
				if m.rowOrder == nil {
					m.rowOrder = map[string]int{}
				}
				m.rowOrder[id] = m.rowOrderNext
				m.rowOrderNext++
				m.debugf("[行序] %s 首次上屏，序号 %d", id, m.rowOrder[id])
			}
		}
		sort.SliceStable(rows, func(a, b int) bool {
			return m.rowOrder[rowIdentity(rows[a].Key)] < m.rowOrder[rowIdentity(rows[b].Key)]
		})
	}

	// ---- 设备栏变化日志：只认上屏行差异，与设备栏严格同帧 ----
	// 在最终 rows 排序后、构造 Snapshot 前生成，日志直接进同一帧 Snapshot.Log。
	rowLogs := m.syncDeviceRowLogsLocked(rows)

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

	snap := Snapshot{
		Version: appVersion,
		Scrcpy:  m.scrcpyVer,
		Status:  st,
		LanRows: lanRows,
		USB:     usb,
		Link:    link,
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
		Healing:  m.healing,
		VPNWarn:  m.vpnWarnActive,
		USBOnly:  m.usbOnly,
		USBWire:  m.usbMir,
		Hint:     hint,
		HintTone: tone,
		Log:      append([]string{}, m.log...),
		Busy:     m.busy,
		Record:   rec,
		Stuck: StuckState{
			Shown:        m.stuckDialogShown,
			Phase:        m.stuckPhase,
			PID:          m.stuckPID,
			Path:         m.stuckPath,
			Name:         stuckProcessNameLocked(m.stuckPath),
			Cmd:          stuckCommandLocked(m.stuckPID),
			CanClean:     m.stuckPID > 0,
			Countdown:    m.stuckCountdown,
			CanReopen:    m.stuckRoundDone && !m.running && m.stuckPhase != "recovered",
			Active:       m.stuckRoundDone && m.stuckPhase != "recovered",
			CleanedByApp: m.stuckCleanedByApp,
			DetectedAt:   m.stuckDetectedAt.Format("15:04"),
			RecoveredAt:  m.stuckRecoveredAt.Format("15:04"),
		},
	}
	m.mu.Unlock()
	// 持久化放到锁外，避免持锁去拿文件锁
	for _, line := range rowLogs {
		m.st.Log(line)
	}
	return snap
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

// onlineRowCount 1 号卡第四行：当前在线设备数量（2026-12-15 用户定）。
// **以上屏为准**：这一行画出了 USB 或 WiFi 图标就算在线（握手中也按在线显示，
// 与设备栏「握手中不闪离线」一致）；离线行没有图标，**不算**。
// 按合并行数 —— 双在线（USB+WiFi 同一台）算 1 台。
// ⛔ 不要改 pickableCount：它管的是「选用」按钮能不能点，语义是「真在线」。
// **调用方必须已持有 m.mu。**
func (m *Model) onlineRowCount() int {
	n := 0
	for _, r := range m.merged {
		if r.usb != nil || r.wifi != nil {
			n++
		}
	}
	return n
}

// statusDeviceCount 1 号卡第四行真正显示的数字（2026-12-15 用户定）：
//
//	· **识别阶段**（初始化与重新探测**等同对待**）→ 显示扫描的 N；
//	· **上屏阶段** → 用上屏口径的在线设备数量。
//
// N 取 scanShownCount（界面上真正显示的那个计数）而不是 scanDeviceCount（真实值）——
// 这样它和扫描文案「正在扫描，发现 N 台设备」在屏幕上永远一致。
// **调用方必须已持有 m.mu。**
func (m *Model) statusDeviceCount() int {
	if m.scan.Warmup || m.scan.Running || m.redetecting || m.progressFilling ||
		m.scanStage == "identifying" {
		return m.scanShownCount
	}
	return m.onlineRowCount()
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

// ---------- 2 号卡「投屏方式」开关（2026-12-15 与 mac 对齐）----------

// linkSerialFor 按开关挑一条链路返回 serial；开关那条不在才退到另一条。
// 调用方必须已持有 m.mu。
func (m *Model) linkSerialFor(r *merged) string {
	usable := func(d *adb.Device) string {
		if d == nil || !(d.Online() || d.Handshaking()) {
			return ""
		}
		return d.Serial
	}
	usb := usable(r.usb)
	wifi := usable(r.wifi)
	if m.linkMode == "usb" {
		if usb != "" {
			return usb
		}
		if wifi != "" {
			return wifi
		}
	} else {
		if wifi != "" {
			return wifi
		}
		if usb != "" {
			return usb
		}
	}
	// 两条链路都不在场（握手中 / 掉线）→ 退回这一行的代表设备
	if r.wifi != nil {
		return r.wifi.Serial
	}
	if r.usb != nil {
		return r.usb.Serial
	}
	if r.other != nil {
		return r.other.Serial
	}
	return ""
}

// selectedRowLocked 当前生效的那一行（用户手选的那台，或唯一在线的那台）。
// 与 mac 的 selectedRow 同一套规则。调用方必须已持有 m.mu。
func (m *Model) selectedRowLocked() *merged {
	var picked *merged
	online := 0
	var only *merged
	for i := range m.merged {
		r := &m.merged[i]
		var d *adb.Device
		if r.wifi != nil {
			d = r.wifi
		} else if r.usb != nil {
			d = r.usb
		} else {
			d = r.other
		}
		if d == nil || !(d.Online() || d.Handshaking()) {
			continue
		}
		key := m.snOf(d.Serial)
		if st, ok := m.presence[key]; ok && st != nil && !st.IsOnline {
			continue
		}
		online++
		only = r
		if picked == nil && m.userPicked != "" && key == m.userPicked {
			if st, ok := m.presence[key]; ok && st != nil && st.IsPicked {
				picked = r
			}
		}
	}
	if picked != nil {
		return picked
	}
	if online == 1 {
		return only
	}
	return nil
}

// linkSupportLocked 当前选中设备支持哪几种投屏方式：none / usbOnly / wifiOnly / both。
// **严格按设备栏上屏画出的图标**（2026-12-15 用户定）：
// 前端画图标用的是 `row.USB = r.usb != nil` / `row.WiFi = r.wifi != nil`，这里同一份判据，
// 判定与肉眼所见永远一致。调用方必须已持有 m.mu。
func (m *Model) linkSupportLocked() string {
	r := m.selectedRowLocked()
	if r == nil {
		return "none"
	}
	if m.usbOnly {
		if r.usb != nil {
			return "usbOnly"
		}
		return "none"
	}
	usb := r.usb != nil
	wifi := r.wifi != nil
	switch {
	case usb && wifi:
		return "both"
	case usb:
		return "usbOnly"
	case wifi:
		return "wifiOnly"
	}
	return "none"
}

// linkEvalBlockedLocked 预填充阶段：肉眼看到的设备栏**不是最终态**，2 号卡一律不判定
// （2026-12-15 用户定）。覆盖：启动预热 / 扫描 / 重新探测 / 进度补满 / 识别阶段 /
// 自愈与恢复宽限 / 待识别设备。调用方必须已持有 m.mu。
func (m *Model) linkEvalBlockedLocked() bool {
	if m.scan.Warmup || m.scan.Running || m.redetecting || m.progressFilling {
		return true
	}
	if m.scanStage == "identifying" {
		return true
	}
	if m.healing || time.Now().Before(m.healGraceUntil) {
		return true
	}
	if len(m.pendingIdentify) > 0 {
		return true
	}
	return false
}

// syncLinkModeLocked 2 号卡开关：以**肉眼所见的设备栏**为唯一依据（2026-12-15 用户定）。
//
// 规则：
//
//	· 设备栏这一行画出了哪些图标（USB / WiFi）= 这台设备的支持情况；
//	· 开关当前值被支持 → **绝对不动**；
//	· 当前值不被支持 → 拨到它支持的那一档。
//
// ⛔ 预填充阶段整轮不判定（见 linkEvalBlockedLocked）。
// ⛔ 没有任何真实在线链路的行（纯握手占位 / 离线行）也不判定。
// 调用方必须已持有 m.mu。
func (m *Model) syncLinkModeLocked() {
	if m.usbOnly {
		m.linkMode = "usb"
		return
	}
	if m.linkEvalBlockedLocked() {
		return
	}
	r := m.selectedRowLocked()
	if r == nil {
		return
	}
	// 全是握手中占位或离线行 → 预填充，不判定
	usbOnline := r.usb != nil && r.usb.Online()
	wifiOnline := r.wifi != nil && r.wifi.Online()
	if !usbOnline && !wifiOnline {
		return
	}

	// 支持情况 = 设备栏这一行画出来的图标
	usbShown := r.usb != nil
	wifiShown := r.wifi != nil
	if !usbShown && !wifiShown {
		return
	}

	// 当前值被支持 → 绝对不动
	if m.linkMode == "usb" && usbShown {
		return
	}
	if m.linkMode == "wifi" && wifiShown {
		return
	}

	// 当前值不被支持 → 拨到它支持的那一档
	if usbShown && !wifiShown {
		m.linkMode = "usb"
		m.debugf("[投屏方式] 设备栏 %s 只画出 USB → 开关拨到 USB", r.key)
	} else if wifiShown && !usbShown {
		m.linkMode = "wifi"
		m.debugf("[投屏方式] 设备栏 %s 只画出 WiFi → 开关拨到无线", r.key)
	}
	// 两个图标都在 → 当前值必然被支持，上面已经 return
}

// toggleLinkMode 用户点 2 号卡开关。
// 设备只支持一种方式 → 不动开关，冒一条提示；否则正常切换。
//
// ⚠️ **切换必须当场生效**（2026-12-15 用户定：点击 CD 太长，要和 mac 一致）——
// mac 是 @Published 改完立刻上屏；win 原来这里调 refreshDevices，
// 那是一整轮 adb 轮询，点下去要等它跑完才看得到开关动，像有冷却。
// 改成：只重算 active（纯内存，不碰 adb）→ flush。
// 下一轮轮询自然会照常刷新，不会丢任何状态。
func (m *Model) toggleLinkMode() {
	m.mu.Lock()
	if m.usbOnly {
		m.linkMode = "usb"
		m.showLinkTipLocked("当前为仅 USB 模式，重启 App 可恢复 WiFi")
		m.mu.Unlock()
		m.flush()
		return
	}
	switch m.linkSupportLocked() {
	case "usbOnly":
		m.linkMode = "usb"
		m.showLinkTipLocked("该设备仅支持 USB 投屏")
	case "wifiOnly":
		m.linkMode = "wifi"
		m.showLinkTipLocked("该设备仅支持 WiFi 投屏")
	default:
		if m.linkMode == "wifi" {
			m.linkMode = "usb"
		} else {
			m.linkMode = "wifi"
		}
		m.debugf("[投屏方式] 用户拨到 %s", m.linkMode)
	}
	// 开关决定投屏走哪条链路 → 当场重算 active（纯内存，不跑 adb）
	if r := m.selectedRowLocked(); r != nil {
		if s := m.linkSerialFor(r); s != "" {
			m.active = s
		}
	}
	m.mu.Unlock()
	m.flush()
}

// showLinkTipLocked 冒提示，1 秒后自动消失（用户定：先 1 秒）。
// 调用方必须已持有 m.mu。
func (m *Model) showLinkTipLocked(text string) {
	m.linkTip = text
	m.linkTipSeq++
	seq := m.linkTipSeq
	go func() {
		time.Sleep(1 * time.Second)
		m.mu.Lock()
		if m.linkTipSeq == seq {
			m.linkTip = ""
		}
		m.mu.Unlock()
		m.flush()
	}()
}

// ---------- 1 号卡「系统信息」：adb server 三态（2026-12-15 与 mac 对齐）----------

// adbServerLabel 三态文案（用户定的语义，别自己改）：
//
//	ok      —— 正常（系统绿）
//	healing —— 恢复中（橙黄，**真自愈专用**，不用纯黄）
//	stuck   —— 失去响应（系统红：别人的 server 僵死 / 自愈失败 / 投屏中不自愈 / 试满 2 次放弃）
func adbServerLabel(state string) string {
	switch state {
	case "healing":
		return "adb server · 恢复中"
	case "stuck":
		return "adb server · 失去响应"
	}
	return "adb server · 正常"
}

// adbServerStateLocked 当前 adb server 状态。
// ⚠️ 判定只读内存里的自愈标志，**不额外探测** —— 探测已经在轮询最前面做了，
// 这里只是把结果给 1 号卡看。平时恒为 ok（用户明确「后台怎么样不必让用户全知道」）。
// 调用方必须已持有 m.mu。
func (m *Model) adbServerStateLocked() string {
	if m.healing {
		return "healing"
	}
	if m.serverStuckNotified {
		return "stuck"
	}
	return "ok"
}
