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

// mkRepo creates dir (and its parents) as a git repository: with a .git
// directory, or with a .git file like worktrees and submodules have.
func mkRepo(t *testing.T, dir string, gitFile bool) {
	t.Helper()
	if gitFile {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: elsewhere\n"), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
}

// orphans calls findOrphanedProjects, which must search a directory
func orphans(t *testing.T, configDir string, projects []dao.Project) []string {
	t.Helper()
	got, searched, err := findOrphanedProjects(configDir, projects)
	if err != nil {
		t.Fatalf("findOrphanedProjects: %v", err)
	}
	if !searched {
		t.Fatal("findOrphanedProjects searched no directory")
	}
	return got
}

func TestFindOrphanedProjects(t *testing.T) {
	configDir := t.TempDir()

	// The config directory is itself a git repository and must never be reported
	mkRepo(t, configDir, false)

	mkRepo(t, filepath.Join(configDir, "active"), false)
	mkRepo(t, filepath.Join(configDir, "orphan"), false)
	mkRepo(t, filepath.Join(configDir, "group", "nested-active"), false)
	mkRepo(t, filepath.Join(configDir, "group", "nested-orphan"), false)
	mkRepo(t, filepath.Join(configDir, "active-wt"), true)

	// Kept: in a directory that holds no project, a worktree or submodule
	// (.git file), hidden, or a symlink
	mkRepo(t, filepath.Join(configDir, "group", "deeper", "deep-repo"), false)
	mkRepo(t, filepath.Join(configDir, "io", "input", "repo-to-analyse"), false)
	mkRepo(t, filepath.Join(configDir, "other-worktree"), true)
	mkRepo(t, filepath.Join(configDir, ".hidden-repo"), false)
	mkRepo(t, filepath.Join(configDir, ".cache", "repo"), false)
	if err := os.Symlink(filepath.Join(configDir, "orphan"), filepath.Join(configDir, "link")); err != nil {
		t.Fatal(err)
	}

	// A repository inside a project (submodule, vendored checkout) is the project's business
	mkRepo(t, filepath.Join(configDir, "active", "vendor", "lib"), false)

	// Directories that aren't git repositories are never reported
	if err := os.MkdirAll(filepath.Join(configDir, "notes", "drafts"), 0755); err != nil {
		t.Fatal(err)
	}

	projects := []dao.Project{
		{Name: "active", Path: filepath.Join(configDir, "active"), WorktreeList: []dao.Worktree{{Path: "../active-wt", Branch: "dev"}}},
		{Name: "nested-active", Path: filepath.Join(configDir, "group", "nested-active")},
		{Name: "not-cloned", Path: filepath.Join(configDir, "group", "not-cloned")},
	}

	want := []string{
		filepath.Join("group", "nested-orphan"),
		"orphan",
	}
	if got := orphans(t, configDir, projects); !reflect.DeepEqual(got, want) {
		t.Errorf("orphans:\n got  %v\n want %v", got, want)
	}
}

func TestFindOrphanedProjectsRelativeAndDefaultPaths(t *testing.T) {
	configDir := t.TempDir()
	mkRepo(t, filepath.Join(configDir, "by-name"), false)
	mkRepo(t, filepath.Join(configDir, "sub", "by-path"), false)
	mkRepo(t, filepath.Join(configDir, "sub", "by-path-wt"), false)
	mkRepo(t, filepath.Join(configDir, "sub", "orphan"), false)

	projects := []dao.Project{
		{Name: "by-name"},
		{Name: "x", Path: "sub/by-path", WorktreeList: []dao.Worktree{{Path: filepath.Join(configDir, "sub", "by-path-wt")}}},
	}

	want := []string{filepath.Join("sub", "orphan")}
	if got := orphans(t, configDir, projects); !reflect.DeepEqual(got, want) {
		t.Errorf("orphans:\n got  %v\n want %v", got, want)
	}
}

// The path of a project of the config is already resolved: a $ in it is not
// expanded again
func TestFindOrphanedProjectsDollarInPath(t *testing.T) {
	configDir := t.TempDir()
	mkRepo(t, filepath.Join(configDir, "price$list"), false)
	mkRepo(t, filepath.Join(configDir, "price"), false)

	projects := []dao.Project{{Name: "price$list", Path: filepath.Join(configDir, "price$list")}}

	if got, want := orphans(t, configDir, projects), []string{"price"}; !reflect.DeepEqual(got, want) {
		t.Errorf("orphans:\n got  %v\n want %v", got, want)
	}
}

func TestFindOrphanedProjectsKeepsRepositoriesHoldingProjects(t *testing.T) {
	configDir := t.TempDir()
	mkRepo(t, filepath.Join(configDir, "top"), false)
	mkRepo(t, filepath.Join(configDir, "platform"), false)
	mkRepo(t, filepath.Join(configDir, "platform", "plugins", "active"), false)
	mkRepo(t, filepath.Join(configDir, "platform", "plugins", "old"), false)
	mkRepo(t, filepath.Join(configDir, "orphan"), false)

	projects := []dao.Project{
		{Name: "top", Path: filepath.Join(configDir, "top")},
		{Name: "active", Path: filepath.Join(configDir, "platform", "plugins", "active")},
	}

	want := []string{"orphan", filepath.Join("platform", "plugins", "old")}
	if got := orphans(t, configDir, projects); !reflect.DeepEqual(got, want) {
		t.Errorf("orphans:\n got  %v\n want %v", got, want)
	}
}

func TestFindOrphanedProjectsThroughSymlinks(t *testing.T) {
	realDir := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(realDir, alias); err != nil {
		t.Fatal(err)
	}
	mkRepo(t, filepath.Join(realDir, "via-alias"), false)
	mkRepo(t, filepath.Join(realDir, "via-real"), false)
	mkRepo(t, filepath.Join(realDir, "orphan"), false)

	projects := []dao.Project{
		{Name: "via-alias", Path: filepath.Join(alias, "via-alias")},
		{Name: "via-real", Path: filepath.Join(realDir, "via-real")},
	}

	// Config directory and project paths may each be reached through the symlink or not
	for _, configDir := range []string{realDir, alias} {
		if got, want := orphans(t, configDir, projects), []string{"orphan"}; !reflect.DeepEqual(got, want) {
			t.Errorf("config dir %s, orphans:\n got  %v\n want %v", configDir, got, want)
		}
	}
}

// A project whose path reaches the config directory through a symlink from
// outside of it (path: ~/code/api, with ~/code -> <config dir>/repos)
func TestFindOrphanedProjectsSymlinkFromOutside(t *testing.T) {
	configDir := t.TempDir()
	mkRepo(t, filepath.Join(configDir, "repos", "web"), false)
	mkRepo(t, filepath.Join(configDir, "repos", "api"), false)
	mkRepo(t, filepath.Join(configDir, "repos", "old"), false)
	code := filepath.Join(t.TempDir(), "code")
	if err := os.Symlink(filepath.Join(configDir, "repos"), code); err != nil {
		t.Fatal(err)
	}

	projects := []dao.Project{
		{Name: "web", Path: filepath.Join(configDir, "repos", "web")},
		{Name: "api", Path: filepath.Join(code, "api")},
	}

	want := []string{filepath.Join("repos", "old")}
	if got := orphans(t, configDir, projects); !reflect.DeepEqual(got, want) {
		t.Errorf("orphans:\n got  %v\n want %v", got, want)
	}
}

func TestFindOrphanedProjectsLetterCase(t *testing.T) {
	configDir := t.TempDir()
	mkRepo(t, filepath.Join(configDir, "group", "repo"), false)
	if _, err := os.Stat(filepath.Join(configDir, "GROUP", "REPO")); err != nil {
		t.Skip("case-sensitive file system: a differently cased path is another directory")
	}

	projects := []dao.Project{{Name: "repo", Path: filepath.Join(configDir, "Group", "Repo")}}

	if got := orphans(t, configDir, projects); len(got) != 0 {
		t.Errorf("a project configured with different letter case was reported as orphaned: %v", got)
	}
}

func TestFindOrphanedProjectsWithoutProjectsBelowConfigDir(t *testing.T) {
	configDir := t.TempDir()
	mkRepo(t, filepath.Join(configDir, "repo"), false)

	projects := []dao.Project{{Name: "elsewhere", Path: filepath.Join(t.TempDir(), "elsewhere")}}

	got, searched, err := findOrphanedProjects(configDir, projects)
	if err != nil {
		t.Fatalf("findOrphanedProjects: %v", err)
	}
	if searched || len(got) != 0 {
		t.Errorf("expected no directory searched when no project lives below the config directory, got searched %v, %v", searched, got)
	}
}

func TestFindOrphanedProjectsMissingConfigDir(t *testing.T) {
	_, _, err := findOrphanedProjects(filepath.Join(t.TempDir(), "missing"), nil)
	if err == nil {
		t.Fatal("expected an error for a missing config directory")
	}
}

// A clone is only removed when nothing in it would be lost
func TestLocalWork(t *testing.T) {
	ws := t.TempDir()
	repo := func(name string) string {
		dir := filepath.Join(ws, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	remote := repo("remote.git")
	git(t, remote, "init", "-q", "--bare")
	seed := repo("seed")
	git(t, seed, "init", "-q")
	git(t, seed, "commit", "-q", "--allow-empty", "-m", "x")
	git(t, seed, "push", "-q", remote, "main")

	pushed := filepath.Join(ws, "pushed")
	git(t, ws, "clone", "-q", remote, pushed)

	empty := repo("empty")
	git(t, empty, "init", "-q")

	changed := filepath.Join(ws, "changed")
	git(t, ws, "clone", "-q", remote, changed)
	if err := os.WriteFile(filepath.Join(changed, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	stashed := filepath.Join(ws, "stashed")
	git(t, ws, "clone", "-q", remote, stashed)
	if err := os.WriteFile(filepath.Join(stashed, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, stashed, "stash", "-q", "-u")

	unpushed := filepath.Join(ws, "unpushed")
	git(t, ws, "clone", "-q", remote, unpushed)
	git(t, unpushed, "commit", "-q", "--allow-empty", "-m", "local")

	withWorktree := filepath.Join(ws, "with-worktree")
	git(t, ws, "clone", "-q", remote, withWorktree)
	git(t, withWorktree, "worktree", "add", "-q", "-b", "wt", filepath.Join(ws, "wt"), "origin/main")

	for path, want := range map[string]string{
		pushed:       "",
		empty:        "",
		changed:      "it has uncommitted changes",
		stashed:      "it has stashes",
		unpushed:     "it has commits on no remote",
		withWorktree: "it has linked worktrees",
		repo("none"): "it can't be checked for local work",
	} {
		if got := localWork(path); got != want {
			t.Errorf("%s: localWork = %q, want %q", filepath.Base(path), got, want)
		}
	}
}

func TestRemoveOrphanedProjectsKeepsEverythingWithoutTerminal(t *testing.T) {
	configDir := t.TempDir()
	orphan := filepath.Join(configDir, "orphan")
	mkRepo(t, orphan, false)
	mkRepo(t, filepath.Join(configDir, "active"), false)

	stdin, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	oldStdin := os.Stdin
	os.Stdin = stdin
	t.Cleanup(func() {
		os.Stdin = oldStdin
		_ = stdin.Close()
	})

	config := &dao.Config{
		Path:        filepath.Join(configDir, "mani.yaml"),
		Dir:         configDir,
		ProjectList: []dao.Project{{Name: "active", Path: filepath.Join(configDir, "active")}},
	}
	if err := RemoveOrphanedProjects(config); err != nil {
		t.Fatalf("RemoveOrphanedProjects: %v", err)
	}

	if _, err := os.Stat(orphan); err != nil {
		t.Errorf("orphan was removed without confirmation: %v", err)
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
