#!/bin/bash
# 下载 scrcpy 官方 Windows 包到 vendor-bin（不进仓库）
# 2026-12-18 用户定：adb 改用官方 5.0.1 包自带的 37.0.1（与 scrcpy 同包配对），不再单独拉 3.3.3/36.0.0。
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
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

fetch scrcpy-win64 "$SC_VER" scrcpy-win64
fetch scrcpy-winarm64 "$SC_VER" scrcpy-winarm64

echo "✅ scrcpy Windows 二进制就绪（均含官方自带 adb）："
echo "   win64   scrcpy $SC_VER + adb → $DEST/scrcpy-win64/scrcpy-win64-v$SC_VER"
echo "   arm64   scrcpy $SC_VER + adb → $DEST/scrcpy-winarm64/scrcpy-winarm64-v$SC_VER"
