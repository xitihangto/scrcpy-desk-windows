// Scrcpy Desk（Windows）前端：只负责渲染与发命令，不含业务规则

let isWebview = false;   // 由 boot() 探测后决定（WebView2 的绑定可能晚于页面加载）

async function send(cmd) {
  const payload = JSON.stringify(cmd);
  if (isWebview) {
    try { return await window.host(payload); } catch (e) { return null; }
  }
  try {
    await fetch("/host", { method: "POST", body: payload });
  } catch (e) {}
  return null;
}

function subscribe(fn) {
  if (isWebview) {
    window.__push = fn;
  } else {
    const es = new EventSource("/events");
    es.onmessage = (e) => { try { fn(JSON.parse(e.data)); } catch (err) {} };
  }
}

const $ = (id) => document.getElementById(id);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

let last = null;
let g_last = null;

// ---------- 图标 ----------
const ICON_USB = `<svg width="12" height="12" viewBox="0 0 88.784 88.784" fill="#EB9933" xmlns="http://www.w3.org/2000/svg" style="flex:0 0 auto"><path d="M58.74,0H30.027v26.033H58.74C58.74,26.033,58.74,0,58.74,0z M40.173,17.497h-6.281v-6.281h6.281 V17.497z M54.875,17.497h-6.277v-6.281h6.277V17.497z M65.436,28.931c-0.204,0.612-1.027,1.045-2.434,1.045H25.846c-1.525,0-2.412-0.497-2.498-1.199 c-0.104,0.39-0.168,0.841-0.168,1.396v28.684c0,4.556,3.819,8.285,8.482,8.285h25.442c4.663,0,8.478-3.729,8.478-8.285V30.173 C65.59,29.679,65.518,29.293,65.436,28.931z M47.108,74.182h5.075c1.432,0,2.609-1.17,2.609-2.605v-1.843c0-0.136-0.064-0.251-0.075-0.379 h-20.65c-0.025,0.129-0.075,0.247-0.075,0.379v1.843c0,1.428,1.163,2.605,2.602,2.605h5.264c0.161,1.406,0.784,4.32,3.189,7.233 c4.03,4.885,10.944,7.369,20.557,7.369v-5.2C50.372,83.58,47.602,76.659,47.108,74.182z"/></svg>`;
const ICON_WIFI = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#5C6BF2" stroke-width="2.2" stroke-linecap="round"><path d="M3 9a16 16 0 0 1 18 0"/><path d="M6.5 12.5a11 11 0 0 1 11 0"/><path d="M10 16a6 6 0 0 1 4 0"/><circle cx="12" cy="19.5" r="1.2" fill="#5C6BF2" stroke="none"/></svg>`;
const ICON_WIFI_WHITE = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#FFFFFF" stroke-width="2.2" stroke-linecap="round"><path d="M3 9a16 16 0 0 1 18 0"/><path d="M6.5 12.5a11 11 0 0 1 11 0"/><path d="M10 16a6 6 0 0 1 4 0"/><circle cx="12" cy="19.5" r="1.2" fill="#FFFFFF" stroke="none"/></svg>`;
// 透明占位图标：与 ICON_WIFI 同尺寸，用来撑住行高（不可见）
const ICON_WIFI_TRANSPARENT = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="transparent" stroke-width="2.2" style="visibility:hidden"><path d="M3 9a16 16 0 0 1 18 0"/><path d="M6.5 12.5a11 11 0 0 1 11 0"/><path d="M10 16a6 6 0 0 1 4 0"/><circle cx="12" cy="19.5" r="1.2" fill="transparent" stroke="none"/></svg>`;
const ICON_USB_LIGHT = `<svg width="12" height="12" viewBox="0 0 88.784 88.784" fill="#FFFFFF" xmlns="http://www.w3.org/2000/svg" style="flex:0 0 auto"><path d="M58.74,0H30.027v26.033H58.74C58.74,26.033,58.74,0,58.74,0z M40.173,17.497h-6.281v-6.281h6.281 V17.497z M54.875,17.497h-6.277v-6.281h6.277V17.497z M65.436,28.931c-0.204,0.612-1.027,1.045-2.434,1.045H25.846c-1.525,0-2.412-0.497-2.498-1.199 c-0.104,0.39-0.168,0.841-0.168,1.396v28.684c0,4.556,3.819,8.285,8.482,8.285h25.442c4.663,0,8.478-3.729,8.478-8.285V30.173 C65.59,29.679,65.518,29.293,65.436,28.931z M47.108,74.182h5.075c1.432,0,2.609-1.17,2.609-2.605v-1.843c0-0.136-0.064-0.251-0.075-0.379 h-20.65c-0.025,0.129-0.075,0.247-0.075,0.379v1.843c0,1.428,1.163,2.605,2.602,2.605h5.264c0.161,1.406,0.784,4.32,3.189,7.233 c4.03,4.885,10.944,7.369,20.557,7.369v-5.2C50.372,83.58,47.602,76.659,47.108,74.182z"/></svg>`;
// 设备类别小图标：显示器（电视） / 手机（其余）
const ICON_DISPLAY_SM = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#8E8E93" stroke-width="1.8" stroke-linejoin="round" style="vertical-align:-1px;margin-left:5px"><rect x="2.2" y="4.6" width="19.6" height="13.2" rx="1.6"/><rect x="4" y="6.4" width="16" height="9.6" fill="#8E8E93" stroke="none"/><path d="M8.6 21h6.8" stroke-linecap="round"/><path d="M12 17.8v3.2"/></svg>`;
const ICON_PHONE_SM = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#8E8E93" stroke-width="1.8" stroke-linejoin="round" style="vertical-align:-1px;margin-left:5px"><rect x="7" y="2.2" width="10" height="19.6" rx="2.2"/><rect x="8.5" y="4.4" width="7" height="14.2" fill="#8E8E93" stroke="none"/><path d="M11 20.6h2" stroke-linecap="round"/></svg>`;
// 日志用的设备类别小图标（黑色线条，与文字同色，跨平台一致）
const LOG_ICON_TV = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#3A3A3C" stroke-width="1.8" stroke-linejoin="round" style="vertical-align:-1px;margin-right:4px"><rect x="2.2" y="4.6" width="19.6" height="13.2" rx="1.6"/><rect x="4" y="6.4" width="16" height="9.6" fill="#3A3A3C" stroke="none"/><path d="M8.6 21h6.8" stroke-linecap="round"/><path d="M12 17.8v3.2"/></svg>`;
const LOG_ICON_PHONE = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#3A3A3C" stroke-width="1.8" stroke-linejoin="round" style="vertical-align:-1px;margin-right:4px"><rect x="7" y="2.2" width="10" height="19.6" rx="2.2"/><rect x="8.5" y="4.4" width="7" height="14.2" fill="#3A3A3C" stroke="none"/><path d="M11 20.6h2" stroke-linecap="round"/></svg>`;
const ICON_REFRESH = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#1f2328" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" style="vertical-align:-1px;margin-right:3px"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>`;
const ICON_NONE = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#DE5257" stroke-width="2.2" stroke-linecap="round"><rect x="7" y="2" width="10" height="20" rx="2.4"/><path d="M4 4l16 16"/></svg>`;
// 提示条用的圆圈 i（与 mac 的 info.circle.fill 对齐）
const ICON_INFO = `<svg width="12" height="12" viewBox="0 0 24 24" fill="#FFFFFF"><path d="M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm0 4.6a1.3 1.3 0 1 1 0 2.6 1.3 1.3 0 0 1 0-2.6zM13.4 17h-2.8v-6.4h2.8V17z"/></svg>`;

