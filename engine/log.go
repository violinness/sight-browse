package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 统一日志：桌面端、常驻实例与 Agent 任务的诊断信息都写到
// ~/.sight-browse/logs/engine.log，出问题时只查一个地方即可。
// Windows GUI 构建还会把标准输出/错误重定向到同一文件（见 console_windows.go）。

const logMaxBytes = 5 << 20 // 单个日志文件上限 5MB，超过后轮转为 engine.log.1

func logDir() string  { return filepath.Join(configDir(), "logs") }
func logFile() string { return filepath.Join(logDir(), "engine.log") }

var logMu sync.Mutex

// stderrPointsToLog 为 true 表示 stderr 已被重定向到统一日志文件（Windows GUI 构建），
// 此时 logf 不再向 stderr 重复打印同一行，避免日志文件出现重复内容。
var stderrPointsToLog atomic.Bool

// logf 追加一条带时间戳的日志，并同时输出到 stderr（有终端时用户仍能看到）。
func logf(level, format string, args ...interface{}) {
	line := fmt.Sprintf("%s [%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), level, fmt.Sprintf(format, args...))
	logMu.Lock()
	if f := openLogLocked(); f != nil {
		_, _ = f.WriteString(line)
		_ = f.Close()
	}
	logMu.Unlock()
	if !stderrPointsToLog.Load() {
		fmt.Fprint(os.Stderr, line)
	}
}

func logInfo(format string, args ...interface{})  { logf("INFO", format, args...) }
func logWarn(format string, args ...interface{})  { logf("WARN", format, args...) }
func logError(format string, args ...interface{}) { logf("ERROR", format, args...) }

// openLogLocked 打开日志文件，超过上限时先轮转。调用方持有 logMu。
func openLogLocked() *os.File {
	if err := os.MkdirAll(logDir(), 0700); err != nil {
		return nil
	}
	p := logFile()
	if st, err := os.Stat(p); err == nil && st.Size() > logMaxBytes {
		_ = os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil
	}
	return f
}

// recentLogLines 返回日志末尾 n 行（供 doctor 展示最近错误）。
func recentLogLines(n int) []string {
	b, err := os.ReadFile(logFile())
	if err != nil || len(b) == 0 {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// lastLogError 返回日志中最近一条 ERROR 行。
func lastLogError() string {
	lines := recentLogLines(400)
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "[ERROR]") {
			return lines[i]
		}
	}
	return ""
}
