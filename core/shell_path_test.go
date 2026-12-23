//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// A program in a directory with a space in its name is the program, not
// whatever is before the space with the rest of the path as its flag.
func TestFormatShellPathWithSpace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "with space", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"node", "bash", "julia", "deno"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	node := filepath.Join(dir, "node")
	bash := filepath.Join(dir, "bash")
	julia := filepath.Join(dir, "julia")
	deno := filepath.Join(dir, "deno")

	tests := []struct {
		name    string
		shell   string
		want    string // FormatShell
		program string // FormatShellString
		args    []string
	}{
		{"without a flag gets the flag of the program", node, node + " -e", node, []string{"-e", "cmd"}},
		{"with a flag keeps it", node + " -e", node + " -e", node, []string{"-e", "cmd"}},
		{"another flag is kept", bash + " -x", bash + " -x", bash, []string{"-x", "cmd"}},
		{"deno gets eval", deno, deno + " eval", deno, []string{"eval", "cmd"}},
		{"deno with a subcommand keeps it", deno + " run", deno + " run", deno, []string{"run", "cmd"}},
		{"unknown program gets no flag", julia, julia, julia, []string{"cmd"}},
		{"unknown program keeps its flag", julia + " -e", julia + " -e", julia, []string{"-e", "cmd"}},

		// Without a space in the path, as before
		{"bare shell", "bash", "bash -c", "bash", []string{"-c", "cmd"}},
		{"bare shell with flag", "bash -c", "bash -c", "bash", []string{"-c", "cmd"}},
		{"bare deno", "deno", "deno eval", "deno", []string{"eval", "cmd"}},
		{"deno run", "deno run", "deno run", "deno", []string{"run", "cmd"}},
		{"path with flag", "/usr/local/bin/nu -c", "/usr/local/bin/nu -c", "/usr/local/bin/nu", []string{"-c", "cmd"}},
		{"path that doesn't exist, with flag", "/no/such/bash -c", "/no/such/bash -c", "/no/such/bash", []string{"-c", "cmd"}},
		{"bare unknown program", "julia", "julia", "julia", []string{"cmd"}},

		// A path that isn't a file is split at its first space, as before
		{"path with a space that doesn't exist", "/no/with space/node", "/no/with space/node", "/no/with", []string{"space/node", "cmd"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatShell(tt.shell)
			if got != tt.want {
				t.Errorf("FormatShell(%q) = %q, want %q", tt.shell, got, tt.want)
			}

			// The shell of a task is formatted again when it's run, and the
			// shell of the config again when it's the shell of a task
			if again := FormatShell(got); again != got {
				t.Errorf("FormatShell(FormatShell(%q)) = %q, want %q", tt.shell, again, got)
			}

			program, args := FormatShellString(tt.shell, "cmd")
			if program != tt.program || !reflect.DeepEqual(args, tt.args) {
				t.Errorf("FormatShellString(%q) = %q, %q, want %q, %q", tt.shell, program, args, tt.program, tt.args)
			}
		})
	}
}