function toneClass(tone) {
  return tone === "warn" ? "dot-warn" : tone === "accent" ? "dot-accent" : tone === "bad" ? "dot-bad" : "";
}

// ---------- 左栏 ----------
function renderStatus(s) {
  const st = s.status;
  const dotColor = st.dot === "ok" ? "#2BAD70" : st.dot === "warn" ? "#EB9933" : "rgba(255,255,255,.55)";
  let body = "";
  if (st.hasDevice) {
    const detail = [st.model, st.sn ? "SN " + st.sn : "", st.android ? "Android " + st.android : ""]
      .filter(Boolean).join(" · ");
    const connIcon = st.isUsb ? ICON_USB : ICON_WIFI_WHITE;   // 青绿卡上用白色，蓝色太接近背景
    const connText = st.isUsb ? "USB 有线 · " + esc(st.addr) : esc(displayAddr(st.addr));
    body = `
      <div class="hero-name">${esc(st.name)}</div>
      ${detail ? `<div class="hero-detail">${esc(detail)}</div>` : ""}
      <div class="hero-conn">${connIcon}<span>${connText}</span></div>`;
  } else {
    body = `
      <div class="hero-name hero-empty">${st.undecided ? "多台设备，请在下表选用" : "未连接"}</div>
      <div class="hero-detail hero-placeholder">暂无型号</div>
      <div class="hero-conn hero-hint-strong"><span>点右上角「重新探测」或插线开始</span>${ICON_WIFI_TRANSPARENT}</div>`;
  }
  const html = `
    <div class="card-head"><span class="dot" style="background:${dotColor}"></span>
      <span>${esc(st.title)}</span><span class="spacer"></span>
      <button class="hero-redetect" id="btnRedetect" ${(s.scan && (s.scan.running || s.scan.filling || s.scan.redetect || s.scan.pending)) || s.busy ? "disabled" : ""}>${ICON_REFRESH}重新探测</button></div>
    ${body}`;
  // 内容没变就不重建 DOM：否则每 2 秒重建会把 hover 状态清掉，导致按钮"抽搐"
  const prev = $("cardStatus").dataset.html || "";
  if (prev === html) return;
  $("cardStatus").dataset.html = html;
  $("cardStatus").innerHTML = html;
  $("btnRedetect").onclick = () => send({ cmd: "redetect" });
}

