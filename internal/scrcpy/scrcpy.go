// Package scrcpy 负责启动/停止投屏进程并把输出按行流出去。
package scrcpy

import (
	"bufio"
	"io"
	"os/exec"
	"strings"
	"sync"
)

// Runner 是一次投屏进程
type Runner struct {
	cmd    *exec.Cmd
	mu     sync.Mutex
	done   bool
	onLine func(string)
}

// start 内部实现：带隐藏窗口（平台相关）
func newCmd(exe string, args []string) *exec.Cmd {
	cmd := exec.Command(exe, args...)
	setupHidden(cmd)
	return cmd
}

// Start 启动 scrcpy，onLine 会被并发调用，onExit 在进程结束时调用一次
func Start(exe string, args []string, env []string, onLine func(string), onExit func(code int)) (*Runner, error) {
	cmd := newCmd(exe, args)
	if env != nil {
		cmd.Env = env
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// 与 mac 端「父 App 主动失活，让 scrcpy 窗口自然接管前台」对齐：
	// 父 App 不轮询、不强抬窗口，只把「可切到前台」的许可交给 scrcpy 进程，
	// 由它自己显示投屏窗口时接管前台（Win32: AllowSetForegroundWindow）。
	allowChildForeground(cmd.Process.Pid)
	r := &Runner{cmd: cmd, onLine: onLine}
	go r.pump(stdout)
	go r.pump(stderr)
	go func() {
		err := cmd.Wait()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = -1
			}
		}
		r.mu.Lock()
		r.done = true
		r.mu.Unlock()
		if onExit != nil {
			onExit(code)
		}
	}()
	return r, nil
}

func (r *Runner) pump(rc io.ReadCloser) {
	defer rc.Close()
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		if r.onLine != nil {
			r.onLine(sc.Text())
		}
	}
}

// Stop 结束进程
func (r *Runner) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done || r.cmd == nil || r.cmd.Process == nil {
		return
	}
	_ = r.cmd.Process.Kill()
}

// Running 是否还在跑
func (r *Runner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.done
}

// Version 实探 scrcpy 版本号：跑一次 `scrcpy --version`，解析首行
// （形如 "scrcpy 5.0.1 <https://github.com/Genymobile/scrcpy>"）。探不到返回 ""。
//
// ⚠️ 必须走 newCmd → 带 CREATE_NO_WINDOW：**scrcpy.exe 是控制台子系统**，
// 用裸 exec.Command 起它会**闪一下黑框**（2026-12-16 用户真机看到的，
// 就是因为第一版把探测写在了 main 包里、绕过了 setupHidden）。
//
// `--version` 纯打印后退出，不起 adb server、不连设备；只在启动时跑一次。
func Version(exe string) string {
	out, err := newCmd(exe, []string{"--version"}).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "scrcpy ") {
			continue
		}
		if parts := strings.Fields(line); len(parts) >= 2 {
			return parts[1]
		}
	}
	return ""
}
