// Package netprobe 负责"只扫真实局域网"这一层。
//
// 规则来自 macOS 版的教训（2026-12-05 定）：
//   - 判断依据是"这块网卡本身是不是虚拟的"，绝不用网段判断
//   - 虚拟网卡一律排除，即使它是主网卡
//   - 169.254/16（链路本地）与 100.64/10（CGNAT / Tailscale）永远不算局域网
//   - 调试开关 AllowVirtual（--allow-virtual-nic）只为"在虚拟机里验证"存在，
//     正式使用不能带
package netprobe

import (
	"net"
	"strings"
	"sync"
	"time"
)

// AllowVirtual 仅调试：放行虚拟网卡（虚拟机里客户机网卡本身就是虚拟的）
var AllowVirtual bool

// BypassAllFilters 实验模式：放行所有网卡/网段过滤，仅保留僵尸网段判定。
// 用于复现"VPN 隧道把整段 IP 都当端口开放"的极端网络。正式使用必须为 false。
var BypassAllFilters bool

// virtualNameHints 是已知虚拟网卡的名字/描述片段（Windows 上叫法，macOS 上也兼容）
var virtualNameHints = []string{
	"vethernet",  // Hyper-V / WSL
	"tailscale",  // Tailscale
	"zerotier",   // ZeroTier
	"virtualbox", // VirtualBox host-only
	"vmnet",      // VMware
	"vmware",
	"wireguard",   // WireGuard
	"tap-windows", // OpenVPN TAP
	"openvpn",
	"wintun",
	"loopback", // 回环
	"pseudo",   // 伪接口
	"npcap",    // 抓包驱动
	"docker",
	"wsl",
	"vpn",
}

// Iface 是一块候选网卡
type Iface struct {
	Name   string
	IP     net.IP
	Prefix string // 192.168.1
}

// Virtual 判断是否虚拟网卡
func Virtual(name string) bool {
	l := strings.ToLower(name)
	for _, h := range virtualNameHints {
		if strings.Contains(l, h) {
			return true
		}
	}
	return false
}

// LocalIPv4s 列出可作为局域网扫描入口的网卡
func LocalIPv4s() []Iface {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []Iface
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		// 点对点（VPN 隧道）直接排除（实验模式下放行）
		if !BypassAllFilters && ifc.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		isVirtual := Virtual(ifc.Name)
		if isVirtual && !AllowVirtual && !BypassAllFilters {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			ip := ipn.IP.To4()
			if !isLAN(ip) {
				continue
			}
			// 只接受 /24（实验模式下放行）
			if !BypassAllFilters {
				if ones, bits := ipn.Mask.Size(); bits != 32 || ones != 24 {
					continue
				}
			}
			out = append(out, Iface{Name: ifc.Name, IP: ip, Prefix: prefixOf(ip)})
		}
	}
	return out
}

func isLAN(ip net.IP) bool {
	if ip == nil || ip.To4() == nil {
		return false
	}
	if BypassAllFilters {
		return true
	}
	if ip[0] == 169 && ip[1] == 254 { // 链路本地
		return false
	}
	// 10.x 与 100.64/10 一律放行：公司/校园网常用 10.x，部分宽带用 100.64/10。
	// 宁可多扫一轮，也不能因为"看起来像大内网"就把真实网络整个跳过。
	return ip[0] == 10 ||
		(ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127) ||
		(ip[0] == 192 && ip[1] == 168) ||
		(ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31)
}

func prefixOf(ip net.IP) string {
	return ip.String()[:strings.LastIndex(ip.String(), ".")]
}

// Skipped 返回被跳过的虚拟网卡名（用于日志，让用户知道为什么没扫）
func Skipped() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		if Virtual(ifc.Name) && !AllowVirtual && !BypassAllFilters {
			if addrs, err := ifc.Addrs(); err == nil && len(addrs) > 0 {
				out = append(out, ifc.Name)
			}
		}
	}
	return out
}

// ScanResult 是一次扫描命中的地址
type ScanResult struct {
	IP string
}

// Scan 扫一个 /24（先快扫再补扫），progress 回调 (已扫, 总数)
// Scan 只扫一轮（超时 1.5s，兼顾锁屏/省电时首包慢）。
// progress(done, total, hits)：done 已扫数、total 总数、hits 当前已发现端口数。
// ScanAll 把所有网段的 IP 合并成一个大列表，一次性并发扫完（与 macOS 版一致）。
// 这样 progress 回调用到的 hits 天然是"全局命中总数"，不需要按网段累加。
// 返回 每个 IP → 所属网段前缀 的映射，供僵尸网段判定按段聚合。
// OnHitIP 命中一个 IP 时回调（串行，在扫描过程中实时触发）。
// 正常构建时由 actions.go 置为 nil，不影响任何行为。
var OnHitIP func(ip string)