// ---------- 2 号卡「投屏方式」（2026-12-15 与 mac 对齐，替代原「USB 插线探测」卡）----------
// ⚠️ 恒定三行、无标题行（用户定）：① 当前投屏方式 + 开关 ② 设备信息 / 兜底 ③ 支持方式 / 未选择。
//    第三行必须恒定显示 —— 否则卡片高度会随选没选设备跳变。
function renderLink(s) {
  const L = s.link || {};
  const mode = L.mode === "usb" ? "usb" : "wifi";
  const support = L.support || "none";
  const SUPPORT = { usbOnly: "USB", wifiOnly: "WIFI", both: "USB/WIFI" };

  // ⚠️ **开关元素必须常驻、不能每帧重建**（2026-12-15 用户定：点击 CD 太长）。
  // 重建 innerHTML 会把圆点换成新元素 → CSS transition 不认新元素 → 圆点直接跳变没有动效，
  // 而且 onclick 也要重新绑。所以骨架只建一次，之后只改 class / 文本。
  const el = $("cardUSB");
  if (!$("linkSwitch")) {
    el.innerHTML = `
      <div class="link-row"><span id="linkModeText"></span>
        <span class="spacer"></span>
        <div class="link-switch" id="linkSwitch">
          <div class="link-knob"></div>
          <span class="link-ico usb">${ICON_USB}</span>
          <span class="link-ico wifi">${ICON_WIFI}</span>
        </div></div>
      <div id="linkRow2Host"></div>
      <div id="linkRow3Host"></div>`;
    // 点击**当场翻转**再发命令：不等后端回包，和 mac 的 @Published 一样即时。
    // ⚠️ 但设备只支持一种方式时**不许翻**（mac 也不翻，只冒提示）——
    //    先翻了再被后端纠回来，界面上就是一次假动作。support 存在 dataset 里现场读。
    $("linkSwitch").onclick = () => {
      const sw = $("linkSwitch");
      const sup = sw.dataset.support || "none";
      if (sup !== "usbOnly" && sup !== "wifiOnly") {
        const next = sw.classList.contains("usb") ? "wifi" : "usb";
        sw.classList.remove("usb", "wifi");
        sw.classList.add(next);
        $("linkModeText").textContent = "当前投屏方式：" + (next === "usb" ? "USB" : "无线");
      }
      send({ cmd: "toggleLink" });
    };
  }

  // 开关档位：只在变了的时候才改 class（改 class 才会触发 transition 动效）
  const sw = $("linkSwitch");
  sw.dataset.support = support;
  if (!sw.classList.contains(mode)) {
    sw.classList.remove("usb", "wifi");
    sw.classList.add(mode);
  }
  const modeText = "当前投屏方式：" + (mode === "usb" ? "USB" : "无线");
  if ($("linkModeText").textContent !== modeText) $("linkModeText").textContent = modeText;

  // 第二行：有线 = 名字优先 + 序列号先截断；无线 = 都左对齐，放不下才 IP 右对齐（见 measureLinkRow2）
  let row2;
  if (L.hasDev) {
    const addr = L.isUsb ? L.addr : displayAddr(L.addr);   // 无线去掉冒号端口号
    row2 = `<div class="link-row2 ${L.isUsb ? "wired" : "wireless"}" id="linkRow2">
      <span class="link-name">${esc(L.name)}</span>
      <span class="link-addr">${esc(addr)}</span></div>`;
  } else {
    row2 = `<div class="link-empty">请在右侧设备栏选择投屏设备</div>`;
  }
  const host2 = $("linkRow2Host");
  if (host2.dataset.html !== row2) {
    host2.dataset.html = row2;
    host2.innerHTML = row2;
    measureLinkRow2();
  }

  // 第三行：恒定显示（没选设备时是「当前未选择设备」）—— 否则卡片高度会跳变
  const row3 = support === "none"
    ? `<div class="link-line3 faint">当前未选择设备</div>`
    : `<div class="link-line3">当前设备支持投屏方式：${SUPPORT[support] || ""}</div>`;
  const host3 = $("linkRow3Host");
  if (host3.dataset.html !== row3) {
    host3.dataset.html = row3;
    host3.innerHTML = row3;
  }
}

// 无线第二行的自动测量（对应 mac 的 ViewThatFits）：
// 默认都左对齐；只有一行放不下、要截断了，才加 .overflow 变成「IP 右对齐 + 名字截断」。
// ⚠️ 量的是**文字元素本身**（scrollWidth vs clientWidth），量外层容器会读到 overflow:hidden 之后的值。
function measureLinkRow2() {
  const row = $("linkRow2");
  if (!row || !row.classList.contains("wireless")) return;
  const name = row.querySelector(".link-name");
  const addr = row.querySelector(".link-addr");
  if (!name || !addr) return;
  // 先摘掉 overflow 态量一次「自然宽度」：名字不截断 + IP 完整
  row.classList.remove("overflow");
  const need = name.scrollWidth + addr.scrollWidth + 4;   // 4 = gap
  const have = row.clientWidth;
  if (need > have + 0.5) row.classList.add("overflow");
}

// 「无法切换」提示条：贴在右侧吸顶栏左侧，1 秒后自动消失（后端清空 tip 后这里自动隐藏）
let lastTipSeq = -1;
function renderLinkTip(s) {
  const L = s.link || {};
  const el = $("linkTip");
  if (!el) return;
  if (!L.tip) {
    el.classList.add("link-tip-hidden");
    return;
  }
  // 只有新提示才重播动效：同一句提示在多次快照里出现时不要反复抖
  if (L.tipSeq !== lastTipSeq) {
    lastTipSeq = L.tipSeq;
    el.innerHTML = `${ICON_INFO}<span>${esc(L.tip)}</span>`;
    el.classList.remove("link-tip-hidden");
    // 重新触发入场动画
    el.style.animation = "none"; void el.offsetWidth; el.style.animation = "";
  }
}

function renderQuality(s) {
  const q = s.quality;
  const parts = q.summary.split(" · ");
  $("cardQuality").innerHTML = `
    <div class="card-head"><span>☰</span><span>当前画质</span></div>
    <div class="chips" style="margin:8px 0 8px">${parts.map((p) => `<span class="mini-chip">${esc(p)}</span>`).join("")}</div>
    <div class="card-desc">在右侧「画质与参数」里调整</div>`;
}

function renderAbout(s) {
  $("cardAbout").innerHTML = `
    <div class="card-head"><span>ⓘ</span><span>关于</span><span class="spacer"></span>
      <span class="card-version">v${esc(s.version)}</span></div>
    <div class="about-body">
      <div class="about-lines">把 scrcpy 包装成图形界面：插线读 IP、切无线、挑画质、一键投屏。</div>
      <div class="about-bullets">
        <div class="about-bullet"><i>✓</i><span>局域网探测，没连也能认出是哪台</span></div>
        <div class="about-bullet"><i>✓</i><span>品牌型号、画质参数、上次 IP 自动记住</span></div>
        <div class="about-bullet"><i>✓</i><span>USB 插线自动切无线，拔线后照常投</span></div>
      </div>
    </div>
    <div class="about-foot">@xitihangto · scrcpy 3.3.3 · Apache-2.0</div>
    <button class="about-github" id="btnRepo">↗ 在 GitHub 上查看</button>`;
  $("btnRepo").onclick = () => send({ cmd: "openRepo" });
}

