package views

import "fmt"

// paneTitle is the title of a pane: its name, and how many items it shows.
// When a filter hides some of them, it's how many are shown out of how many
// there are, as "Projects (3/10)". A pane without a name has no title.
func paneTitle(name string, shown int, total int) string {
	if name == "" {
		return ""
	}
	if shown == total {
		return fmt.Sprintf("%s (%d)", name, total)
	}
	return fmt.Sprintf("%s (%d/%d)", name, shown, total)
}
