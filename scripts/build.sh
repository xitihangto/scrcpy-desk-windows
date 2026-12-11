#!/bin/bash
# 交叉编译 Windows 版（amd64 + arm64）并打包成可直接运行的目录与 zip。
# 在 macOS 上执行；纯 Go 实现，不需要 mingw。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DIST="$ROOT/dist"
VENDOR="$ROOT/vendor-bin/scrcpy-win64/scrcpy-win64-v3.3.3"
VER="${1:-0.1.0}"

if [ ! -d "$VENDOR" ]; then
  echo "❌ 缺少 scrcpy Windows 二进制，先跑 scripts/fetch-scrcpy.sh"
  exit 1
fi
if [ ! -f "$ROOT/Resources/icon.ico" ]; then
  echo "❌ 缺少 Resources/icon.ico"
  exit 1
fi

rm -rf "$DIST"
mkdir -p "$DIST"

# scrcpy 官方只发 win64（x64），ARM 机器上由系统模拟运行
SC_FILES=(adb.exe AdbWinApi.dll AdbWinUsbApi.dll scrcpy.exe SDL2.dll \
          avcodec-61.dll avformat-61.dll avutil-59.dll swresample-5.dll swscale-8.dll \
          libusb-1.0.dll scrcpy-server icon.png)

pack() {
  local arch="$1" suffix="$2" goarch="$3"
  local out="$DIST/ScrcpyDesk-Windows-$arch"
  echo "== 编译 windows/$goarch"
  ( cd "$ROOT" && GOOS=windows GOARCH="$goarch" go build -trimpath \
      -ldflags "-s -w -H=windowsgui -X main.buildChannel=${CHANNEL:-dev}" -o "$out/ScrcpyDesk.exe" . )
  mkdir -p "$out/bin" "$out/Resources"
  for f in "${SC_FILES[@]}"; do
    if [ -f "$VENDOR/$f" ]; then cp "$VENDOR/$f" "$out/bin/"; fi
  done
  cp "$ROOT/Resources/icon.ico" "$out/Resources/"
  cp "$ROOT/Resources/icon.png" "$out/Resources/"
  # 根目录也放一份图标，方便用户直接看到
  cp "$ROOT/Resources/icon.ico" "$out/"
  ( cd "$DIST" && zip -qr "ScrcpyDesk-Windows-$arch.zip" "ScrcpyDesk-Windows-$arch" )
  echo "   → dist/ScrcpyDesk-Windows-$arch.zip"

  # 调试版（慢扫描）：只在本地桌面生成，不进 dist、不进 zip、不进 git。
  # 用途：把扫描拖到约 6 秒，让平时一闪而过的时序问题肉眼可见。
  local slowdir="$HOME/Desktop/ScrcpyDesk-Windows-$arch"
  if [ -d "$slowdir" ]; then
    ( cd "$ROOT" && GOOS=windows GOARCH="$goarch" go build -tags slowscan -trimpath \
        -ldflags "-s -w -H=windowsgui" -o "$slowdir/ScrcpyDesk-slow.exe" . )
    echo "   → ~/Desktop/ScrcpyDesk-Windows-$arch/ScrcpyDesk-slow.exe（调试版·慢扫描）"
  fi
}

pack amd64 "" amd64
pack arm64 "" arm64

echo
echo "✅ 产物："
ls -lh "$DIST"/*.zip | sed 's/^/   /'