function renderHint(s) {
  $("hintDot").className = "dot " + toneClass(s.hintTone);
  $("hintText").textContent = s.hint;
}

// ---------- 右栏 ----------
// 把 adb 原始状态翻译成用户能看懂的话；认不出的统一兜底为「设备离线」
function friendlyState(raw) {
  const s = String(raw || "").trim().toLowerCase();
  switch (s) {
    case "offline": return "设备离线";
    case "unauthorized": return "未授权";
    case "authorizing": return "等待授权";
    case "device": return "在线";
    case "connecting": return "连接中";
    case "rescue": return "连接异常";
    case "": case "unknown": return "已断开";
    default: return "设备离线";     // 任何脏数据都不直接显示
  }
}

// 界面展示用的地址：只留 IP，去掉冒号和端口（与 macOS 端 displayAddr 同规则）。
// 端口号普通人看不懂，而且 IP 末位和 5555 连在一起容易看错。
// 只用于给人看的字；data-pick / 内部逻辑继续用完整的 ip:port。
function displayAddr(raw) {
  const s = String(raw || "").trim();
  const parts = s.split(":");
  if (parts.length === 2 && parts[0].split(".").length === 4 && /^\d+$/.test(parts[1])) return parts[0];
  return s;
}

// 只显示形如 IP:端口 或正常序列号的串；异常时兜底，避免 adb 输出截断后出现「adb:」这类乱码
function safeSerial(raw) {
  const s = String(raw || "").trim();
  const parts = s.split(":");
  if (parts.length === 2 && parts[0].split(".").length === 4 && /^\d+$/.test(parts[1])) return s;
  if (s.length >= 4 && !s.endsWith(":") && !s.startsWith(":") && /^[A-Za-z0-9._-]+$/.test(s)) return s;
  return "设备地址未知";
}

// ---------- 右栏布局：设备行数 → 是否内部滚动 ----------
// 窗口外框固定不变（后端不再按行数增高窗口）。
//   ≤3 行：与原来完全一样 —— 无滚动条、日志框弹性撑满、底边距不变。
//   ≥4 行：右栏内部滚动；日志框固定为「3 台时」的实际大小，
//           所以滚到底的底边距与 3 台时一致，滚动距离恒为 50 × (行数 - 3)。
// 行数由 renderRows 记下，整帧渲染结束后（render 末尾）再调 applyRightLayout：
// 不靠定时器、不靠扫描结束事件，扫描期固定 1 行（探测行），收尾那一帧才切到真实行数。
//
// ⛔ 两个已经踩过的坑，别再犯：
//   ① 布局必须放在整帧渲染的最后。右栏还有参数区、启动按钮、日志要写 DOM，
//      放在 renderRows 里量到的是「参数区还没渲染」的高度（实测日志框被算高一大截）。
//   ② 量高度必须补上 col.scrollTop。getBoundingClientRect 的差值是视口里的相对位置，
//      右栏一滚动它就变小 —— 不补的话用户往下滚一次，下一帧日志框就高一截
//      （实测 74 → 324 → 574 → 824…，越滚越高）。
// 两条基准，别混：
//   SCROLL_ROWS —— 到第几行才开始内部滚动。1~3 台是常规用法，日志框弹性自适应；
//                  4 台起是「极客玩法」，窗口外框不动、右栏内部滚动。
//   LOG_BASE_ROWS —— ≥4 行时日志框固定成「第几台时的高度」。
//                  定为 2 = 用户实测拍板：2 台时的日志框高度最舒服
//                  （1 台略偏高、3 台略偏低，都能接受但不是最舒服）。
//                  起初是 3（对齐 3 台时）→ 滚到底头重脚轻；
//                  改成 1（高两个设备行）后用户实看，指定要 2。
const SCROLL_ROWS = 3;
const LOG_BASE_ROWS = 2;
const ROW_H = 50;      // .row 固定高度（见 app.css）
let layoutRows = 1;    // 最近一次渲染出来的设备行数

function applyRightLayout(rowCount) {
  const col = document.querySelector(".col-right");
  const log = $("log");
  if (!col || !log) return;
  if (rowCount <= SCROLL_ROWS) {
    col.classList.remove("multi");
    log.style.height = "";
    return;
  }
  col.classList.add("multi");
  // 日志框顶部在右栏内容里的偏移（补上滚动量），再按行数归一到「LOG_BASE_ROWS 台时」的位置
  const top = log.getBoundingClientRect().top - col.getBoundingClientRect().top + col.scrollTop;
  const aboveBase = top - ROW_H * (rowCount - LOG_BASE_ROWS);
  const px = Math.max(0, Math.round(col.clientHeight - aboveBase)) + "px";
  if (log.style.height !== px) log.style.height = px;   // 值没变就不写，避免无谓重排
}
// 用户手动拉大窗口时重算（窗口最小尺寸已锁死，但可以拉大）
window.addEventListener("resize", () => {
  applyRightLayout(layoutRows);
  syncRightScrollbar();
  syncLogScrollbar();
  measureLinkRow2();     // 2 号卡第二行的自动测量也要跟着重算
});

// ---------- 自绘滚动条（右栏一条、日志框一条） ----------
// 原生滚动条太粗，而且紧贴内容右边、一点距离都没有。两处都改成自绘：
// 4px 宽、圆角、半透明、可拖动；轨道不拦鼠标（pointer-events:none），只有滑块能点。
// 同类逻辑只留这一份 —— 两条都走 syncScrollbar() / bindThumbDrag()，不再各写各的。
const SB_MIN_THUMB = { right: 28, log: 18 };   // 滑块最小高度：内容再长也抓得住
const LS_INSET = 8;                            // 日志框轨道上下内缩，避开圆角（否则滑块从圆角外穿出去）

