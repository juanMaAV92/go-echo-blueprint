package apptest

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// Log keeps the lines instead of writing them.
type Log struct {
	mu    sync.Mutex
	lines []string
}

func (l *Log) add(level, step, message string, args []any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, strings.TrimSpace(fmt.Sprintln(append([]any{level, step, message}, args...)...)))
}

// Text returns the lines that contain part, one per row.
func (l *Log) Text(part string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, line := range l.lines {
		if strings.Contains(line, part) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// Fatal does not end the process.
func (l *Log) Fatal(_ context.Context, step, message string, args ...any) {
	l.add("fatal", step, message, args)
}

func (l *Log) Error(_ context.Context, step, message string, args ...any) {
	l.add("error", step, message, args)
}

func (l *Log) Warning(_ context.Context, step, message string, args ...any) {
	l.add("warn", step, message, args)
}

func (l *Log) Info(_ context.Context, step, message string, args ...any) {
	l.add("info", step, message, args)
}

func (l *Log) Debug(_ context.Context, step, message string, args ...any) {
	l.add("debug", step, message, args)
}
