package cmd

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/spf13/cobra"

	"github.com/alajmo/mani/core/dao"
)

// After a task, its variables are completed as `name=`, with the value that the
// task gives them, before the task names. A variable that is given is left out,
// and the value of a variable isn't completed.
func TestRunCompletions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MANI_USER_CONFIG", "")
	if err := os.Unsetenv("MANI_USER_CONFIG"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)

	path := filepath.Join(dir, "mani.yaml")
	content := `env:
  GLOBAL: config
projects:
  a:
    path: .
tasks:
  checkout:
    desc: Check out a branch
    env:
      branch: main
    cmd: git checkout $branch
  commit-push:
    env:
      message: ''
      remote: origin
    commands:
      - task: checkout
        env:
          branch: develop
      - cmd: echo $amend
        env:
          amend: |
            false
            or true
`
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	config, err := dao.ReadConfig(path, "", false)
	if err != nil {
		t.Fatal(err)
	}

	tasks := []string{"checkout\tCheck out a branch", "commit-push"}
	noFile := cobra.ShellCompDirectiveNoFileComp
	noSpace := cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveNoSpace
	for _, c := range []struct {
		name       string
		args       []string
		toComplete string
		want       []string
		directive  cobra.ShellCompDirective
	}{
		{"no task", nil, "", tasks, noFile},
		{"after a task", []string{"checkout"}, "", append([]string{"branch=\tmain"}, tasks...), noFile},
		{
			// The env on a reference is before the env of the referenced
			// task, and a value is its first line
			"the variables of the commands",
			[]string{"commit-push"}, "",
			append([]string{"message=", "remote=\torigin", "branch=\tdevelop", "amend=\tfalse"}, tasks...),
			noFile,
		},
		{
			"a variable that is given is left out",
			[]string{"commit-push", "message=hi", "branch=x"}, "",
			append([]string{"remote=\torigin", "amend=\tfalse"}, tasks...),
			noFile,
		},
		{
			"the variables of each task",
			[]string{"checkout", "commit-push"}, "",
			append([]string{"branch=\tmain", "message=", "remote=\torigin", "amend=\tfalse"}, tasks...),
			noFile,
		},
		{
			// Only variables start with m: no space after the `=`
			"only a variable is completed",
			[]string{"commit-push"}, "m",
			append([]string{"message=", "remote=\torigin", "branch=\tdevelop", "amend=\tfalse"}, tasks...),
			noSpace,
		},
		{
			// A task name starts with c too: it needs the space
			"a variable and a task are completed",
			[]string{"checkout"}, "",
			append([]string{"branch=\tmain"}, tasks...),
			noFile,
		},
		{"a task name", []string{"checkout"}, "co", append([]string{"branch=\tmain"}, tasks...), noFile},
		{"the value of a variable", []string{"checkout"}, "branch=", []string{}, noFile},
		{"a task that doesn't exist", []string{"nope"}, "", tasks, noFile},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, directive := runCompletions(&config, c.args, c.toComplete)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("completions = %q, want %q", got, c.want)
			}
			if directive != c.directive {
				t.Errorf("directive = %v, want %v", directive, c.directive)
			}
		})
	}
}
