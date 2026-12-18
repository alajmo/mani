package exec

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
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

// A clone that fails is an error of the sync, after the clones of the other
// projects, and is the error of the project whose clone it is.
func TestCloneReposFailedClone(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, source, "init", "-q")
	git(t, source, "commit", "-q", "--allow-empty", "-m", "init")

	missing := "file://" + filepath.Join(root, "missing.git")
	notRepo := filepath.Join(root, "not-a-repo")
	if err := os.Mkdir(notRepo, 0o755); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		parallel   bool
		projects   []dao.Project
		wantFailed []string
		wantCloned []string
		wantNot    bool // a project whose directory is not a clone
	}{
		{
			name:       "all cloned",
			projects:   []dao.Project{{Name: "a", URL: "file://" + source}, {Name: "b", URL: "file://" + source}},
			wantCloned: []string{"a", "b"},
		},
		{
			name:       "one fails, the rest are cloned",
			projects:   []dao.Project{{Name: "a", URL: "file://" + source}, {Name: "bad", URL: missing}, {Name: "c", URL: "file://" + source}},
			wantFailed: []string{"bad"},
			wantCloned: []string{"a", "c"},
		},
		{
			name:       "in parallel",
			parallel:   true,
			projects:   []dao.Project{{Name: "a", URL: "file://" + source}, {Name: "bad", URL: missing}, {Name: "c", URL: "file://" + source}},
			wantFailed: []string{"bad"},
			wantCloned: []string{"a", "c"},
		},
		{
			name:       "several fail, in the order of the config",
			projects:   []dao.Project{{Name: "x", URL: missing}, {Name: "a", URL: "file://" + source}, {Name: "y", URL: missing}},
			wantFailed: []string{"x", "y"},
			wantCloned: []string{"a"},
		},
		{
			name:       "a clone command that fails",
			projects:   []dao.Project{{Name: "a", URL: "file://" + source}, {Name: "bad", URL: "file://" + source, Clone: "exit 7"}},
			wantFailed: []string{"bad"},
			wantCloned: []string{"a"},
		},
		{
			name:       "a failed clone and a directory that is not a clone are both errors",
			projects:   []dao.Project{{Name: "bad", URL: missing}, {Name: "not-a-repo", URL: "file://" + source}},
			wantFailed: []string{"bad"},
			wantNot:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.wantNot {
				if err := os.Mkdir(filepath.Join(dir, "not-a-repo"), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			config := &dao.Config{
				Path:                    dir,
				Dir:                     dir,
				SyncRemotes:             core.Ptr(false),
				RemoveOrphanedWorktrees: core.Ptr(false),
				ProjectList:             tt.projects,
			}

			err := CloneRepos(config, tt.projects, core.SyncFlags{Parallel: tt.parallel, Forks: 4})

			var failed *core.ProjectsCloneFailed
			if gotFailed := errors.As(err, &failed); gotFailed != (len(tt.wantFailed) > 0) {
				t.Fatalf("CloneRepos error = %v, want a failed clone of %v", err, tt.wantFailed)
			}
			if failed != nil && !reflect.DeepEqual(failed.Names, tt.wantFailed) {
				t.Errorf("failed clones = %v, want %v", failed.Names, tt.wantFailed)
			}

			var notCloned *core.ProjectsNotCloned
			if got := errors.As(err, &notCloned); got != tt.wantNot {
				t.Errorf("CloneRepos error = %v, a directory that is not a clone: %v, want %v", err, got, tt.wantNot)
			}

			if len(tt.wantFailed) == 0 && !tt.wantNot && err != nil {
				t.Errorf("CloneRepos = %v, want no error", err)
			}

			for _, name := range tt.wantCloned {
				if !isClone(filepath.Join(dir, name)) {
					t.Errorf("project %s is not cloned", name)
				}
			}
		})
	}
}
