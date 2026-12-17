#!/bin/bash
# 下载 scrcpy 官方 Windows 包到 vendor-bin（不进仓库）
# adb 保持 36.0.0（3.3.3 自带）；scrcpy 内核用 5.0.1（win64 + winarm64 原生包）。
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ADB_VER="3.3.3"
SC_VER="5.0.1"
DEST="$ROOT/vendor-bin"
mkdir -p "$DEST"
cd "$DEST"

fetch() {
  local pkg="$1" ver="$2" sub="$3"
  local target="$sub/$pkg-v$ver"
  if [ ! -d "$target" ]; then
    [ -f "$pkg-v$ver.zip" ] || curl -L --fail -o "$pkg-v$ver.zip" \
      "https://github.com/Genymobile/scrcpy/releases/download/v$ver/$pkg-v$ver.zip"
    mkdir -p "$sub"
    unzip -o -q "$pkg-v$ver.zip" -d "$sub"
  fi
}

fetch scrcpy-win64 "$ADB_VER" scrcpy-win64
fetch scrcpy-win64 "$SC_VER" scrcpy-win64
fetch scrcpy-winarm64 "$SC_VER" scrcpy-winarm64

echo "✅ scrcpy Windows 二进制就绪："
echo "   adb    $ADB_VER → $DEST/scrcpy-win64/scrcpy-win64-v$ADB_VER"
echo "   win64  $SC_VER → $DEST/scrcpy-win64/scrcpy-win64-v$SC_VER"
echo "   arm64  $SC_VER → $DEST/scrcpy-winarm64/scrcpy-winarm64-v$SC_VER"
