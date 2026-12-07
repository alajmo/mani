package cmd

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/alajmo/mani/core/dao"
)

func TestAddCommand(t *testing.T) {
	// The command is pasted into a shell: a value is quoted when it has to
	// be, a < or > among them, so that it is not a redirection. The
	// placeholder <name> is not a value.
	for _, tt := range []struct {
		conflict dao.Conflict
		want     string
	}{
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"}},
			"mani project add <name> --url git@github.com:acme/api.git --path acme/<name>",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "api", URL: "git@github.com:acme/api.git"}},
			"mani project add <name> --url git@github.com:acme/api.git",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "joe's-tools", Path: "joe's-tools", URL: "https://github.com/joe/tools"}, KeepPath: true},
			`mani project add <name> --url https://github.com/joe/tools --path 'joe'\''s-tools'`,
		},
		{
			dao.Conflict{Project: dao.Project{Name: "a>b", Path: "a>b", URL: "https://h.example.com/o/x<y"}, KeepPath: true},
			"mani project add <name> --url 'https://h.example.com/o/x<y' --path 'a>b'",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "x", Path: "my dir/x", URL: "https://h.example.com/o/x"}},
			"mani project add <name> --url https://h.example.com/o/x --path 'my dir'/<name>",
		},
		// Cloned in another directory: added there, under its name if it is free
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"}, ClonedIn: "old dir/api", NameFree: true},
			"mani project add api --url git@github.com:acme/api.git --path 'old dir/api'",
		},
		// A URL through an ssh host alias without a user, which the argument
		// would be taken for a name
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "api", URL: "work:acme/api.git"}, ClonedIn: "api", NameFree: true, Gone: true},
			"mani project add api --url work:acme/api.git --path api",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"}, ClonedIn: "api"},
			"mani project add <name> --url git@github.com:acme/api.git --path api",
		},
	} {
		if got := addCommand(tt.conflict, ""); got != tt.want {
			t.Errorf("addCommand(%+v)\n got: %s\nwant: %s", tt.conflict.Project, got, tt.want)
		}
	}
}

func TestAddCommand_PowerShell(t *testing.T) {
	// On Windows, the command is pasted into PowerShell: in single quotes, a
	// ' is written twice, and a quoted part is not joined to a plain one
	prev := windows
	windows = true
	t.Cleanup(func() { windows = prev })

	for _, tt := range []struct {
		conflict dao.Conflict
		want     string
	}{
		{
			dao.Conflict{Project: dao.Project{Name: "joe's-tools", Path: "joe's-tools", URL: "https://github.com/joe/tools"}, KeepPath: true},
			"mani project add <name> --url https://github.com/joe/tools --path 'joe''s-tools'",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"}},
			"mani project add <name> --url 'git@github.com:acme/api.git' --path 'acme/<name>'",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "x", Path: "libs\\x", URL: "https://h.example.com/o/x"}, KeepPath: true},
			`mani project add <name> --url https://h.example.com/o/x --path libs\x`,
		},
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"}, ClonedIn: "old dir/api", NameFree: true},
			"mani project add api --url 'git@github.com:acme/api.git' --path 'old dir/api'",
		},
	} {
		if got := addCommand(tt.conflict, ""); got != tt.want {
			t.Errorf("addCommand(%+v)\n got: %s\nwant: %s", tt.conflict.Project, got, tt.want)
		}
	}
}

func TestAddCommand_Config(t *testing.T) {
	// A config that is not found from the current directory, as of `mani
	// init <dir>`, is given to the command
	for _, tt := range []struct {
		conflict dao.Conflict
		config   string
		want     string
	}{
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "libs/api", URL: "git@github.com:acme/api.git"}, KeepPath: true},
			"my ws/mani.yaml",
			"mani project add <name> --url git@github.com:acme/api.git --path libs/api -c 'my ws/mani.yaml'",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"}, ClonedIn: "other/api", NameFree: true},
			"ws/mani.yaml",
			"mani project add api --url git@github.com:acme/api.git --path other/api -c ws/mani.yaml",
		},
	} {
		if got := addCommand(tt.conflict, tt.config); got != tt.want {
			t.Errorf("addCommand(%+v)\n got: %s\nwant: %s", tt.conflict.Project, got, tt.want)
		}
	}
}

func TestPrintGoneClones_PathThatManiExpands(t *testing.T) {
	// No command is printed with a path that mani would read as another
	// directory
	out := captureStdout(t, func() {
		printGoneClones([]dao.Conflict{{Project: dao.Project{Name: "old", URL: "git@github.com:acme/old.git"}, ClonedIn: "we$ird/old", Gone: true, Rename: true}}, "", "")
	})
	if strings.Contains(out, "mani project add") || !strings.Contains(out, "rename its directory first") {
		t.Fatalf("output:\n%s", out)
	}
}

// captureStdout returns what f writes to stdout.
func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = stdout }()
	f()
	_ = w.Close()
	out, _ := io.ReadAll(r)
	return string(out)
}
