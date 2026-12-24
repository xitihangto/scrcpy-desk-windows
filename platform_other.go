//go:build !windows

package main

import (
	"os/exec"
	"path/filepath"
	"unsafe"
)

func joinPath(parts ...string) string { return filepath.Join(parts...) }

func openURL(url string) { _ = exec.Command("open", url).Start() }

// ensureSingleInstance 非 Windows 平台不限制（仅为能跨平台编译）
func ensureSingleInstance() bool { return true }

func setWindowIcon(hwnd unsafe.Pointer, icoPath string) {}

func requestCloseMainWindow(hwnd unsafe.Pointer) bool { return false }
