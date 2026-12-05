package misc

import (
	"strings"
	"testing"
)

func TestTextModalSize(t *testing.T) {
	// The text, the padding around it (a line above and below) and the
	// border: every line of the text is shown
	for text, height := range map[string]int{
		"one line":                   5,
		"two\nlines":                 6,
		"three\nlines\nof text":      7,
		"a task\nis\nstill\nrunning": 8,
	} {
		if _, got := textModalSize(text, 200, 50); got != height {
			t.Errorf("%q: height = %d, want %d", text, got, height)
		}
	}
	if width, _ := textModalSize("short", 200, 50); width != 45+8 {
		t.Errorf("width = %d, want %d", width, 45+8)
	}
}

func TestTextModalSize_FitsTheTerminal(t *testing.T) {
	// With its padding and border, in a terminal of 24 rows
	for _, lines := range []int{18, 20, 22, 24, 40} {
		if _, height := textModalSize(strings.Repeat("line\n", lines), 200, 24); height > 24 {
			t.Errorf("%d lines: height = %d, more than the 24 rows of the terminal", lines, height)
		}
	}
}
