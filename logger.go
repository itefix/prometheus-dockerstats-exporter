package main

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Level is a log severity.
type Level int

const (
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
)

var levelNames = [...]string{"DEBUG", "INFO", "WARN", "ERROR"}

func (l Level) String() string { return levelNames[l] }

// parseLevel returns LevelInfo for unknown names.
func parseLevel(name string) Level {
	for i, n := range levelNames {
		if strings.EqualFold(name, n) {
			return Level(i)
		}
	}
	return LevelInfo
}

// Logger writes timestamped, level filtered lines. It is safe for concurrent use.
type Logger struct {
	mu  sync.Mutex
	out io.Writer
	min Level
}

func NewLogger(out io.Writer, min Level) *Logger {
	return &Logger{out: out, min: min}
}

func (l *Logger) log(level Level, format string, args ...any) {
	if level < l.min {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.out, "[%s] [%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), level, fmt.Sprintf(format, args...))
}

func (l *Logger) Debugf(format string, args ...any) { l.log(LevelDebug, format, args...) }
func (l *Logger) Infof(format string, args ...any)  { l.log(LevelInfo, format, args...) }
func (l *Logger) Warnf(format string, args ...any)  { l.log(LevelWarn, format, args...) }
func (l *Logger) Errorf(format string, args ...any) { l.log(LevelError, format, args...) }
