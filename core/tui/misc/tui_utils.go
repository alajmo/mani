package misc

import (
	"github.com/alajmo/mani/core/dao"
	"github.com/alajmo/mani/core/print"
	"github.com/rivo/tview"
	"golang.org/x/term"
)

func SetActive(box *tview.Box, title string, active bool) {
	if active {
		box.SetBorderColor(STYLE_BORDER_FOCUS.Fg)
		box.SetTitleAlign(STYLE_TITLE_ACTIVE.Align)
		title = dao.StyleFormat(title, STYLE_TITLE_ACTIVE.FormatStr)
		if title != "" {
			title = ColorizeTitle(title, *TUITheme.TitleActive)
			box.SetTitle(title)
		}
	} else {
		box.SetBorderColor(STYLE_BORDER.Fg)
		box.SetTitleAlign(STYLE_TITLE.Align)
		title = dao.StyleFormat(title, STYLE_TITLE.FormatStr)
		if title != "" {
			title = ColorizeTitle(title, *TUITheme.Title)
			box.SetTitle(title)
		}
	}
}

func GetTexztModalSize(text string) (int, int) {
	termWidth, termHeight, _ := term.GetSize(0)
	return textModalSize(text, termWidth, termHeight)
}

// textModalSize returns the width and the height of a modal that shows text,
// in a terminal of termWidth and termHeight: of the text, the padding around
// it (a line above and below, two columns left and right) and the border.
func textModalSize(text string, termWidth, termHeight int) (int, int) {
	textWidth, textHeight := print.GetTextDimensions(text)

	width := textWidth
	height := textHeight

	// Min Width - sane minimum default width
	if width < 45 {
		width = 45
	}

	// Max Width - can't be wider than terminal width
	if width > termWidth {
		width = termWidth - 20 // Add some margin left/right
		height = height + 4    // Since text wraps, add some margin to height
	}

	// Max Height - can't be taller than terminal width
	if height > termHeight {
		height = termHeight - 5 // Add some margin top/bottom
	}

	width += 8  // The border, the padding and some room
	height += 4 // The border and the padding: with less, the last lines are hidden

	// It fits in the terminal, with its padding and border: a longer text is
	// scrolled
	if termHeight > 0 && height > termHeight {
		height = termHeight
	}

	return width, height
}
