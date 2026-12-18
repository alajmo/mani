//go:build !windows

package exec

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alajmo/mani/core/dao"
)

// A command that prints more than the 64 KB of a pipe, to stdout and stderr, in
// several projects at once, must not block the readers of its output: they
// can't hold the lock of the table while they wait for the command.
func TestRunTableCmdLargeOutput(t *testing.T) {
	const size = 200000
	const projects = 3

	data := dao.TableOutput{}
	for range projects {
		data.Rows = append(data.Rows, dao.Row{Columns: []string{"p", ""}})
	}

	var dataMutex sync.RWMutex
	var done sync.WaitGroup
	finished := make(chan struct{})

	for i := range projects {
		done.Add(1)
		go func() {
			defer done.Done()
			cmd := TableCmd{
				rIndex: i,
				cIndex: 1,
				client: Client{Name: "p", Path: t.TempDir()},
				shell:  "sh",
				cmdArr: []string{"-c", "head -c 200000 /dev/zero | tr '\\0' a; head -c 200000 /dev/zero | tr '\\0' b >&2"},
			}
			var wg sync.WaitGroup
			if err := RunTableCmd(cmd, data, &dataMutex, &wg); err != nil {
				t.Errorf("RunTableCmd: %v", err)
			}
		}()
	}
	go func() {
		done.Wait()
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(20 * time.Second):
		t.Fatal("RunTableCmd didn't return: the output of the command is not read")
	}

	for i, row := range data.Rows {
		cell := row.Columns[1]
		if a, b := strings.Count(cell, "a"), strings.Count(cell, "b"); a != size || b != size {
			t.Errorf("row %d: got %d bytes of stdout and %d of stderr, want %d of each", i, a, b, size)
		}
	}
}

// The output of a command is its stdout followed by its stderr, each on lines of
// its own, whichever of the two is read first.
func TestRunTableCmdStdoutAndStderr(t *testing.T) {
	tests := []struct {
		name string
		cmd  string
		want string
	}{
		{"stdout and stderr", "echo out; echo err >&2", "out\nerr"},
		{"stderr written first", "echo err >&2; echo out", "out\nerr"},
		{"without trailing newlines", "printf out; printf err >&2", "out\nerr"},
		{"multiple lines", "printf 'a\\nb\\n'; printf 'c\\nd\\n' >&2", "a\nb\nc\nd"},
		{"only stdout", "echo out", "out"},
		{"only stderr", "echo err >&2", "err"},
		{"no output", "true", ""},
		{"empty line of stdout", "echo; echo err >&2", "err"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range 20 {
				data := dao.TableOutput{Rows: []dao.Row{{Columns: []string{"p", ""}}}}
				cmd := TableCmd{
					rIndex: 0,
					cIndex: 1,
					client: Client{Name: "p", Path: t.TempDir()},
					shell:  "sh",
					cmdArr: []string{"-c", tt.cmd},
				}

				var dataMutex sync.RWMutex
				var wg sync.WaitGroup
				if err := RunTableCmd(cmd, data, &dataMutex, &wg); err != nil {
					t.Fatalf("RunTableCmd: %v", err)
				}

				if got := data.Rows[0].Columns[1]; got != tt.want {
					t.Fatalf("cell = %q, want %q", got, tt.want)
				}
			}
		})
	}
}
