#!/bin/bash
# 发版前检查 README / CHANGELOG 与现实是否一致（与 macOS 版 scripts/check-readme.sh 同构）。
# 用户 2026-12-12 要求：本地先自己查，没问题再推 CI，别让 CI 跑到最后才因为文档失败。
# 用法：scripts/check-readme.sh        # 有不一致时退出码 1
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
README="$ROOT/README.md"
CHANGELOG="$ROOT/CHANGELOG.md"
MODEL="$ROOT/model.go"
FAIL=0

say()  { printf "%s\n" "${1:-}"; }
bad()  { printf "❌ %s\n" "${1:-}"; FAIL=1; }
warn() { printf "⚠️  %s\n" "${1:-}"; }

# 版本号只有一个来源：model.go 的 appVersion
VER=$(grep -oE 'const appVersion = "[0-9.]+"' "$MODEL" 2>/dev/null | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' || echo "")

say "== 版本一致性"
if [ -z "$VER" ]; then
  bad "读不到 model.go 里的 appVersion"
else
  if grep -q "$VER" "$README"; then
    say "   model.go ${VER} 在 README 中出现 ✓"
  else
    bad "README.md 里没有版本号 ${VER}"
  fi
fi

say
say "== 更新日志（CHANGELOG.md）"
if [ ! -f "$CHANGELOG" ]; then
  bad "缺少 CHANGELOG.md"
elif [ -n "$VER" ]; then
  if grep -q "^## v${VER}" "$CHANGELOG"; then
    if grep -A3 "^## v${VER}" "$CHANGELOG" | grep -q "（待填）"; then
      bad "v${VER} 的更新日志还是占位符（待填）"
    else
      say "   v${VER} 已有内容 ✓"
    fi
  else
    bad "CHANGELOG.md 里没有 ## v${VER} 这一节"
  fi
fi
if grep -q "CHANGELOG.md" "$README"; then
  say "   README 已链接 CHANGELOG ✓"
else
  warn "README 没有链接到 CHANGELOG.md（读者找不到更新日志）"
fi

say
say "== 架构陈述一致性"
NOTSUP=$(grep -cE "仅支持 amd64|不支持 arm64|arm64.*不支持" "$README")
if [ "$NOTSUP" -gt 0 ]; then
  bad "README 里还有「不支持 arm64」类表述，但当前已发布 amd64 + arm64 两个包"
else
  say "   没有与双架构发布矛盾的表述 ✓"
fi

say
say "== 下载产物是否与实际产物对应"
for a in amd64 arm64; do
  if grep -q "${a}.zip" "$README"; then
    say "   $a 包链接 ✓"
  else
    bad "README 里没有 $a 包的下载说明"
  fi
done

say
say "== 可疑的过时表述（需要人眼确认，不算失败）"
# 这些词出现即提醒：可能忘了跟进功能变化
PATTERN='不支持|暂不支持|无法|尚未|待实现|TODO|待填'
HITS=$(grep -nE "$PATTERN" "$README" | head -12)
if [ -n "$HITS" ]; then
  while IFS= read -r line; do warn "$line"; done <<< "$HITS"
  say "   ↑ 逐条确认：这些限制现在是否仍然成立"
else
  say "   没发现可疑表述 ✓"
fi

say
say "== 界面文案与实现是否对得上（需要人眼确认，不算失败）"
# 2026-12-12 起界面只显示 IP、不再显示端口；文档里若还写「xxx:5555」当界面文案就是过时的。
# 只查「给人看的界面描述」，`adb tcpip 5555` 这类原理说明不算。
UI_HITS=$(grep -rnE "已连接 [0-9.]+\.[0-9.x]+:5555|已连上 [0-9.]+\.[0-9.x]+:5555" "$README" "$ROOT/docs" 2>/dev/null | head -10)
if [ -n "$UI_HITS" ]; then
  while IFS= read -r line; do warn "$line"; done <<< "$UI_HITS"
  say "   ↑ 界面已不显示端口，这些描述要跟着改"
else
  say "   没发现过时的界面地址描述 ✓"
fi

say
if [ "$FAIL" -eq 0 ]; then say "✅ 检查通过"; else say "❌ 存在问题，修完再推"; fi
exit "$FAIL"
