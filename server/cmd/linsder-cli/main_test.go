package main

import "testing"

func TestDecodeKeyBytes(t *testing.T) {
	cases := []struct {
		in   []byte
		kind keyKind
		ch   rune
	}{
		{[]byte{0x1b, '[', 'A'}, keyUp, 0},
		{[]byte{0x1b, '[', 'B'}, keyDown, 0},
		{[]byte{0x1b, 'O', 'A'}, keyUp, 0},
		{[]byte{0x1b, 'O', 'B'}, keyDown, 0},
		{[]byte{0x1b, '[', 'C'}, keyRight, 0},
		{[]byte{0x1b, '[', 'D'}, keyLeft, 0},
		{[]byte{0x1b}, keyEsc, 0},
		{[]byte{3}, keyCtrlC, 0},
		{[]byte{4}, keyEOF, 0},
		{[]byte{'\r'}, keyEnter, 0},
		{[]byte{'\n'}, keyEnter, 0},
		{[]byte{'f'}, keyRune, 'f'},
		{nil, keyEOF, 0},
	}
	for _, tc := range cases {
		got := decodeKeyBytes(tc.in)
		if got.kind != tc.kind || got.ch != tc.ch {
			t.Errorf("decodeKeyBytes(%v) = (%v,%q), want (%v,%q)", tc.in, got.kind, got.ch, tc.kind, tc.ch)
		}
	}
}

func TestWrapIndex(t *testing.T) {
	if got := wrapIndex(0, -1, 5); got != 4 {
		t.Errorf("wrapIndex(0,-1,5) = %d, want 4", got)
	}
	if got := wrapIndex(4, 1, 5); got != 0 {
		t.Errorf("wrapIndex(4,1,5) = %d, want 0", got)
	}
	if got := wrapIndex(2, 1, 5); got != 3 {
		t.Errorf("wrapIndex(2,1,5) = %d, want 3", got)
	}
	if got := wrapIndex(0, 1, 0); got != 0 {
		t.Errorf("wrapIndex(0,1,0) = %d, want 0", got)
	}
}
