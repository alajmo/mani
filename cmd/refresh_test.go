package cmd

import (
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
			"mani project add git@github.com:acme/api.git --name <name> --path acme/<name>",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "api", URL: "git@github.com:acme/api.git"}},
			"mani project add git@github.com:acme/api.git --name <name>",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "joe's-tools", Path: "joe's-tools", URL: "https://github.com/joe/tools"}, KeepPath: true},
			`mani project add https://github.com/joe/tools --name <name> --path 'joe'\''s-tools'`,
		},
		{
			dao.Conflict{Project: dao.Project{Name: "a>b", Path: "a>b", URL: "https://h.example.com/o/x<y"}, KeepPath: true},
			"mani project add 'https://h.example.com/o/x<y' --name <name> --path 'a>b'",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "x", Path: "my dir/x", URL: "https://h.example.com/o/x"}},
			"mani project add https://h.example.com/o/x --name <name> --path 'my dir'/<name>",
		},
		// Cloned in another directory: added there, under its name if it is free
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"}, ClonedIn: "old dir/api", NameFree: true},
			"mani project add git@github.com:acme/api.git --name api --path 'old dir/api'",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"}, ClonedIn: "api"},
			"mani project add git@github.com:acme/api.git --name <name> --path api",
		},
	} {
		if got := addCommand(tt.conflict); got != tt.want {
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
			"mani project add https://github.com/joe/tools --name <name> --path 'joe''s-tools'",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"}},
			"mani project add 'git@github.com:acme/api.git' --name <name> --path 'acme/<name>'",
		},
		{
			dao.Conflict{Project: dao.Project{Name: "x", Path: "libs\\x", URL: "https://h.example.com/o/x"}, KeepPath: true},
			`mani project add https://h.example.com/o/x --name <name> --path libs\x`,
		},
		{
			dao.Conflict{Project: dao.Project{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"}, ClonedIn: "old dir/api", NameFree: true},
			"mani project add 'git@github.com:acme/api.git' --name api --path 'old dir/api'",
		},
	} {
		if got := addCommand(tt.conflict); got != tt.want {
			t.Errorf("addCommand(%+v)\n got: %s\nwant: %s", tt.conflict.Project, got, tt.want)
		}
	}
}
