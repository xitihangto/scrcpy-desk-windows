# 环境与接手步骤

> 目标：在一台**全新机器**上，从 clone 到跑起来，尽量少踩坑。
> 项目背景与已知问题见 [HANDOFF.md](../HANDOFF.md)，测试清单见 [TEST.md](TEST.md)。

---

## 一、需要什么

| 依赖 | 版本 | 说明 |
|---|---|---|
| **Go** | **1.22+**（实测 1.27 可用） | 纯 Go 实现，**不需要 cgo / mingw / Visual Studio** |
| Git | 任意 | |
| scrcpy 的 Windows 二进制 | 5.0.1（含自带 adb 37.0.1） | 用脚本自动下载，不用手动找 |
| `go-winres` | 最新 | 只在改了图标 / 清单时需要；脚本会提示 |

**不需要**：Node.js、npm、WebView2 SDK、.NET、Python。
界面是静态 HTML/CSS/JS，通过 `go:embed` 打进二进制；WebView2 用的是系统自带运行时。

---

## 二、Windows 上接手（推荐）

```powershell
git clone <本仓库地址> ScrcpyDesk-Windows
cd ScrcpyDesk-Windows

# 1) 一次性初始化：检查 Go、装 go-winres、下载 scrcpy 二进制
powershell -ExecutionPolicy Bypass -File scripts\setup.ps1

# 2) 编译出 exe（当前架构）
powershell -ExecutionPolicy Bypass -File scripts\build-native.ps1

# 3) 运行
dist\ScrcpyDesk.exe
```

首次运行会在 `%APPDATA%\ScrcpyDesk\` 下创建：

| 文件 | 内容 |
|---|---|
| `settings.json` | 画质参数 |
| `last.log` | 运行日志（release 渠道） |

**设备信息不落盘**（型号、序列号、地址只在内存）；旧版本留下的 `device.json`、`known.json` 会在启动时被清掉。
**僵尸网段清单也不落盘**：只在内存里、仅本次运行有效，关闭 App 即释放（旧版本留下的 `zombie_prefixes.json` 启动时清掉）。

**日志位置按构建渠道区分**（`-X main.buildChannel`）：

| 渠道 | 日志路径 |
|---|---|
| `dev`（默认，`scripts/build.sh` 打的就是这个） | **桌面** `ScrcpyDesk-测试日志.log` |
| `release` | `%APPDATA%\ScrcpyDesk\last.log` |

测试版放桌面是为了方便直接拖取，不用去翻 AppData。
日志带时间戳，超过 512KB 自动裁到末尾 128KB；启动时会把两个路径都写进日志。

**出问题先看日志**，开头是环境自检（adb / scrcpy / 图标路径是否齐全）。

---

## 三、macOS / Linux 上交叉编译

```bash
scripts/fetch-scrcpy.sh          # 下载官方 scrcpy win64 到 vendor-bin/
scripts/build.sh 0.6.2           # 产出 dist/ScrcpyDesk-Windows-{amd64,arm64}.zip
```

产物目录结构（解压即用）：

```
ScrcpyDesk-Windows-amd64/
├── ScrcpyDesk.exe        主程序
├── icon.ico              应用窗口图标
└── bin/                  adb.exe / scrcpy.exe / scrcpy-server / DLL / scrcpy.png / disconnected.png
```

> ⚠️ 必须整目录使用。只拷 exe 会找不到 `bin/`，日志里会写「⚠️ 缺少 scrcpy」。

---

## 四、改图标 / 清单后要重新生成资源

```bash
go install github.com/tc-hib/go-winres@latest
~/go/bin/go-winres make --in winres/winres.json --arch amd64,arm64 --out rsrc
```

`winres/winres.json` 里声明了 **DPI 感知（per-monitor v2）**——这是字体不发糊的关键，
不要删。图标源是同目录下的 `icon{16..256}.png`。

---

## 五、开发时常用的调试手段

```powershell
# 让 Go 程序打印更多信息（默认就行，除非要查启动问题）
$env:GODEBUG=""

# 看路径是否都对（程序启动时已自动记进日志）
type "$env:APPDATA\ScrcpyDesk\last.log"
```

程序自带的调试参数：

| 参数 | 作用 |
|---|---|
| `--serve` | 不建窗口，改用本地 HTTP + 默认浏览器（WebView2 异常时的兜底） |
| `--allow-virtual-nic` | **仅调试**：放行虚拟网卡；正式使用不要带 |

需要 scrcpy 的详细日志时，临时在 `actions.go` 的启动参数里加 `-V verbose` 即可（没有做成开关）。

---

## 六、接手后的第一件事

1. 插上手机，确认手机上「USB 调试」已授权
2. 手机通知栏把 USB 用途改成 **「传照片」或「传文件」**（不要「仅充电」）
3. 跑 `dist\ScrcpyDesk.exe`，点「启动投屏」
4. 若没声音：先看**手机媒体音量**（旧问题已结案，不是程序 bug，见 HANDOFF 第二节）

---

## 七、代码地图（改哪里找哪里）

| 想改什么 | 去哪 |
|---|---|
| 窗口创建 / 绑定 / 退出 hook | `main.go` |
| 状态机、发给前端的 JSON 结构 | `model.go`（含 `deriveHint` 文案推导） |
| 连接 / 探测 / 扫描 / 投屏动作 | `actions.go` |
| adb 命令封装 | `internal/adb/adb.go` |
| 网卡过滤与局域网扫描 | `internal/netprobe/netprobe.go` |
| scrcpy 子进程与日志流 | `internal/scrcpy/scrcpy.go` |
| 设置 / 缓存 / 日志持久化 | `internal/store/store.go` |
| 界面结构与样式 | `ui/index.html`、`ui/app.css`、`ui/app.js` |
| 窗口图标（Win32） | `platform_windows.go` |

前端与后端的契约：后端每 2 秒推一份完整快照，前端也会主动 `snapshot` 拉取兜底。
**改字段名时两边都要改**（`model.go` 的 json tag ↔ `ui/app.js` 的读取处）。