// Package adb 封装 adb 调用：设备列表、机型属性、IP 探测、切无线。
//
// 设计原则（从 macOS 版踩坑得来）：
//   - 所有调用都带超时，绝不无限等
//   - 投屏进行中不做任何"破坏性"调用（disconnect / kill-server / tcpip），
//     由上层 AppModel 负责守卫，这一层只提供能力
package adb

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Client 绑定一个 adb 可执行文件与 server 端口
type Client struct {
	Bin string // 例如 <安装目录>\bin\adb.exe
}

// Device 是 `adb devices -l` 解析出来的一条
type Device struct {
	Serial  string
	State   string // device / offline / unauthorized / unknown
	IsUSB   bool
	Model   string // adb 报的机型（ABR_AL00）
	Product string // ABR-AL00
	Device  string // HWABR-Q
	// Placeholder 仅用于界面显示占位：本轮 adb 观察里暂时没有这条链路，
	// 但设备栏处于总原则的「两拍待确认」保持期。
	// ⛔ 任何 adb 观察 / 扫描 / 探测目标选择都必须跳过 Placeholder 记录。
	Placeholder bool
}

// Online 是否可用
func (d Device) Online() bool { return d.State == "device" }

// Handshaking **握手状态**：设备还在 adb 列表里，只是调试服务正在重新握手 / 重新要授权。
//
// 手机插上数据线的一瞬间必然走一遍（2026-12-14 真机实测，app 全程关闭也一样）：
// `offline → authorizing → offline → device`，4~8 秒后自己恢复。
// 这期间**不当掉线处理** —— 用户定：持续握手就持续在线，不做任何掉线判定。
// ⛔ 只对 USB 生效：无线设备掉线有端口探测兜底，不能套这条。
//
// 2026-12-17 总原则 4 对齐：Windows 也加入 USB 总线条件（internal/usbprobe），
// 只有「系统 USB 总线能查到 SN」AND「adb devices -l 能看到该 USB serial」同时成立才持续在线；
// Handshaking 只描述 adb 侧握手状态，是否保留由 model 轮询结合总线结果按两拍确认决定。
func (d Device) Handshaking() bool {
	return d.IsUSB && (d.State == "offline" || d.State == "authorizing" || d.State == "unauthorized")
}

// TCP 是否是 IP:端口 形式
func (d Device) TCP() bool { return strings.Contains(d.Serial, ":") }

type runResult struct {
	Out string
	Err error
}

func (c Client) run(timeout time.Duration, args ...string) runResult {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Bin, args...)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	return runResult{Out: string(out), Err: err}
}

// Devices 跑一次 adb devices -l
// validSerial 判断是否像真正的设备序列号：IP:端口 或 字母数字序列号
func validSerial(s string) bool {
	if s == "" {
		return false
	}
	if parts := strings.Split(s, ":"); len(parts) == 2 {
		// IP:端口
		ip := strings.Split(parts[0], ".")
		if len(ip) != 4 {
			return false
		}
		for _, seg := range ip {
			if seg == "" {
				return false
			}
			for _, ch := range seg {
				if ch < '0' || ch > '9' {
					return false
				}
			}
		}
		port := parts[1]
		if port == "" {
			return false
		}
		for _, ch := range port {
			if ch < '0' || ch > '9' {
				return false
			}
		}
		return true
	}
	// 普通序列号：字母数字/-/_，长度 >= 4，不能带冒号
	if len(s) < 4 {
		return false
	}
	for _, ch := range s {
		ok := (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') || ch == '-' || ch == '_' || ch == '.'
		if !ok {
			return false
		}
	}
	return true
}

// validState 只接受 adb 真正会报的设备状态
func validState(s string) bool {
	switch s {
	case "device", "offline", "unauthorized", "authorizing", "connecting",
		"recovery", "rescue", "sideload", "bootloader", "host":
		return true
	}
	return false
}

func (c Client) Devices() ([]Device, error) {
	r := c.run(5*time.Second, "devices", "-l")
	if r.Err != nil && strings.TrimSpace(r.Out) == "" {
		return nil, fmt.Errorf("adb devices 失败: %v", r.Err)
	}
	var list []Device
	for _, line := range strings.Split(r.Out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "List of devices") || strings.HasPrefix(line, "*") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		// 严格校验：adb 有时会把警告/错误信息混进输出（如 "adb.exe: no devices"），
		// 不校验就会被当成设备，界面上出现 "adb.exe:" 这种假设备
		if !validSerial(fields[0]) || !validState(fields[1]) {
			continue
		}
		d := Device{Serial: fields[0], State: fields[1], IsUSB: !strings.Contains(fields[0], ":")}
		for _, f := range fields[2:] {
			switch {
			case strings.HasPrefix(f, "model:"):
				d.Model = strings.TrimPrefix(f, "model:")
			case strings.HasPrefix(f, "product:"):
				d.Product = strings.TrimPrefix(f, "product:")
			case strings.HasPrefix(f, "device:"):
				d.Device = strings.TrimPrefix(f, "device:")
			}
		}
		list = append(list, d)
	}
	return list, nil
}

