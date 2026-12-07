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
// overrides both. The env written on the reference overrides the wrapping
// task's. An inline command's own env overrides the task's (gh-128).
func TestParseTask_EnvOfReferencedTask(t *testing.T) {
	dir := t.TempDir()
	noUserConfig(t, dir)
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
      - task: checkout
        env:
          branch: reference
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
		withEnv   []string
	}{
		{
			name: "the wrapping task sets the env of the referenced task",
			// OTHER is set by the referenced task, over the config
			reference: []string{"FROM_CONFIG=config", "OTHER=checkout", "branch=shopping", "inline=wrapper"},
			inline:    []string{"FROM_CONFIG=config", "OTHER=config", "branch=shopping", "inline=command"},
			// The env on the reference overrides the wrapping task's
			withEnv: []string{"FROM_CONFIG=config", "OTHER=checkout", "branch=reference", "inline=wrapper"},
		},
		{
			name:      "the command line sets both",
			userArgs:  []string{"branch=cli", "inline=cli"},
			reference: []string{"FROM_CONFIG=config", "OTHER=checkout", "branch=cli", "inline=cli"},
			inline:    []string{"FROM_CONFIG=config", "OTHER=config", "branch=cli", "inline=cli"},
			withEnv:   []string{"FROM_CONFIG=config", "OTHER=checkout", "branch=cli", "inline=cli"},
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
				{"reference with env", cmds[2].EnvList, c.withEnv},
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

// noUserConfig keeps the user config out of a test: its env would be imported.
func noUserConfig(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("MANI_USER_CONFIG", "")
	if err := os.Unsetenv("MANI_USER_CONFIG"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
}

// Tasks that are run together (`mani run wrapper other`) are run as the
// commands of one task, without an env: the commands of a task keep the env of
// their task.
func TestParseTask_EnvOfTasksRunTogether(t *testing.T) {
	dir := t.TempDir()
	noUserConfig(t, dir)
	// Counts how often the env of wrapper is evaluated
	counter := filepath.Join(dir, "counter")
	config := `projects:
  a:
    path: .
tasks:
  checkout:
    env:
      branch: ''
    cmd: echo $branch
  wrapper:
    env:
      branch: shopping
      inline: wrapper
      N: $(echo >> ` + counter + `; wc -l < ` + counter + ` | tr -d ' ')
    commands:
      - task: checkout
      - cmd: echo $inline
    cmd: echo done
`
	path := filepath.Join(dir, "mani.yaml")
	if err := os.WriteFile(path, []byte(config), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err := dao.ReadConfig(path, "", true)
	if err != nil {
		t.Fatal(err)
	}
	tasks, _, err := dao.ParseManyTasks([]string{"wrapper", "checkout", "wrapper"}, &core.RunFlags{Projects: []string{"a"}}, &core.SetRunFlags{}, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	exec := Exec{Tasks: tasks, Config: cfg}
	if err := exec.ParseTask(nil, &core.RunFlags{}, &core.SetRunFlags{}); err != nil {
		t.Fatal(err)
	}

	cmds := exec.Tasks[0].Commands
	if len(cmds) != 7 {
		t.Fatalf("commands = %d, want 7: the two of wrapper and its cmd, checkout, and wrapper again", len(cmds))
	}
	for i, want := range [][]string{
		// The env of wrapper is evaluated once, as when it is run on its own
		{"N=1", "branch=shopping", "inline=wrapper"}, // checkout, referenced by wrapper
		{"N=1", "branch=shopping", "inline=wrapper"}, // the inline command of wrapper
		{"N=1", "branch=shopping", "inline=wrapper"}, // the cmd of wrapper, after its commands
		{"branch="}, // checkout, run on its own
		// wrapper, named again, is evaluated again, as when it is run twice
		{"N=2", "branch=shopping", "inline=wrapper"},
		{"N=2", "branch=shopping", "inline=wrapper"},
		{"N=2", "branch=shopping", "inline=wrapper"},
	} {
		env := append([]string{}, cmds[i].EnvList...)
		sort.Strings(env)
		if !reflect.DeepEqual(env, want) {
			t.Errorf("command %d: env = %v, want %v", i, env, want)
		}
	}
}
