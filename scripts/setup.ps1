# 一次性初始化：检查 Go、装 go-winres、下载 scrcpy 二进制
# 用法：powershell -ExecutionPolicy Bypass -File scripts\setup.ps1
$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Set-Location $Root

Write-Host "== 检查 Go" -ForegroundColor Cyan
$go = Get-Command go -ErrorAction SilentlyContinue
if (-not $go) {
    Write-Host "❌ 没找到 go，请先安装 Go 1.22+：https://go.dev/dl/" -ForegroundColor Red
    exit 1
}
$ver = (& go version) -replace "go version go", "" -replace " .*", ""
Write-Host "   Go $ver"

Write-Host "== 编译一次（会触发依赖下载）" -ForegroundColor Cyan
& go build -o dist\ScrcpyDesk.exe .

Write-Host "== 安装 go-winres（改图标/清单时才需要）" -ForegroundColor Cyan
# 版本固定，避免上游变更导致资源格式变化
& go install github.com/tc-hib/go-winres@latest

Write-Host "== 下载 scrcpy Windows 二进制（5.0.1，含官方自带 adb）" -ForegroundColor Cyan
$scVer = "5.0.1"
$pkg = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "scrcpy-winarm64" } else { "scrcpy-win64" }
$vendor = Join-Path $Root "vendor-bin"
$target = Join-Path $vendor "$pkg\$pkg-v$scVer"
if (Test-Path $target) {
    Write-Host "   已存在，跳过"
} else {
    New-Item -ItemType Directory -Force -Path (Join-Path $vendor $pkg) | Out-Null
    $zip = Join-Path $vendor "$pkg-v$scVer.zip"
    if (-not (Test-Path $zip)) {
        Invoke-WebRequest -Uri "https://github.com/Genymobile/scrcpy/releases/download/v$scVer/$pkg-v$scVer.zip" -OutFile $zip
    }
    Expand-Archive -Path $zip -DestinationPath (Join-Path $vendor $pkg) -Force
    Write-Host "   完成"
}

Write-Host ""
Write-Host "✅ 初始化完成。下一步：" -ForegroundColor Green
Write-Host "   powershell -ExecutionPolicy Bypass -File scripts\build-native.ps1"
