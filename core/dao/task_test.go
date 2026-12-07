package dao

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/alajmo/mani/core"
)

func TestTask_ParseTask(t *testing.T) {
	config := Config{
		Shell: "sh -c",
		SpecList: []Spec{
			DEFAULT_SPEC,
		},
		TargetList: []Target{
			DEFAULT_TARGET,
		},
		ThemeList: []Theme{
			DEFAULT_THEME,
		},
	}

	tests := []struct {
		name          string
		task          Task
		expectError   bool
		expectedShell string
	}{
		{
			name: "basic task parsing",
			task: Task{
				Name:       "test-task",
				Cmd:        "echo hello",
				SpecData:   DEFAULT_SPEC,
				TargetData: DEFAULT_TARGET,
				ThemeData:  DEFAULT_THEME,
			},
			expectError:   false,
			expectedShell: "sh -c",
		},
		{
			name: "custom shell",
			task: Task{
				Name:       "node-task",
				Shell:      "node -e",
				Cmd:        "console.log('hello')",
				SpecData:   DEFAULT_SPEC,
				TargetData: DEFAULT_TARGET,
				ThemeData:  DEFAULT_THEME,
			},
			expectError:   false,
			expectedShell: "node -e",
		},
		{
			name: "with commands",
			task: Task{
				Name: "multi-cmd",
				Commands: []Command{
					{
						Name: "cmd1",
						Cmd:  "echo first",
					},
					{
						Name: "cmd2",
						Cmd:  "echo second",
					},
				},
				SpecData:   DEFAULT_SPEC,
				TargetData: DEFAULT_TARGET,
				ThemeData:  DEFAULT_THEME,
			},
			expectError:   false,
			expectedShell: "sh -c",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			taskErrors := &ResourceErrors[Task]{}
			tt.task.ParseTask(config, taskErrors)

			if tt.expectError && len(taskErrors.Errors) == 0 {
				t.Error("expected errors but got none")
			}
			if !tt.expectError && len(taskErrors.Errors) > 0 {
				t.Errorf("unexpected errors: %v", taskErrors.Errors)
			}
			if tt.task.Shell != tt.expectedShell {
				t.Errorf("expected shell %q, got %q", tt.expectedShell, tt.task.Shell)
			}
		})
	}
}

func TestTask_GetTaskProjects(t *testing.T) {
	config := Config{
		Shell: DEFAULT_SHELL,
		ProjectList: []Project{
			{Name: "proj1", Tags: []string{"frontend"}},
			{Name: "proj2", Tags: []string{"backend"}},
			{Name: "proj3", Tags: []string{"frontend", "api"}},
		},
		SpecList: []Spec{
			DEFAULT_SPEC,
		},
		TargetList: []Target{
			DEFAULT_TARGET,
		},
		ThemeList: []Theme{
			DEFAULT_THEME,
		},
	}

	tests := []struct {
		name          string
		task          *Task
		flags         *core.RunFlags
		setFlags      *core.SetRunFlags
		expectedCount int
		expectError   bool
	}{
		{
			name: "filter by tags",
			task: &Task{
				Name:  "test-task",
				Shell: DEFAULT_SHELL,
				TargetData: Target{
					Name: "default",
					Tags: []string{"frontend"},
				},
				SpecData:  DEFAULT_SPEC,
				ThemeData: DEFAULT_THEME,
			},
			flags:         &core.RunFlags{},
			setFlags:      &core.SetRunFlags{},
			expectedCount: 2,
			expectError:   false,
		},
		{
			name: "filter by projects",
			task: &Task{
				Name: "test-task",
				TargetData: Target{
					Name:     DEFAULT_TARGET.Name,
					Projects: []string{"proj1", "proj2"},
				},
				SpecData:  DEFAULT_SPEC,
				ThemeData: DEFAULT_THEME,
			},
			flags:         &core.RunFlags{},
			setFlags:      &core.SetRunFlags{},
			expectedCount: 2,
			expectError:   false,
		},
		{
			name: "override with flag projects",
			task: &Task{
				Name: "test-task",
				TargetData: Target{
					Name:     DEFAULT_TARGET.Name,
					Projects: []string{"proj1"},
				},
				SpecData:  DEFAULT_SPEC,
				ThemeData: DEFAULT_THEME,
			},
			flags: &core.RunFlags{
				Projects: []string{"proj2", "proj3"},
			},
			setFlags:      &core.SetRunFlags{},
			expectedCount: 2,
			expectError:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projects, err := config.GetTaskProjects(tt.task, tt.flags, tt.setFlags)

			if tt.expectError && err == nil {
				t.Error("expected error but got none")
			}
			if !tt.expectError && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if len(projects) != tt.expectedCount {
				t.Errorf("expected %d projects, got %d", tt.expectedCount, len(projects))
			}
		})
	}
}

