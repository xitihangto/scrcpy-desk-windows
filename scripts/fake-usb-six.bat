@echo off
rem Verify-only launcher for ScrcpyDesk.
rem Injects 6 fake USB devices during scan, so with 2 real devices you get 8
rem in total and can watch the counter step 1 -> 8 at 0.5s per step.
rem Do NOT use this for normal use.
cd /d "%~dp0"
if not exist "ScrcpyDesk.exe" (
  echo ScrcpyDesk.exe not found in this folder.
  pause
  exit /b 1
)
start "" "ScrcpyDesk.exe" --fake-usb-six
