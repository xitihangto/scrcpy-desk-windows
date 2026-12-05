//go:build !windows

package adb

import (
	"net"
	"os/exec"
	"strconv"
	"time"
)

func hideWindow(cmd *exec.Cmd) {}

func dialTimeout(ip string, port int, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("tcp", net.JoinHostPort(ip, strconv.Itoa(port)), timeout)
}
