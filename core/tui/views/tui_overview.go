package views

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rivo/tview"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
	"github.com/alajmo/mani/core/tui/components"
	"github.com/alajmo/mani/core/tui/misc"
)

// ShowOverviewModal shows the config files that are read, and how many
// projects, tasks and other resources they have.
func ShowOverviewModal() {
	sections := overviewSections(misc.Config)

	table := tview.NewTable()
	table.SetEvaluateAllRows(true)
	table.SetBackgroundColor(misc.STYLE_DEFAULT.Bg)
	fillSectionsTable(table, sections)

	root := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(table, 0, 1, true)
	root.SetBorder(true)
	root.SetBorderPadding(0, 0, 2, 1)
	root.SetBorderColor(misc.STYLE_BORDER_FOCUS.Fg)

	width, height := sectionsSize(sections)
	components.OpenModal("overview-modal", "Overview", root, width, height)
	misc.App.SetFocus(table)
}

// overviewSections are the rows of the overview of the config
func overviewSections(config *dao.Config) []tableSection {
	home, _ := os.UserHomeDir()

	// The user config is among the configs that are read, when there is one
	userConfig := ""
	if config.UserConfigFile != nil {
		if path, err := core.GetAbsolutePath(config.Dir, *config.UserConfigFile, ""); err == nil {
			userConfig = filepath.Clean(path)
		}
	}

	files := tableSection{
		title: "--- Config ---",
		rows:  [][2]string{{"Config", shortenHome(config.Path, home)}},
	}
	var imports []string
	for _, path := range config.ConfigPaths {
		if path == config.Path || slices.Contains(imports, path) {
			continue
		}
		if path == userConfig {
			files.rows = append(files.rows, [2]string{"User config", shortenHome(path, home)})
			continue
		}
		imports = append(imports, path)
	}
	for i, path := range imports {
		label := ""
		if i == 0 {
			label = "Imports"
		}
		files.rows = append(files.rows, [2]string{label, displayPath(config.Dir, path, home)})
	}
	files.rows = append(files.rows, [2]string{"Shell", config.Shell})

	count := func(n int) string { return strconv.Itoa(n) }
	resources := tableSection{
		title: "--- Resources ---",
		rows: [][2]string{
			{"Projects", count(len(config.ProjectList))},
			{"Tasks", count(len(config.TaskList))},
			{"Tags", count(len(config.GetTags()))},
			{"Paths", count(len(config.GetProjectPaths()))},
			{"Specs", count(len(config.SpecList))},
			{"Targets", count(len(config.TargetList))},
			{"Themes", count(len(config.ThemeList))},
			{"Env", count(len(config.EnvList))},
		},
	}

	return []tableSection{files, resources}
}

// sectionsSize is the width and height of a modal that shows the sections
func sectionsSize(sections []tableSection) (int, int) {
	labelWidth, textWidth, rows := 0, 0, 0
	for i, section := range sections {
		if i > 0 {
			rows++
		}
		rows++
		textWidth = max(textWidth, len(section.title))
		for _, row := range section.rows {
			labelWidth = max(labelWidth, len(row[0]))
			textWidth = max(textWidth, len(row[1]))
			rows++
		}
	}

	// The border, the padding, and the space after the label
	return labelWidth + 2 + textWidth + 6, rows + 2
}

// displayPath is the path of a config, relative to the directory of the main
// config when it's in it
func displayPath(dir string, path string, home string) string {
	rel, err := filepath.Rel(dir, path)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return rel
	}
	return shortenHome(path, home)
}

// shortenHome writes a path in the home directory with ~
func shortenHome(path string, home string) string {
	if home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return filepath.Join("~", rest)
	}
	return path
}
