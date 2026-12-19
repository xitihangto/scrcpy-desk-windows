# HANDOFF：Windows 版交接说明

> 写于 2026-12-05，由 macOS 上的 DSH 会话完成。
> 当时环境：Mac（M4）→ 虚拟机里跑 Windows，中间隔了「宿主 → 虚拟机 → USB 直通 → 音频虚拟化」好几层，
> 验证成本极高。**建议在真实 Windows 机器上接手**，很多现象会自然消失。

---

## 零、最高优先级原则：Windows 界面必须按系统 DPI 自适配

> 用户 2026-12-05 定，**优先级仅次于「投屏期间保护投屏链路」（只读状态观察照常，主动操作跳过）**。

Windows 上任何"界面尺寸/位置/字号"的判断，**都必须在运行时读取系统设置再计算**，
不能写死物理像素。理由：Windows 的缩放比例可能是 100% / 125% / 150% / 200% / 300%
（未激活的系统还会把它锁死在某个值），写死就会出现"窗口小到没法用"或"大到溢出屏幕"。

必须做到：

| 项 | 做法 |
|---|---|
| **初始窗口大小** | 逻辑尺寸 × `GetDpiForSystem()/96`，再用 `SPI_GETWORKAREA` 限制在 92% 以内，并设下限（640×480） |
| **窗口/任务栏图标** | 按 `GetDpiForWindow()` 的 16*dpi/96、32*dpi/96 显式取图，**不要用 `LR_DEFAULTSIZE`** |
| **清单** | `dpiAwareness = per-monitor v2`（`winres/winres.json`），否则整个窗口位图被拉伸、字发糊 |
| **界面布局** | 前端用 CSS 逻辑像素（WebView2 自己处理缩放），不要用 JS 去读物理分辨率算宽度 |

反例（都真实踩过）：

- 写死 `1010×760` 物理像素 → 300% 缩放下等于 337×253，窗口小得必须手动拉大
- 用 `LR_DEFAULTSIZE` 取图标 → 高 DPI 下取到 32px 再被放大，看着像糊的 16×16
- 没有 manifest → 字体整体发糊

**新加任何跟窗口尺寸/图标/坐标相关的功能，先过一遍这张表。**

---

## 一、这个项目是什么

