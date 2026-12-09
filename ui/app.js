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
let lastScanRunning = false;
let g_last = null;
let logAutoScroll = true;

// ---------- 图标 ----------
const ICON_USB = `<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="#EB9933" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="8.5" y="2.5" width="7" height="6" rx="1.6"/><path d="M12 8.5v4"/><path d="M12 12.5c-2.4 0-3.6 1.6-3.6 3.4 0 1 .3 1.8.9 2.6"/><path d="M12 12.5c2.4 0 3.6 1.6 3.6 3.4 0 1-.3 1.8-.9 2.6"/><path d="M9.3 20.5h5.4"/></svg>`;
const ICON_WIFI = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#5C6BF2" stroke-width="2.2" stroke-linecap="round"><path d="M3 9a16 16 0 0 1 18 0"/><path d="M6.5 12.5a11 11 0 0 1 11 0"/><path d="M10 16a6 6 0 0 1 4 0"/><circle cx="12" cy="19.5" r="1.2" fill="#5C6BF2" stroke="none"/></svg>`;
const ICON_WIFI_WHITE = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#FFFFFF" stroke-width="2.2" stroke-linecap="round"><path d="M3 9a16 16 0 0 1 18 0"/><path d="M6.5 12.5a11 11 0 0 1 11 0"/><path d="M10 16a6 6 0 0 1 4 0"/><circle cx="12" cy="19.5" r="1.2" fill="#FFFFFF" stroke="none"/></svg>`;
// 透明占位图标：与 ICON_WIFI 同尺寸，用来撑住行高（不可见）
const ICON_WIFI_TRANSPARENT = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="transparent" stroke-width="2.2" style="visibility:hidden"><path d="M3 9a16 16 0 0 1 18 0"/><path d="M6.5 12.5a11 11 0 0 1 11 0"/><path d="M10 16a6 6 0 0 1 4 0"/><circle cx="12" cy="19.5" r="1.2" fill="transparent" stroke="none"/></svg>`;
const ICON_REFRESH = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#1f2328" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" style="vertical-align:-1px;margin-right:3px"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>`;
const ICON_NONE = `<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#DE5257" stroke-width="2.2" stroke-linecap="round"><rect x="7" y="2" width="10" height="20" rx="2.4"/><path d="M4 4l16 16"/></svg>`;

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
    const connText = st.isUsb ? "USB 有线 · " + esc(st.addr) : esc(st.addr);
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

function renderUSB(s) {
  const u = s.usb;
  $("cardUSB").innerHTML = `
    <div class="card-head"><span style="font-size:11px">🔌</span><span>USB 插线探测</span>
      <span class="spacer"></span>${u.present ? '<span class="card-badge badge-in">已插入</span>' : ''}</div>
    <div class="card-desc" style="margin-top:6px">插上数据线会自动探测并切无线。</div>
    ${u.present
      ? `<div class="card-note"><strong>${esc(u.label)}</strong> <span style="opacity:.7">${esc(u.serial)}</span></div>`
      : `<div class="card-note">当前没有 USB 设备</div>`}`;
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
        <div class="about-bullet"><i>✓</i><span>局域网探测 + mDNS，没连也能认出是哪台</span></div>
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
function renderRows(s) {
  // 三个阶段（与 macOS 一致）：scanning → finishing → identifying，任一阶段都显示探测行
  const stage = (s.scan && s.scan.stage) || "";
  const scanning = stage === "scanning" || stage === "finishing" || stage === "identifying"
                   || (s.scan && (s.scan.running || s.scan.filling || s.scan.pending));
  // 探测中：显示转圈 + 文案 + 百分比 + 进度条（与 macOS 一致）
  if (scanning) {
    const pct = Math.round((s.scan.progress || 0) * 100);
    const text = s.scan.phase || "正在探测…";
    // 识别阶段：进度条整条彩色渐变 + 色相流动，不显示百分比
    const identifying = !!(s.scan && s.scan.identifying);
    const row = $("rows");
    const already = row.querySelector(".detecting-row");
    if (already) {
      // 关键：探测行已存在时只更新内容，不重建 DOM。
      // 重建会让 .spin 的 CSS 动画从头开始 → 视觉上"抽搐/倒转"。
      const t = row.querySelector(".detecting-text");
      if (t) t.textContent = text;
      const pctEl = row.querySelector(".detecting-pct");
      if (identifying) {
        if (pctEl) pctEl.remove();
      } else if (pctEl) {
        pctEl.textContent = pct + "%";
      }
      const bar = row.querySelector(".detecting-bar");
      if (bar) {
        const isFlow = bar.classList.contains("flow");
        if (identifying && !isFlow) {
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
      return;
    }
    // 首次创建
    const pctHtml = identifying ? "" : `<span class="detecting-pct">${pct}%</span>`;
    const barHtml = identifying
      ? `<div class="detecting-bar flow"></div>`
      : `<div class="detecting-bar"><i style="width:${pct}%"></i></div>`;
    setHTML("rows", `
      <div class="detecting-row">
        <div class="detecting-line">
          <span class="spin"></span>
          <span class="detecting-text">${esc(text)}</span>
          ${pctHtml}
        </div>
        ${barHtml}
      </div>`);
    return;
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
    return;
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
      !r.usb && !r.wifi ? `<span class="tag tag-bad">${esc(r.state)}</span>` : "",
    ].join("");
    let pick = "";
    if (r.picked) {
      pick = `<span class="picked-capsule">已选</span>`;
    } else if (r.canPick) {
      pick = `<button class="pill" data-pick="${esc(r.addr)}">选用</button>`;
    }
    return `<div class="row">
      <div class="row-icons ${single ? "single" : ""}">${icons}</div>
      <div class="row-main">
        <div class="row-title">${esc(r.title)}</div>
        <div class="row-sub">${esc(r.sub)}</div>
      </div>
      <div class="row-right">
        ${r.addr ? `<span class="row-addr">${esc(r.addr)}</span>` : ""}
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
    const ready = s.status.hasDevice || s.usb.present || s.rows.length > 0;
    btn.disabled = !ready || s.busy;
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

function renderLog(s) {
  const el = $("log");
  const atBottom = el.scrollTop + el.clientHeight >= el.scrollHeight - 24;
  el.textContent = s.log.join("\n");
  if (atBottom || logAutoScroll) el.scrollTop = el.scrollHeight;
  logAutoScroll = true;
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

function render(s) {
  last = s;
  // 探测结束（scan running → false）时，通知后端按行数调整窗口高度
  if (lastScanRunning && !s.scan.running) {
    setTimeout(() => send({ cmd: "fitWindow" }), 300);
  }
  lastScanRunning = s.scan.running;
  renderStatus(s);
  renderUSB(s);
  renderQuality(s);
  renderAbout(s);
  renderRows(s);
  renderParams(s);
  renderLaunch(s);
  renderChip(s);
  renderHint(s);
  renderLog(s);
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