func TestTask_CmdParse(t *testing.T) {
	config := &Config{
		Shell: DEFAULT_SHELL,
		ProjectList: []Project{
			{Name: "test-project", Path: "/test/path"},
		},
		SpecList: []Spec{
			DEFAULT_SPEC,
		},
		TargetList: []Target{
			DEFAULT_TARGET,
		},
		ThemeList: []Theme{
			DEFAULT_THEME,
		},
	}

	tests := []struct {
		name           string
		cmd            string
		runFlags       *core.RunFlags
		setFlags       *core.SetRunFlags
		expectTasks    int
		expectProjects int
		expectError    bool
	}{
		{
			name: "basic command",
			cmd:  "echo hello",
			runFlags: &core.RunFlags{
				Target:   "default",
				Projects: []string{"test-project"},
			},
			setFlags:       &core.SetRunFlags{},
			expectTasks:    1,
			expectProjects: 1,
			expectError:    false,
		},
		{
			name: "command with no matching projects",
			cmd:  "echo hello",
			runFlags: &core.RunFlags{
				Projects: []string{"non-existent"},
				Target:   "default",
			},
			setFlags:       &core.SetRunFlags{},
			expectTasks:    0,
			expectProjects: 0,
			expectError:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tasks, projects, err := ParseCmd(tt.cmd, tt.runFlags, tt.setFlags, config)
			if tt.expectError && err == nil {
				t.Error("expected error but got none")
			}
			if !tt.expectError && err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			if len(tasks) != tt.expectTasks {
				t.Errorf("expected %d tasks, got %d", tt.expectTasks, len(tasks))
			}
			if len(projects) != tt.expectProjects {
				t.Errorf("expected %d projects, got %d", tt.expectProjects, len(projects))
			}
		})
	}
}

