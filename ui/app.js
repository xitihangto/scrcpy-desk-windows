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
// 投屏方式开关专用（currentColor：选中侧保留原色，未选中侧由 CSS 置 85% 白 —— 2026-12-18 与 mac 对齐）
const ICON_USB_SW = ICON_USB.replace('fill="#EB9933"', 'fill="currentColor"');
const ICON_WIFI_SW = ICON_WIFI.split('#5C6BF2').join('currentColor');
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
// 「画质与参数」三行左侧图标（对应 mac 的 SF Symbols：rectangle.expand.vertical / speedometer / film）
// ⚠️ 用户 2026-12-19 提供 SVG，颜色改成 mac 的 Theme.accent（#5C6BF2，与 --accent 同值），按原 viewBox 比例缩到 ~12px 高
const ICON_PARAM_SIZE = `<svg width="13.5" height="10.8" viewBox="0 0 1296 1024" fill="#5C6BF2" xmlns="http://www.w3.org/2000/svg"><path d="M1197.317512 0.546097H100.004C45.326045 0.546097 1.023932 46.076928 1.023932 102.051863v662.142524c0 55.974935 44.370375 101.437504 98.911806 101.437504h513.94547v86.897674H264.720485a35.223252 35.223252 0 0 0-34.813679 35.701086c0 19.727751 15.563762 35.701087 34.813679 35.701087h767.880542c19.181655 0 34.813679-15.973335 34.813679-35.701087a35.223252 35.223252 0 0 0-34.813679-35.701086h-349.160723V865.631891h513.94547c54.541431 0 98.911806-45.530831 98.911806-101.437504v-662.142524c0-55.974935-44.370375-101.505766-98.980068-101.505766z m29.35271 763.64829c0 16.519432-13.106326 30.035331-29.35271 30.035331H100.004a29.69402 29.69402 0 0 1-29.35271-30.035331v-662.142524c0-16.587694 13.174588-30.035331 29.35271-30.035331H1197.317512c16.178121 0 29.35271 13.447637 29.35271 30.035331v662.142524zM153.726285 200.34931l88.877275 50.787014a34.131058 34.131058 0 0 0 33.858009-59.251516l-88.877275-50.787015a34.131058 34.131058 0 1 0-33.858009 59.251517z m177.822812 101.642291l88.877275 50.787014a34.131058 34.131058 0 1 0 33.858009-59.251517l-88.877275-50.855276a34.131058 34.131058 0 0 0-33.858009 59.319779zM509.235384 403.497367l88.945537 50.787014a34.131058 34.131058 0 0 0 33.85801-59.251517l-88.877275-50.787014a34.131058 34.131058 0 1 0-33.926272 59.251517z m177.822812 101.574028l88.877275 50.855277a34.131058 34.131058 0 0 0 33.926272-59.319779l-88.945537-50.787014a34.131058 34.131058 0 1 0-33.85801 59.251516z m177.822812 101.642291l88.877275 50.787014a34.131058 34.131058 0 0 0 33.858009-59.251517l-88.877275-50.787014a34.131058 34.131058 0 0 0-33.858009 59.251517z m177.822812 101.574028l66.623825 38.090261a34.131058 34.131058 0 0 0 33.858009-59.251517l-66.623825-38.09026a34.131058 34.131058 0 1 0-33.858009 59.251516z"/></svg>`;
const ICON_PARAM_RATE = `<svg width="14" height="12" viewBox="0 0 1185 1024" fill="#5C6BF2" xmlns="http://www.w3.org/2000/svg"><path d="M992.633263 971.829895a40.421053 40.421053 0 1 1-56.589474-57.344 477.776842 477.776842 0 0 0 141.850948-339.536842 485.052632 485.052632 0 0 0-970.105263 0 477.776842 477.776842 0 0 0 141.904842 339.536842 40.421053 40.421053 0 1 1-57.45179 56.966737A560.613053 560.613053 0 0 1 592.842105 13.473684c310.810947 0 563.469474 250.610526 565.894737 561.475369a557.810526 557.810526 0 0 1-166.103579 396.880842zM67.368421 660.210526a40.421053 40.421053 0 1 1 0-80.842105h80.842105a40.421053 40.421053 0 1 1 0 80.842105h-80.842105z m970.105263 0a40.421053 40.421053 0 1 1 0-80.842105h80.842105a40.421053 40.421053 0 1 1 0 80.842105h-80.842105zM200.380632 244.250947a40.582737 40.582737 0 1 1 57.344-57.344l40.421052 40.421053a40.582737 40.582737 0 1 1-57.344 57.344l-40.421052-40.421053z m687.157894 687.157895a40.582737 40.582737 0 0 1 57.344-57.344l40.421053 40.421053a40.582737 40.582737 0 0 1-57.344 57.344l-40.421053-40.421053z m40.421053-744.501895a40.582737 40.582737 0 1 1 57.344 57.344l-40.421053 40.421053a40.582737 40.582737 0 1 1-57.344-57.344l40.421053-40.421053z m-687.157895 687.157895a40.582737 40.582737 0 0 1 57.344 57.344l-40.421052 40.421053a40.582737 40.582737 0 0 1-57.344-57.344l40.421052-40.421053zM552.421053 94.315789a40.421053 40.421053 0 1 1 80.842105 0v80.842106a40.421053 40.421053 0 1 1-80.842105 0v-80.842106z m148.749473 436.924632l-40.421052 10.940632c-29.642105 7.006316-58.745263 16.330105-86.878316 27.917473a52.978526 52.978526 0 0 0-15.36 67.476211 35.947789 35.947789 0 0 0 52.11621 16.976842 837.093053 837.093053 0 0 0 88.549053-94.962526l9.701053-10.940632 20.156631-24.252632-27.863579 6.844632z m-61.44-67.47621l40.421053-10.940632c31.959579-8.084211 65.913263-16.168421 99.866947-23.821474l32.714106-7.653052 12.934736-2.856421a40.421053 40.421053 0 0 1 40.421053 64.673684c0 1.994105-4.042105 5.658947-8.08421 10.13221l-21.396211 26.677895c-22.635789 27.486316-45.271579 54.972632-67.098947 80.842105l-9.701053 11.317895a684.732632 684.732632 0 0 1-106.711579 110.69979 116.789895 116.789895 0 0 1-166.965895-47.696843 133.820632 133.820632 0 0 1 43.654737-173.379368 489.903158 489.903158 0 0 1 109.945263-37.995789z"/></svg>`;
const ICON_PARAM_CODEC = `<svg width="12" height="12" viewBox="0 0 1024 1024" fill="#5C6BF2" xmlns="http://www.w3.org/2000/svg"><path d="M1006.933333 383.624533h-207.5648v256.750934H1006.933333v204.8H17.066667v-204.8h207.5648v-256.750934H17.066667v-204.8h989.866666v204.8zM258.7648 678.980267H197.563733v103.799466h103.799467v-102.638933H258.7648v-1.160533z m436.394667 103.799466v-103.799466h-103.799467v103.799466h103.799467z m70.075733-103.799466v1.160533h-42.5984v102.638933h103.799467v-103.799466h-61.201067z m192.443733 103.799466v-103.799466h-103.799466v103.799466h103.799466z m-525.038933 0v-103.799466H328.840533v103.799466h103.799467z m131.242667 0v-103.799466h-103.765334v103.799466h103.765334z m-393.762134 0v-103.799466H66.321067v103.799466h103.799466z m122.7776-399.1552v256.750934h438.203734v-256.750934H292.898133z m8.465067-38.6048V241.220267H197.563733v103.799466h103.799467z m393.796267 0V241.220267h-103.799467v103.799466h103.799467z m131.2768 0V241.220267h-103.799467v103.799466h103.799467z m131.242666 0V241.220267h-103.799466v103.799466h103.799466z m-525.038933 0V241.220267H328.840533v103.799466h103.799467z m131.242667 0V241.220267h-103.765334v103.799466h103.765334z m-393.762134 0V241.220267H66.321067v103.799466h103.799466z"/></svg>`;

