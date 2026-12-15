//go:build !windows

// Package sysinfo 在非 Windows 上只提供占位实现，让 mac 上的交叉编译 / go vet 能通过。
package sysinfo

func OSVersion() string { return "Windows" }
func Display() string   { return "显示器 读取失败" }