// 把 scrollEl 的滚动状态映射到 bar / thumb 上；滚不动就整条藏起来
function syncScrollbar(scrollEl, bar, thumb, minThumb) {
  if (!scrollEl || !bar || !thumb) return;
  const scrollable = scrollEl.scrollHeight - scrollEl.clientHeight;
  if (scrollable <= 1) {
    bar.classList.add("sb-hidden");
    return;
  }
  bar.classList.remove("sb-hidden");
  const trackH = bar.clientHeight;
  const thumbH = Math.max(minThumb, Math.round(trackH * scrollEl.clientHeight / scrollEl.scrollHeight));
  const travel = Math.max(1, trackH - thumbH);
  const h = thumbH + "px";
  const tf = "translateY(" + (travel * scrollEl.scrollTop / scrollable) + "px)";
  if (thumb.style.height !== h) thumb.style.height = h;      // 值没变就不写，避免无谓重排
  if (thumb.style.transform !== tf) thumb.style.transform = tf;
}

// 右栏：轨道 = app 右侧那条留白（宽度 --app-pad-r），滑块居中 → 两侧各留一半。
// 原生滚动条已隐藏，所以内容宽度在 3 台与多设备之间完全一样，不再有宽度跳变。
function syncRightScrollbar() {
  const col = document.querySelector(".col-right");
  const bar = $("rightScroll");
  const thumb = $("rightScrollThumb");
  if (!col || !bar || !thumb) return;
  syncToolbarStuck(col);          // 工具栏吸顶的「顶住了没有」跟右栏滚动状态走同一处
  if (!col.classList.contains("multi")) {   // ≤3 台不滚动，轨道必须藏掉
    bar.classList.add("sb-hidden");
    return;
  }
  syncScrollbar(col, bar, thumb, SB_MIN_THUMB.right);
}

// 工具栏吸顶：position: sticky 由 CSS 负责（只在 .multi 档生效），
// 这里只负责「真的被顶住了吗」—— 顶住才加投影，1~3 台与多设备的初始态都不该有阴影。
// 走 scroll 事件 + 每帧渲染后调用，跟右栏滚动条同一条更新链，不另起定时器。
function syncToolbarStuck(col) {
  const tb = document.querySelector(".toolbar");
  if (!tb) return;
  const stuck = col.classList.contains("multi") && col.scrollTop > 0;
  if (tb.classList.contains("stuck") !== stuck) tb.classList.toggle("stuck", stuck);
}

// 日志框：轨道对齐日志框本体（不含上方「运行日志」标题），离右边框 2px、上下避开圆角
function syncLogScrollbar() {
  const log = $("log");
  const bar = $("logScroll");
  const thumb = $("logScrollThumb");
  if (!log || !bar || !thumb) return;
  // 日志框高度会随行数/窗口变（1 台时最高、3 台时最矮），所以轨道位置每帧现场算
  const top = (log.offsetTop + LS_INSET) + "px";
  const h = Math.max(0, log.offsetHeight - LS_INSET * 2) + "px";
  if (bar.style.top !== top) bar.style.top = top;         // 值没变就不写，避免无谓重排
  if (bar.style.height !== h) bar.style.height = h;
  syncScrollbar(log, bar, thumb, SB_MIN_THUMB.log);
}

// 拖动滑块：按「滑块走 1px 对应内容走多少」换算，跟手
function bindThumbDrag(scrollEl, bar, thumb, sync) {
  if (!scrollEl || !bar || !thumb) return;
  let drag = null;
  scrollEl.addEventListener("scroll", sync, { passive: true });
  thumb.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    drag = { y: e.clientY, top: scrollEl.scrollTop, id: e.pointerId };
    try { thumb.setPointerCapture(e.pointerId); } catch (err) {}
    bar.classList.add("dragging");
  });
  thumb.addEventListener("pointermove", (e) => {
    if (!drag) return;
    const scrollable = scrollEl.scrollHeight - scrollEl.clientHeight;
    const travel = bar.clientHeight - thumb.offsetHeight;
    if (scrollable <= 0 || travel <= 0) return;
    scrollEl.scrollTop = drag.top + (e.clientY - drag.y) * (scrollable / travel);
    sync();   // 立刻跟手，不等 scroll 事件（它要等下一帧）
  });
  const end = (e) => {
    if (!drag) return;
    drag = null;
    try { thumb.releasePointerCapture(e.pointerId); } catch (err) {}
    bar.classList.remove("dragging");
  };
  thumb.addEventListener("pointerup", end);
  thumb.addEventListener("pointercancel", end);
}

function bindScrollbars() {
  bindThumbDrag(document.querySelector(".col-right"), $("rightScroll"), $("rightScrollThumb"), syncRightScrollbar);
  bindThumbDrag($("log"), $("logScroll"), $("logScrollThumb"), syncLogScrollbar);
}

// renderRows 只负责把行写进 DOM，并把真实行数记到 layoutRows。
// 布局不在这里做 —— 见上面「坑 ①」，要等整帧右栏都渲染完再量。
function renderRows(s) {
  layoutRows = renderRowsDOM(s);
}