Scrcpy Desk 的 Windows 版：给 [scrcpy](https://github.com/Genymobile/scrcpy) 套一层图形界面，
把「插线读 IP → 切无线 → 调画质 → 投屏」这套命令包成点击操作。

- 界面：HTML/CSS/JS，跑在系统 WebView2 里（Chromium 内核）
- 后端：纯 Go（**无 cgo**），WebView 用 `github.com/jchv/go-webview2`
- 投屏：调用官方 `scrcpy.exe`，画面仍是 scrcpy 自己的原生窗口
- 设计基准：**1:1 复刻 macOS 版**（配色/圆角/间距/字号，见 §五）

macOS 版在 `../ScrcpyDesk/`（SwiftUI），当前已发版 v1.2.2（win 已发版 v0.6.2；两端本地另有未发版提交），所有产品规则都从那边继承。

---

## 二、当前状态（2026-12-05 接手时快照）

> ⚠️ 本节是 2026-12-05 的状态记录；最新状态见 `START-HERE.md` §二。

### 能用的

| 功能 | 验证情况 |
|---|---|
| 启动（无控制台黑框、任务栏图标正确） | ✅ ARM Windows（para / UTM 都试过） |
| 界面渲染（四张渐变卡片、分组、参数、日志） | ✅ |
| 设备识别（品牌 / 市场名 / SN / Android 版本） | ✅ |
| 插线自动探测 IP → `adb tcpip 5555` → 切无线 | ✅ UTM 下通过 |
| 无线投屏（启动/停止/参数生效） | ✅ |
| 退出清理（投屏进程 + adb server） | ✅ |
| x64 包 | ✅ 用户实测通过 |

### 明确未解决

| 问题 | 现象 | 判断 |
|---|---|---|
| ~~投屏没有声音~~ | **已结案，不是 bug** | 原因是 **手机媒体音量被调到最低**（压测时静音挂机忘了调回）。scrcpy 的 `--audio-source=output` 抓的是设备输出端混音，已经过音量衰减，所以抓到的是静音。**排查音频时第一步永远是看手机媒体音量。** |
| USB 直通不稳 | para/UTM 里插线有时能接管有时不能 | 环境问题，非本程序；真机不会有 |
| 字体清晰度 | UTM 下模糊，para 下清晰 | 环境问题，已解决 |
| 系统缩放改不了 | Windows 设置里的缩放比例是灰的 | **Windows 未激活** 导致，不是我们的问题；应用必须自己按 DPI 适配（见 §六.9） |

**接手第一步就测音频**：真机上跑一次，如果直接有声，说明就是虚拟机虚拟声卡的锅，代码不用改。

---

## 三、代码结构与构建

```
ScrcpyDesk-Windows/
├── main.go                  # 窗口创建、Bind、SetHtml、退出 hook
├── model.go                 # 状态机 + 快照（发给前端的状态 JSON）
├── actions.go               # 连接/探测/扫描/投屏/退出清理等动作
├── platform_windows.go      # Win32：设置窗口图标（按 DPI 取图）
├── platform_other.go        # 非 Windows 占位（只为让 go vet 过得去）
├── internal/
│   ├── adb/adb.go           # adb 调用：devices / getprop / shell / tcpip / connect / PnP 诊断
│   ├── netprobe/netprobe.go # 网卡枚举（排除虚拟网卡）+ /24 扫描
│   ├── scrcpy/scrcpy.go     # scrcpy 子进程 + 日志流
│   └── store/store.go       # %APPDATA%\ScrcpyDesk 下的设置/记录/缓存/日志
├── ui/                      # index.html + app.css + app.js（go:embed）
├── winres/                  # go-winres 清单与图标源（DPI 声明在这里）
├── Resources/               # 构建素材（不进发布包）：icon.ico（exe 窗口图标）、icon.png（投屏图标源）
├── scripts/
│   ├── fetch-scrcpy.sh      # 下载官方 scrcpy win64 到 vendor-bin/
│   └── build.sh             # 交叉编译 amd64 + arm64 并打包 zip
└── docs/
    ├── TEST.md              # 逐项测试清单
    ├── STATUS.md            # 测试进展与环境问题台账
    └── ui-preview.png       # 界面预览
```

### 在 macOS 上构建（无 cgo，不需要 mingw）

```bash
scripts/fetch-scrcpy.sh        # 首次：拉官方 scrcpy win64 到 vendor-bin/
scripts/build.sh 0.6.2         # 产出 dist/ScrcpyDesk-Windows-{amd64,arm64}.zip
```

需要 `go-winres`（改了 `winres/` 里的图标或清单后要重新生成 syso）：

```bash
go install github.com/tc-hib/go-winres@latest
~/go/bin/go-winres make --in winres/winres.json --arch amd64,arm64 --out rsrc
```

### 在 Windows 上构建（接手后推荐）

```powershell
go build -trimpath -ldflags "-s -w -H=windowsgui" -o dist\ScrcpyDesk.exe .
```

`-H=windowsgui` 必须有，否则会带一个控制台黑框。

---

## 四、必须遵守的规则（都是踩坑换来的）

1. **投屏运行期间只保留只读状态观察**：状态轮询 / presence 两拍确认照常；会破坏投屏链路的主动操作
   （端口探测 + `adb disconnect`、自动重连、`adb tcpip`、扫描）投屏中一律跳过。
   违反会出现「投屏看着看着自己断」。
2. **Wi-Fi 优先、USB 兜底**：只要无线在线就走无线；`active` 不能残留成 USB 串号。
3. **虚拟网卡一律不扫**：Hyper-V / WSL / Tailscale / ZeroTier / VirtualBox / VMware / WireGuard 全排除。
   判断依据是网卡身份，**不是网段**。`--allow-virtual-nic` 仅供虚拟机内测试。
4. **有线投屏必须「传照片/传文件」**，不要「仅充电」（实测 5 分钟内必断）。
5. **手动停止 ≠ 意外中断**：scrcpy 被 Kill 时退出码是 1，要用 `stopReq` 标记区分。
6. **日志每条带时间戳**，文件超过 512KB 裁到末尾 128KB。

---

## 五、界面复刻要点

| 元素 | 值 |
|---|---|
| 卡片渐变 | Teal `#1A6C7A→#43CDC4`、Purple `#6B2F89→#6569DC`、Green `#1C7A34→#54CD6B`、Pink `#9E1831→#FF4F66` |
| 圆角 | 卡片 12.5 / 分组 11 / 启动按钮 9.5 / 分组按钮 8 / 胶囊 6 |
| 功能色 | accent `rgb(92,107,242)`、ok `rgb(43,173,112)`、warn `rgb(235,153,51)`、bad `rgb(222,82,87)` |
| 字号 | 标题 13 / 正文 12 / 次要 11 / 日志 10.5 |
| 左栏 | 250px，卡片内边距 10~11px；「关于」卡片 flex 撑满剩余高度 |
| 字体 | `"Segoe UI", "Microsoft YaHei UI"` |

界面预览：`docs/ui-preview-v0.6.0.png`（用无头 Chrome 渲染同名页面得到，与 WebView2 同内核）。

---

## 六、关键技术坑（别再踩一次）

1. **`Bind` 必须早于 `SetHtml`**
   go-webview2 的绑定是通过 `AddScriptToExecuteOnDocumentCreated` 注入的，只对之后加载的页面生效。
   顺序反了页面里就没有 `window.host`，前端会以为自己在浏览器里，界面全空。

2. **JS 内联要转义 `</`**
   模板字符串里有 `</div>`，直接内联会被 HTML 解析器当成 `</script>` 截断。
   当前做法：`strings.ReplaceAll(js, "</", "<\\/")`。

3. **前端不要只依赖后端推送**
   现在是「首屏主动拉 `snapshot`」+「每 2 秒轮询兜底」，推送只是加速。

4. **`HideWindow` 会连投屏窗口一起隐藏**
   `scrcpy.exe` 是控制台子系统，用 `CREATE_NO_WINDOW` 即可不弹黑框；
   `STARTF_USESHOWWINDOW=SW_HIDE` 会把它创建的第一个窗口（投屏窗口）也藏起来。

5. **`adb shell getprop <key>` 只输出值**
   要按 `[key]: [value]` 解析就必须不带参数地读全量，否则全空。

6. **图标要声明 DPI 感知**
   没有 manifest 的 exe 会被 Windows 当 DPI-unaware，125%/150% 缩放下整体位图拉伸 → 字体发糊。
   已在 `winres/winres.json` 声明 `per-monitor v2`，并按 `GetDpiForWindow` 取图标尺寸。

7. **Windows 图标不需要 80% 安全区**
   macOS 那套 824/1024 留白在 Windows 上会显得小一圈，现在用 100% 铺满的图。

8. **初始窗口尺寸必须按 DPI 换算**
   `CreateWindowEx` 收的是**物理像素**。写死 `1010×760` 时：
   100% 缩放下等于 1010×760（正常），300% 缩放下只等于 337×253（小到没法用）。

   **具体会惨到什么程度（300% 缩放的实例）**：

   ```
   窗口物理尺寸固定 1010×760
   系统 300% 缩放 → 窗口能表达的逻辑空间 = 1010/3 × 760/3 = 337×253
   而内容需要 1010×760 的逻辑空间才装得下
   → 可见比例 = (1/3) × (1/3) = 1/9
   → 屏幕上只剩"左上角一小块"，其余全在窗口外
   ```

   现在用 `GetDpiForSystem()` 取缩放比换算（300% 时传 3030×2280 物理像素
   = 1010×760 逻辑），并用 `SPI_GETWORKAREA` 限制在 92% 以内、下限 640×480。

   > **为什么这个 bug 藏得久**：100% 缩放下恰好正常（物理=逻辑），
   > 125%/150% 只是"看着偏小、怪但能用"，**只有 300% 会炸成 1/9**。
   > 在本机 100% 环境下开发完全看不出来，一进 para（默认 300%）就暴露。
   > 补充：Windows 未激活时，系统设置里的"缩放比例"是灰的、改不了。这不是故障，
   > 正是**应用必须自己适配 DPI** 的理由——不要指望用户去改系统缩放。

9. **adb 退出清理**
   `kill-server` 之后用 `tasklist` 快查，只有确实残留才拉 PowerShell 按路径杀
   （无脑调 PowerShell 会让关窗口要等 5 秒）。

---

## 六·五、当前策略（2026-12-14 更新）

**「只修不增」的冻结已解除** —— 用户已在真实 Windows 机器上接手并持续验证，
功能与 macOS 版逐条对齐（健康探测与自愈、固定行序、身份固化、纯 USB 掉线后 WiFi 复活等）。

仍然成立的两条：

- **只在真实 Windows 上验证**；虚拟机里的现象先记为环境问题，不写代码去适配。
- **macOS 是基准**：发现 mac 有疑点只报告、不擅自动；win 跟着 mac 的结论走。

## 七、接手后建议的下一步

1. **在真机上跑一次 `dist/ScrcpyDesk-Windows-amd64.zip`**，主要确认 USB 直连与声音
2. 声音问题已知结论：先看**手机媒体音量**（见 §二），不要一上来怀疑 SDL/声卡
3. 补齐功能：多设备场景、扫描在「已连接」状态下的行为、托盘/最小化（未做）
4. 排版与仓库：本地 git 尚无远端，**按用户要求先不建 GitHub 仓库**，等确认可用后再建
5. 版本号现在是 `0.6.2`（macOS 版是 `1.2.2`），界面里的「关于」卡片也是这个值

---

## 八、git 与仓库

```
私有仓库：https://github.com/xitihangto/scrcpy-desk-windows
分支：main
```

- **私有**，用于多台机器之间同步代码（避免 U 盘来回拷）
- **日志位置分渠道**：`dev` 构建（`scripts/build.sh` 默认）把日志写到**桌面**
  `ScrcpyDesk-测试日志.log`，方便测试拖取；`release` 构建用 `%APPDATA%\ScrcpyDesk\last.log`。
  渠道由 `-X main.buildChannel=dev|release` 注入，默认 dev。
- `dist/` 与 `vendor-bin/` 已 gitignore：产物和 scrcpy 二进制不进仓库，
  新机器用 `scripts/fetch-scrcpy.sh` 或 `scripts/setup.ps1` 重新拉
- 接手步骤见 [docs/SETUP.md](docs/SETUP.md)
- **公开发布前请先与用户确认**：用户要求"初始公开版本必须是验证过可用的状态"，
  现在这个仓库是私有的工作区，不代表可以直接开源

---

## 九、一句话总结

**功能是通的，界面是像的，剩下的是「虚拟机夹层」制造的假 bug。**
换到真机上，大概率只剩「音频能不能直接响」一个待验证点。