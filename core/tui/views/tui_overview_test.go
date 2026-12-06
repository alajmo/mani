package views

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/alajmo/mani/core/dao"
)

func TestPaneTitle(t *testing.T) {
	for _, c := range []struct {
		name         string
		shown, total int
		want         string
	}{
		{"[1] Projects", 10, 10, "[1] Projects (10)"},
		{"Tags", 3, 10, "Tags (3/10)"},
		{"Tasks", 0, 4, "Tasks (0/4)"},
		{"Tasks", 0, 0, "Tasks (0)"},
		{"", 3, 10, ""},
	} {
		if got := paneTitle(c.name, c.shown, c.total); got != c.want {
			t.Errorf("paneTitle(%q, %d, %d) = %q, want %q", c.name, c.shown, c.total, got, c.want)
		}
	}
}

func TestOverviewSections(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	userConfigDir := filepath.Join(home, ".config", "mani")
	configDir := filepath.Join(home, "work")
	for _, d := range []string{userConfigDir, filepath.Join(configDir, "shared")} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("MANI_USER_CONFIG", "")
	if err := os.Unsetenv("MANI_USER_CONFIG"); err != nil {
		t.Fatal(err)
	}

	files := map[string]string{
		filepath.Join(configDir, "mani.yaml"): `import:
  - shared/tasks.yaml
env:
  A: a
projects:
  api:
    path: api
    tags: [backend]
  web:
    path: frontend/web
    tags: [frontend, ui]
tasks:
  hello:
    cmd: echo hello
specs:
  fast:
    parallel: true
`,
		filepath.Join(configDir, "shared", "tasks.yaml"): `tasks:
  bye:
    cmd: echo bye
targets:
  backend:
    tags: [backend]
`,
		filepath.Join(userConfigDir, "config.yaml"): `env:
  B: b
`,
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	config, err := dao.ReadConfig(filepath.Join(configDir, "mani.yaml"), "", true)
	if err != nil {
		t.Fatal(err)
	}

	want := []tableSection{
		{
			title: "--- Config ---",
			rows: [][2]string{
				{"Config", "~/work/mani.yaml"},
				{"User config", "~/.config/mani/config.yaml"},
				{"Imports", "shared/tasks.yaml"},
				{"Shell", "bash -c"},
			},
		},
		{
			title: "--- Resources ---",
			rows: [][2]string{
				{"Projects", "2"},
				{"Tasks", "2"},
				{"Tags", "3"},
				{"Paths", "1"},
				// With the default spec and target, which are always there
				{"Specs", "2"},
				{"Targets", "2"},
				{"Themes", "1"},
				{"Env", "2"},
			},
		},
	}
	got := overviewSections(&config)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("overviewSections() =\n%v\nwant\n%v", got, want)
	}
}

func TestDisplayPath(t *testing.T) {
	home := filepath.Join("/", "home", "me")
	dir := filepath.Join(home, "work")
	for _, c := range []struct {
		path, want string
	}{
		{filepath.Join(dir, "shared", "tasks.yaml"), filepath.Join("shared", "tasks.yaml")},
		{filepath.Join(home, "other", "mani.yaml"), filepath.Join("~", "other", "mani.yaml")},
		{filepath.Join(home, "workshop", "mani.yaml"), filepath.Join("~", "workshop", "mani.yaml")},
		{filepath.Join("/", "etc", "mani.yaml"), filepath.Join("/", "etc", "mani.yaml")},
	} {
		if got := displayPath(dir, c.path, home); got != c.want {
			t.Errorf("displayPath(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}
