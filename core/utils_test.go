package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// git runs git in dir, without the configs of the system and the user.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	cmd := exec.Command("git", append([]string{"-c", "init.defaultBranch=main", "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestGetWorktreeList(t *testing.T) {
	// The main worktree and the repo itself are not listed: for a repo whose
	// git dir is elsewhere, git lists that git dir as the main worktree
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mkdir := func(path string) string {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}

	repo := mkdir(filepath.Join(dir, "repo"))
	git(t, repo, "init", "-q")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "x")
	git(t, repo, "worktree", "add", "-q", "-b", "feature", filepath.Join(dir, "feature"))

	separate := mkdir(filepath.Join(dir, "separate"))
	mkdir(filepath.Join(dir, "store"))
	git(t, separate, "init", "-q", "--separate-git-dir="+filepath.Join(dir, "store", "separate.git"))
	git(t, separate, "commit", "-q", "--allow-empty", "-m", "x")
	git(t, separate, "worktree", "add", "-q", "-b", "fix", filepath.Join(dir, "fix"))

	// A symlink to the repo
	if err := os.Symlink(repo, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]map[string]string{
		repo:                          {filepath.Join(dir, "feature"): "feature"},
		separate:                      {filepath.Join(dir, "fix"): "fix"},
		filepath.Join(dir, "link"):    {filepath.Join(dir, "feature"): "feature"},
		filepath.Join(dir, "feature"): {},
	} {
		got, err := GetWorktreeList(path)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: worktrees = %v, want %v", filepath.Base(path), got, want)
		}
	}
}

func TestWithoutCredentials(t *testing.T) {
	for in, want := range map[string]string{
		"https://ci-bot:ghp_SECRET@github.com/other/svc.git": "https://github.com/other/svc.git",
		"https://ghp_SECRET@github.com/other/svc.git":        "https://github.com/other/svc.git",
		"http://user:pass@git.example.com:8080/a/b":          "http://git.example.com:8080/a/b",
		"https://github.com/acme/api.git":                    "https://github.com/acme/api.git",
		"git@github.com:acme/api.git":                        "git@github.com:acme/api.git",
		"ssh://git@github.com:22/acme/api.git":               "ssh://git@github.com:22/acme/api.git",
		"/srv/git/api":                                       "/srv/git/api",
		// A password that fails to parse as a URL
		"https://bot:pa%ss@git.example.com/acme/api.git": "https://git.example.com/acme/api.git",
		"HTTPS://user@host.example.com":                  "HTTPS://host.example.com",
		"https://host.example.com/a@b/c.git":             "https://host.example.com/a@b/c.git",
	} {
		if got := WithoutCredentials(in); got != want {
			t.Errorf("WithoutCredentials(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGitCloneURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://me@example.com:dummy password@host/a/b.git": "https://me%40example.com:dummy password@host/a/b.git",
		"http://me@example.com:p@ss@host:8080/a/b@c.git":     "http://me%40example.com:p%40ss@host:8080/a/b@c.git",
		"https://me%40example.com:p%40ss@host/a/b.git":       "https://me%40example.com:p%40ss@host/a/b.git",
		"https://host/a/b@c.git":                             "https://host/a/b@c.git",
		"git@host:a/b.git":                                   "git@host:a/b.git",
		"ssh://git@host:22/a/b.git":                          "ssh://git@host:22/a/b.git",
	} {
		if got := GitCloneURL(in); got != want {
			t.Errorf("GitCloneURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGetRemoteURL_Credentials(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "remote", "add", "origin", "https://ci-bot:ghp_SECRET@github.com/other/svc.git")
	if got, _ := GetRemoteURL(dir); got != "https://github.com/other/svc.git" {
		t.Fatalf("GetRemoteURL = %q, want it without the credentials", got)
	}
}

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
		// "node -c" takes the command for the path of a script to check.
		{"/home/ashish/.nvm/versions/node/v22.0.0/bin/node", "/home/ashish/.nvm/versions/node/v22.0.0/bin/node -e"},
		{"/usr/share/nodejs/bin/node", "/usr/share/nodejs/bin/node -e"},
		{"/home/harsh/.local/bin/python3", "/home/harsh/.local/bin/python3 -c"},
		// And a directory named after a shell must not add a flag to another program.
		{"/opt/bash-tools/bin/julia", "/opt/bash-tools/bin/julia"},
	}
	for _, tt := range tests {
		if got := FormatShell(tt.shell); got != tt.want {
			t.Errorf("FormatShell(%q) = %q, want %q", tt.shell, got, tt.want)
		}
	}
}

func TestFormatShellPrograms(t *testing.T) {
	tests := []struct {
		shell string
		want  string
	}{
		// Shells
		{"dash", "dash -c"},
		{"ksh", "ksh -c"},
		{"csh", "csh -c"},
		{"tcsh", "tcsh -c"},
		{"fish", "fish -c"},
		{"pwsh", "pwsh -c"},
		{"nu", "nu -c"},
		// Programs that run the command as code
		{"bun", "bun -e"},
		{"ruby", "ruby -e"},
		{"perl", "perl -e"},
		{"php", "php -r"},
		// deno takes a subcommand, not a flag
		{"deno", "deno eval"},
		{"/home/ashish/.deno/bin/deno", "/home/ashish/.deno/bin/deno eval"},
		{"deno eval", "deno eval"},
		{"deno run", "deno run"},
		// A version or an extension of the program doesn't change it
		{"python3.12", "python3.12 -c"},
		{"/usr/bin/php8.3", "/usr/bin/php8.3 -r"},
		{"ruby3.2", "ruby3.2 -e"},
		{"ksh93", "ksh93 -c"},
		{"bash-5.2", "bash-5.2 -c"},
		{"C:/tools/Bun.exe", "C:/tools/Bun.exe -e"},
		// Names of a known kind that aren't in the table
		{"ash", "ash -c"},
		{"rbash", "rbash -c"},
		{"nodejs", "nodejs -e"},
		// The flag is given by the user
		{"ruby -e", "ruby -e"},
		{"php -r", "php -r"},
		// Unknown programs get nothing
		{"julia", "julia"},
		{"/usr/share/julia/bin/julia", "/usr/share/julia/bin/julia"},
	}
	for _, tt := range tests {
		if got := FormatShell(tt.shell); got != tt.want {
			t.Errorf("FormatShell(%q) = %q, want %q", tt.shell, got, tt.want)
		}
	}
}

func TestFormatShellStringDeno(t *testing.T) {
	program, args := FormatShellString("deno", `console.log("hi")`)
	if program != "deno" || !reflect.DeepEqual(args, []string{"eval", `console.log("hi")`}) {
		t.Errorf("FormatShellString(deno) = %q, %q", program, args)
	}
}
