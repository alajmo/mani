package exec

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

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

func TestFindOrphanedProjects(t *testing.T) {
	configDir := t.TempDir()

	// The config directory is itself a git repository and must never be reported
	mkRepo(t, configDir, false)

	mkRepo(t, filepath.Join(configDir, "active"), false)
	mkRepo(t, filepath.Join(configDir, "orphan"), false)
	mkRepo(t, filepath.Join(configDir, "group", "nested-active"), false)
	mkRepo(t, filepath.Join(configDir, "group", "nested-orphan"), false)
	mkRepo(t, filepath.Join(configDir, "active-wt"), true)

	// Kept: deeper than any project, a worktree or submodule (.git file), or in a hidden directory
	mkRepo(t, filepath.Join(configDir, "group", "deeper", "deep-repo"), false)
	mkRepo(t, filepath.Join(configDir, "other-worktree"), true)
	mkRepo(t, filepath.Join(configDir, ".cache", "repo"), false)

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

	got, err := findOrphanedProjects(configDir, projects)
	if err != nil {
		t.Fatalf("findOrphanedProjects: %v", err)
	}

	want := []string{
		filepath.Join("group", "nested-orphan"),
		"orphan",
	}
	if !reflect.DeepEqual(got, want) {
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

	got, err := findOrphanedProjects(configDir, projects)
	if err != nil {
		t.Fatalf("findOrphanedProjects: %v", err)
	}
	want := []string{filepath.Join("sub", "orphan")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("orphans:\n got  %v\n want %v", got, want)
	}
}

func TestFindOrphanedProjectsKeepsRepositoriesHoldingProjects(t *testing.T) {
	configDir := t.TempDir()
	mkRepo(t, filepath.Join(configDir, "platform"), false)
	mkRepo(t, filepath.Join(configDir, "platform", "plugins", "active"), false)
	mkRepo(t, filepath.Join(configDir, "orphan"), false)

	projects := []dao.Project{{Name: "active", Path: filepath.Join(configDir, "platform", "plugins", "active")}}

	got, err := findOrphanedProjects(configDir, projects)
	if err != nil {
		t.Fatalf("findOrphanedProjects: %v", err)
	}
	if want := []string{"orphan"}; !reflect.DeepEqual(got, want) {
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
		got, err := findOrphanedProjects(configDir, projects)
		if err != nil {
			t.Fatalf("findOrphanedProjects(%s): %v", configDir, err)
		}
		if want := []string{"orphan"}; !reflect.DeepEqual(got, want) {
			t.Errorf("config dir %s, orphans:\n got  %v\n want %v", configDir, got, want)
		}
	}
}

func TestFindOrphanedProjectsLetterCase(t *testing.T) {
	configDir := t.TempDir()
	mkRepo(t, filepath.Join(configDir, "group", "repo"), false)
	if _, err := os.Stat(filepath.Join(configDir, "GROUP", "REPO")); err != nil {
		t.Skip("case-sensitive file system: a differently cased path is another directory")
	}

	projects := []dao.Project{{Name: "repo", Path: filepath.Join(configDir, "Group", "Repo")}}

	got, err := findOrphanedProjects(configDir, projects)
	if err != nil {
		t.Fatalf("findOrphanedProjects: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("a project configured with different letter case was reported as orphaned: %v", got)
	}
}

func TestFindOrphanedProjectsWithoutProjectsBelowConfigDir(t *testing.T) {
	configDir := t.TempDir()
	mkRepo(t, filepath.Join(configDir, "repo"), false)

	projects := []dao.Project{{Name: "elsewhere", Path: filepath.Join(t.TempDir(), "elsewhere")}}

	got, err := findOrphanedProjects(configDir, projects)
	if err != nil {
		t.Fatalf("findOrphanedProjects: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected no orphans when no project lives below the config directory, got %v", got)
	}
}

func TestFindOrphanedProjectsMissingConfigDir(t *testing.T) {
	_, err := findOrphanedProjects(filepath.Join(t.TempDir(), "missing"), nil)
	if err == nil {
		t.Fatal("expected an error for a missing config directory")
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
	defer stdin.Close()
	oldStdin := os.Stdin
	os.Stdin = stdin
	defer func() { os.Stdin = oldStdin }()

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
