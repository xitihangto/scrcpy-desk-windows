# 测试进展与已知环境问题

最后更新：2026-12-05

## 已验证通过

| 项 | 环境 | 结果 |
|---|---|---|
| 启动 / 无控制台窗口 | Windows ARM（UTM 虚拟机，模拟运行 x64 包） | ✅ |
| 界面渲染（卡片、分组、参数、日志） | 同上 | ✅ |
| 设备识别（品牌 / 市场名 / SN / Android） | 同上 | ✅ |
| 插线自动探测 IP → `adb tcpip` → 切无线 | 同上 | ✅ |
| 无线投屏 | 同上 | ✅ |
| 启动/停止投屏、参数生效 | 同上 | ✅ |
| 退出清理（投屏进程 + adb） | 同上 | ✅ |
| **x64 包在真 x64 环境** | Windows x64 | ✅ **通过（用户实测）** |

## 环境侧问题（不是本程序的 bug）

**UTM 的 USB 直通不稳定**（ARM 虚拟机）
- 插拔 USB 时 UTM 会弹"是否连接到虚拟机"，有时接管失败、有时识别成错误模式
- 一旦接管成功，投屏全程稳定（长时间无中断）
- 判断：UTM/QEMU 的 USB 直通栈问题，与本程序无关
- 计划：改用 Parallels 复测（USB 实现更成熟）

**字体发糊**（UTM 虚拟机内）
- 可能是虚拟机显示合成 / 缩放导致，非本程序渲染问题
- 本程序已声明 `dpiAwareness=PerMonitorV2`，并用 `GetDpiForWindow` 按 DPI 取图标
- 计划：Parallels 下复测；若仍模糊，再查 WebView2 的 `--force-device-scale-factor`

**Windows 未激活**：不影响字体渲染，已排除。

> 术语：下文 **para** = Parallels Desktop（用户嫌原名拼写反人类，统一简称 para）

## 与 macOS 版的已知差异（**别乱改**）

- **禁用按钮样式**：macOS 版刚改成"深灰字 + 较实灰底"（黑色 45% 字 / 白 52% 底）；
  Windows 版是 CSS 的 `opacity + saturation` 实现，用户确认"现在就是完美状态"，**保持不动**。
  改之前先问。

## 音频问题结案（2026-12-05）

**不是程序 bug**：手机媒体音量被压测时调到了最低，而 scrcpy 的 `--audio-source=output`
抓的是输出端混音（已过音量衰减），于是抓到静音——播放链路完全正常。

排查音频的正确顺序：

1. 手机媒体音量 > 50%
2. Windows 音量合成器里 scrcpy 未静音
3. 再怀疑捕获/驱动

## 待办

- [ ] Parallels 复测：字体清晰度、USB 直连稳定性
- [ ] 局域网扫描在"已连接"状态下点「重新探测」的行为复验
- [ ] 多设备场景（两台手机 / 模拟器）未测
- [ ] 打包给真机 x64 的分发形态确认（zip 是否够用）

## 关于 x64 兼容性的判断原则（用户 2026-12-05 定）

本机是 ARM 真机，无论经过哪条虚拟化/翻译路径，x64 程序都不可能在苹果芯片上原生执行。
所以**中间路径不重要，结论只看一件事：x64 程序能不能跑通**。

- 已验证：ARM Windows 里跑本项目的 x64 包（我们的 Go 主体是 arm64 原生，
  只有 scrcpy.exe / adb.exe 走 Prism 翻译）→ 全功能通过
- 推论：真机 x64 上没有任何翻译层，只会更稳更快
- 因此"x64 真机未亲测"不再算风险项

### 为什么两条路殊途同归（用户 2026-12-05 的论证）

| 路线 | 第一层损失 | 第二层损失 | 总计 |
|---|---|---|---|
| (1) ARM 上装 x64 Windows | 整机 x86 模拟（不能硬件虚拟化，极慢） | 无（客户机内 x64 原生） | 两层里最贵的一层占满 |
| (2) ARM 上装 ARM Windows | 虚拟化（arm→arm，很便宜） | Prism 翻译 x64 程序（贵） | 便宜的 + 贵的 |
| 真机 x64 | 无 | 无 | —— |

两条路都逃不掉"虚拟化 + 翻译"两道损失，中间顺序不同但总量相当，
还要额外承受 USB 直通之类的环境缺陷。**在这种苛刻条件下能跑通，真机只会更好。**

## 未推送到 GitHub

按约定：本地 git 仓库（`ScrcpyDesk-Windows/`）先不推，等用户排版、确认可用后再建远端。

## 实机踩坑笔记（2026-12-06）

### 华为 HDB / HiSuite 模式会抢走 USB（Windows 上几乎必然）