// Meta 是一台设备的机型信息
type Meta struct {
	SN string
	// SNReal = true 表示 SN 是真从 ro.serialno 读到的。
	// false 表示没读到（getprop 失败 / 属性缺失），此时 SN 只是「地址兜底」——
	// 调用方**不能**拿它跟期望 SN 比较，否则会把「读失败」误判成「这台 IP 换了一台设备」。
	SNReal  bool
	Brand   string
	Model   string
	Market  string // 市场名（HUAWEI P50）
	Android string
	IsTV    bool // 电视/显示器等非手机大屏设备（快判据）
}

// 市场名属性链，取第一个非空；与 macOS 版保持一致
var marketKeys = []string{
	"ro.product.marketname",
	"ro.config.marketing_name",
	"ro.vivo.market.name",
	"ro.oppo.market.name",
	"ro.vendor.oplus.market.enname",
	"ro.product.oppo_model",
	"ro.vendor.product.display",
	"ro.vendor.product.marketname",
	"ro.product.vendor.model",
}

var junkNames = map[string]bool{"": true, "unknown": true, "null": true, "0": true, "android": true}

// FetchMeta 读 getprop；失败时返回空值而不是错误（设备可能刚好掉线）
func (c Client) FetchMeta(serial string) Meta {
	return c.FetchMetaTimeout(serial, 10*time.Second)
}

// FetchMetaTimeout 指定超时的 getprop（识别阶段用短超时）
func (c Client) FetchMetaTimeout(serial string, timeout time.Duration) Meta {
	// 注意：`getprop 某个key` 只输出值；只有不带参数才输出 "[key]: [value]"。
	// 之前按 key 逐个查再按 "[k]: [v]" 解析，结果全是空 —— 这里改成一次读全量。
	r := c.run(timeout, "-s", serial, "shell", "getprop")
	m := Meta{SN: serial}
	// ⚠️ **进解析前先判退出码**（SELF_HEAL.md 踩坑 6，mac 同）：
	// 超时 / 命令失败时 r.Err 非 nil，输出可能是半截报错文字。
	// 不判就往下解析，脏数据会进来（mac 上实测设备名显示成那句超时提示、
	// SN 读不到导致 key 退化成地址）。
	if r.Err != nil {
		return m
	}
	if strings.TrimSpace(r.Out) == "" {
		return m
	}
	values := props(r.Out)
	m.Brand = strings.TrimSpace(values["ro.product.brand"])
	m.Model = strings.TrimSpace(values["ro.product.model"])
	m.Android = strings.TrimSpace(values["ro.build.version.release"])
	if sn := strings.TrimSpace(values["ro.serialno"]); sn != "" {
		m.SN = sn
		m.SNReal = true
	}
	for _, k := range marketKeys {
		v := strings.TrimSpace(values[k])
		if !junkNames[strings.ToLower(v)] {
			m.Market = v
			break
		}
	}
	if strings.HasPrefix(strings.ToLower(m.Market), "android") {
		m.Market = ""
	}
	// 快判据：HDMI 设备类型 = 0（Sink，即显示端），或 characteristics 含 tv
	hdmi := strings.TrimSpace(values["ro.hdmi.device_type"])
	chars := strings.ToLower(strings.TrimSpace(values["ro.build.characteristics"]))
	m.IsTV = hdmi == "0" || strings.Contains(chars, "tv")
	return m
}

var propRe = regexp.MustCompile(`^\[([^\]]+)\]: \[(.*)\]$`)

func props(out string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if mm := propRe.FindStringSubmatch(strings.TrimSpace(line)); mm != nil {
			m[mm[1]] = mm[2]
		}
	}
	return m
}

// Shell 在设备上跑一条 shell 命令
func (c Client) Shell(serial, script string, timeout time.Duration) string {
	r := c.run(timeout, "-s", serial, "shell", script)
	return r.Out
}

var inetRe = regexp.MustCompile(`inet\s+(\d+\.\d+\.\d+\.\d+)`)

