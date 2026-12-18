// Package logbuf 提供带时间戳的内存环形日志，同时输出到标准输出。
package logbuf

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// Entry 一条日志。
type Entry struct {
	Time  string `json:"time"`
	Level string `json:"level"`
	Msg   string `json:"msg"`
}

// Logger 环形日志器。
type Logger struct {
	mu    sync.Mutex
	lines []Entry
	max   int
	level int
	dump  bool
}

const (
	levelDebug = iota
	levelInfo
	levelWarn
	levelError
)

// New 创建日志器。level 取 debug|info|warn|error；容量默认 400 条。
func New(level string) *Logger {
	l := &Logger{max: 400, level: levelInfo, dump: true}
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		l.level = levelDebug
	case "warn", "warning":
		l.level = levelWarn
	case "error":
		l.level = levelError
	}
	return l
}

func (l *Logger) logf(lv int, tag, format string, args ...any) {
	if l == nil || lv < l.level {
		return
	}
	now := time.Now()
	msg := fmt.Sprintf(format, args...)
	e := Entry{Time: now.Format("2006-01-02 15:04:05"), Level: tag, Msg: msg}
	l.mu.Lock()
	l.lines = append(l.lines, e)
	if len(l.lines) > l.max {
		l.lines = l.lines[len(l.lines)-l.max:]
	}
	dump := l.dump
	l.mu.Unlock()
	if dump {
		fmt.Fprintf(os.Stdout, "%s [%s] %s\n", e.Time, strings.ToUpper(tag), msg)
	}
}

// Debugf 调试日志。
func (l *Logger) Debugf(format string, args ...any) { l.logf(levelDebug, "debug", format, args...) }

// Infof 普通日志。
func (l *Logger) Infof(format string, args ...any) { l.logf(levelInfo, "info", format, args...) }

// Warnf 警告日志。
func (l *Logger) Warnf(format string, args ...any) { l.logf(levelWarn, "warn", format, args...) }

// Errorf 错误日志。
func (l *Logger) Errorf(format string, args ...any) { l.logf(levelError, "error", format, args...) }

// Tail 返回最近 limit 条日志（按时间正序）。
func (l *Logger) Tail(limit int) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if limit <= 0 || limit > len(l.lines) {
		limit = len(l.lines)
	}
	out := make([]Entry, limit)
	copy(out, l.lines[len(l.lines)-limit:])
	return out
}