function renderRowsDOM(s) {
  // 三个阶段（与 macOS 一致）：scanning → finishing → identifying，任一阶段都显示探测行
  const stage = (s.scan && s.scan.stage) || "";
  const scanning = stage === "scanning" || stage === "finishing" || stage === "identifying"
                   || (s.scan && (s.scan.running || s.scan.filling || s.scan.pending));
  // 探测中：显示转圈 + 文案 + 百分比 + 进度条（与 macOS 一致）
  if (scanning) {
    const pct = Math.round((s.scan.progress || 0) * 100);
    const text = s.scan.phase || "正在预热，请稍后…";
    // 识别阶段：进度条整条彩色渐变 + 色相流动，不显示百分比
    const identifying = !!(s.scan && s.scan.identifying);
    const warmup = !!(s.scan && s.scan.warmup);
    const row = $("rows");
    const already = row.querySelector(".detecting-row");
    if (already) {
      // 关键：探测行已存在时只更新内容，不重建 DOM。
      // 重建会让 .spin 的 CSS 动画从头开始 → 视觉上"抽搐/倒转"。
      const t = row.querySelector(".detecting-text");
      if (t) t.textContent = text;
      const pctEl = row.querySelector(".detecting-pct");
      if (identifying || warmup) {
        if (pctEl) pctEl.remove();
      } else if (pctEl) {
        pctEl.textContent = pct + "%";
      }
      const bar = row.querySelector(".detecting-bar");
      if (bar) {
        const isFlow = bar.classList.contains("flow");
        const isWarm = bar.classList.contains("warmup");
        if (warmup && !isWarm) {
          bar.className = "detecting-bar warmup";
          bar.innerHTML = "";
        } else if (!warmup && isWarm) {
          bar.className = "detecting-bar" + (identifying ? " flow" : "");
          bar.innerHTML = identifying ? "" : `<i style="width:${pct}%"></i>`;
        } else if (identifying && !isFlow && !isWarm) {
          bar.classList.add("flow");
          bar.innerHTML = "";
        } else if (!identifying && isFlow) {
          bar.classList.remove("flow");
          bar.innerHTML = `<i style="width:${pct}%"></i>`;
        } else if (!identifying) {
          const i = bar.querySelector("i");
          if (i) i.style.width = pct + "%";
        }
      }
      return 1;   // 探测行永远按 1 行算（扫描期与 1 台时完全一样）
    }
    // 首次创建
    const pctHtml = (identifying || warmup) ? "" : `<span class="detecting-pct">${pct}%</span>`;
    const barHtml = warmup
      ? `<div class="detecting-bar warmup"></div>`
      : (identifying
        ? `<div class="detecting-bar flow"></div>`
        : `<div class="detecting-bar"><i style="width:${pct}%"></i></div>`);
    setHTML("rows", `
      <div class="detecting-row">
        <div class="detecting-line">
          <span class="spin"></span>
          <span class="detecting-text">${esc(text)}</span>
          ${pctHtml}
        </div>
        ${barHtml}
      </div>`);
    return 1;
  }
  if (!s.rows.length) {
    // 无设备：主体一行 + 辅助小字，高度对齐"探测中/单设备"，避免容器抖动
    // 无设备态：完全复用设备行的 DOM 结构（row / row-icons / row-main / row-title / row-sub）
    // 只换图标和文字，这样高度、行距、字重、对齐必然与设备行一致
    setHTML("rows", `
      <div class="row">
        <div class="row-icons single">${ICON_NONE}</div>
        <div class="row-main row-main-cn">
          <div class="row-title">未检测到设备</div>
          <div class="row-sub">插上数据线，或点右上角「重新探测」</div>
        </div>
        <div class="row-right"></div>
      </div>`);
    return 1;   // 占位行也是 1 行
  }
  setHTML("rows", s.rows.map((r) => {
    // 离线设备（既无 USB 也无 WiFi）：显示红色"设备离线"图标
    const offline = !r.usb && !r.wifi;
    const icons = [
      r.usb ? ICON_USB : "",
      r.wifi ? ICON_WIFI : "",
      offline ? ICON_NONE : "",
    ].filter(Boolean).join("");
    const single = (r.usb ? 1 : 0) + (r.wifi ? 1 : 0) < 2;
    const tags = [
      r.usb ? `<span class="tag tag-usb">USB 已连接</span>` : "",
      r.wifi ? `<span class="tag tag-wifi">WiFi 在线</span>` : "",
      !r.usb && !r.wifi ? `<span class="tag tag-bad">${esc(friendlyState(r.state))}</span>` : "",
    ].join("");
    let pick = "";
    if (r.picked) {
      // 「已选」胶囊可以点：点击 = 取消选择，回到无人被选中。
      // ⚠️ 文字**恒为「已选」**（2026-12-14 用户定）：原来悬停时会变成「取消」，
      // 实测体验不好 —— 字一变就像状态变了，容易看成「已经取消」。
      // 悬停提示只保留两样：外圈向外扩 1px + 「点击取消选择」的冒泡提示（title）。
      pick = `<button class="picked-capsule" data-unpick="1" title="点击取消选择">已选</button>`;
    } else if (r.canPick) {
      pick = `<button class="pill" data-pick="${esc(r.addr)}">选用</button>`;
    }
    return `<div class="row">
      <div class="row-icons ${single ? "single" : ""}">${icons}</div>
      <div class="row-main">
        <div class="row-title">${esc(r.title)}${r.isTV ? ICON_DISPLAY_SM : ICON_PHONE_SM}</div>
        <div class="row-sub">${esc(r.sub)}</div>
      </div>
      <div class="row-right">
        ${r.addr ? `<span class="row-addr">${esc(displayAddr(safeSerial(r.addr)))}</span>` : ""}
        ${tags}${pick}
      </div>
    </div>`;
  }).join(""));

  document.querySelectorAll("[data-pick]").forEach((btn) => {
    btn.onclick = () => {
      const addr = btn.getAttribute("data-pick");
      const row = s.rows.find((x) => x.addr === addr);
      if (row) send({ cmd: "choose", serial: addr });
    };
  });
  // 「已选」胶囊：点击 = 取消选择
  document.querySelectorAll("[data-unpick]").forEach((btn) => {
    btn.onclick = () => send({ cmd: "unchoose" });
  });
  return s.rows.length;   // 真实设备行数：几行就按几行排
}


const SIZE_OPTS = [["0", "原生"], ["1920", "1920"], ["1600", "1600"], ["1280", "1280"], ["1024", "1024"]];

