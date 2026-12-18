# 在 Windows 上编译当前架构的 exe，并把 scrcpy 二进制一起摆好
# 用法：powershell -ExecutionPolicy Bypass -File scripts\build-native.ps1 [-Version 0.1.0]
param([string]$Version = "0.1.0")
$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Set-Location $Root

$scVer = "5.0.1"
$pkg = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "scrcpy-winarm64" } else { "scrcpy-win64" }
$vendor = Join-Path $Root "vendor-bin\$pkg\$pkg-v$scVer"
if (-not (Test-Path $vendor)) {
    Write-Host "❌ 缺少 scrcpy 二进制，先跑 scripts\setup.ps1" -ForegroundColor Red
    exit 1
}

$out = Join-Path $Root "dist\run"
if (Test-Path $out) { Remove-Item $out -Recurse -Force }
New-Item -ItemType Directory -Force -Path (Join-Path $out "bin"), (Join-Path $out "Resources") | Out-Null

Write-Host "== 编译 ScrcpyDesk.exe" -ForegroundColor Cyan
& go build -trimpath -ldflags "-s -w -H=windowsgui" -o (Join-Path $out "ScrcpyDesk.exe") .

Write-Host "== 复制 scrcpy 运行库" -ForegroundColor Cyan
$files = @("adb.exe","AdbWinApi.dll","AdbWinUsbApi.dll","scrcpy.exe","scrcpy-server","SDL3.dll",
           "avcodec-63.dll","avformat-63.dll","avutil-61.dll","swresample-7.dll",
           "libusb-1.0.dll","disconnected.png")
foreach ($f in $files) {
    $src = Join-Path $vendor $f
    if (Test-Path $src) { Copy-Item $src (Join-Path $out "bin") }
}
Copy-Item "Resources\icon.ico" (Join-Path $out "Resources")
Copy-Item "Resources\icon.png" (Join-Path $out "Resources")
Copy-Item "Resources\icon.png" (Join-Path $out "Resources\scrcpy.png")
Copy-Item "Resources\icon.png" (Join-Path $out "bin\scrcpy.png")
Copy-Item (Join-Path $vendor "disconnected.png") (Join-Path $out "Resources")

Write-Host ""
Write-Host "✅ 完成：$out\ScrcpyDesk.exe" -ForegroundColor Green
