# Scrcpy Desk（Windows 版）

> 状态：**初步 demo**，尚未发布。界面按 macOS 版 1:1 复刻，功能正在补齐。

把 scrcpy 的日常操作（插线读 IP → 切无线 → 调画质 → 投屏）包成图形界面。
真正的投屏能力全部来自 [scrcpy](https://github.com/Genymobile/scrcpy)（Apache-2.0）。

## 接手开发

新机器从 clone 到跑起来：见 **[docs/SETUP.md](docs/SETUP.md)**（依赖、构建、目录结构、代码地图）。

```powershell
git clone <本仓库地址> ScrcpyDesk-Windows
cd ScrcpyDesk-Windows
powershell -ExecutionPolicy Bypass -File scripts\setup.ps1        # 一次性初始化
powershell -ExecutionPolicy Bypass -File scripts\build-native.ps1 # 编译
dist\run\ScrcpyDesk.exe
```

## 快速开始（在 Windows 上测）

1. 解压 `dist/ScrcpyDesk-Windows-amd64.zip`（或 `-arm64.zip`）到任意目录，**不要只复制 exe**
   —— 它依赖同目录下的 `bin\` 和 `Resources\`
2. 双击 `ScrcpyDesk.exe`
3. 插上手机（数据线），手机通知栏把 USB 用途改成 **「传照片」或「传文件」**
   （实测「仅充电」模式 5 分钟内必断，详见下方）
4. 手机弹「允许 USB 调试」→ 允许
5. app 会自动探测手机 Wi-Fi IP、切到无线，之后可以拔线

## 目录结构

```
ScrcpyDesk-Windows-amd64\
├── ScrcpyDesk.exe         主程序（Go + WebView2）
├── bin\
│   ├── adb.exe            内嵌 adb
│   ├── scrcpy.exe         内嵌 scrcpy（官方 win64 构建）
│   ├── scrcpy-server
│   └── *.dll              SDL2 / ffmpeg / libusb 等运行库
└── Resources\
    ├── icon.ico
    └── icon.png
```

## 已知差异（相对 macOS 版）

| 项 | macOS | Windows |
|---|---|---|
| 窗口图标 | 可用 `SCRCPY_ICON_PATH` 换 | **scrcpy.exe 内嵌图标，无法替换**，投屏窗口保持 scrcpy 原样 |
| 毛玻璃 | 系统材质 | CSS 近似（无真实 blur） |
| Dock 图标动画 | 不做 | 无 Dock 概念 |
| 无线调试开关 | — | 同样需要先插线一次执行 `adb tcpip 5555` |

## 设计约束（从 macOS 版踩坑得来，改代码前先看）

- **投屏期间禁碰网络**：不探测端口、不 `adb disconnect`、不重启 adb server、不 `adb tcpip`、不扫描
  —— 否则会出现"看着看着自己断"
- **虚拟网卡一律不扫**：Hyper-V / WSL / Tailscale / ZeroTier / VirtualBox / VMware / WireGuard 全部排除；
  判断依据是网卡身份，**不是网段**
- `--allow-virtual-nic` 仅供**虚拟机内测试**放行，正式使用不要带
- 有线投屏必须「传照片 / 传文件」，不要用「仅充电」
- 日志每条带时间戳，文件超过 512KB 自动裁到末尾 128KB

## 开发

```bash
scripts/fetch-scrcpy.sh      # 拉 scrcpy 官方 win64 包到 vendor-bin/
scripts/build.sh 0.1.0       # 交叉编译 amd64 + arm64，产出 dist/*.zip
```

纯 Go 实现（`github.com/jchv/go-webview2`），**不需要 mingw/cgo**，在 macOS 上直接交叉编译。

调试参数：

| 参数 | 作用 |
|---|---|
| `--debug` | 打开 WebView2 调试（右键菜单 / devtools） |
| `--serve` | 不建窗口，改用本地 HTTP + 默认浏览器（WebView2 缺失时兜底） |
| `--allow-virtual-nic` | 仅调试：放行虚拟网卡 |

## 数据存放

`%APPDATA%\ScrcpyDesk\`：`settings.json`（画质）、`device.json`（上次设备）、`known.json`（机型缓存）、`last.log`（日志）

## 许可

Apache-2.0。内嵌的 scrcpy / adb 遵循各自上游许可。