func TestConfig_FilterProjects(t *testing.T) {
	// Setup test configuration with sample projects
	config := Config{
		ProjectList: []Project{
			{Name: "root", Path: "/path", RelPath: ".", Tags: []string{}},
			{Name: "frontend", Path: "/path/frontend", RelPath: "frontend", Tags: []string{"web", "ui"}},
			{Name: "backend", Path: "/path/backend", RelPath: "backend", Tags: []string{"api", "db"}},
			{Name: "mobile", Path: "/path/mobile", RelPath: "mobile", Tags: []string{"ui", "app"}},
			{Name: "docs", Path: "/path/docs", RelPath: "docs", Tags: []string{"docs"}},
			{Name: "shared", Path: "/path/shared", RelPath: "shared", Tags: []string{"lib", "shared"}},
		},
	}

	tests := []struct {
		name             string
		cwdFlag          bool
		allProjectsFlag  bool
		projectsFlag     []string
		projectPathsFlag []string
		tagsFlag         []string
		tagsExprFlag     string
		expectedCount    int
		expectedNames    []string
		expectError      bool
	}{
		{
			name:            "single project",
			allProjectsFlag: true,
			projectsFlag:    []string{"frontend"},
			tagsFlag:        []string{"ui"},
			expectedCount:   1,
			expectedNames:   []string{"frontend"},
			expectError:     false,
		},
		{
			name:          "filter by project names",
			projectsFlag:  []string{"frontend", "backend"},
			expectedCount: 2,
			expectedNames: []string{"frontend", "backend"},
			expectError:   false,
		},
		{
			name:             "partial path matching",
			projectPathsFlag: []string{"front"}, // Should match 'frontend'
			expectedCount:    1,
			expectedNames:    []string{"frontend"},
			expectError:      false,
		},
		{
			name:          "filter by single tag",
			tagsFlag:      []string{"ui"},
			expectedCount: 2,
			expectedNames: []string{"frontend", "mobile"},
			expectError:   false,
		},
		{
			name:          "filter by multiple tags - intersection",
			tagsFlag:      []string{"ui", "web"},
			expectedCount: 1,
			expectedNames: []string{"frontend"},
			expectError:   false,
		},
		{
			name:             "filter by project paths",
			projectPathsFlag: []string{"frontend"},
			expectedCount:    1,
			expectedNames:    []string{"frontend"},
			expectError:      false,
		},
		{
			name:          "filter by tags expression",
			tagsExprFlag:  "ui && !web",
			expectedCount: 1,
			expectedNames: []string{"mobile"},
			expectError:   false,
		},
		{
			name:          "multiple criteria - intersection",
			projectsFlag:  []string{"frontend", "mobile", "backend"},
			tagsFlag:      []string{"ui"},
			expectedCount: 2,
			expectedNames: []string{"frontend", "mobile"},
			expectError:   false,
		},
		{
			name:          "non-existent project name",
			projectsFlag:  []string{"nonexistent"},
			expectedCount: 0,
			expectError:   true,
		},
		{
			name:          "non-existent tag",
			tagsFlag:      []string{"nonexistent"},
			expectedCount: 0,
			expectedNames: []string{},
			expectError:   true,
		},
		{
			name:          "invalid tags expression",
			tagsExprFlag:  "ui && (NOT", // Invalid syntax
			expectedCount: 0,
			expectError:   true,
		},
		{
			name:          "cwd flag with other flags",
			cwdFlag:       true,
			projectsFlag:  []string{"root"},
			expectedCount: 1,
			expectedNames: []string{""},
			expectError:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projects, err := config.FilterProjects(
				tt.cwdFlag,
				tt.allProjectsFlag,
				tt.projectsFlag,
				tt.projectPathsFlag,
				tt.tagsFlag,
				tt.tagsExprFlag,
			)

			// Check error expectations
			if tt.expectError && err == nil {
				t.Error("expected error but got none")
			}
			if !tt.expectError && err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			// Skip further checks if we expected an error
			if tt.expectError {
				return
			}

			// Check number of projects returned
			if len(projects) != tt.expectedCount {
				t.Errorf("expected %d projects, got %d", tt.expectedCount, len(projects))
			}

			// Check specific projects returned (if specified)
			if tt.expectedNames != nil {
				actualNames := make([]string, len(projects))
				for i, p := range projects {
					actualNames[i] = p.Name
				}

				// Sort both slices to ensure consistent comparison
				sort.Strings(actualNames)
				sort.Strings(tt.expectedNames)

				if !reflect.DeepEqual(actualNames, tt.expectedNames) {
					t.Errorf("expected projects %v, got %v", tt.expectedNames, actualNames)
				}
			}
		})
	}
}

// TestConfig_GetCommand_EnvInheritedByChildTask is a regression test for gh-98.
//
// When a task references another task via `commands: - task: <name>`, the
// referenced task's env vars must be carried through GetCommand() so that
// ParseTasksEnv can later evaluate them. Previously, GetCommand() built a
// Command struct without copying the Env yaml.Node, so ParseNodeEnv received
// an empty node and the env vars were silently dropped.
func TestConfig_GetCommand_EnvInheritedByChildTask(t *testing.T) {
	// Build a yaml.Node the same way yaml.Unmarshal would produce one for
	// an `env:` mapping on a task.
	envYAML := `
ABC: def
FOO: bar
`
	var envDoc yaml.Node
	if err := yaml.Unmarshal([]byte(envYAML), &envDoc); err != nil {
		t.Fatalf("failed to parse env yaml: %v", err)
	}
	// yaml.Unmarshal returns a document node; the mapping node is its first child.
	envNode := *envDoc.Content[0]

	config := Config{
		Shell: DEFAULT_SHELL,
		TaskList: []Task{
			{
				Name: "task1",
				Cmd:  "echo $ABC",
				Env:  envNode,
			},
		},
	}

	cmd, err := config.GetCommand("task1")
	if err != nil {
		t.Fatalf("unexpected error from GetCommand: %v", err)
	}

	// The Env yaml.Node must have been copied onto the returned Command so
	// that ParseTaskEnv can subsequently extract the env vars. If Env is
	// dropped (the gh-98 bug), ParseNodeEnv returns an empty slice.
	got := ParseNodeEnv(cmd.Env)
	expected := []string{"ABC=def", "FOO=bar"}
	if !equalStringSlices(got, expected) {
		t.Errorf("expected env %v inherited from referenced task, got %v", expected, got)
	}
}

