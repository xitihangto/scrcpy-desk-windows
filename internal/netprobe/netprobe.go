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
		// 点对点（VPN 隧道）直接排除
		if ifc.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		isVirtual := Virtual(ifc.Name)
		if isVirtual && !AllowVirtual {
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
			out = append(out, Iface{Name: ifc.Name, IP: ip, Prefix: prefixOf(ip)})
		}
	}
	return out
}

func isLAN(ip net.IP) bool {
	if ip == nil || ip.To4() == nil {
		return false
	}
	if ip[0] == 169 && ip[1] == 254 { // 链路本地
		return false
	}
	if ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127 { // CGNAT / Tailscale
		return false
	}
	return ip[0] == 10 || (ip[0] == 192 && ip[1] == 168) || (ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31)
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
		if Virtual(ifc.Name) && !AllowVirtual {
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
func Scan(prefix string, port int, progress func(done, total, hits int, newIP string)) []ScanResult {
	hosts := make([]string, 0, 254)
	for i := 1; i <= 254; i++ {
		hosts = append(hosts, prefix+"."+itoa(i))
	}
	return scanRound(hosts, port, 300*time.Millisecond, progress)
}

func scanRound(hosts []string, port int, timeout time.Duration, progress func(int, int, int, string)) []ScanResult {
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results []ScanResult
		done    int
	)
	sem := make(chan struct{}, 64)
	for _, h := range hosts {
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
