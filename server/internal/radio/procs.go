package radio

import (
	"bufio"
	"context"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// LogRing keeps the most recent log lines for /api/logs.
type LogRing struct {
	mu    sync.Mutex
	lines []string
	max   int
}

func NewLogRing(max int) *LogRing { return &LogRing{max: max} }

func (l *LogRing) Add(line string) {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return
	}
	if len(line) > 400 {
		line = line[:400] + "…"
	}
	l.mu.Lock()
	l.lines = append(l.lines, time.Now().UTC().Format("15:04:05 ")+line)
	if len(l.lines) > l.max {
		l.lines = l.lines[len(l.lines)-l.max:]
	}
	l.mu.Unlock()
}

func (l *LogRing) Lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

// Command builds an exec.Cmd that runs in its own process group and is
// terminated (SIGTERM, then SIGKILL after 3 s) when ctx ends.
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

// killGroup is the hard fallback used when WaitDelay expires.
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// PumpLines reads r line by line and calls fn for each line.
func PumpLines(r io.Reader, fn func(string)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 256*1024)
	for sc.Scan() {
		fn(sc.Text())
	}
}

// StderrTo forwards a process's stderr into the log ring with a prefix.
func StderrTo(cmd *exec.Cmd, log *LogRing, prefix string) error {
	pipe, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	go PumpLines(pipe, func(s string) { log.Add(prefix + ": " + s) })
	return nil
}