function toneClass(tone) {
  return tone === "warn" ? "dot-warn" : tone === "accent" ? "dot-accent" : tone === "bad" ? "dot-bad" : "";
}

// ---------- 左栏 ----------
function renderStatus(s) {
  const st = s.status || {};
  // 僵死期间（别人的 server 占着 5037）：第三行换文案 + 「重新探测」临时变「尝试恢复」。
  // ⚠️ 2026-12-16 用户定：第三行文字太小、不宜加按钮，原来的 `›` 可点入口太难点中，
  //    改成箭头指向右上角按钮，由按钮来重开弹窗。
  const stuckActive = !!(s.stuck && s.stuck.active);
  // 投屏中僵死：按钮禁用（沿用「投屏中不弹窗、不让用户误点掐断画面」）
  const stuckLocked = stuckActive && !!s.running;
  // ⚠️ 2026-12-16 用户定：**僵死期间按钮必须可点**（除非投屏中）。
  //    僵死时它的唯一作用是重开修复弹窗（stuckReopen），跟扫描忙不忙毫无关系 ——
  //    原来把 scan.pending / filling / redetect / busy 也算进禁用条件，
  //    于是「初始化被闸门拦下 → 弹窗 → 直接关掉」这条路上 scanFound 一直是 -1（pending=true），
  //    按钮就永远灰着，用户再也打不开弹窗。mac 端的禁用条件没有这几项，所以没这个问题。
  const scanBusy = (!!(s.scan && (s.scan.running || s.scan.filling || s.scan.redetect || s.scan.pending))) || !!s.busy;
  const btnDisabled = stuckActive ? stuckLocked : scanBusy;
  // 圆点颜色即 adb server 状态：绿 = 正常 / 橙黄 = 真自愈中 / 红 = 失去响应
  const dotColor = st.server === "stuck" ? "#DE5257"
                 : st.server === "healing" ? "#EB9933" : "#2BAD70";
  // ⚠️ 四行恒定（不随选没选设备跳变）；第 ②③④ 行统一字重 500（2026-12-15 用户定）。
  // 标题行**无圆点**，纯「系统信息」四个字 + 重新探测按钮。
  const html = `
    <div class="sys-head"><span class="sys-title">系统信息</span><span class="spacer"></span>
      <button class="hero-redetect" id="btnRedetect"${stuckActive ? ' style="color:#FF375F"' : ""} ${btnDisabled ? "disabled" : ""}>${ICON_REFRESH}${stuckActive ? "尝试恢复" : "重新探测"}</button></div>
    <div class="sys-line">${esc(st.os || "Windows")}</div>
    <div class="sys-row"><span class="sys-dot" style="background:${dotColor}"></span>
      <span class="sys-line">${esc(stuckActive ? "adb server · 无响应，点击按钮解决 ↑" : (st.label || "adb server · 正常"))}</span></div>
    <div class="sys-line">当前已探测在线设备数量：共 ${st.devices ?? 0} 台</div>`;
  // 内容没变就不重建 DOM：否则每 2 秒重建会把 hover 状态清掉，导致按钮"抽搐"
  const prev = $("cardStatus").dataset.html || "";
  if (prev === html) return;
  $("cardStatus").dataset.html = html;
  $("cardStatus").innerHTML = html;
  // 僵死期间「重新探测」必然失败 → 临时变成「尝试恢复」，点了重开修复弹窗；恢复后自动还原。
  $("btnRedetect").onclick = () => send({ cmd: stuckActive ? "stuckReopen" : "redetect" });
}

