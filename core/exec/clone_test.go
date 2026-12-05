package exec

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// git runs git in dir, without the configs of the system and the user.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	cmd := exec.Command("git", append([]string{"-c", "init.defaultBranch=main", "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestIsClone(t *testing.T) {
	// A clone is a repository of its own, that git can use: not a directory
	// in another repository, as the workspace, nor one with a .git that git
	// can't use
	ws := t.TempDir()
	git(t, ws, "init", "-q")
	mkdir := func(name string) string {
		dir := filepath.Join(ws, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	repo := mkdir("repo")
	git(t, repo, "init", "-q")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "x")
	git(t, repo, "worktree", "add", "-q", "-b", "wt", filepath.Join(ws, "wt"))

	blank := mkdir("svc ")
	git(t, blank, "init", "-q")

	empty := mkdir("empty")
	emptyGitFile := mkdir("empty-git-file")
	if err := os.WriteFile(filepath.Join(emptyGitFile, ".git"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	dangling := mkdir("dangling")
	if err := os.WriteFile(filepath.Join(dangling, ".git"), []byte("gitdir: "+filepath.Join(ws, "gone")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(repo, filepath.Join(ws, "link")); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]bool{
		repo:                      true,
		blank:                     true,
		filepath.Join(ws, "wt"):   true,
		filepath.Join(ws, "link"): true,
		empty:                     false,
		emptyGitFile:              false,
		dangling:                  false,
		filepath.Join(ws, "none"): false,
	} {
		if got := isClone(path); got != want {
			t.Errorf("%s: isClone = %v, want %v", filepath.Base(path), got, want)
		}
	}
}
