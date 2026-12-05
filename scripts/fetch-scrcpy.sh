#!/bin/bash
# 下载 scrcpy 官方 Windows 包到 vendor-bin（不进仓库）
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VER="3.3.3"
DEST="$ROOT/vendor-bin"
mkdir -p "$DEST"
cd "$DEST"
if [ ! -d "scrcpy-win64/scrcpy-win64-v$VER" ]; then
  [ -f "scrcpy-win64-v$VER.zip" ] || curl -L -o "scrcpy-win64-v$VER.zip" \
    "https://github.com/Genymobile/scrcpy/releases/download/v$VER/scrcpy-win64-v$VER.zip"
  unzip -o -q "scrcpy-win64-v$VER.zip" -d scrcpy-win64
fi
echo "✅ scrcpy Windows 二进制就绪：$DEST/scrcpy-win64/scrcpy-win64-v$VER"