function renderLink(s) {
  const L = s.link || {};
  const mode = L.mode === "usb" ? "usb" : "wifi";
  const support = L.support || "none";
  const SUPPORT = { usbOnly: "USB", wifiOnly: "WIFI", both: "USB / WIFI" };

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
          <span class="link-ico usb">${ICON_USB_SW}</span>
          <span class="link-ico wifi">${ICON_WIFI_SW}</span>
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
        $("linkModeText").textContent = "当前投屏方式：" + (next === "usb" ? "USB（有线）" : "WIFI（无线）");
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
  const modeText = "当前投屏方式：" + (mode === "usb" ? "USB（有线）" : "WIFI（无线）");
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
      <div class="about-lines">把 scrcpy 包装成图形界面：插线读 IP、打开无线通道、挑画质、一键投屏。</div>
      <div class="about-bullets">
        <div class="about-bullet"><i>✓</i><span>局域网探测，设备在线状态实时更新</span></div>
        <div class="about-bullet"><i>✓</i><span>品牌型号、画质参数、信息齐全</span></div>
        <div class="about-bullet"><i>✓</i><span>USB插线主动探测，有线无线投屏均可选</span></div>
      </div>
    </div>
    <div class="about-foot">基于开源项目 · scrcpy ${esc(s.scrcpy || "?")} · Apache-2.0</div>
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
        ${r.showAddr ? `<span class="row-addr">${esc(displayAddr(safeSerial(r.showAddr)))}</span>` : ""}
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
    <div class="param"><span class="param-ico">${ICON_PARAM_SIZE}</span><span class="param-label">分辨率</span>
      ${seg("segSize", SIZE_OPTS, q.maxSize, null, dis)}</div>
    <div class="param"><span class="param-ico">${ICON_PARAM_RATE}</span><span class="param-label">码率</span>
      ${seg("segBitrate", q.bitrates.map((b) => [b, b]), q.bitrate, null, dis)}</div>
    <div class="param"><span class="param-ico">${ICON_PARAM_CODEC}</span><span class="param-label">编码</span>
      ${seg("segCodec", [["h264", "H.264"], ["h265", "H.265"]], q.codec, null, dis)}
      <span class="param-label param-label-inline">帧率</span>
      ${seg("segFps", [["0", "不限"], ["60", "60"], ["30", "30"]], q.fps, null, dis)}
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
  renderStuck(s);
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


// ---------- 僵死修复弹窗（别人的 server，2026-12-16 用户定，设计稿 v0.10）----------
//
// ⛔ 三条红线：绝不无感自发执行 / 授权只对本次生效（勾选不落盘、不记忆）/
//    先摆事实（进程名 + 进程号 + 路径 + 完整命令）再让用户勾。
// ⚠️ 独立弹窗，不复用 shortcutModal（那是按钮网格）；z-index 必须高于 .heal-mask。

// Win 徽标 + 电源图标：用户 2026-12-16 提供的现成 SVG，颜色跟随文字
const STUCK_WIN_LOGO = `<svg fill="currentColor" aria-hidden="true" viewBox="0 0 1024 1024" xmlns="http://www.w3.org/2000/svg"><path d="M180.532703 507.367493c158.678976-65.355497 235.486292-30.474059 304.269865 16.21838l-79.440283 273.0447c-69.018933-46.431495-144.083559-84.635609-303.396985-18.776645l77.643358-270.088368L180.532703 507.367493z"></path><path d="M526.399965 549.988196c68.989257 46.397726 139.539057 80.43903 301.656341 24.985044l-75.661214 263.243473c-159.14151 65.832358-235.541551 28.585035-304.439734-18.128893L526.399965 549.988196z"></path><path d="M498.022661 474.363821c-41.512463-27.970028-86.198198-54.113455-149.667741-54.582129-41.86448-0.322341-91.709725 11.587919-155.011446 37.731346l78.410837-271.752264c159.198815-65.822125 235.701187-28.520567 304.673048 18.128893L498.022661 474.363821z"></path><path d="M922.033677 249.996774c-158.988014 65.700351-235.394195 28.753881-304.214606-17.613146l-78.428234 271.986601c68.7672 46.62797 151.876036 84.896552 304.315914 16.685008L922.033677 249.996774z"></path></svg>`;
const STUCK_POWER = `<svg fill="currentColor" aria-hidden="true" viewBox="0 0 1024 1024" xmlns="http://www.w3.org/2000/svg"><path d="M512.006302 355.409005c24.207151 0 44.294171-20.08702 44.294171-44.295747V44.295747C556.300473 20.08702 536.213454 0 512.006302 0c-24.725516 0-44.295747 19.570231-44.295746 44.295747V311.113258c0 24.725516 19.570231 44.295747 44.295746 44.295747z"></path><path d="M913.776634 276.092928c-53.569588-80.877473-124.996755-141.029817-214.281502-178.227594-15.801453-6.582757-32.44899 1.033578-38.625248 15.966889-6.187287 14.944339 0.55933 32.857064 15.4501 39.153066 78.856009 33.361249 141.129079 85.503364 188.007194 156.073418 46.878116 70.559025 70.570054 148.348368 70.570054 233.334944 0 57.174506-11.340997 112.285007-33.484143 164.315257-22.154176 52.020796-52.537585 97.350121-90.140285 134.95282s-82.932024 67.986109-134.95282 90.140285c-52.03025 22.143147-107.140751 33.482568-164.313682 33.482568-57.176081 0-112.29446-11.339421-164.315256-33.482568-52.020796-22.154176-97.350121-52.537585-134.952821-90.140285-37.602699-37.604275-67.998714-82.9336-90.140285-134.95282-22.1526-52.03025-33.482568-107.140751-33.482568-164.315257 0-83.965602 22.65836-161.227128 68.504474-231.795606 45.846114-70.570054 107.558279-123.337673 184.402277-156.590207 14.835625-6.417321 22.790708-23.460328 15.966888-38.108459-7.09797-15.253152-24.328471-22.450384-39.142037-15.966889-87.702869 38.338493-157.625361 98.382123-210.162946 178.731778S29.873711 447.099657 29.873711 542.393651c0 65.41792 12.659754 127.832792 38.119488 186.973617 25.536938 59.328318 60.394983 110.613321 103.019044 153.503653 42.877728 43.140849 94.217876 77.866547 153.502078 103.019044 59.70173 25.328962 122.074061 38.110035 187.490406 38.110035 65.416344 0 127.700444-12.965416 186.973617-38.110035 59.711183-25.339991 111.128534-59.878194 154.018866-103.019044 42.625636-42.890333 77.040945-94.361253 102.502255-153.503653 25.538513-59.326743 38.626824-121.555697 38.626824-186.973617 0-96.842786-26.780067-185.434279-80.349655-266.300723z"></path></svg>`;

// 按钮图标用**系统图标字体**（Segoe Fluent Icons，Win10 回落 Segoe MDL2 Assets）—— 别自己画
const ICO_COPY = `<span class="ico-font">\uE8C8</span>`;
const ICO_CMD = `<span class="ico-font">\uE756</span>`;

let stuckAgreed = false;     // 勾选框：只存在于弹窗生命周期内，关掉即失效
let stuckCopiedUntil = 0;  // 「复制命令」点完：图标换绿色勾，直到这个时间戳（2 秒）
let stuckShownPrev = false;

// 占用者路径 hover 提示：停 200ms 弹出完整路径（2026-12-16 用户定）
let pathTipTimer = null;
function showPathTip(anchor) {
  const tip = $("pathTip");
  if (!tip || !anchor) return;
  tip.textContent = anchor.textContent;
  tip.classList.remove("path-tip-hidden");
  // 定位基准是**整条占用者胶囊**（.stuck-fact），不是里面那段路径文字 ——
  // 路径是 flex:1，宽度会随右侧胶囊变化，拿它当基准气泡就会偏。
  const box = anchor.closest(".stuck-fact") || anchor;
  const r = box.getBoundingClientRect();
  const tr = tip.getBoundingClientRect();
  // 2026-12-16 用户定：气泡在占用者胶囊**正上方**、水平居中，带朝下的尾巴，
  // **气泡主体底边**距胶囊顶边 4px（纯边到边，不含投影晕染）；
  // 尾巴尖因此会落进胶囊内部 —— 用户明确接受。
  const GAP = 4, EDGE = 8;
  const center = r.left + r.width / 2;
  let left = center - tr.width / 2;
  if (left < EDGE) left = EDGE;
  if (left + tr.width > window.innerWidth - EDGE) left = Math.max(EDGE, window.innerWidth - EDGE - tr.width);
  let top = r.top - GAP - tr.height;
  if (top < EDGE) top = EDGE;
  // 尾巴：正常情况就是气泡正中；被窗口边界挤过之后仍指向胶囊中心，但不许越出圆角
  let tailX = center - left;
  tailX = Math.max(18, Math.min(tr.width - 18, tailX));
  tip.style.left = left + "px";
  tip.style.top = top + "px";
  tip.style.setProperty("--tail-x", tailX + "px");
}
function hidePathTip() {
  clearTimeout(pathTipTimer);
  const tip = $("pathTip");
  if (tip) tip.classList.add("path-tip-hidden");
}

function renderStuck(s) {
  const el = $("stuckModal");
  if (!el) return;
  const st = s.stuck || {};
  if (!st.shown) {
    if (!el.classList.contains("stuck-hidden")) el.classList.add("stuck-hidden");
    stuckShownPrev = false;
    stuckAgreed = false;
    hidePathTip();
    return;
  }
  // 与「快捷操作」互斥（用户定）：僵死弹窗一出，快捷操作直接关掉，不做叠加
  if (!stuckShownPrev) { closeShortcuts(); stuckAgreed = false; }
  stuckShownPrev = true;

  const recovered = st.phase === "recovered";
  const cleaning = st.phase === "cleaning";
  const failed = st.phase === "failed";
  const locked = recovered || cleaning;       // 倒计时 / ③ 执行中：全禁用，只留「关闭」
  const usable = !!st.canClean;
  const dis = locked ? "disabled" : "";

  const title = recovered
    ? `adb 服务已恢复，本窗口将在 ${st.countdown} 秒后自动关闭`
    : (failed ? "清理失败，请尝试重启电脑以恢复正常"
              : "检测到adb服务端口无响应，程序无法正常运行");
  const sub = recovered
    ? "设备会自动连回来，不用重开本 app。"
    : "共3种方法，任选其中1种。从左到右，本 app 介入得越来越深 —— 最右边是唯一会替你动手的一档。";
  // 2026-12-16 用户定：关闭按钮上方的时间文案（检测于 / 已恢复于）全部去掉，把位置让给按钮。

  // ③ 结果态（v0.11）：成功 = 绿底「清理成功」；失败 = 红底不变「清理失败」。
  // ⚠️ 结果态禁用但不变灰；执行期间（cleaning）仍照常变灰。
  const success = recovered && !!st.cleanedByApp;
  const done = success || failed;
  const cleanLabel = !usable ? "无法代执行"
    : (cleaning ? "正在清理…" : (success ? "清理成功" : (failed ? "清理失败" : "帮我清理")));
  const cleanNote = !usable
    ? "没查到进程号时这一档不可用 —— 只剩左边两条路。"
    : (failed ? "结束占用进程后 adb 服务未能恢复。这一档不会自动重试。"
      : (success ? "清理已完成，本窗口将在 3 秒后自动关闭。"
        : (recovered ? "服务已恢复，这一档没有执行过。"
          : (cleaning ? "正在结束占用进程并重启 adb 服务…"
                      : "勾选后按钮才可点。只对这一次有效，不保存、不记忆。"))));
  const cleanDisabled = !usable || !stuckAgreed || locked || failed;
  const cleanCls = success ? "stuck-btn ok result" : (failed ? "stuck-btn danger result" : "stuck-btn danger");

  const html = `
  <div class="stuck-sheet">
    <div class="stuck-head">
      <span class="stuck-dot" style="background:${recovered ? "var(--ok)" : "var(--bad)"}"></span>
      <div>
        <div class="stuck-title">${esc(title)}</div>
      </div>
      <div class="stuck-meta">
        <button class="stuck-ghost" id="stuckClose">关闭</button>
      </div>
    </div>

    <div class="stuck-fact">
      <span class="k">占用者</span>
      <span class="path">${esc(st.path || "未知程序（拿不到路径）")}</span>
      <span class="stuck-chip mono">${st.pid > 0 ? "进程号 " + st.pid : "无进程号"}</span>
      <span class="stuck-chip ${recovered ? "good" : "bad"}">${recovered ? "已恢复端口响应" : "不响应任何请求"}</span>
    </div>

    <!-- 2026-12-16 用户定：副标题与「占用者胶囊」上下换位 —— 胶囊在上、这行在下；整行加粗。 -->
    <div class="stuck-subline">${esc(sub)}</div>

    <div class="stuck-cols">
      <!-- ① 自己清理 -->
      <div class="stuck-card">
        <div class="stuck-card-head">
          <span class="stuck-badge" style="background:var(--ok)">1</span>
          <div>
            <div class="stuck-card-title">自己清理</div>
            <div class="stuck-card-sub">你动手，app 不碰任何进程</div>
            <span class="stuck-tag" style="color:var(--ok);background:rgba(43,173,112,.12)">你执行 · app 不碰进程</span>
          </div>
        </div>
        <div class="stuck-body">
          <div class="stuck-label">在命令行里执行这一行</div>
          <div class="stuck-term">
            <div class="stuck-term-bar">命令提示符</div>
            <div class="stuck-term-body">
              <div class="stuck-cmd">${esc(st.cmd || "")}</div>
              <div class="stuck-hint">回车后没有任何输出 = 已经结束掉了</div>
            </div>
          </div>
          <div class="stuck-step"><span class="n">①</span><span>点下方「复制命令」</span></div>
          <div class="stuck-step"><span class="n">②</span><span>点「打开命令行」</span></div>
          <div class="stuck-step"><span class="n">③</span><span>粘贴（Ctrl+V）后按回车</span></div>
          <div class="stuck-cost good">只影响占用 5037 的<b>这一个进程</b>，别的什么都不动。</div>
          <div class="stuck-actions">
            <button class="stuck-btn" id="stuckCopy" ${dis}>复制命令${Date.now() < stuckCopiedUntil ? '<span class="stuck-copied">\u2713</span>' : ICO_COPY}</button>
            <button class="stuck-btn" id="stuckOpen" ${dis}>打开命令行${ICO_CMD}</button>
          </div>
          <div class="stuck-note">app 只是帮你把命令摆好、把命令行打开 —— 按不按回车由你决定。</div>
        </div>
      </div>

      <!-- ② 重启电脑 -->
      <div class="stuck-card">
        <div class="stuck-card-head">
          <span class="stuck-badge" style="background:var(--warn)">2</span>
          <div>
            <div class="stuck-card-title">重启电脑</div>
            <div class="stuck-card-sub">不用学命令，但会关掉所有程序</div>
            <span class="stuck-tag" style="color:var(--warn);background:rgba(235,153,51,.12)">先存盘，再重启</span>
          </div>
        </div>
        <div class="stuck-body">
          <div class="stuck-big">⚠️ 先把所有没保存的工作存好</div>
          <div class="stuck-step"><span class="n">·</span><span>重启会关掉所有程序，没保存的内容会丢</span></div>
          <div class="stuck-step"><span class="n">·</span><span>重启后重新打开本 app，设备会自动连回来</span></div>
          <div class="stuck-label">怎么重启</div>
          <div class="stuck-muted"><span class="stuck-ico">${STUCK_WIN_LOGO}</span>开始 → <span class="stuck-ico sm">${STUCK_POWER}</span>电源 → 重启</div>
          <div class="stuck-cost">本 app <b>不会</b>替你重启，也<b>不会</b>倒计时自动重启 —— 这一下只能你自己按。</div>
          <div class="stuck-noaction">本 app 不提供重启按钮</div>
          <!-- 2026-12-16 用户定：换成用户视角的两行文案（原来那句是开发者视角 + 口语化），
               长度自然折成两行 —— 与 ③ 的说明行等高，三张卡底部的圆角矩形底边才能对齐。 -->
          <div class="stuck-note">重启会关闭所有正在运行的程序，未保存的文档、表格和编辑中的内容都会丢失，请先保存。</div>
        </div>
      </div>

      <!-- ③ 帮我清理（终极杀招） -->
      <div class="stuck-card sensitive${usable ? "" : " dim"}">
        <div class="stuck-card-head">
          <span class="stuck-badge" style="background:var(--bad)">3</span>
          <div>
            <div class="stuck-card-title">帮我清理${usable ? "" : '<span class="off">（暂不可用）</span>'}</div>
            <div class="stuck-card-sub">app 替你动手，只此一次</div>
            <span class="stuck-tag" style="color:var(--bad);background:rgba(222,82,87,.12)">app 替你执行 · 需当场授权</span>
          </div>
        </div>
        <div class="stuck-body">
          <div class="stuck-muted">本软件原则上不干预其他进程 —— 这是临时例外。</div>
          <div class="stuck-label">将结束这个进程</div>
          <div class="stuck-target">
            <div class="who">${esc(st.name || "未知程序")} · <span class="pid">${st.pid > 0 ? "进程号 " + st.pid : "无进程号"}</span></div>
            ${st.path ? `<div class="path">${esc(st.path)}</div>` : ""}
            <div class="exec"><span class="k">即将执行</span><span class="v">${esc(usable ? (st.cmd || "") : "（没有进程号可结束）")}</span></div>
          </div>
          <div class="stuck-cost">所有连着的安卓设备都会<b>断开</b>；别的正在用 adb 的程序（Android Studio 等）也会<b>断线</b>。</div>
          ${usable ? `<label class="stuck-check"><input type="checkbox" id="stuckAgree" ${stuckAgreed ? "checked" : ""} ${dis}><span>我已了解代价，同意结束上述进程</span></label>` : ""}
          <button class="${cleanCls}" id="stuckClean" ${cleanDisabled ? "disabled" : ""}>${cleanLabel}</button>
          <div class="stuck-note">${esc(cleanNote)}</div>
        </div>
      </div>
    </div>
  </div>`;

  if (el.dataset.html !== html) {
    el.dataset.html = html;
    el.innerHTML = html;
    $("stuckClose").onclick = () => send({ cmd: "stuckClose" });
    const cp = $("stuckCopy");
    if (cp) cp.onclick = () => {
      send({ cmd: "stuckCopy" });
      // 图标立刻换成绿色勾，2 秒后恢复（2026-12-16 用户定，取代冒泡）
      stuckCopiedUntil = Date.now() + 2000;
      if (last) renderStuck(last);
      setTimeout(() => { if (last) renderStuck(last); }, 2000);
    };
    const op = $("stuckOpen"); if (op) op.onclick = () => send({ cmd: "stuckOpenCmd" });
    // 占用者路径：hover 200ms 后弹出完整路径
    const pp = el.querySelector(".stuck-fact .path");
    if (pp) {
      pp.onmouseenter = () => { clearTimeout(pathTipTimer); pathTipTimer = setTimeout(() => showPathTip(pp), 200); };
      pp.onmouseleave = () => { hidePathTip(); };
    }
    const ag = $("stuckAgree");
    if (ag) ag.onchange = (e) => { stuckAgreed = e.target.checked; if (last) renderStuck(last); };
    const cl = $("stuckClean");
    // ⚠️ 点完**不要清勾选**（用户 2026-12-16 定）：保持勾选态，只在下次弹窗 / 下次开 app 时才重置。
    //    勾选只是「这次授权已给」的可见状态，清掉会让人以为没点过。
    if (cl) cl.onclick = () => { send({ cmd: "stuckClean" }); };
  }
  el.classList.remove("stuck-hidden");
}

