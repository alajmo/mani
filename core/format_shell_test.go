package core

import "testing"

func TestFormatShellUsesProgramName(t *testing.T) {
	tests := []struct {
		shell string
		want  string
	}{
		{"bash", "bash -c"},
		{"/bin/bash", "/bin/bash -c"},
		{"zsh", "zsh -c"},
		{"sh", "sh -c"},
		{"/bin/sh", "/bin/sh -c"},
		{"node", "node -e"},
		{"python3", "python3 -c"},
		{"bash -c", "bash -c"},
		// A directory whose name contains "sh" must not decide the flag:
		// "node -c" checks the syntax of a script instead of running it.
		{"/home/ashish/.nvm/versions/node/v22.0.0/bin/node", "/home/ashish/.nvm/versions/node/v22.0.0/bin/node -e"},
		{"/usr/share/nodejs/bin/node", "/usr/share/nodejs/bin/node -e"},
		{"/home/harsh/.local/bin/python3", "/home/harsh/.local/bin/python3 -c"},
		// And a directory named after a shell must not add a flag to another program.
		{"/opt/bash-tools/bin/deno", "/opt/bash-tools/bin/deno"},
	}
	for _, tt := range tests {
		if got := FormatShell(tt.shell); got != tt.want {
			t.Errorf("FormatShell(%q) = %q, want %q", tt.shell, got, tt.want)
		}
	}
}
