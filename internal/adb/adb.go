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
}

// Online 是否可用
func (d Device) Online() bool { return d.State == "device" }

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

// ConnectTimeout 指定超时的 connect（识别阶段用短超时，避免 offline 设备卡住）
func (c Client) ConnectTimeout(addr string, timeout time.Duration) bool {
	r := c.run(timeout, "connect", addr)
	out := strings.ToLower(r.Out)
	return strings.Contains(out, "connected to") && !strings.Contains(out, "failed")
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

// StartServer 预热 adb server（幂等：没起就拉起，起了就立即返回）。
// 初始化时先调它，避免后续每个 adb 命令都在等 server 冷启动 ——
// 实测冷启动期间连 adb disconnect 这种纯本地操作都能卡 3 秒。
func (c Client) StartServer() {
	c.run(10*time.Second, "start-server")
}

// KillServer 重启 adb server（会断掉所有传输，投屏中禁止调用）
func (c Client) KillServer() {
	c.run(8*time.Second, "kill-server")
	c.run(8*time.Second, "start-server")
}

// PnPStatus 用 PowerShell 列出系统里与安卓相关的设备状态，用于诊断
// "资源管理器能看到手机，但 adb 看不到" 这类问题（多半是驱动）。
func PnPStatus() string {
	ps := `Get-PnpDevice -PresentOnly -ErrorAction SilentlyContinue | ` +
		`Where-Object { $_.FriendlyName -match 'Android|ADB|HUAWEI|HDB|Composite' } | ` +
		`Select-Object Status,Class,FriendlyName | Format-Table -AutoSize | Out-String -Width 200`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// KillServerHard 关掉 adb server。
//
// 顺序上"能快就快"：kill-server 通常几百毫秒就干净了，
// 只有确认还有残留时才拉起 PowerShell（它启动就要 1~2 秒，
// 之前每次退出都无脑调用，导致关窗口后要等 5 秒 adb 才消失）。
func (c Client) KillServerHard() {
	c.KillServer()
	if !adbStillRunning() {
		return
	}
	// 只杀我们自己目录下的 adb.exe，避免波及 Android Studio 等其它工具
	ps := `Get-Process adb -ErrorAction SilentlyContinue | Where-Object { $_.Path -like '*ScrcpyDesk*' } | Stop-Process -Force`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	hideWindow(cmd)
	_ = cmd.Run()
}

// adbStillRunning 用 tasklist 快速判断（比 PowerShell 快一个数量级）
func adbStillRunning() bool {
	cmd := exec.Command("tasklist", "/FI", "IMAGENAME eq adb.exe", "/NH")
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "adb.exe")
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
