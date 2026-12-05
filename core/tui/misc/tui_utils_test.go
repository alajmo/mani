package misc

import "testing"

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
