package exec

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
)

// The env of a task that is referenced with `task:` holds defaults: the env of
// the task that references it overrides it, and env given on the command line
// overrides both. An inline command's own env overrides the task's (gh-128).
func TestParseTask_EnvOfReferencedTask(t *testing.T) {
	dir := t.TempDir()
	config := `env:
  FROM_CONFIG: config
  OTHER: config
projects:
  a:
    path: .
tasks:
  checkout:
    env:
      branch: ''
      OTHER: checkout
    cmd: echo $branch
  wrapper:
    env:
      branch: shopping
      inline: wrapper
    commands:
      - task: checkout
      - name: inline
        env:
          inline: command
        cmd: echo $inline
`
	path := filepath.Join(dir, "mani.yaml")
	if err := os.WriteFile(path, []byte(config), 0644); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name      string
		userArgs  []string
		reference []string
		inline    []string
	}{
		{
			name: "the wrapping task sets the env of the referenced task",
			// OTHER is set by the referenced task, over the config
			reference: []string{"FROM_CONFIG=config", "OTHER=checkout", "branch=shopping", "inline=wrapper"},
			inline:    []string{"FROM_CONFIG=config", "OTHER=config", "branch=shopping", "inline=command"},
		},
		{
			name:      "the command line sets both",
			userArgs:  []string{"branch=cli", "inline=cli"},
			reference: []string{"FROM_CONFIG=config", "OTHER=checkout", "branch=cli", "inline=cli"},
			inline:    []string{"FROM_CONFIG=config", "OTHER=config", "branch=cli", "inline=cli"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := dao.ReadConfig(path, "", true)
			if err != nil {
				t.Fatal(err)
			}
			task, err := cfg.GetTask("wrapper")
			if err != nil {
				t.Fatal(err)
			}
			exec := Exec{Tasks: []dao.Task{*task}, Config: cfg}
			if err := exec.ParseTask(c.userArgs, &core.RunFlags{}, &core.SetRunFlags{}); err != nil {
				t.Fatal(err)
			}

			cmds := exec.Tasks[0].Commands
			if cmds[0].TaskRef != "checkout" {
				t.Fatalf("the first command is not the reference to checkout: %+v", cmds[0])
			}
			for _, got := range []struct {
				name string
				env  []string
				want []string
			}{
				{"reference", cmds[0].EnvList, c.reference},
				{"inline", cmds[1].EnvList, c.inline},
			} {
				env := append([]string{}, got.env...)
				sort.Strings(env)
				if !reflect.DeepEqual(env, got.want) {
					t.Errorf("%s: env = %v, want %v", got.name, env, got.want)
				}
			}
		})
	}
}