// WifiIPv4 读手机 wlan0 的 IPv4（走 adb shell，不扫描局域网）
func (c Client) WifiIPv4(serial string) string {
	out := c.Shell(serial, "ip -4 addr show wlan0 2>/dev/null || ip -4 addr show wlan1 2>/dev/null", 8*time.Second)
	if mm := inetRe.FindStringSubmatch(out); mm != nil {
		return mm[1]
	}
	// 兜底：老机型
	out2 := c.Shell(serial, "getprop dhcp.wlan0.ipaddress", 6*time.Second)
	ip := strings.TrimSpace(out2)
	if net4Re.MatchString(ip) {
		return ip
	}
	return ""
}

var net4Re = regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`)

// Connect 连一台 TCP 设备，返回是否连上
func (c Client) Connect(addr string) bool {
	return c.ConnectTimeout(addr, 10*time.Second)
}

// isDeviceOnline 查 adb 列表里该地址是否真的进入 state=device
func (c Client) isDeviceOnline(addr string) bool {
	list, err := c.Devices()
	if err != nil {
		return false
	}
	for _, d := range list {
		if d.Serial == addr && d.State == "device" {
			return true
		}
	}
	return false
}

// waitDeviceOnline 在预算内等该地址真正进入 adb 的 device 状态
func (c Client) waitDeviceOnline(addr string, budget time.Duration) bool {
	deadline := time.Now().Add(budget)
	for {
		if c.isDeviceOnline(addr) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// ConnectTimeout 指定超时的 connect（识别阶段用短超时，避免 offline 设备卡住）。
//
// 必须确认 adb 列表真的进入 device 才算成功（2026-12-18 与 mac 对齐）：
// adb 里残留同一地址的 offline 条目时，connect 只回 already connected to ...、列表仍 offline；
// 这时先 disconnect 清掉失效条目再重连一次 —— 不能误判成功，也不能误判失败去退避。
func (c Client) ConnectTimeout(addr string, timeout time.Duration) bool {
	r := c.run(timeout, "connect", addr)
	out := strings.ToLower(r.Out)
	saidConnected := strings.Contains(out, "connected to") && !strings.Contains(out, "failed")
	if !saidConnected {
		// 输出没报连上时，列表里可能本来就已经是 device（例如重复调用），仍以真实状态为准
		return c.isDeviceOnline(addr)
	}
	if c.waitDeviceOnline(addr, 1200*time.Millisecond) {
		return true
	}
	if strings.Contains(out, "already connected") {
		c.Disconnect(addr)
		r2 := c.run(timeout, "connect", addr)
		out2 := strings.ToLower(r2.Out)
		if !strings.Contains(out2, "connected to") || strings.Contains(out2, "failed") {
			return false
		}
		return c.waitDeviceOnline(addr, 1200*time.Millisecond)
	}
	return false
}

// Disconnect 断开一台 TCP 设备
func (c Client) Disconnect(addr string) {
	c.run(6*time.Second, "disconnect", addr)
}

// TCPIP 让手机在 5555 端口开无线调试（会让 adbd 重启，投屏中禁止调用）
func (c Client) TCPIP(serial string, port int) (string, bool) {
	r := c.run(12*time.Second, "-s", serial, "tcpip", strconv.Itoa(port))
	out := strings.TrimSpace(r.Out)
	ok := strings.Contains(strings.ToLower(out), "restarting") || r.Err == nil
	return out, ok
}

// StartServerTimeout 起 adb server（自愈用）。
// ⚠️ 超时必须给够：新 server 要清理残留连接、重建设备通道，实测要 5~10 秒。
// 返回 nil = 成功。
func (c Client) StartServerTimeout(timeout time.Duration) error {
	r := c.run(timeout, "start-server")
	if r.Err != nil {
		return fmt.Errorf("start-server 失败: %v (%s)", r.Err, strings.TrimSpace(r.Out))
	}
	return nil
}

// ResetServer **启动初始化专用**：把 adb server 彻底重置成一个干净的新服务。
//
// ⚠️ **顺序是铁律**（2026-12-14 真机踩到，代价是一整轮排查）：
//
//	① kill-server            正常几百毫秒就干净
//	② 查残留（tasklist）      只可能查到**上次残留**的，因为这时还没起新的
//	③ 强杀残留（PowerShell）  只杀我们自己目录下的 adb.exe，不越界
//	④ 等 5037 释放           总预算 2 秒
//	⑤ **最后才 start-server** ← 必须收尾，否则启动结束时机器上一个服务都没有
//
// **上一版的顺序是错的**：先 kill+start，再查残留、再强杀 ——
// 第 ② 步查到的正是第 ① 步**刚起的那个**，第 ③ 步把它杀了，之后没有任何人再起服务。
// 后果：扫描开场那句读设备列表对着「没有服务」白等满 5 秒、两台设备 connect 全部失败
// → 首扫 0 设备、上屏 0 设备；等用户点「重新探测」时，下一条 adb 命令自己把服务拉起来
// 才恢复正常。日志特征：`[预热] 用时 8.5s`（正常 2~3 秒）+ `[N] 扫描开场 N=0` 卡 5 秒。
//
// 返回每一步的实测记录，调用方写进 debug.log —— 这条路以前**一行日志都没有**，
// 出问题只能靠时间反推。
func (c Client) ResetServer() []string {
	var logs []string

	t0 := time.Now()
	r := c.run(8*time.Second, "kill-server")
	logs = append(logs, fmt.Sprintf("kill-server 用时 %.2fs（err=%v）", time.Since(t0).Seconds(), r.Err))

	t1 := time.Now()
	running, how := adbStillRunning()
	logs = append(logs, fmt.Sprintf("查残留 %.2fs → %s", time.Since(t1).Seconds(), how))
	if running {
		t2 := time.Now()
		killed := forceKillOwnAdb()
		logs = append(logs, fmt.Sprintf("强杀残留 %.2fs → %s", time.Since(t2).Seconds(), killed))
	}

	t3 := time.Now()
	released := waitPortReleased(2 * time.Second)
	logs = append(logs, fmt.Sprintf("等 5037 释放 %.2fs → %s", time.Since(t3).Seconds(), released))

	// ⚠️ 必须以起服务收尾 —— 少了这一步，前面清理得再干净，启动后也没有服务可用。
	t4 := time.Now()
	sr := c.run(8*time.Second, "start-server")
	logs = append(logs, fmt.Sprintf("start-server 用时 %.2fs（err=%v）", time.Since(t4).Seconds(), sr.Err))

	return logs
}

// ShutdownServer **退出清理专用**：把 adb server 关掉，**不起新的**。
//
// 顺序与 ResetServer 前四步相同，只是没有最后的 start-server ——
// 退出就是要让它消失。
func (c Client) ShutdownServer() []string {
	var logs []string

	t0 := time.Now()
	r := c.run(8*time.Second, "kill-server")
	logs = append(logs, fmt.Sprintf("kill-server 用时 %.2fs（err=%v）", time.Since(t0).Seconds(), r.Err))

	t1 := time.Now()
	running, how := adbStillRunning()
	logs = append(logs, fmt.Sprintf("查残留 %.2fs → %s", time.Since(t1).Seconds(), how))
	if running {
		t2 := time.Now()
		killed := forceKillOwnAdb()
		logs = append(logs, fmt.Sprintf("强杀残留 %.2fs → %s", time.Since(t2).Seconds(), killed))
	}

	return logs
}

// forceKillOwnAdb 用 PowerShell 强杀**我们自己目录下**的 adb.exe。
// 只按路径匹配，不按进程名 —— 避免波及 Android Studio 等其它工具。
func forceKillOwnAdb() string {
	ps := `Get-Process adb -ErrorAction SilentlyContinue | Where-Object { $_.Path -like '*ScrcpyDesk*' } | Stop-Process -Force`
	if _, err := runCmd(timeoutPowerShellCleanup, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps); err != nil {
		return fmt.Sprintf("执行出错（%v）", err)
	}
	return "已执行"
}

// waitPortReleased 等 5037 释放，**总预算**看表算，不数次数。
//
// ⚠️ 数次数的话，单次 netstat 的 2 秒超时叠 10 次就是 20 多秒，远超「等 2 秒」的本意。
func waitPortReleased(budget time.Duration) string {
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if !PortServerListening() {
			return "已释放"
		}
		time.Sleep(200 * time.Millisecond)
	}
	if PortServerListening() {
		return "超时仍在占用（可能不是我们的进程，不越界）"
	}
	return "已释放"
}

// adbStillRunning 用 tasklist 判断还有没有 adb.exe 活着。
//
// ⚠️ **超时 / 出错一律按「还在跑」处理** —— 查不到 ≠ 已经没了。
// 返回 false 就等于让强杀被跳过，上次残留的僵死 server 会拖垮整个启动流程。
//
// 第二个返回值是给日志看的说明。
func adbStillRunning() (bool, string) {
	out, err := runCmd(timeoutTasklistCleanup, "tasklist", "/FI", "IMAGENAME eq adb.exe", "/NH")
	if err != nil {
		return true, fmt.Sprintf("查不到（%v），保守当作还在跑", err) // 保守：继续走强杀
	}
	if strings.Contains(strings.ToLower(string(out)), "adb.exe") {
		return true, "有残留"
	}
	return false, "无残留"
}

// PortOpen 探活一个 TCP 端口（仅用于扫描/诊断，投屏期间不要调用）
func PortOpen(ip string, port int, timeout time.Duration) bool {
	conn, err := dialTimeout(ip, port, timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
