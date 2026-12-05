//go:build !windows

package adb

import "strconv"

func itoa(i int) string { return strconv.Itoa(i) }