func ScanAll(prefixes []string, port int, progress func(done, total, hits int)) map[string]string {
	hosts := make([]string, 0, 254*len(prefixes))
	prefixOfIP := make(map[string]string, cap(hosts))
	for _, p := range prefixes {
		for i := 1; i <= 254; i++ {
			ip := p + "." + itoa(i)
			hosts = append(hosts, ip)
			prefixOfIP[ip] = p
		}
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		hits = make(map[string]string, 64)
		done int
	)
	// 全部一起并发（不分批，与 macOS 一致）：信号量容量 = 地址总数，等于不限制。
	sem := make(chan struct{}, len(hosts))
	slowStep := demoSlowPerHost(len(hosts))
	if slowStep > 0 {
		debugf("[调试] 慢扫描：目标 %.1fs / %d 个地址 → 每个 %.1fms", slowScanTargetSecForLog(), len(hosts), float64(slowStep.Microseconds())/1000)
	}
	for _, h := range hosts {
		// 【DEMO 专用·用完删除】串行 + 每地址固定 40ms，总耗时约 254×40ms ≈ 10 秒。
		// 顺序与真实扫描一致（前面的地址先扫到），只是整体变慢。
		demoSlow(slowStep)
		wg.Add(1)
		sem <- struct{}{}
		go func(ip string) {
			defer wg.Done()
			defer func() { <-sem }()
			t0 := time.Now()
			ok := portOpen(ip, port, 600*time.Millisecond)
			cost := time.Since(t0)
			if ok {
				debugf("[扫描命中] %s:%d 耗时%.0fms（仅TCP可达，未验证）", ip, port, float64(cost.Milliseconds()))
				if OnHitIP != nil {
					OnHitIP(ip) // 【DEMO】实时回调
				}
			}
			mu.Lock()
			done++
			d := done
			if ok {
				hits[ip] = prefixOfIP[ip]
			}
			n := len(hits)
			mu.Unlock()
			if progress != nil && (d%16 == 0 || ok) {
				progress(d, len(hosts), n)
			}
		}(h)
	}
	wg.Wait()
	if progress != nil {
		progress(len(hosts), len(hosts), len(hits))
	}
	return hits
}

// ScanOnly 只做 TCP 探测、返回命中的 IP 列表，**不做任何识别**。
// 给"僵尸网段判定"用：先拿到整段命中数，再决定要不要逐个 adb connect。
func ScanOnly(prefix string, port int, progress func(done, total, hits int)) []string {
	hosts := make([]string, 0, 254)
	for i := 1; i <= 254; i++ {
		hosts = append(hosts, prefix+"."+itoa(i))
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		hits []string
		done int
	)
	// 全部一起并发（不分批，与 macOS 一致）：信号量容量 = 地址总数，等于不限制。
	sem := make(chan struct{}, len(hosts))
	slowStep := demoSlowPerHost(len(hosts))
	for _, h := range hosts {
		// 【调试】串行 + 每地址固定延迟（由目标秒数算出），整体变慢但顺序与真实一致
		demoSlow(slowStep)
		wg.Add(1)
		sem <- struct{}{}
		go func(ip string) {
			defer wg.Done()
			defer func() { <-sem }()
			t0 := time.Now()
			ok := portOpen(ip, port, 600*time.Millisecond)
			cost := time.Since(t0)
			if ok {
				debugf("[扫描命中] %s:%d 耗时%.0fms（仅TCP可达，未验证）", ip, port, float64(cost.Milliseconds()))
				if OnHitIP != nil {
					OnHitIP(ip) // 【DEMO】实时回调
				}
			}
			mu.Lock()
			done++
			d := done
			if ok {
				hits = append(hits, ip)
			}
			n := len(hits)
			mu.Unlock()
			if progress != nil && d%16 == 0 {
				progress(d, len(hosts), n)
			}
		}(h)
	}
	wg.Wait()
	if progress != nil {
		progress(len(hosts), len(hosts), len(hits))
	}
	return hits
}

// ZombieThreshold 一个 /24 里命中超过这个数，判定为异常网段（VPN 隧道 / 防火墙全端口回 SYN-ACK）
const ZombieThreshold = 200

// Debugf 由上层注入，用来把扫描细节写进 debug.log（nil 时不写）
var Debugf func(format string, args ...any)

func debugf(format string, args ...any) {
	if Debugf != nil {
		Debugf(format, args...)
	}
}

func Scan(prefix string, port int, progress func(done, total, hits int, newIP string)) []ScanResult {
	hosts := make([]string, 0, 254)
	for i := 1; i <= 254; i++ {
		hosts = append(hosts, prefix+"."+itoa(i))
	}
	return scanRound(hosts, port, 600*time.Millisecond, progress)
}

func scanRound(hosts []string, port int, timeout time.Duration, progress func(int, int, int, string)) []ScanResult {
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results []ScanResult
		done    int
	)
	// 全部一起并发（不分批，与 macOS 一致）：信号量容量 = 地址总数，等于不限制。
	sem := make(chan struct{}, len(hosts))
	slowStep := demoSlowPerHost(len(hosts))
	for _, h := range hosts {
		// 【调试】串行 + 每地址固定延迟（由目标秒数算出），整体变慢但顺序与真实一致
		demoSlow(slowStep)
		wg.Add(1)
		sem <- struct{}{}
		go func(ip string) {
			defer wg.Done()
			defer func() { <-sem }()
			ok := portOpen(ip, port, timeout)
			mu.Lock()
			done++
			d := done
			if ok {
				results = append(results, ScanResult{IP: ip})
			}
			n := len(results)
			mu.Unlock()
			if progress != nil && (d%16 == 0 || ok) {
				newIP := ""
				if ok {
					newIP = ip
				}
				progress(d, len(hosts), n, newIP)
			}
		}(h)
	}
	wg.Wait()
	if progress != nil {
		progress(len(hosts), len(hosts), len(results), "")
	}
	return results
}

// PortOpen 供外部（掉线快速探测）调用：单次 TCP 探测某 IP:端口是否可达
func PortOpen(ip string, port int, timeout time.Duration) bool {
	return portOpen(ip, port, timeout)
}

func portOpen(ip string, port int, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, itoa(port)), timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [4]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}
