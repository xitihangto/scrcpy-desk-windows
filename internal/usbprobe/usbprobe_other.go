//go:build !windows

// Package usbprobe 在非 Windows 上给交叉编译 / go vet 提供占位实现。
package usbprobe

// HasSerial 非 Windows 恒为 false（真机判断只在 Windows 生效）。
func HasSerial(serial string) bool { return false }