// Same as TestConfig_GetCommand_EnvInheritedByChildTask, but for tasks that are
// run together (`mani run task1 task2`), which are converted to commands of a
// single task with ConvertTaskToCommand().
func TestTask_ConvertTaskToCommand_EnvKept(t *testing.T) {
	var task Task
	src := "cmd: echo $ABC\nenv:\n  ABC: def\n  FOO: bar\n"
	if err := yaml.Unmarshal([]byte(src), &task); err != nil {
		t.Fatalf("failed to parse task yaml: %v", err)
	}

	cmd := task.ConvertTaskToCommand()

	// The same way the env of a command is evaluated when it's run
	got, err := ParseTaskEnv(cmd.Env, []string{}, []string{"ABC=parent", "PARENT=1"}, []string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	sort.Strings(got)

	// The env of the task takes precedence over the env of the parent
	expected := []string{"ABC=def", "FOO=bar", "PARENT=1"}
	if !equalStringSlices(got, expected) {
		t.Errorf("expected env %v, got %v", expected, got)
	}
}

// The output of a spec defined in the task is validated, same as for a named spec.
func TestTask_ParseTaskInlineSpecOutput(t *testing.T) {
	config := Config{
		Shell:      "sh -c",
		SpecList:   []Spec{DEFAULT_SPEC},
		TargetList: []Target{DEFAULT_TARGET},
		ThemeList:  []Theme{DEFAULT_THEME},
	}

	tests := []struct {
		output  string
		wantErr string
	}{
		{output: ""},
		{output: "table"},
		{output: "jsonl"},
		{output: "text", wantErr: "invalid output `text`, expected one of: stream, table, html, markdown, json, jsonl, yaml"},
		{output: "jsno", wantErr: "invalid output `jsno`, expected one of: stream, table, html, markdown, json, jsonl, yaml"},
	}

	for _, tt := range tests {
		src := "cmd: echo hi\nspec:\n  parallel: true\n"
		if tt.output != "" {
			src += "  output: " + tt.output + "\n"
		}

		var task Task
		if err := yaml.Unmarshal([]byte(src), &task); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		taskErrors := &ResourceErrors[Task]{}
		task.ParseTask(config, taskErrors)

		switch {
		case tt.wantErr == "" && len(taskErrors.Errors) > 0:
			t.Errorf("%q: unexpected errors: %v", tt.output, taskErrors.Errors)
		case tt.wantErr != "" && (len(taskErrors.Errors) != 1 || taskErrors.Errors[0].Error() != tt.wantErr):
			t.Errorf("%q: got errors %v, want %q", tt.output, taskErrors.Errors, tt.wantErr)
		}
		if !task.SpecData.Parallel {
			t.Errorf("%q: the spec was not applied", tt.output)
		}
	}
}

// An env that is not a mapping of names to values is a config error, and not
// a panic when it is read in pairs: the env of the config, of a task, of a
// command, and of a reference to a task.
func TestReadConfig_EnvThatIsNotAMapping(t *testing.T) {
	for _, c := range []struct{ name, config, want string }{
		{"config", "env: [a=b]\n", "env is a list"},
		{"task", "tasks:\n  t:\n    env: [a=b]\n    cmd: echo\n", "env is a list"},
		{"command", "tasks:\n  t:\n    commands:\n      - cmd: echo\n        env: x\n", "env is a single value"},
		{"reference", "tasks:\n  r:\n    cmd: echo\n  t:\n    commands:\n      - task: r\n        env: [branch=main]\n", "env is a list"},
	} {
		path := writeConfig(t, "projects:\n  a:\n    path: .\n"+c.config)
		_, err := ReadConfig(path, "", true)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}

	// An empty env is no env
	path := writeConfig(t, "env:\nprojects:\n  a:\n    path: .\ntasks:\n  t:\n    env:\n    cmd: echo\n")
	if _, err := ReadConfig(path, "", true); err != nil {
		t.Errorf("empty env: err = %v", err)
	}
}

// A reference to a task runs only its cmd: a reference to a task without a
// cmd, or with commands, is an error, and not a command that does nothing or
// leaves out the commands.
func TestReadConfig_ReferenceToTaskWithoutCmd(t *testing.T) {
	for _, c := range []struct{ task, want string }{
		{"commands:\n      - cmd: make", "task `build` has `commands:`"},
		{"cmd: make\n    commands:\n      - cmd: make test", "task `build` has `commands:`"},
		{"desc: nothing", "task `build` has no `cmd`"},
	} {
		path := writeConfig(t, `projects:
  a:
    path: .
tasks:
  build:
    `+c.task+`
  ci:
    commands:
      - task: build
`)
		_, err := ReadConfig(path, "", true)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("build with %q: err = %v, want %q", c.task, err, c.want)
		}
	}
}

