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
