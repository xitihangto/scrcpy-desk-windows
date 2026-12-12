#!/usr/bin/env bash
# 发版前自检：任何一项失败都不许打 tag。
# 用法：./scripts/preflight.sh
set -uo pipefail

cd "$(dirname "$0")/.." || exit 1
FAIL=0

red()  { printf '\033[31m❌ %s\033[0m\n' "$1"; FAIL=1; }
ok()   { printf '\033[32m✅ %s\033[0m\n' "$1"; }
info() { printf '\033[36m→ %s\033[0m\n' "$1"; }

echo "===== 发版前自检 ====="

# 1) 工作区必须干净
info "工作区状态"
if [ -n "$(git status --porcelain)" ]; then
  red "工作区有未提交改动，先提交再发版"
  git status --porcelain | head -10
else
  ok "工作区干净"
fi

# 2) 版本号：model.go 的 appVersion 必须与上个 tag 不同
info "版本号"
VER=$(grep -oE 'const appVersion = "[0-9.]+"' model.go | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' || echo "")
if [ -z "$VER" ]; then
  red "读不到 model.go 里的 appVersion"
else
  LAST_TAG=$(git describe --tags --abbrev=0 2>/dev/null || echo "")
  if [ "v$VER" = "$LAST_TAG" ]; then
    red "版本号 $VER 与最近 tag $LAST_TAG 相同，没有 bump"
  else
    ok "版本号 ${VER}（上个 tag：${LAST_TAG:-无}）"
  fi
  # README 里也要提到这个版本
  if grep -q "$VER" README.md; then
    ok "README 提到了 $VER"
  else
    red "README.md 里没有 $VER"
  fi
fi

# 2·一) README / CHANGELOG 一致性（与 macOS 版一致）
# 用户 2026-12-12 要求：本地先自己查，没问题再推 CI —— 别让 CI 跑到最后才因为文档失败。
info "README 一致性"
if [ -x ./scripts/check-readme.sh ]; then
  if ./scripts/check-readme.sh >/tmp/preflight_readme.log 2>&1; then
    ok "README 一致性检查通过（提醒项见 /tmp/preflight_readme.log）"
    grep -E "^⚠️" /tmp/preflight_readme.log | head -12
  else
    red "README 一致性检查失败："
    tail -20 /tmp/preflight_readme.log
  fi
else
  red "缺少 scripts/check-readme.sh"
fi

# 3) go vet（CI 会跑，本地先过一遍）
info "go vet"
if GOOS=windows GOARCH=arm64 go vet -unsafeptr=false ./... >/tmp/preflight_vet.log 2>&1; then
  ok "go vet 通过"
else
  red "go vet 失败："
  tail -15 /tmp/preflight_vet.log
fi

# 4) 编译（不打包）
info "编译"
if GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "-s -w -H=windowsgui" -o /tmp/preflight_build.exe . >/tmp/preflight_build.log 2>&1; then
  ok "编译通过"
else
  red "编译失败："
  grep -E "error" /tmp/preflight_build.log | head -10
fi

# 5) CHANGELOG 里有当前版本的条目
info "CHANGELOG"
if [ -f CHANGELOG.md ]; then
  if grep -q "v$VER" CHANGELOG.md; then
    ok "CHANGELOG 有 v$VER 条目"
  else
    red "CHANGELOG.md 里没有 v$VER"
  fi
else
  red "缺少 CHANGELOG.md"
fi

# 6) 前端 JS 语法（UI 改坏了会整个白屏）
info "前端 JS 语法"
if command -v node >/dev/null 2>&1; then
  if node --check ui/app.js >/tmp/preflight_js.log 2>&1; then
    ok "ui/app.js 语法正确"
  else
    red "ui/app.js 语法错误："
    tail -5 /tmp/preflight_js.log
  fi
else
  info "本机没有 node，跳过 JS 检查（CI 会兜底）"
fi

echo
if [ $FAIL -ne 0 ]; then
  printf '\033[31m===== 自检未通过，不许打 tag =====\033[0m\n'
  exit 1
fi
printf '\033[32m===== 自检全部通过，可以打 tag =====\033[0m\n'
