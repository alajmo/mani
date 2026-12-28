//go:build !windows

package exec

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
)

// A task that fails in a project is reported as a failure of that project, in
// every output format, also when ignore_errors lets the other commands run.
func TestFailedProjects(t *testing.T) {
	failInA := dao.Task{Cmd: "[ \"$(basename \"$PWD\")\" != a ] || exit 1", ShellProgram: "sh", CmdArg: []string{"-c", "[ \"$(basename \"$PWD\")\" != a ] || exit 1"}}
	failThenOk := dao.Task{
		Commands: []dao.Command{shCommand("a", "exit 2"), shCommand("b", "echo b")},
		SpecData: dao.Spec{IgnoreErrors: true},
	}

	for _, tt := range []struct {
		name string
		task dao.Task
		want []string
	}{
		{"one project fails", failInA, []string{"a"}},
		{"ignore_errors still reports the failure", failThenOk, []string{"a", "b"}},
		{"no failure", dao.Task{Cmd: "true", ShellProgram: "sh", CmdArg: []string{"-c", "true"}}, nil},
	} {
		for _, parallel := range []bool{false, true} {
			for _, output := range []string{"stream", "table", "json", "jsonl", "yaml"} {
				exec := newTestExec(t, tt.task, "a", "b")
				for i, c := range exec.Clients {
					dir := filepath.Join(t.TempDir(), c.Name)
					if err := os.Mkdir(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					exec.Clients[i].Path = dir
				}
				for i := range exec.Tasks {
					exec.Tasks[i].SpecData.IgnoreErrors = tt.task.SpecData.IgnoreErrors
					exec.Tasks[i].SpecData.Parallel = parallel
					exec.Tasks[i].SpecData.Forks = 4
					exec.Tasks[i].SpecData.Output = output
				}

				var got []string
				switch output {
				case "table":
					_, errs := exec.Table(&core.RunFlags{Silent: true})
					got = exec.failedProjects(errs)
				case "json", "jsonl", "yaml":
					var err error
					got, err = exec.Structured(false, output, io.Discard)
					if err != nil {
						t.Fatalf("%s/%s: %v", tt.name, output, err)
					}
				default:
					got = exec.failedProjects(exec.TextErrors(false, io.Discard, io.Discard))
				}

				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("%s parallel=%v output=%s: failed projects %v, want %v", tt.name, parallel, output, got, tt.want)
				}
			}
		}
	}
}

func TestProjectsFailedError(t *testing.T) {
	var err error = &core.ProjectsFailed{Names: []string{"a"}}
	if err.Error() != "task failed in project "+bt+"a"+bt {
		t.Errorf("unexpected message: %s", err)
	}
	err = &core.ProjectsFailed{Names: []string{"a", "b"}}
	var target *core.ProjectsFailed
	if !errors.As(err, &target) || err.Error() != "task failed in projects "+bt+"a"+bt+", "+bt+"b"+bt {
		t.Errorf("unexpected message: %s", err)
	}
}

const bt = "`"
