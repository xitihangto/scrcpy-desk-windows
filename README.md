# Scrcpy Desk（Windows 版）

> 状态：**可用的初步版本**。界面按 macOS 版 1:1 复刻，核心功能已验证通过，后续持续打磨。

把 scrcpy 的日常操作（插线读 IP → 切无线 → 调画质 → 投屏）包成图形界面。
真正的投屏能力全部来自 [scrcpy](https://github.com/Genymobile/scrcpy)（Apache-2.0）。

![Scrcpy Desk 主界面](docs/ui-preview-v0.6.0.png)

## 接手开发

**先读 [START-HERE.md](START-HERE.md)**（给接手者/Agent 的第一封信），
再按需深入 [docs/SETUP.md](docs/SETUP.md)（依赖、构建、目录结构、代码地图）与
[HANDOFF.md](HANDOFF.md)（完整交接）。

```powershell
git clone https://github.com/xitihangto/scrcpy-desk-windows.git ScrcpyDesk-Windows
cd ScrcpyDesk-Windows
powershell -ExecutionPolicy Bypass -File scripts\setup.ps1        # 一次性初始化
powershell -ExecutionPolicy Bypass -File scripts\build-native.ps1 # 编译
dist\run\ScrcpyDesk.exe
```


> [!IMPORTANT]
> ## ⚠️ 建议尽量别开 VPN（尤其是「全局代理 / TUN 模式」类的 VPN）
>
> **很多 VPN（如闪连、Clash、Surge 的 TUN 模式等）会劫持整个局域网网段**——
> 对网段里**每一个不存在**的 IP 都回 SYN-ACK，伪装成"端口全开"。
>
> 表现就是：**扫描时明明没几台设备，却显示几十上百台"僵尸设备"**，
> 或者**你自己的设备反而扫不到 / 连不上**。
>
> **所以建议：扫描 / 投屏期间尽量别开 VPN。**
>
> **如果一定要开，也没关系——只要你自己测一下：开着 VPN 时局域网扫描和投屏都正常，
> 那就可以继续用。**
>
> ### 👉 如果开着确实影响了（扫不到设备、连不上、投屏断），那就只能先关掉 VPN 再投屏。
>
> 本程序已内置僵尸网段拦截（一个 /24 里命中超过 200 个就整段丢弃）做兜底，
> 但这只是补救，不能替代"自己测一下是否受影响"。
> 僵尸网段清单**只在本次运行内存里有效，关闭 App 即释放**（不落盘）：万一开着 VPN 时
> 误判了真实网段，关掉 VPN 并重启 App 就能恢复扫描，不会被永久跳过。
> 若真实局域网整段被僵尸命中，App 会弹出提示：可点「使用USB」仅本次运行改用纯 USB 模式（关闭所有 WiFi
> 相关的功能、只保留 USB 设备；重启 App 恢复 WiFi），或点「关闭程序」正常退出；关掉 VPN 后重新打开即可恢复。

## ⚠️ 重要：首次使用前装手机驱动

Windows 默认会给手机接口装一个微软通用驱动（`WinUsb Device`），
多数情况下 **adb 无法通过它识别设备**：
表现：资源管理器能看到手机，但程序里「当前没有 USB 设备」。

> **关于华为手机**：Windows 11 专业版自带驱动仅在 USB 用途为「仅充电」时可识别；
> 改为「传照片」或「传文件」后无法识别，需要安装华为手机助手 HiSuite 驱动。
> 本程序正常使用要求 USB 用途为「传照片 / 传文件」，因此仍需安装驱动。
> 其他品牌 / 机型未逐一实测，不保证免驱可用。

**安装手机厂商官方的电脑助手软件，它会一并装好 ADB 驱动。**

> **可能遇到的问题**：部分 Windows 电脑会阻止加载手机助手安装的驱动，
> 需要在 Windows 安全中心关闭「内存完整性」后再重试（具体步骤请自行搜索，或者让 AI agent（如 workbuddy、千问work、豆包工作、DeepSeek harness 等）帮忙自动改，README 不展开）。
> 实测关闭「内存完整性」并装好驱动后，卸载 HiSuite 驱动仍可正常识别。

| 品牌 | 软件名称 | 官网 / 下载 |
|---|---|---|
| 华为 / 荣耀（HDB 机型） | **华为手机助手 HiSuite** | https://consumer.huawei.com/cn/support/hisuite/ |
| 小米 / 红米 | **小米手机助手** | https://zhushou.xiaomi.com/ |
| OPPO / 一加 / realme | **OPPO 手机助手** | https://zs.oppo.com/ |
| vivo / iQOO | **vivo 手机助手**（安装时勾选「运行 adb 驱动安装」） | https://zs.vivo.com/ |
| 三星 | **Samsung Smart Switch**（S 换机助手） | https://www.samsung.com.cn/support/apps-services/what-is-samsung-smart-switch |
| 其他品牌 | 装该品牌的官方电脑助手即可（名字一般叫「XX 手机助手」） | 搜「品牌名 + 手机助手」 |

**最简单的做法：装你自己品牌的助手就行**，不用管什么 INF、VID——那都是开发者的活。

> **实在搞不清自己手机该装哪个？** 可以随便装一个通用的手机助手（比如豌豆荚、
> 360 手机助手、应用宝这类），它们通常能自动识别机型并下载对应驱动。
> **但这不推荐作为首选**：这些软件往往捆绑广告、常驻后台，能用官方助手就别用它。

**华为手机的小技巧**：把 USB 用途改成「传输文件」时，手机会自动挂载一个只读光驱，
里面就带「华为手机助手安装向导」，双击装完即可，不用去官网下。

> 如果你的品牌找不到官方助手（少见），才需要手动装 Google USB Driver：
> 那是开发者工具，需要改 INF 文件加厂商 ID，[这里](https://developer.android.com/studio/run/device)有说明。
> 一般用户不用理会这一条。

装完驱动后 **不需要重插或重启**，`adb` 会立刻认出设备。

### 装完之后能不能卸载助手？

**可以，但要注意三点**（原生助手和通用助手都一样）：

| 要点 | 说明 |
|---|---|
| **卸载时别勾"同时删除驱动"** | 如果卸载向导里有类似选项，**不要勾**，否则驱动被删，USB 又会认不到 |
| **卸完测一下** | 重新插拔手机跑一次程序，确认还能认到设备 |
| **如果不正常就装回来** | 驱动被删或失效，重新装一次助手即可恢复 |
| 只想关掉后台自启 | 不用卸载，去「任务管理器 → 启动」或助手自己的设置里取消开机自启即可 |

> 简单说：**驱动可以留着，软件本身可以卸**。卸载前看清有没有"同时删除驱动"的勾选项，卸载后自己验证一次。

### ⚠️ 插线时助手自启，可能和本程序「抢」adb

**现象**：插上手机后，助手软件自动弹出来，
然后本程序这边的设备列表时有时无、或者连上又掉。

> **几乎所有品牌的手机助手都会这样**（华为 HiSuite、小米手机助手、OPPO/vivo 助手、
> 三星 Smart Switch，以及豌豆荚这类通用助手），**不是华为独有**。
> 只要你装了助手，就按下面的方法处理。

**原因**：助手软件自己也要用 adb。它启动时会执行 `adb start-server`，
和本程序用的是**同一个 adb 服务端口（5037）**。两者交替重启这个服务，
就会互相把对方的连接踢掉——表现为"USB 时好时坏"。

**处理办法**（任选，按推荐程度）：

| 做法 | 说明 |
|---|---|
| **① 关掉助手的开机自启和插线自动启动**（推荐） | 保留驱动，只是不让它自动跑起来抢 adb。在助手的设置里找「插线自动启动」「开机启动」并关闭（不同软件叫法略有差异） |
| ② 用完后直接退出助手 | 系统托盘右键 → 退出，别让它常驻 |
| ③ 投屏前先退出助手 | 至少保证投屏期间只有本程序在用 adb |

**验证方法**：关闭助手后重新插线，看本程序的设备列表是否稳定出现。

> 说明：这个问题**不是本程序的 bug**，而是两个软件共用同一个 adb 服务导致的。
> 只要装上驱动后让助手"不自动运行"，就完全不影响本程序使用。

**注意**：部分机型（如华为）还必须在「开发者选项」里
**关闭「允许 HiSuite 通过 HDB 连接设备」**，否则 USB 会被 HDB 抢走，只剩 MTP，
ADB 接口不会出现。

## 快速开始（在 Windows 上测）

1. 解压 `dist/ScrcpyDesk-Windows-amd64.zip`（或 `-arm64.zip`）到任意目录，**不要只复制 exe**
   —— 它依赖同目录下的 `bin\` 和 `icon.ico`
2. 双击 `ScrcpyDesk.exe`
3. 插上手机（数据线），手机通知栏把 USB 用途改成 **「传照片」或「传文件」**
   （实测「仅充电」模式 5 分钟内必断，详见下方）
4. 手机弹「允许 USB 调试」→ 允许
5. app 会自动探测手机 Wi-Fi IP、切到无线，之后可以拔线

## 目录结构

```
ScrcpyDesk-Windows-amd64\
├── ScrcpyDesk.exe         主程序（Go + WebView2）
├── icon.ico               应用窗口图标
└── bin\
    ├── adb.exe            内嵌 adb
    ├── scrcpy.exe         内嵌 scrcpy（官方 win64 构建）
    ├── scrcpy-server
    ├── scrcpy.png         投屏窗口图标（app 图标，替换官方包自带的安卓机器人）
    ├── disconnected.png   投屏断线时的窗口图标
    └── *.dll              SDL3 / ffmpeg / libusb 等运行库
```

## 已知差异（相对 macOS 版）

| 项 | macOS | Windows |
|---|---|---|
| 窗口图标 | `SCRCPY_ICON_DIR` 指向包内 `Resources/icons/` | `SCRCPY_ICON_DIR` 指向 exe 同级 `bin/`（scrcpy 5.0.1 起） |
| 毛玻璃 | 系统材质 | CSS 近似（无真实 blur） |
| Dock 图标动画 | 不做 | 无 Dock 概念 |
| 无线调试开关 | — | 同样需要先插线一次执行 `adb tcpip 5555` |

## 设计约束（从 macOS 版踩坑得来，改代码前先看）

- **投屏期间只保留状态观察**：只读状态 / presence 两拍确认照常跑；会破坏投屏链路的主动操作
  （600ms 端口探测 + disconnect、`adb disconnect` 清理、自动重连、USB→Wi-Fi 的 `adb tcpip`）投屏中一律跳过
  —— 否则会出现"看着看着自己断"
- **虚拟网卡一律不扫**：Hyper-V / WSL / Tailscale / ZeroTier / VirtualBox / VMware / WireGuard 全部排除；
  判断依据是网卡身份，**不是网段**
- `--allow-virtual-nic` 仅供**虚拟机内测试**放行，正式使用不要带
- 有线投屏必须「传照片 / 传文件」，不要用「仅充电」
- 日志每条带时间戳，文件超过 512KB 自动裁到末尾 128KB

## 开发

```bash
scripts/fetch-scrcpy.sh      # 拉 scrcpy 5.0.1（win64 / winarm64，含官方自带 adb 37.0.1）到 vendor-bin/
scripts/build.sh 0.9.4       # 交叉编译 amd64 + arm64，产出 dist/*.zip（参数是版本号）
```

纯 Go 实现（`github.com/jchv/go-webview2`），**不需要 mingw/cgo**，在 macOS 上直接交叉编译。

> 每次编译后的固定收尾：把桌面部署目录 `~/Desktop/ScrcpyDesk-Windows-arm64/` 的 `ScrcpyDesk.exe` 同步更新到与 `dist/` 一致；
> 若 `bin/`、`icon.ico` 等资源有变动也一并同步，并核对 sha256 与构建戳（`strings ScrcpyDesk.exe | grep 'YYMMDD-HHMM'`）。

调试参数：

| 参数 | 作用 |
|---|---|
| `--debug` | 打开 WebView2 调试（右键菜单 / devtools） |
| `--serve` | 不建窗口，改用本地 HTTP + 默认浏览器（WebView2 缺失时兜底） |
| `--allow-virtual-nic` | 仅调试：放行虚拟网卡 |

## 数据存放

`%APPDATA%\ScrcpyDesk\`：`settings.json`（画质）、`last.log`（日志）

**设备信息一律不落盘**：型号、序列号、地址只在内存里，重启即清空。
**僵尸网段清单也只在内存里、仅本次运行有效**，关闭 App 即释放、不落盘；
旧版本留下的 `device.json`、`known.json`、`zombie_prefixes.json` 会在启动时被清掉。
另有 `debug.log` 在 exe 同级目录，记录扫描与连接细节，排查问题用。

## 许可

Apache-2.0。内嵌的 scrcpy / adb 遵循各自上游许可。

## 更新日志

完整历史在 **[CHANGELOG.md](CHANGELOG.md)**。

## 发版

**所有发布包都由 CI 构建，本地不产出发布物。**

### 发版前必做：检查 README 一致性

> 每次发版前**必须**通读一遍 README，确认没有与当前版本/实际行为不符的内容。
> 常见要查的点：
> - 版本号示例（上面 `build.sh 0.9.4`、下面 `git tag v0.9.4`）
> - 截图是否还是旧版本界面
> - 功能描述有没有已经改掉/新增的
> - 下载链接、系统要求
>
> 这一步和 macOS 版的做法一致：**文档不准，比没有文档更糟。**

### 发版步骤

1. 把 `model.go` 里的 `appVersion` 改成新版本号（当前 `0.9.4`）
2. 通读 README，按上面的清单核对一遍
3. 更新 `docs/ui-preview-v<版本>.png`（界面有变化时用真实截图；文件名带版本号，绕开 GitHub 图片缓存）
4. 提交并打 tag：

```bash
git tag v0.9.4 && git push origin v0.9.4
```

CI 会自动编译 amd64 / arm64、打入官方 scrcpy 5.0.1（含自带 adb 37.0.1）、创建 Release 并附 `SHA256SUMS.txt`。

---

## 遇到问题？把日志发给我

**「扫不到手机 / 连不上 / 投屏中断」这类问题，单看截图没法定位，需要日志。**

1. 打开 ScrcpyDesk 所在的文件夹（就是你双击 `ScrcpyDesk.exe` 的那个目录）
2. 里面有个 **`debug.log`**，直接发给我（提 issue 或贴到对话里都行）

> 如果 `debug.log` 太大，可以只发**最后一次启动之后**的那一段。
> 日志只记录本机与设备之间的连接过程，不含任何个人信息；
> 手机名 / 型号 / IP 会出现在里面，介意的话可以把这几项打码。

### 常见：扫不到设备

- **要求手机和电脑在同一个 `/24` 网段**
  （通俗说法：**IP 地址前三段相同**，例如都是 `192.168.1.xxx`；如果分别是192.168.1.xxx和192.168.2.xxx 就无法探测更无法投屏）
- 当前版本**只扫描 `/24` 网段**。`/16`、`/8` 这类大网段（大公司内网）不支持——
  一台手机配一个家用路由器就是 `/24`，几乎不会遇到这个限制。
- 如果日志里出现「跳过」字样（如网卡被过滤、网段不是 `/24`），那就是原因所在。
