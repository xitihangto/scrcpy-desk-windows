package main

import "strings"

// rowLogSnap 是设备栏「上一帧实际画出来的一行」的日志判据快照。
// 设备栏日志只认这里的前后差异，与后台 presence / pending / 握手状态完全切断。
type rowLogSnap struct {
	Key    string
	Title  string
	IsTV   bool
	Online bool
	USB    bool
	WiFi   bool
	IP     string
}

func looksLikeIPv4(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 3 {
			return false
		}
		n := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
			n = n*10 + int(c-'0')
		}
		if n > 255 {
			return false
		}
	}
	return true
}

// rowIPForLogLocked 取该行上屏无线地址对应的 IP（仅 IPv4，不带端口）。
// 优先用这一行实际显示的无线地址，显示地址退化成 SN 时再回落到总参数 LastIP。
func (m *Model) rowIPForLogLocked(row RowState) string {
	if !row.WiFi {
		return ""
	}
	if row.ShowAddr != "" {
		if ip := displayAddr(row.ShowAddr); looksLikeIPv4(ip) {
			return ip
		}
		if host, _, ok := strings.Cut(row.ShowAddr, ":"); ok && looksLikeIPv4(host) {
			return host
		}
	}
	if st := m.presence[row.Key]; st != nil && looksLikeIPv4(st.LastIP) {
		return st.LastIP
	}
	if st := m.presence[m.snOf(row.Key)]; st != nil && looksLikeIPv4(st.LastIP) {
		return st.LastIP
	}
	return ""
}

func rowWiFiConnLine(base, ip string) string {
	if ip == "" {
		return base
	}
	return base + "：IP " + ip
}

func newRowLogLine(c rowLogSnap) string {
	icon := "[[PHONE]]"
	kind := "手机/平板"
	if c.IsTV {
		icon = "[[TV]]"
		kind = "电视/盒子"
	}
	line := icon + " 列表加入已识别设备（" + kind + "）：" + c.Title
	if !c.Online {
		return line + "，当前离线"
	}
	conn := ""
	switch {
	case c.USB && c.WiFi:
		conn = "USB+Wi-Fi"
	case c.USB:
		conn = "USB"
	case c.WiFi:
		conn = "Wi-Fi"
	}
	if conn == "" {
		return line + "，当前离线"
	}
	line += "，连接方式：" + conn
	if c.WiFi && c.IP != "" {
		line += "，IP地址：" + c.IP
	}
	return line
}

// syncDeviceRowLogsLocked 在设备栏快照提交处比较「上一帧设备栏 vs 本帧设备栏」，
// 生成与设备栏同一帧输出的日志。调用方必须已持有 m.mu。
func (m *Model) syncDeviceRowLogsLocked(rows []RowState) []string {
	// 扫描 / 补满 / 识别 / 重新探测阶段：设备栏视作 0 行，只重置基线，不产生日志。
	if m.scan.Running || m.redetecting || m.progressFilling || m.scanStage == "identifying" {
		m.rowLogPrev = nil
		return nil
	}
	// 保护轮询那一帧：本轮 UI 设备栏日志静音（只消费一次；基线照更新，不补发）
	silent := m.rowLogSilentOnce
	m.rowLogSilentOnce = false

	curr := make([]rowLogSnap, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		if r.Key == "" || seen[r.Key] {
			continue
		}
		seen[r.Key] = true
		c := rowLogSnap{
			Key:    r.Key,
			Title:  r.Title,
			IsTV:   r.IsTV,
			Online: r.Online && (r.USB || r.WiFi),
			USB:    r.USB,
			WiFi:   r.WiFi,
		}
		if c.Online && c.WiFi {
			c.IP = m.rowIPForLogLocked(r)
		}
		if !c.Online {
			c.USB = false
			c.WiFi = false
		}
		curr = append(curr, c)
	}

	prevByKey := make(map[string]rowLogSnap, len(m.rowLogPrev))
	for _, p := range m.rowLogPrev {
		prevByKey[p.Key] = p
	}

	var lines []string
	for _, c := range curr {
		p, existed := prevByKey[c.Key]
		name := c.Title
		if name == "" {
			name = p.Title
		}
		if !existed {
			if line := newRowLogLine(c); line != "" {
				lines = append(lines, line)
			}
			continue
		}
		if !p.Online && !c.Online {
			continue
		}
		if p.Online && !c.Online {
			lines = append(lines, "检测到 "+name+" 已离线")
			continue
		}
		if !p.Online && c.Online {
			switch {
			case c.USB && c.WiFi:
				base := "检测到 " + name + " 已上线：USB + Wi-Fi"
				if c.IP != "" {
					base += "（IP " + c.IP + "）"
				}
				lines = append(lines, base)
			case c.USB:
				lines = append(lines, "检测到 "+name+" 的 USB 已连接")
			case c.WiFi:
				lines = append(lines, rowWiFiConnLine("检测到 "+name+" 的 Wi-Fi 已连接", c.IP))
			}
			continue
		}

		// 前后都在线：按链路集合变化归并成一条（同一帧只出一行）
		addedUSB := c.USB && !p.USB
		removedUSB := p.USB && !c.USB
		addedWifi := c.WiFi && !p.WiFi
		removedWifi := p.WiFi && !c.WiFi
		switch {
		case addedUSB && !addedWifi && !removedUSB && !removedWifi:
			lines = append(lines, "检测到 "+name+" 的 USB 已连接")
		case addedWifi && !addedUSB && !removedUSB && !removedWifi:
			lines = append(lines, rowWiFiConnLine("检测到 "+name+" 的 Wi-Fi 已连接", c.IP))
		case removedUSB && !removedWifi && !addedUSB && !addedWifi:
			lines = append(lines, "检测到 "+name+" 的 USB 已断开")
		case removedWifi && !removedUSB && !addedUSB && !addedWifi:
			lines = append(lines, "检测到 "+name+" 的 Wi-Fi 已断开")
		case removedUSB && addedWifi && !removedWifi && !addedUSB:
			lines = append(lines, rowWiFiConnLine("检测到 "+name+" 的 USB 已断开，Wi-Fi 已连接", c.IP))
		case removedWifi && addedUSB && !removedUSB && !addedWifi:
			lines = append(lines, "检测到 "+name+" 的 Wi-Fi 已断开，USB 已连接")
		}
	}
	// 正常阶段设备栏只增不减；兜底处理极端情况下整行消失（仍以离线记）。
	for _, p := range m.rowLogPrev {
		if seen[p.Key] {
			continue
		}
		if p.Online {
			lines = append(lines, "检测到 "+p.Title+" 已离线")
		}
	}

	m.rowLogPrev = curr
	if silent {
		m.debugf("[保护轮询] 本轮 UI 日志静音（差异 %d 行不输出、不补发）", len(lines))
		return nil
	}
	if len(lines) > 0 {
		m.log = append(m.log, lines...)
		if len(m.log) > 400 {
			m.log = m.log[len(m.log)-400:]
		}
	}
	return lines
}
