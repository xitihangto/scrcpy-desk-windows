#!/bin/bash
# 交叉编译 Windows 版（amd64 + arm64）并打包成可直接运行的目录与 zip。
# 在 macOS 上执行；纯 Go 实现，不需要 mingw。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DIST="$ROOT/dist"
VER="${1:-0.1.0}"

# ---------- 外带二进制：两套分开取，别混 ----------
#
# ① adb 那套：**保持 app 自带的 36.0.0**（2026-12-16 用户定：只升 scrcpy 内核，不升 adb）。
#    已实测 scrcpy 5.0.1 + adb 36.0.0 组合正常工作、无版本不匹配警告，
#    所以 3.3.3 的 adb.exe / AdbWinApi.dll / AdbWinUsbApi.dll 继续用（这三个必须同架构配套）。
ADB_VENDOR="$ROOT/vendor-bin/scrcpy-win64/scrcpy-win64-v3.3.3"
ADB_FILES=(adb.exe AdbWinApi.dll AdbWinUsbApi.dll)

# ② scrcpy 那套：**按架构各取原生包**（2026-12-16 用户定）。
#    5.0.1 起官方同时发 win64 与 winarm64 —— ARM 机器不再跑 x64 转译内核。
#    ⛔ 踩过的坑（临时评测版实测）：libusb-1.0.dll 必须与 scrcpy.exe 同架构，
#       混用会启动即 `0xC0000135`（STATUS_DLL_NOT_FOUND），日志里连一行 [scrcpy] 都没有。
VENDOR_AMD64="$ROOT/vendor-bin/scrcpy-win64/scrcpy-win64-v5.0.1"
VENDOR_ARM64="$ROOT/vendor-bin/scrcpy-winarm64/scrcpy-winarm64-v5.0.1"
SC_FILES=(scrcpy.exe scrcpy-server SDL3.dll \
          avcodec-63.dll avformat-63.dll avutil-61.dll swresample-7.dll \
          libusb-1.0.dll disconnected.png scrcpy.png)

for d in "$ADB_VENDOR" "$VENDOR_AMD64" "$VENDOR_ARM64"; do
  if [ ! -d "$d" ]; then
    echo "❌ 缺少 $d，先跑 scripts/fetch-scrcpy.sh"
    exit 1
  fi
done
if [ ! -f "$ROOT/Resources/icon.ico" ]; then
  echo "❌ 缺少 Resources/icon.ico"
  exit 1
fi

rm -rf "$DIST"
mkdir -p "$DIST"

pack() {
  local arch="$1" goarch="$2" vendor="$3"
  local out="$DIST/ScrcpyDesk-Windows-$arch"
  echo "== 编译 windows/$goarch"
  ( cd "$ROOT" && STAMP=$(date +%y%m%d-%H%M)
    GOOS=windows GOARCH="$goarch" go build -trimpath \
      -ldflags "-s -w -H=windowsgui -X main.buildChannel=${CHANNEL:-dev} -X main.buildStamp=$STAMP" -o "$out/ScrcpyDesk.exe" . )
  mkdir -p "$out/bin" "$out/Resources"

  # adb 那套（app 自带 36.0.0，三个文件必须同架构配套）
  for f in "${ADB_FILES[@]}"; do
    if [ -f "$ADB_VENDOR/$f" ]; then cp "$ADB_VENDOR/$f" "$out/bin/"; fi
  done
  # scrcpy 那套（按架构取原生包）
  for f in "${SC_FILES[@]}"; do
    if [ -f "$vendor/$f" ]; then cp "$vendor/$f" "$out/bin/"; fi
  done

  # 架构自检：别把 x64 的 scrcpy / libusb 装进 arm64 产物（混架构 = 启动即 0xC0000135）
  local want="x86-64"; [ "$goarch" = "arm64" ] && want="Aarch64"
  if ! file "$out/bin/scrcpy.exe" | grep -q "$want"; then
    echo "❌ $out/bin/scrcpy.exe 架构不对（应为 $want）："
    file "$out/bin/scrcpy.exe" | sed 's/^/   /'
    exit 1
  fi
  if ! file "$out/bin/libusb-1.0.dll" | grep -q "$want"; then
    echo "❌ $out/bin/libusb-1.0.dll 架构不对（应为 $want）—— 这正是 0xC0000135 的成因："
    file "$out/bin/libusb-1.0.dll" | sed 's/^/   /'
    exit 1
  fi

  cp "$ROOT/Resources/icon.ico" "$out/Resources/"
  cp "$ROOT/Resources/icon.png" "$out/Resources/"
  # 5.0.1 的 SCRCPY_ICON_DIR 约定：目录里要有 scrcpy.png（程序图标）+ disconnected.png（断开图标）
  cp "$ROOT/Resources/icon.png" "$out/Resources/scrcpy.png"
  cp "$vendor/disconnected.png" "$out/Resources/" 2>/dev/null || true
  # 根目录也放一份图标，方便用户直接看到
  cp "$ROOT/Resources/icon.ico" "$out/"
  ( cd "$DIST" && zip -qr "ScrcpyDesk-Windows-$arch.zip" "ScrcpyDesk-Windows-$arch" )
  echo "   → dist/ScrcpyDesk-Windows-$arch.zip"

  # 慢扫描调试：不再生成 slow.exe（避免装错版本），改为启动参数：
  #   ScrcpyDesk.exe --slow-scan=6
}

pack amd64 amd64 "$VENDOR_AMD64"
pack arm64 arm64 "$VENDOR_ARM64"

echo
echo "✅ 产物："
ls -lh "$DIST"/*.zip | sed 's/^/   /'
