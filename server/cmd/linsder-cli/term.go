package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

var errInterrupt = errors.New("interrupted")

type keyKind int

const (
	keyRune keyKind = iota
	keyUp
	keyDown
	keyLeft
	keyRight
	keyEnter
	keyEsc
	keyCtrlC
	keyEOF
)

type keyEvent struct {
	kind keyKind
	ch   rune
}

func isTTY(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && (fi.Mode()&os.ModeCharDevice) != 0
}

func sttyRun(args ...string) (string, error) {
	cmd := exec.Command("stty", args...)
	cmd.Stdin = os.Stdin
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

func termWidth() int {
	if out, err := sttyRun("size"); err == nil {
		fields := strings.Fields(out)
		if len(fields) == 2 {
			if cols, err := strconv.Atoi(fields[1]); err == nil && cols > 0 {
				if cols < 48 {
					return 48
				}
				if cols > 100 {
					return 100
				}
				return cols
			}
		}
	}
	return 76
}

// enterRaw puts stdin into unbuffered raw mode so single keys and arrow escape
// sequences arrive immediately and Ctrl+C yields byte 0x03 cleanly.
func enterRaw() (restore func(), ok bool) {
	if !isTTY(os.Stdin) || !isTTY(os.Stdout) {
		return func() {}, false
	}
	saved, err := sttyRun("-g")
	if err != nil || saved == "" {
		return func() {}, false
	}
	if _, err := sttyRun("-icanon", "-echo", "-isig", "min", "1", "time", "0"); err != nil {
		return func() {}, false
	}
	return func() {
		_, _ = sttyRun(saved)
	}, true
}

// readRawKey reads from os.Stdin directly so arrow escape sequences (3 bytes
// delivered in one read) are parsed cleanly without blocking on a lone Esc.
func readRawKey() keyEvent {
	var buf [16]byte
	n, err := os.Stdin.Read(buf[:])
	if err != nil || n == 0 {
		return keyEvent{kind: keyEOF}
	}
	return decodeKeyBytes(buf[:n])
}

func decodeKeyBytes(b []byte) keyEvent {
	if len(b) == 0 {
		return keyEvent{kind: keyEOF}
	}
	switch b[0] {
	case 3:
		return keyEvent{kind: keyCtrlC}
	case 4:
		return keyEvent{kind: keyEOF}
	case '\r', '\n':
		return keyEvent{kind: keyEnter}
	case 0x1b:
		if len(b) >= 3 && (b[1] == '[' || b[1] == 'O') {
			switch b[2] {
			case 'A':
				return keyEvent{kind: keyUp}
			case 'B':
				return keyEvent{kind: keyDown}
			case 'C':
				return keyEvent{kind: keyRight}
			case 'D':
				return keyEvent{kind: keyLeft}
			}
		}
		return keyEvent{kind: keyEsc}
	default:
		return keyEvent{kind: keyRune, ch: rune(b[0])}
	}
}

func readSecret(label string) (string, error) {
	fmt.Print(label)
	if !isTTY(os.Stdin) || !isTTY(os.Stdout) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && len(line) == 0 {
			return "", errInterrupt
		}
		return strings.TrimSpace(line), nil
	}
	saved, err := sttyRun("-g")
	if err == nil && saved != "" {
		_, _ = sttyRun("-echo", "-icanon", "-isig", "min", "1", "time", "0")
		defer func() { _, _ = sttyRun(saved) }()
	}
	var out []byte
	var buf [16]byte
	for {
		n, err := os.Stdin.Read(buf[:])
		if err != nil || n == 0 {
			fmt.Println()
			return "", errInterrupt
		}
		for _, ch := range buf[:n] {
			switch ch {
			case 3, 4: // Ctrl+C / Ctrl+D
				fmt.Println()
				return "", errInterrupt
			case '\r', '\n':
				fmt.Println()
				return strings.TrimSpace(string(out)), nil
			case 127, 8: // Backspace
				if len(out) > 0 {
					out = out[:len(out)-1]
				}
			default:
				if ch >= 32 && ch < 127 {
					out = append(out, ch)
				}
			}
		}
	}
}

func wrapIndex(cur, delta, n int) int {
	if n <= 0 {
		return 0
	}
	return (cur + delta + n) % n
}
