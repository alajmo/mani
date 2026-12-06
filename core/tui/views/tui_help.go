package views

import (
	"fmt"

	"github.com/alajmo/mani/core/tui/components"
	"github.com/alajmo/mani/core/tui/misc"
	"github.com/rivo/tview"
)

var Version = "v0.34.0"

func ShowHelpModal() {
	t, table := createShortcutsTable()
	components.OpenModal("help-modal", "Help", t, 65, 37)
	misc.App.SetFocus(table)
}

func shortcutRow(shortcut string, description string) (*tview.TableCell, *tview.TableCell) {
	shortcut = fmt.Sprintf("[%s:%s:%s]%s[-:-:-]",
		misc.STYLE_SHORTCUT_LABEL.Fg, misc.STYLE_SHORTCUT_LABEL.Bg, misc.STYLE_SHORTCUT_LABEL.AttrStr, shortcut,
	)

	description = fmt.Sprintf("[%s:%s:%s]%s[-:-:-]",
		misc.STYLE_SHORTCUT_TEXT.Fg, misc.STYLE_SHORTCUT_TEXT.Bg, misc.STYLE_SHORTCUT_TEXT.AttrStr, description,
	)

	r1 := tview.NewTableCell(shortcut + "  ").
		SetTextColor(misc.STYLE_SHORTCUT_TEXT.Fg).
		SetAlign(tview.AlignRight).
		SetSelectable(false)

	r2 := tview.NewTableCell(description).
		SetAlign(tview.AlignLeft).
		SetSelectable(false)

	return r1, r2
}

func titleRow(title string) (*tview.TableCell, *tview.TableCell) {
	r1 := tview.NewTableCell("").
		SetTextColor(misc.STYLE_SHORTCUT_TEXT.Fg).
		SetAlign(tview.AlignRight).
		SetSelectable(false)

	r2 := tview.NewTableCell(title).
		SetTextColor(misc.STYLE_TABLE_HEADER.Fg).
		SetAttributes(misc.STYLE_TABLE_HEADER.Attr).
		SetAlign(tview.AlignLeft).
		SetSelectable(false)

	return r1, r2
}

// tableSection is a section of a modal that shows rows of a label and its text,
// as the help modal does
type tableSection struct {
	title string
	rows  [][2]string
}

// fillSectionsTable adds the sections to the table, with their titles, and an
// empty row between two sections
func fillSectionsTable(table *tview.Table, sections []tableSection) {
	currentRow := 0
	for i, section := range sections {
		// Add spacing between sections except for the first one
		if i > 0 {
			r1, r2 := titleRow("")
			table.SetCell(currentRow, 0, r1)
			table.SetCell(currentRow, 1, r2)
			currentRow++
		}

		// Add section title
		r1, r2 := titleRow(section.title)
		table.SetCell(currentRow, 0, r1)
		table.SetCell(currentRow, 1, r2)
		currentRow++

		// Add the rows of this section
		for _, row := range section.rows {
			r1, r2 := shortcutRow(row[0], row[1])
			table.SetCell(currentRow, 0, r1)
			table.SetCell(currentRow, 1, r2)
			currentRow++
		}
	}
}

func createShortcutsTable() (*tview.Flex, *tview.Table) {
	table := tview.NewTable()
	table.SetEvaluateAllRows(true)
	table.SetBackgroundColor(misc.STYLE_DEFAULT.Bg)

	sections := []tableSection{
		{
			title: "--- Global ---",
			rows: [][2]string{
				{"?", "Show this help"},
				{"q", "Quits program, or closes the modal in front (not while a task runs)"},
				{"Ctrl + c", "Quits program, also while a task runs"},
				{"F5", "Reload app"},
				{"R, F6", "Re-sync screen buffer"},
			},
		},
		{
			title: "--- Navigation ---",
			rows: [][2]string{
				{"r, F1", "Switch to run page"},
				{"e, F2", "Switch to exec page"},
				{"p, F3", "Switch to projects page"},
				{"t, F4", "Switch to tasks page"},
				{"1-9", "Focus specific pane"},
				{"Tab", "Focus next pane"},
				{"Shift + Tab", "Focus previous pane"},
				{"g", "Go to first item in the current pane"},
				{"G", "Go to last item in the current pane"},
				{"Ctrl + o", "Show task options"},
				{"Ctrl + s", "Toggle between selection and output view"},
				{"Ctrl + e", "Toggle between Table and Tree view"},
			},
		},
		{
			title: "--- Actions ---",
			rows: [][2]string{
				{"Escape", "Close"},
				{"/", "Free text search"},
				{"f", "Filter items for the current pane"},
				{"F", "Clear filter for the current selected pane"},
				{"a", "Select all items in the current pane"},
				{"c", "Clear all selections in the current pane"},
				{"C", "Clear all filters and selections"},
				{"d", "Describe the selected item"},
				{"o", "Open the current selected item in $EDITOR"},
				{"Space, Enter", "Toggle selection"},
				{"Ctrl + r", "Run tasks"},
				{"Ctrl + x", "Clear"},
			},
		},
	}

	fillSectionsTable(table, sections)

	versionString := fmt.Sprintf("[-:-:b]Mani %s", Version)
	text := tview.NewTextView()
	text.SetDynamicColors(true)
	text.SetText(versionString).SetTextAlign(tview.AlignRight)

	root := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(text, 1, 0, true).
		AddItem(table, 0, 1, true)

	root.SetBorder(true)
	root.SetBorderPadding(0, 0, 2, 1)
	root.SetBorderColor(misc.STYLE_BORDER_FOCUS.Fg)

	return root, table
}
