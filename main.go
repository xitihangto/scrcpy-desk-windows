//go:build windows

package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	webview2 "github.com/jchv/go-webview2"
	"scrcpydesk/internal/netprobe"
	"scrcpydesk/internal/store"
)

//go:embed ui
var uiFS embed.FS

// buildChannel 由构建脚本注入：
//
//	dev（默认）→ 日志放桌面，方便测试时直接拖取
//	release      → 日志放 %APPDATA%\ScrcpyDesk\
var buildChannel = "dev"

// buildStamp 由构建脚本用 -ldflags "-X main.buildStamp=..." 注入，
// 启动时写进 debug.log —— 一眼就能确认跑的是不是刚编出来的那个 exe。
var buildStamp = "dev"

func main() {
	debug := flag.Bool("debug", false, "打开 WebView2 调试（右键菜单 / devtools）")
	serve := flag.Bool("serve", false, "不建窗口，改用本地 HTTP + 默认浏览器（WebView2 缺失时的兜底）")
	allowVirtual := flag.Bool("allow-virtual-nic", false, "仅调试：放行虚拟网卡（虚拟机内测试用，正式使用不要带）")
	bypassAll := flag.Bool("bypass-all-filters", false, "仅调试：放行全部网卡/网段过滤，保留僵尸网段判定（实验用）")
	slowScan := flag.Float64("slow-scan", 0, "仅调试：把整段扫描拖到约 N 秒（如 --slow-scan=6），便于肉眼观察时序")
	fakeUSB := flag.Bool("fake-usb-six", false, "仅验证：扫描阶段额外注入 6 台假 USB 设备（与 macOS 同名同用法），正式使用不要带")
	flag.Parse()

	// 单实例：与 macOS 对齐（macOS 从 Finder/open 打开 app 只会激活已有实例）。
	// 已有实例在跑时，把它的窗口提到前台并退出本进程，
	// 避免两个实例抢同一个 adb server / 同一份 records 状态。
	if !ensureSingleInstance() {
		return
	}

	netprobe.AllowVirtual = *allowVirtual
	netprobe.BypassAllFilters = *bypassAll
	netprobe.SlowScanSeconds = *slowScan

	html, err := readUI()
	if err != nil {
		log.Fatal(err)
	}

	st := store.Open()
	if buildChannel != "release" {
		// 测试版：日志落到 exe 同目录（= 宿主共享桌面目录），宿主可直接读
		if exe, err := os.Executable(); err == nil {
			st.SetLogDir(filepath.Dir(exe), "ScrcpyDesk-测试日志.log")
		}
	}
	model := NewModel(st, nil)
	if *fakeUSB {
		model.fakeUSBCount = 6
	}
	model.debugf("[启动] 构建版本 %s（若与刚编译的时间不符，说明跑的是旧 exe）", buildStamp)
	if *serve {
		runServe(model, html)
		return
	}

	// 初始窗口 = 1900x1372 物理
	winW, winH := scaledWindowSizeNoClamp(1900, 1372)

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     *debug,
		AutoFocus: true,
		DataPath:  filepath.Join(os.Getenv("LOCALAPPDATA"), "ScrcpyDesk", "webview"),
		WindowOptions: webview2.WindowOptions{
			Title:  "Scrcpy Desk",
			Width:  winW,
			Height: winH,
			Center: true,
		},
	})
	if w == nil {
		// WebView2 运行时缺失：退化成浏览器模式，保证还能用
		runServe(model, html)
		return
	}
	defer w.Destroy()

	// 窗口图标（和 macOS 版同一张图）
	if hwnd := w.Window(); hwnd != nil {
		setWindowIcon(hwnd, joinPath(exeDir(), "icon.ico"))
		model.setHWND(hwnd)
		// 窗口外框固定（不再按设备行数增高）；布局稳定后把当前总尺寸锁成最小尺寸，
		// 防止用户把窗口缩到比默认更小
		time.AfterFunc(800*time.Millisecond, func() {
			if w, h := windowRectPhysical(hwnd); w > 0 && h > 0 {
				setMinWindowSize(hwnd, w, h) // 用稳定后的总尺寸当最小
			}
		})
	}

	// 绑定必须早于页面加载：晚绑的话页面里的 window.host 是 undefined，
	// 前端会以为自己在普通浏览器里，从而走错分支（实测就是这个坑）
	_ = w.Bind("host", func(raw string) string {
		return model.Handle(raw)
	})

	// Go → 前端：推一份完整状态
	model.SetEmit(func(json string) {
		w.Dispatch(func() {
			w.Eval("window.__push && window.__push(" + json + ")")
		})
	})

	w.SetHtml(html)
	go model.Run()
	w.Run()

	// 窗口关掉后收尾：结束投屏进程 + 关掉 adb server（否则 adb.exe 会一直驻留后台）
	model.Shutdown()
	os.Exit(0)
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

// readUI 把嵌入的 ui 目录拼成单个 HTML（样式与脚本内联，避免 about:blank 下的路径问题）
func readUI() (string, error) {
	sub, err := fs.Sub(uiFS, "ui")
	if err != nil {
		return "", err
	}
	css, err := fs.ReadFile(sub, "app.css")
	if err != nil {
		return "", err
	}
	js, err := fs.ReadFile(sub, "app.js")
	if err != nil {
		return "", err
	}
	body, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		return "", err
	}
	// JS 里有 </div> 这类字符串，直接内联会被 HTML 解析器当成 </script> 截断，
	// 所以把 </ 统一转义成 <\/ —— 在 JS 字符串里等价，解析器却不会被骗
	jsSafe := strings.ReplaceAll(string(js), "</", "<\\/")
	page := string(body)
	page = replaceOnce(page, "<!--CSS-->", string(css))
	page = replaceOnce(page, "<!--JS-->", jsSafe)
	return page, nil
}

func replaceOnce(s, old, new string) string {
	for i := 0; i+len(old) <= len(s); i++ {
		if s[i:i+len(old)] == old {
			return s[:i] + new + s[i+len(old):]
		}
	}
	return s
}

// runServe 是兜底模式：本地 HTTP 起界面，用默认浏览器打开。
// 只监听 127.0.0.1，不需要端口转发或鉴权。
func runServe(model *Model, html string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	addr := ln.Addr().String()
	var latest = html

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(latest))
	})
	mux.HandleFunc("/host", func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, 0, 1024)
		buf := make([]byte, 1024)
		for {
			n, err := r.Body.Read(buf)
			body = append(body, buf[:n]...)
			if err != nil {
				break
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(model.Handle(string(body))))
	})
	mux.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		if !ok {
			return
		}
		ch := make(chan string, 8)
		model.SetEmit(func(s string) {
			select {
			case ch <- s:
			default:
			}
		})
		defer model.SetEmit(nil)
		for {
			select {
			case s := <-ch:
				fmt.Fprintf(w, "data: %s\n\n", s)
				flusher.Flush()
			case <-r.Context().Done():
				return
			case <-time.After(30 * time.Second):
				fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			}
		}
	})
	go http.Serve(ln, mux)
	go model.Run()

	url := "http://" + addr + "/"
	fmt.Println("Scrcpy Desk（浏览器兜底模式）:", url)
	openURL(url)
	select {}
}
