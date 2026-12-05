package tui

import (
	"strings"
	"testing"

	"github.com/alajmo/mani/core/dao"
)

func TestCheckReload(t *testing.T) {
	// A config without the theme that the TUI uses is not reloaded: the TUI
	// keeps the config it has, and says why
	with := dao.Config{ThemeList: []dao.Theme{{Name: "default"}, {Name: "custom"}}}
	if err := checkReload(&with, "custom"); err != nil {
		t.Fatalf("with the theme: %v", err)
	}

	without := dao.Config{ThemeList: []dao.Theme{{Name: "default"}, {Name: "other"}}}
	err := checkReload(&without, "custom")
	if err == nil || !strings.Contains(err.Error(), "custom") || !strings.Contains(err.Error(), "not reloaded") {
		t.Fatalf("without the theme: err = %v, want one that names it", err)
	}
}
