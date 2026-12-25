# 给"接手的人"（或 AI Agent）的第一封信

> 如果你是被派来接手这个项目的（无论是人还是 AI），**先读完这一页再动手**。
> 后面的 `HANDOFF.md`、`docs/SETUP.md`、`docs/STATUS.md` 是详细资料，这里只讲最重要的。

---

## 一、这是什么

**Scrcpy Desk** 的 Windows 版：给 [scrcpy](https://github.com/Genymobile/scrcpy) 套一层图形界面，
把「插线读 IP → 切无线 → 调画质 → 投屏」包成点击操作。

- **技术栈**：纯 Go（无 cgo）+ 系统 WebView2（HTML/CSS/JS 界面）
- **不需要**：mingw / Node.js / .NET / Android Studio
- **设计基准**：1:1 复刻 macOS 版（另一个仓库 `xitihangto/scrcpy-desk`）

---

## 二、现在的状态（2026-12-20）

当前版本 **v0.9.4**（VPN 弹窗新增「使用USB」仅 USB 模式，仅本次运行有效，踢出无线设备并关闭所有 WiFi 相关功能，控制台标题显示「控制台（仅USB模式）」，已真机实测通过；僵尸网段仅本次运行内存有效；轮询 USB 检查收口与网段扫描自动发现已与 mac 对齐；最新提交见 git 日志，详见工作目录根的 `memory/`）。

### 已验证可用

| 功能 | 状态 |
|---|---|
| 启动、界面渲染、DPI 自适应 | ✅ |
| 设备识别（品牌/机型/SN/Android 版本） | ✅ |
| USB 连接 + 自动 `adb tcpip` 切无线 | ✅（飞牛直通、para 均验证过） |
| 无线投屏、画质参数、停止/退出清理 | ✅ |
| 重置 App（断连接 + 全清 + 暂停自动） | ✅ |
| adb 自愈 / 单实例 / 多设备与设备栏日志 | ✅（真机实测通过） |

### 已知限制

- **虚拟机里 USB 重插不稳定**：para 走设备转发，重插会失败（macOS 转发层缺陷）。
  需要验证 USB 时用飞牛 + PCI 控制器直通。**这不是程序的 bug。**
- **首次使用需装手机驱动**：见 README 顶部。华为 P50 实测 Win11 专业版自带驱动仅在「仅充电」模式可认，切到「传照片 / 传文件」需装 HiSuite；部分电脑需关闭「内存完整性」才允许加载助手驱动（实测关闭后卸载 HiSuite 仍可用）；其他品牌 / 机型未逐一实测。
- **ARM 机器上**：scrcpy.exe 是 x64，靠系统转译运行；主程序本身是原生 arm64。

---

## 三、最重要的一条：Windows 界面必须按系统 DPI 自适配

> 写任何跟"窗口尺寸 / 图标尺寸 / 坐标"相关的代码时：

1. 初始窗口：逻辑尺寸 × `GetDpiForSystem()/96`，`SPI_GETWORKAREA` 限 92%，下限 640×480
2. 图标：按 `GetDpiForWindow()` 算 16/32 × dpi/96 **显式取图**，不用 `LR_DEFAULTSIZE`
3. 清单：`dpiAwareness = per-monitor v2`（在 `winres/winres.json`）
4. 前端布局用 CSS 逻辑像素，别在 JS 里拿物理分辨率反推

**错误示例**：写死 `1010×760` 物理像素 → 300% 缩放下等于 337×253，窗口小到没法用。

---

## 四、开工三步

```powershell
git clone https://github.com/xitihangto/scrcpy-desk-windows.git
cd scrcpy-desk-windows
powershell -ExecutionPolicy Bypass -File scripts\setup.ps1         # 装依赖 + 下 scrcpy
powershell -ExecutionPolicy Bypass -File scripts\build-native.ps1  # 编译
dist\run\ScrcpyDesk.exe
```

详细的构建说明、代码地图、调试参数：**`docs/SETUP.md`**。

---

## 五、改代码前必读的几条铁律

1. **投屏运行期间只保留只读状态观察**：状态轮询 / presence 两拍确认照常；会破坏投屏链路的主动操作
   （600ms 端口探测 + disconnect、`adb disconnect` 清理、自动重连、`adb tcpip`、扫描）投屏中一律跳过。
   违反会出现"投屏看着看着自己断"。
2. **Wi-Fi 优先、USB 兜底**：只要无线在线就用无线。
3. **虚拟网卡一律不扫**：Hyper-V / WSL / Tailscale / ZeroTier / VirtualBox / VMware / WireGuard。
   按身份判断，**不是按网段**。
4. **手动停止 ≠ 意外中断**：scrcpy 被 Kill 时退出码是 1，用 `stopReq` 标记区分。
5. **`Bind` 必须早于 `SetHtml`**：go-webview2 的绑定通过注入脚本实现，只对之后加载的页面生效。
6. **JS 内联要转义 `</`**：否则模板字符串里的 `</div>` 会截断 `<script>`。

（更多坑见 `HANDOFF.md` 第六节）

---

## 六、发版方式

**只有 CI 构建，任何情况下都不要本地打包上传。**

```bash
git tag v0.6.2
git push origin v0.6.2
```

CI（`.github/workflows/build.yml`）会自动：
1. 编译 amd64 + arm64
2. 下载官方 scrcpy 5.0.1 二进制（含自带 adb）打进去
3. 生成 `ScrcpyDesk-Windows-{amd64,arm64}.zip`
4. 创建 GitHub Release + `SHA256SUMS.txt`

日常 push 到 main 也会跑构建校验（不上传 Release）。

---

## 七、文档地图

| 文件 | 给谁看 | 内容 |
|---|---|---|
| `README.md` | **普通用户** | 下载、安装、**装驱动**、使用说明 |
| `HANDOFF.md` | **接手的开发者** | 完整交接：状态、结构、8 个技术坑、待办 |
| `docs/SETUP.md` | 开发者 | 构建、目录、代码地图、调试参数 |
| `docs/STATUS.md` | 开发者 | 所有踩过的坑与结论（USB 驱动、DPI、性能等） |
| `docs/TEST.md` | 测试者 | 逐项测试清单 |

---

## 八、当前待办

- [ ] 长期稳定性测试（长时间投屏是否会掉）
- [ ] 小米 / OPPO / vivo 等非华为机型实测
- [ ] 评估"程序内置 ADB 驱动 + 一键安装"的可行性
- [ ] 未实测分支：自愈「试满 2 次放弃」、重连后核对 SN 发现不一致（需第二台设备顶掉同一 IP）

---

## 九、一句话

**功能是通的，界面是像的，剩下的都是打磨。**
有疑问先看 `docs/STATUS.md`——那里记着所有踩过的坑。

祝顺利。