// A referenced task without a shell is run with the shell of the config, as it
// is on its own, whether it is defined before or after the task that
// references it. An inline command without a shell is run with the shell of
// its task. What is written on a reference overrides the referenced task, and
// `tty: true` on a reference runs it with a TTY, but not the tty of the task.
func TestReadConfig_CommandsOfATask(t *testing.T) {
	path := writeConfig(t, `shell: sh -c
projects:
  a:
    path: .
tasks:
  before:
    cmd: echo before
  ci:
    commands:
      - task: before
      - task: after
      - cmd: echo inline
      - task: interactive
      - task: before
        name: renamed
        desc: written on the reference
        shell: zsh
        tty: true
  zsh:
    shell: zsh
    commands:
      - cmd: echo inline
  after:
    cmd: echo after
  interactive:
    tty: true
    cmd: vim
`)
	config, err := ReadConfig(path, "", true)
	if err != nil {
		t.Fatal(err)
	}
	task, err := config.GetTask("ci")
	if err != nil {
		t.Fatal(err)
	}
	type got struct {
		Name, Desc, Shell, Program string
		TTY                        bool
	}
	want := []got{
		{"before", "", "sh -c", "sh", false},
		{"after", "", "sh -c", "sh", false},
		{"", "", "sh -c", "sh", false},
		// The tty of a referenced task is not taken: it would end the run
		{"interactive", "", "sh -c", "sh", false},
		{"renamed", "written on the reference", "zsh", "zsh", true},
	}
	if len(task.Commands) != len(want) {
		t.Fatalf("commands = %d, want %d", len(task.Commands), len(want))
	}
	for i, cmd := range task.Commands {
		if g := (got{cmd.Name, cmd.Desc, cmd.Shell, cmd.ShellProgram, cmd.TTY}); g != want[i] {
			t.Errorf("command %d = %+v, want %+v", i, g, want[i])
		}
	}

	// The inline command of a task with a shell of its own
	task, err = config.GetTask("zsh")
	if err != nil {
		t.Fatal(err)
	}
	if cmd := task.Commands[0]; cmd.ShellProgram != "zsh" {
		t.Errorf("inline command of zsh: shell = %q, want zsh", cmd.Shell)
	}
}

// A completion is a line: "<name>\t<desc>", with the first line of the
// description, or the name alone.
func TestCompletionWithDesc(t *testing.T) {
	for _, c := range []struct {
		name, desc, want string
	}{
		{"api", "the api", "api\tthe api"},
		{"api", "", "api"},
		{"api", "  \n", "api"},
		{"api", "first line\nsecond line\n", "api\tfirst line"},
		{"api", "with\ttab", "api\twith tab"},
	} {
		if got := completionWithDesc(c.name, c.desc); got != c.want {
			t.Errorf("completionWithDesc(%q, %q) = %q, want %q", c.name, c.desc, got, c.want)
		}
	}
}