| 平台 | HDB 开着时的表现 |
|---|---|
| **macOS** | **永远不被抢**，ADB 接口照常出现 |
| **Windows** | **基本一定被抢**（小概率不抢）：USB 被枚举成 HiSuite 复合设备，只有 WPD + 大容量存储，**没有 ADB 接口** |

被抢时的 PnP 特征：

```
VID_12D1&PID_107D
  MI_00 → Class = WPD              （照片/媒体）
  MI_01 → Class = USB 大容量存储    （存储）
  ✗ 没有 ADB Interface
```

关闭之后立刻正常：

```
VID_12D1&PID_107D
  MI_01 → Class = USBDevice  FriendlyName = ADB Interface   ✅
```

**处理办法（手机端）**：

1. 开发者选项 → 关闭「允许 HiSuite 通过 HDB 连接设备」
2. USB 连接方式选「传输文件 / 传照片」
3. 确认「USB 调试」开启，拔插后允许授权

> 这也是为什么同样的手机在 Mac 上插上就能用、在 Windows 上却怎么都认不到。

### 已放弃：U 盘版 Windows To Go

- 目的：在小主机（飞牛 OS）上临时跑真机 Windows 验证 USB
- 实测：制作 + 首次启动合计 **一个多小时**，成功率极低，**放弃**
- 结论：真机验证改用**朋友家的 x64 电脑**或空闲机器，不再走 WTG

### USB 在「ARM Windows(x64 模拟) + para 直通」下必然失败（环境限制，非程序问题）

**实测证据链（2026-12-06）**：

| 层 | 状态 |
|---|---|
| PnP 枚举 | ✅ `USB\VID_12D1&PID_107D&MI_01` → `ADB Interface` |
| 接口类 | ✅ `USB\COMPAT_VID_12d1&Class_ff&SubClass_42&Prot_01`（标准 ADB 接口） |
| 驱动 | ✅ `WinUsb Device`（Microsoft），Status=OK |
| adb 二进制与 DLL | ✅ `AdbWinApi.dll` / `AdbWinUsbApi.dll` 齐全 |
| 5037 端口 | ✅ 只有自己的 server，无第三方占用 |
| adb USB 监控线程 | ✅ `usb_windows.cpp: Created device thread` |
| **adb 收到设备插拔通知** | ❌ **插拔前后都是一条 `found device` 都没有** |
| TCP 无线链路 | ✅ 完全正常 |

**结论**：`adb` 的 `usb_windows.cpp` 依赖 Windows 的 `WM_DEVICECHANGE` + SetupAPI 通知。
在「ARM 宿主 → para → ARM Windows → x64 模拟」这一串里，设备通知链断掉，
于是 adb 既看得到线程在跑、又永远收不到设备。**属环境限制，真机不复现。**

旁证：UTM 那台（同样是 ARM 模拟）USB 曾经成功过，说明「通知通的时候程序就正常」。

**处置**：USB 验证留给真机（原生 x64 + 直连），不再在模拟环境里追。

## 华为 USB 认不到设备的真正原因（2026-12-06 已定位，结论待补完）

**根因：Windows 给 ADB 接口分配了微软通用 `WinUsb Device` 驱动，它没有注册 adb
枚举设备所需的接口 GUID。**

现象（非常有迷惑性）：

| 检查项 | 结果 |
|---|---|
| PnP 能看到 `ADB Interface` | ✅ Status=OK |
| 接口类 `Class_ff&SubClass_42&Prot_01` | ✅ 标准 ADB 接口 |
| `AdbWinApi.dll` / `AdbWinUsbApi.dll` | ✅ 齐全 |
| adb 版本 | ✅ 官方 1.0.41 / 36.0.0 |
| adb USB 线程 | ✅ `usb_windows.cpp: Created device thread` |
| `adb devices -l` | ❌ 永远只有无线 |
| `DEVPKEY_Device_DriverDesc` | ❗ **WinUsb Device / Microsoft** |

**解决（实测有效）**：装 **HiSuite**（手机用「传输文件」模式连上时，
手机会自动挂载一个只读光驱，里面自带「华为手机助手安装向导」）。

装完 **无需重插、无需重启 adb、无需重启系统**，adb 立刻就能认到设备：

```
FPP0221914004477    device
```

**为什么热生效**：HiSuite 安装程序会把 `MI_01` 的驱动换绑成 `Android ADB Interface`
并触发设备重扫描，所以不用等下次插拔。

### 排查顺序（下次直接照这个走）

1. 看驱动名：
   ```
   Get-PnpDevice -PresentOnly | Where-Object { $_.FriendlyName -like '*ADB*' } |
     Get-PnpDeviceProperty -KeyName DEVPKEY_Device_DriverDesc, DEVPKEY_Device_DriverProvider |
     Format-List
   ```
2. 若是 `WinUsb Device` / `Microsoft` → 装 HiSuite
3. 装完立刻 `adb devices -l` 验证
4. 验证通过后 HiSuite 可卸载，驱动通常保留（卸载后再测一次确认）

