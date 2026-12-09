// Package store 负责所有持久化：设置、上次设备、机型缓存、日志。
// 全部落在 %APPDATA%\ScrcpyDesk 下，不上传任何东西。
package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Dir 返回数据目录（%APPDATA%\ScrcpyDesk）
func Dir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	dir := filepath.Join(base, "ScrcpyDesk")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// Settings 是画质与开关参数
type Settings struct {
	MaxSize       string `json:"maxSize"` // "0"=原生
	Bitrate       string `json:"bitrate"` // 20M / 16M ...
	Codec         string `json:"codec"`   // h264 / h265
	FPS           string `json:"fps"`     // "0"=不限
	NoAudio       bool   `json:"noAudio"`
	Fullscreen    bool   `json:"fullscreen"`
	StayAwake     bool   `json:"stayAwake"`
	TurnScreenOff bool   `json:"turnScreenOff"`
}

// DefaultSettings 与 macOS 版默认值一致
func DefaultSettings() Settings {
	return Settings{
		MaxSize:   "1920",
		Bitrate:   "12M",
		Codec:     "h265",
		FPS:       "60",
		StayAwake: true,
	}
}

// BitrateOptions 分段控件用；20M 为上限（与 macOS 版一致）
var BitrateOptions = []string{"20M", "16M", "12M", "8M", "4M"}

// DeviceRecord 是"上次那台"
type DeviceRecord struct {
	IP        string `json:"ip"`
	Port      int    `json:"port"`
	SerialUSB string `json:"serial_usb"`
	Model     string `json:"model"`
	Source    string `json:"source"`
	Updated   string `json:"updated"`
}

// KnownDevice 是机型缓存（按 SN）
type KnownDevice struct {
	Serial  string `json:"serial"`
	Brand   string `json:"brand"`
	Model   string `json:"model"`
	Market  string `json:"market"`
	Android string `json:"android"`
	LastIP  string `json:"last_ip"`
}

// Store 读写上述文件
type Store struct {
	mu      sync.Mutex
	dir     string
	logFile *os.File
	logPath string // 非空时覆盖默认的 last.log 位置（测试版放桌面）
}

// Open 打开数据目录
func Open() *Store {
	return &Store{dir: Dir()}
}

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

// SetLogDir 把日志文件固定到指定目录（调试：放 exe 同目录，宿主可直接读）
func (s *Store) SetLogDir(dir, name string) {
	s.mu.Lock()
	s.logPath = filepath.Join(dir, name)
	s.mu.Unlock()
}

// UseDesktopLog 把日志文件改到桌面，方便测试时直接拖取
func (s *Store) UseDesktopLog(name string) {
	if dir := DesktopDir(); dir != "" {
		s.mu.Lock()
		s.logPath = filepath.Join(dir, name)
		s.mu.Unlock()
	}
}

// logTarget 返回当前日志文件路径
func (s *Store) logTarget() string {
	if s.logPath != "" {
		return s.logPath
	}
	return s.path("last.log")
}

// DesktopDir 返回桌面目录；OneDrive 重定向的也能认
func DesktopDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	candidates := []string{
		filepath.Join(home, "Desktop"),
		filepath.Join(home, "OneDrive", "Desktop"),
		filepath.Join(home, "OneDrive", "桌面"),
		filepath.Join(home, "桌面"),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}

// LoadSettings 读设置，缺失时返回默认值，并做一次取值收敛
func (s *Store) LoadSettings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := DefaultSettings()
	if data, err := os.ReadFile(s.path("settings.json")); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	// 码率上限收敛：老配置里可能有 100M
	if !contains(BitrateOptions, st.Bitrate) {
		st.Bitrate = "12M"
	}
	return st
}

// SaveSettings 写设置
func (s *Store) SaveSettings(st Settings) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(s.path("settings.json"), st)
}

// LoadRecord 读上次设备
func (s *Store) LoadRecord() *DeviceRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rec DeviceRecord
	data, err := os.ReadFile(s.path("device.json"))
	if err != nil {
		return nil
	}
	if json.Unmarshal(data, &rec) != nil || rec.IP == "" {
		return nil
	}
	if rec.Port == 0 {
		rec.Port = 5555
	}
	return &rec
}

// SaveRecord 写上次设备
func (s *Store) SaveRecord(rec DeviceRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec.Updated = time.Now().Format("2006-01-02 15:04:05")
	writeJSON(s.path("device.json"), rec)
}

// LoadKnown 读机型缓存
func (s *Store) LoadKnown() map[string]KnownDevice {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]KnownDevice{}
	data, err := os.ReadFile(s.path("known.json"))
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

// SaveKnown 写机型缓存
func (s *Store) SaveKnown(m map[string]KnownDevice) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(s.path("known.json"), m)
}

// Reset 清空所有数据（对应「重置 App」）
// ClearLog 删日志文件并清空（重置用）
func (s *Store) ClearLog() {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = os.Remove(s.logTarget())
}

// ClearRecord 只删设备记录和机型缓存（保留设置与日志）。
// 用于"初始化 = 重置"：记录文件只在多设备选择时才需要。
func (s *Store) ClearRecord() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range []string{"device.json", "known.json"} {
		_ = os.Remove(s.path(n))
	}
}

func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range []string{"settings.json", "device.json", "known.json"} {
		_ = os.Remove(s.path(n))
	}
}

// Log 追加一行日志到 last.log，超过 512KB 时裁到末尾 128KB
func (s *Store) Log(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.logTarget()
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString("[" + time.Now().Format("15:04:05") + "] " + line + "\n")
	trimLog(p)
}

// LogPath 给"打开日志"用
func (s *Store) LogPath() string {
	if s.logPath != "" {
		return s.logPath
	}
	return s.path("last.log")
}

func trimLog(p string) {
	info, err := os.Stat(p)
	if err != nil || info.Size() <= 512*1024 {
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return
	}
	tail := data
	if len(data) > 128*1024 {
		tail = data[len(data)-128*1024:]
	}
	if i := indexByte(tail, '\n'); i >= 0 && i+1 < len(tail) {
		tail = tail[i+1:]
	}
	_ = os.WriteFile(p, tail, 0o644)
}

func indexByte(b []byte, c byte) int {
	for i := range b {
		if b[i] == c {
			return i
		}
	}
	return -1
}

func writeJSON(path string, v any) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