function seg(id, opts, value, onPick, disabled) {
  return `<div class="seg" id="${id}">${opts.map(([v, label]) =>
    `<button data-v="${v}" class="${String(v) === String(value) ? "on" : ""}" ${disabled ? "disabled" : ""}>${label}</button>`).join("")}</div>`;
}

function bindSeg(id, cb) {
  const el = $(id);
  if (!el) return;
  el.querySelectorAll("button").forEach((b) => {
    b.onclick = () => cb(b.getAttribute("data-v"));
  });
}

function renderParams(s) {
  const q = s.quality;
  const dis = s.running || s.busy;
  const paramsHtml = `
    <div class="param"><span class="param-label">分辨率</span>
      ${seg("segSize", SIZE_OPTS, q.maxSize, null, dis)}</div>
    <div class="param"><span class="param-label">码率</span>
      ${seg("segBitrate", q.bitrates.map((b) => [b, b]), q.bitrate, null, dis)}</div>
    <div class="param"><span class="param-label">编码</span>
      ${seg("segCodec", [["h264", "H.264"], ["h265", "H.265"]], q.codec, null, dis)}
      <span class="param-label param-label-inline">帧率</span>
      ${seg("segFps", [["0", "不限"], ["60", "60"], ["30", "30"]], q.fps, null, dis)}</div>
    <div class="param"><span class="param-label">选项</span>
      <div class="toggles">
        <label class="toggle"><input type="checkbox" id="cbAudio" ${q.noAudio ? "checked" : ""} ${dis ? "disabled" : ""}><i></i>静音</label>
        <label class="toggle"><input type="checkbox" id="cbFull" ${q.fullscreen ? "checked" : ""} ${dis ? "disabled" : ""}><i></i>全屏</label>
        <label class="toggle"><input type="checkbox" id="cbWake" ${q.stayAwake ? "checked" : ""} ${dis ? "disabled" : ""}><i></i>保持唤醒</label>
        <label class="toggle"><input type="checkbox" id="cbOff" ${q.turnScreenOff ? "checked" : ""} ${dis ? "disabled" : ""}><i></i>启动即熄屏</label>
      </div></div>`;
  // 内容没变就不重建（避免每 2 秒重建 DOM 引起布局抖动）
  if ($("params").dataset.html === paramsHtml) return;
  $("params").dataset.html = paramsHtml;
  $("params").innerHTML = paramsHtml;
  bindSeg("segSize", (v) => send({ cmd: "setPref", key: "maxSize", value: v }));
  bindSeg("segBitrate", (v) => send({ cmd: "setPref", key: "bitrate", value: v }));
  bindSeg("segCodec", (v) => send({ cmd: "setPref", key: "codec", value: v }));
  bindSeg("segFps", (v) => send({ cmd: "setPref", key: "fps", value: v }));
  const bindCb = (id, key) => {
    const el = $(id);
    if (el) el.onchange = () => send({ cmd: "setPref", key, value: el.checked });
  };
  bindCb("cbAudio", "noAudio");
  bindCb("cbFull", "fullscreen");
  bindCb("cbWake", "stayAwake");
  bindCb("cbOff", "turnScreenOff");
}

function renderLaunch(s) {
  const btn = $("btnMirror");
  g_last = s;
  if (s.running) {
    btn.textContent = "■ 停止投屏";
    btn.disabled = false;
  } else {
    btn.textContent = "▶ 启动投屏";
    // 能投屏的两种情况：
    //   ① 用户手动选定了某台（rows[].picked）
    //   ② 只有一台在线 —— 后端内部会自动选它（"真 1 行"时刻意不设 picked，UI 不显示"已选"），
    //      所以这里必须单独放行，否则唯一一台设备时按钮永远是灰的。
    const onlineRows = s.rows.filter((r) => r.online);
    const anyPicked = s.rows.some((r) => r.picked);
    btn.disabled = !(anyPicked || onlineRows.length === 1) || s.busy;
  }
}

function renderChip(s) {
  const chip = $("mirrorChip");
  if (s.running) {
    chip.textContent = s.usbMirror ? "有线投屏中" : "无线投屏中";
    chip.className = "chip";
  } else {
    chip.className = "chip chip-hidden";
  }
}

let lastLogLen = -1;
let lastLogHTML = null;
function renderLog(s) {
  const el = $("log");
  // 后端用占位符 [[TV]] / [[PHONE]] 表示设备类别，这里换成黑色 SVG（跨平台一致）
  const html = s.log.map((line) =>
    esc(line)
      .replaceAll("[[TV]]", LOG_ICON_TV)
      .replaceAll("[[PHONE]]", LOG_ICON_PHONE)
  ).join("\n");
  // ⚠️ **内容没变就整个函数直接返回，一个字节都不碰 DOM**（2026-12-14 用户定）。
  //
  // 原来每次推送都 `el.innerHTML = html` 整块重建 —— 哪怕内容一模一样。
  // 后果：用户正在选中文字（想复制长文案里那条命令）时，下一帧 DOM 被换掉、选区丢失，
  // 表现为「能选但老跳」。僵死期间更明显：那时每轮都判僵死跳过、日志根本没变，
  // 纯粹是白重建。
  //
  // ⛔ 只做「不变就不碰」，**不要加「保留选区」那种复杂处理** ——
  // 用户无意中点了一下日志区就可能导致日志无法自动滚到最下方，反而更糟。
  if (html === lastLogHTML) return;
  const atBottom = el.scrollTop + el.clientHeight >= el.scrollHeight - 24;
  const hasNew = s.log.length !== lastLogLen;
  lastLogLen = s.log.length;
  lastLogHTML = html;
  el.innerHTML = html;
  if (atBottom || hasNew) el.scrollTop = el.scrollHeight;
}

// ---------- 主渲染 ----------

// 只在内容变化时更新 DOM（避免每 2 秒重建导致 hover 丢失 / 视觉抽搐）
function setHTML(id, html) {
  const el = $(id);
  if (!el) return false;
  if (el.dataset.html === html) return false;
  el.dataset.html = html;
  el.innerHTML = html;
  return true;
}