### para 环境结论（2026-12-06 已结案）

| 环境 | USB 通路方式 | 首次连接 | **重插后** |
|---|---|---|---|
| **飞牛 + PCI 控制器直通** | 整个控制器归 Windows 独占 | ✅ | ✅ **正常** |
| **para（macOS）** | Mac 转发单个 USB 设备 | ✅ 装 HiSuite 后能认 | ❌ **失败** |

**原因**：同样的 HiSuite 驱动，飞牛能重插正常、para 不行，说明差异只在 USB 通路方式。
para 依赖 macOS 与虚拟机之间的**设备转发**，重插时上层没有重新枚举设备——**macOS 转发层
的固有缺陷，既不是驱动的锅，也不是程序的 bug**。

**决策（用户 2026-12-06 定）**：

- **主力调试环境用 para**：运行流畅、字体清晰，USB 可忽略
- 需要验证 USB 时用**飞牛直通**
- 以后大量修 bug 都在 para 里做，不再纠结虚拟环境的 USB

### 其余待办

- [ ] 飞牛直通 + HiSuite 的长期稳定性（长时间投屏是否掉）

### 真正待解决的问题：如何不依赖用户装 HiSuite

**目标**：程序自带/自动安装正确的 ADB 驱动，做到"插上就能用"。

难点：
1. Windows 安装驱动需要**管理员权限**（UAC 弹窗不可避免）
2. 驱动需要**数字签名**，自签名的驱动在开启 Secure Boot 的机器上会被拒
3. 华为/小米的驱动有各自 OEM 的 INF，体积加起来不小

可行方案（待评估）：

| 方案 | 做法 | 难点 |
|---|---|---|
| A. 内置 Google USB Driver | 把 `android_winusb.inf` + `.cat` + `.sys` 打进包，程序检测到"WinUsb Device"时提示一键安装 | 需要管理员权限、需要签名；华为 VID 还要写进 INF |
| B. 引导用户装 HiSuite | 检测到驱动不对 → 弹窗告诉用户"手机设置里有安装向导" | 依赖用户操作，不是全自动 |
| C. 用 WinUSB 通用驱动 + 自建 GUID 注册 | 写一个 co-installer 或注册表项，让通用 WinUsb 也暴露 adb 的 GUID | 技术门槛高，且改动系统注册表风险大 |

**用户 2026-12-06 的补充判断（重要）**：
> 「Google 的要改 INF，普通用户恐怕不适用，我这是开发给一般人用的。」

因此面向普通用户的方案只能是 **A（内置驱动 + 一键安装）** 或 **B（引导装厂商助手）**；
改 INF 那条只写进文档给开发者看，**不能作为主推路径**。
README 已按此调整：主推「装自己品牌的手机助手」，Google 驱动降级为脚注。

**关于"小米等真安卓机"的预期**（待实测）：
- 小米/OPPO/vivo 等通常也没预装 ADB 驱动，Windows 同样会装成 `WinUsb Device`
- 但部分机型（尤其开发者向）可能自带标准 ADB 接口描述符，被 Windows 正确识别
- 结论：**"缺驱动"不是华为独有，很可能所有非 Google 设备都这样**；
  这也解释了为什么官方文档常要求"安装 Google USB Driver"

### 助手软件与本程序争夺 adb server（2026-12-06 **已确认**）

**现象**：插上手机后手机助手（HiSuite / 小米助手等）自启，本程序设备列表时有时无。

**推测原因**：助手启动时会自己 `adb start-server`，与本程序共用 5037 端口。
两边的 adb server 交替重启/抢占，会互相踢掉对方建立的连接，
表现就是"USB 时好时坏"。**这在真机上同样可能发生，不限于虚拟机。**

**处理**：装好驱动后关掉助手的「插线自动启动 / 开机自启」，让它不自动运行。
README 已对用户说明。

**适用范围**：**几乎所有品牌的手机助手都有这个行为**（HiSuite、小米手机助手、
OPPO/vivo 助手、三星 Smart Switch、豌豆荚等通用助手），不是华为独有。
只要是靠 adb 工作的厂商工具，都会抢 5037。

**已确认（2026-12-06 用户实测）**：

> 关闭 HiSuite 的「插线自动启动」后，para 里 USB **完全正常**。

这证明"USB 时好时坏"的主因确实是**助手抢占 adb server**，而非虚拟化层。
之前归因于"macOS 设备转发"的判断需要修正——转发层可能是次要因素，
真正的主要原因是两个软件共用 5037 端口。

**后续可选**（非必须）：
- [ ] 程序侧能否检测"外部 adb 干扰"并给出提示（如发现 5037 上 server PID 频繁变化）
- [ ] 长时间插线投屏、反复拔插的稳定性压测
