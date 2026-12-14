package adb

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// 自愈路径上那 3 个外部命令的超时（2026-12-14 用户定）。
//
// ⚠️ 这几个命令原来**没有超时**：一旦挂住，自愈就停在半路，界面一直冻在「正在恢复 adb 服务」。
// 正常耗时实测：netstat / taskkill 都在 100~200 毫秒；
// powershell 光启动就要 1~2 秒，性能差的机器更慢，所以给到 5 秒。
//
// ⚠️ **这组只管自愈路径**（要快）。启动 / 退出清理那条路用下面那组宽松的 ——
// 启动时机器正忙，卡一下很正常，**绝不能因为超时就把清理跳过**（2026-12-14 踩过，见下）。
// `tasklist` 不在自愈路径上，只在启动 / 退出清理里用，所以归下面那组。
const (
	timeoutNetstat    = 2 * time.Second
	timeoutTaskkill   = 2 * time.Second
	timeoutPowerShell = 5 * time.Second
)

// 启动 / 退出清理用的超时：比自愈路径宽松得多。
//
// ⚠️ 这两个命令**不在自愈路径上**（自愈要快），启动时机器正忙、PowerShell 冷启动慢，
// 给紧了就会「查不到 / 杀不掉」，反而把上次残留的僵死 server 留下来。
const (
	timeoutTasklistCleanup   = 10 * time.Second
	timeoutPowerShellCleanup = 20 * time.Second
)

// runCmd 带超时的外部命令。超时后进程会被直接结束（CommandContext 的行为）。
func runCmd(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	hideWindow(cmd)
	return cmd.Output()
}

// ServerHealth adb server 的三种状态（2026-12-14 与 macOS 对齐）。
//
//   - ServerAlive：连上 5037 并正确回答了「你是什么版本」
//   - ServerUnresponsive：**连上了但不回应** —— 这才是僵死
//     （进程还在、端口还占着、但不处理请求）
//   - ServerNotRunning：5037 没人听（服务没起，不是僵死）
type ServerHealth int

const (
	ServerAlive ServerHealth = iota
	ServerUnresponsive
	ServerNotRunning
)

func (h ServerHealth) String() string {
	switch h {
	case ServerAlive:
		return "alive"
	case ServerUnresponsive:
		return "unresponsive"
	default:
		return "notRunning"
	}
}

// ServerPort adb server 默认端口
const ServerPort = 5037

// ProbeServerHealth 轻量探测：直接连本地 5037 发一句 `host:version`。
//
// **为什么不经过 adb 可执行文件**：`adb devices` 要服务把每台设备挨个问一遍，
// 某台设备卡住就会超时 5 秒 —— 而这 5 秒分不清「服务僵死」和「服务在等一台卡住的设备」。
// `host:version` 不涉及任何设备，服务自己就能答，所以：
//   - 1 秒内答上来 → 服务活着（确诊）
//   - 1 秒不回答   → 服务僵死（确诊）
//
// 证据是**双向完整**的，两个方向都能下结论。
// 开销：一次本地连接、一问一答几个字节，可以忽略。
//
// ⚠️ Go 的 net.Conn 自带 SetDeadline，超时完全可控 —— 不需要 macOS 上那套
// 「非阻塞 socket + poll」（macOS 的 SO_RCVTIMEO 不生效，才被迫那样写）。
func ProbeServerHealth(timeout time.Duration) ServerHealth {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(ServerPort)), timeout)
	if err != nil {
		// 连不上：服务没起（不是僵死）
		return ServerNotRunning
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	// adb 协议（macOS 上实测确认）：
	//   · 请求：长度是 **4 个字符的十六进制 ASCII**（如 "000c"），不是二进制 4 字节 —— 容易写错
	//   · 回应：直接是 "OKAY" 或 "FAIL" 四个字节，**没有长度前缀**
	//     （完整回应形如 "OKAY00040029"，后面那段是版本号长度 + 版本号，我们不需要）
	payload := "host:version"
	req := fmt.Sprintf("%04x%s", len(payload), payload)
	if _, err := conn.Write([]byte(req)); err != nil {
		return ServerUnresponsive
	}

	// 这里就是僵死判定点：读不到 4 个字节就说明它不回应。
	resp := make([]byte, 4)
	if _, err := readFull(conn, resp); err != nil {
		return ServerUnresponsive
	}
	if string(resp) == "OKAY" {
		return ServerAlive
	}
	return ServerUnresponsive
}

// readFull 读满 len(buf) 个字节（net.Conn 的 Read 可能只给一部分）
func readFull(conn net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := conn.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
		if n == 0 {
			return total, fmt.Errorf("连接已关闭")
		}
	}
	return total, nil
}

// PortServerListening 5037 还有没有进程在监听（只查端口，不查路径 ——
// 自愈等待循环里要连着调，每次都查路径太浪费）。
func PortServerListening() bool {
	pid, ok := portOwnerPID()
	return ok && pid > 0
}

// PortServerOwner 查 5037 占用者的进程号与它加载的可执行文件路径 ——
// 用来判断僵死的是不是**我们自己**的 server。
//
// ⚠️ 只在确诊僵死之后才跑，平时零开销。
// 返回 ok=false = 查不到（netstat 失败 / 拿不到路径）。调用方按「别人的」处理 ——
// 出长文案，因为长文案里的命令是通用的，什么情况都能解决。
func PortServerOwner() (pid int, path string, ok bool) {
	pid, found := portOwnerPID()
	if !found || pid <= 0 {
		return 0, "", false
	}
	p := processImagePath(pid)
	if p == "" {
		return pid, "", false
	}
	return pid, p, true
}

// portOwnerPID 从 netstat 里找出**正在监听** 5037 的进程号。
//
// netstat -ano 的输出形如：
//
//	TCP    127.0.0.1:5037    0.0.0.0:0    LISTENING    12345
//
// 只认 LISTENING 那一条（别的状态是已建立的连接，不是占用者）。
func portOwnerPID() (int, bool) {
	out, err := runCmd(timeoutNetstat, "netstat", "-ano")
	if err != nil {
		return 0, false
	}
	want := ":" + strconv.Itoa(ServerPort)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, want) {
			continue
		}
		fields := strings.Fields(line)
		// 至少要有：协议 本地地址 外部地址 状态 进程号
		if len(fields) < 5 {
			continue
		}
		if !strings.EqualFold(fields[3], "LISTENING") {
			continue
		}
		// 本地地址必须正好以 :5037 结尾（别把 15037 之类的误认进来）
		if !strings.HasSuffix(fields[1], want) {
			continue
		}
		pid, err := strconv.Atoi(fields[len(fields)-1])
		if err != nil || pid <= 0 {
			continue
		}
		return pid, true
	}
	return 0, false
}

// processImagePath 查某个进程加载的可执行文件完整路径。
//
// 用 PowerShell 的 (Get-Process -Id N).Path —— 能拿到完整路径，
// 这是判断「是不是我们自己的 adb」的唯一可靠依据（不能只看进程名，
// Android Studio 的 adb 进程名一模一样）。
func processImagePath(pid int) string {
	ps := fmt.Sprintf("(Get-Process -Id %d -ErrorAction SilentlyContinue).Path", pid)
	out, err := runCmd(timeoutPowerShell, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// KillProcess 强杀一个进程（自愈用：按进程号杀，不依赖命令行文本）。
func KillProcess(pid int) bool {
	_, err := runCmd(timeoutTaskkill, "taskkill", "/F", "/PID", strconv.Itoa(pid))
	return err == nil
}