// 自愈期间的遮罩（2026-12-14 与 mac 对齐）：盖住整个界面吞掉所有点击，
// 只在日志回一句黄三角提示。按钮外观不变、不置灰 —— 用户不操作时完全无感。
function renderHealMask(s) {
  const mask = $("healMask");
  if (!mask) return;
  if (s.healing) {
    mask.classList.remove("heal-mask-hidden");
    mask.onclick = () => { send({ cmd: "healingBlocked" }); };
  } else {
    mask.classList.add("heal-mask-hidden");
    mask.onclick = null;
  }
}

function render(s) {
  last = s;
  renderHealMask(s);
  renderStatus(s);
  renderLink(s);
  renderLinkTip(s);
  renderQuality(s);
  renderAbout(s);
  renderRows(s);
  renderParams(s);
  renderLaunch(s);
  renderChip(s);
  renderHint(s);
  renderLog(s);
  applyRightLayout(layoutRows);   // 整帧右栏都写完了，最后才量高度
  syncRightScrollbar();           // 滚动条跟在布局后面更新
  syncLogScrollbar();
}

// 轻量确认框（WebView2 里 window.confirm 行为不可靠）
let modalResolve = null;
function confirmBox(title, body, okText) {
  return new Promise((resolve) => {
    modalResolve = resolve;
    $("modalTitle").textContent = title;
    $("modalBody").textContent = body;
    $("modalOk").textContent = okText || "确认";
    $("modal").classList.remove("modal-hidden");
  });
}
function closeModal(ok) {
  $("modal").classList.add("modal-hidden");
  if (modalResolve) { modalResolve(ok); modalResolve = null; }
}

function bind() {
  bindScrollbars();
  $("btnMirror").onclick = () => {
    if (!g_last) return;
    send({ cmd: g_last.running ? "stop" : "start" });
  };
  $("btnShortcuts").onclick = () => openShortcuts();
  $("shortcutClose").onclick = () => closeShortcuts();
  $("shortcutModal").onclick = (e) => { if (e.target === $("shortcutModal")) closeShortcuts(); };
  $("btnReset").onclick = async () => {
    const ok = await confirmBox(
      "重置 App",
      "会断开所有连接，并清空 IP 记录、机型缓存和画质设置。重置后不会自动探测，点「开始探测」或重启 App 才会重新开始。此操作不可撤销。",
      "重置");
    if (ok) send({ cmd: "reset" });
  };
  $("modalCancel").onclick = () => closeModal(false);
  $("modalOk").onclick = () => closeModal(true);
  $("modal").onclick = (e) => { if (e.target === $("modal")) closeModal(false); };
}

// 前端错误也写回后端日志，方便在没有 devtools 的情况下定位
window.onerror = function (msg, src, line, col) {
  try { send({ cmd: "jsError", value: msg + " @" + line + ":" + col }); } catch (e) {}
};

bind();

// 首屏：主动拉一次（不依赖后端推送）
async function pullOnce() {
  try {
    const raw = await send({ cmd: "snapshot" });
    if (raw && raw.length > 2) {
      const snap = typeof raw === "string" ? JSON.parse(raw) : raw;
      if (snap && snap.version) render(snap);
    }
  } catch (e) {}
}

// 等宿主绑定出现（WebView2 里 window.host 可能晚几百毫秒才注入）
let tries = 0;
function boot() {
  tries++;
  if (typeof window.host !== "function") {
    if (tries < 40) {
      setTimeout(boot, 200);
    } else {
      // 8 秒还没拿到宿主绑定：把原因直接写在界面上，别让用户面对一片空白
      const t = document.getElementById("hintText");
      if (t) t.textContent = "前端未连上后端（host 未就绪），请把日志发给开发者";
      const d = document.getElementById("hintDot");
      if (d) d.className = "dot dot-bad";
    }
    return;
  }
  isWebview = true;
  subscribe(render);
  pullOnce();
  setInterval(pullOnce, 2000);   // 兜底轮询：推送坏了也能更新
  return;
}
boot();

// ---------- 快捷操作弹窗 ----------

const SHORTCUTS = [
  { icon: `↩`, label: "返回", code: 4, key: "Alt+B" },
  { icon: `⌂`, label: "回桌面", code: 3, key: "Alt+H" },
  { icon: `≣`, label: "最近任务", code: 187, key: "Alt+S" },
  { icon: `⟳`, label: "旋转屏幕", code: 0, key: "Alt+← / →", rotate: true },
  { icon: `＋`, label: "音量加", code: 24, key: "Alt+↑" },
  { icon: `－`, label: "音量减", code: 25, key: "Alt+↓" },
];

function openShortcuts() {
  const body = $("shortcutBody");
  const items = SHORTCUTS.map((s) => {
    return `<button class="sc-item" data-code="${s.code}" data-rotate="${s.rotate ? 1 : 0}" data-label="${s.label}">
      <span class="sc-icon">${s.icon}</span>
      <span class="sc-label">${s.label}</span>
      <span class="sc-key">${s.key}</span>
    </button>`;
  }).join("");
  body.innerHTML = `<div class="sc-grid">${items}</div>`;
  $("shortcutModal").classList.remove("modal-hidden");

  body.querySelectorAll(".sc-item").forEach((b) => {
    b.onclick = () => {
      if (b.dataset.rotate === "1") {
        send({ cmd: "rotate" });
      } else {
        send({ cmd: "keyevent", key: b.dataset.label, value: parseInt(b.dataset.code) });
      }
      // 点按钮只发命令，不关闭弹窗；关闭用「关闭」按钮
    };
  });
}

function closeShortcuts() {
  $("shortcutModal").classList.add("modal-hidden");
}
