//go:build !windows

package main

import (
	"os/exec"
	"path/filepath"
	"unsafe"
)

func joinPath(parts ...string) string { return filepath.Join(parts...) }

func openFile(path string) { _ = exec.Command("open", path).Start() }

func openURL(url string) { _ = exec.Command("open", url).Start() }

func setWindowIcon(hwnd unsafe.Pointer, icoPath string) {}
