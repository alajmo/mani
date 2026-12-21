package exec

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/alajmo/mani/core/dao"
)

// #166: mani sync wrote a project without a path as its bare name, so git
// ignored every file or directory of that name, not only the project.
func TestUpdateGitignoreIfExistsAnchorsProjectsAtTheRoot(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")

	configPath := filepath.Join(dir, "mani.yaml")
	config := "projects:\n  aaa:\n    url: ../aaa\n  bbb:\n    url: ../bbb\n  nested:\n    url: ../nested\n    path: libs/nested\n"
	if err := os.WriteFile(configPath, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "misc", "aaa"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "misc", "aaa", "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := dao.ReadConfig(configPath, "", false)
	if err != nil {
		t.Fatalf("ReadConfig: %v", err)
	}
	if err := UpdateGitignoreIfExists(&cfg); err != nil {
		t.Fatalf("UpdateGitignoreIfExists: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	want := "# mani #\n/aaa\n/bbb\nlibs/nested\n# mani #\n"
	if string(got) != want {
		t.Errorf(".gitignore =\n%s\nwant\n%s", got, want)
	}

	ignored := func(path string) bool {
		cmd := exec.Command("git", "check-ignore", "-q", path)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		return cmd.Run() == nil
	}
	if ignored("misc/aaa/file") {
		t.Error("misc/aaa/file is ignored, want only the project directory aaa to be ignored")
	}
	if !ignored("aaa") {
		t.Error("the project directory aaa is not ignored")
	}
}

func readGitignore(t *testing.T, dir string) string {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func updateGitignore(t *testing.T, configPath string) {
	t.Helper()
	cfg, err := dao.ReadConfig(configPath, "", false)
	if err != nil {
		t.Fatalf("ReadConfig: %v", err)
	}
	if err := UpdateGitignoreIfExists(&cfg); err != nil {
		t.Fatalf("UpdateGitignoreIfExists: %v", err)
	}
}

// A block written by an older mani has the bare name. The next sync replaces
// it with the anchored entry, once.
func TestUpdateGitignoreIfExistsRewritesAnUnanchoredBlock(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "mani.yaml")
	config := "projects:\n  aaa:\n    url: ../aaa\n  nested:\n    url: ../nested\n    path: libs/nested\n"
	if err := os.WriteFile(configPath, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	existing := "outside\n\n# mani #\naaa\nlibs/nested\n# mani #\n\ntail\n"
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	want := "outside\n\n# mani #\n/aaa\nlibs/nested\n# mani #\n\ntail\n"
	for sync := 1; sync <= 2; sync++ {
		updateGitignore(t, configPath)
		if got := readGitignore(t, dir); got != want {
			t.Errorf("sync %d: .gitignore =\n%s\nwant\n%s", sync, got, want)
		}
	}
}

// Worktrees are written like projects: anchored when they are at the root of
// the mani directory. One that is the mani directory itself, or outside of it
// (also in a sibling whose name starts with the name of the mani directory),
// is not written.
func TestUpdateGitignoreIfExistsWorktrees(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "mani")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "mani.yaml")
	config := `projects:
  root:
    url: ../root
    path: .
  aaa:
    url: ../aaa
    worktrees:
      - path: ../aaa-wt
      - path: ../libs/aaa-nested-wt
      - path: ..
      - path: ../../mani2/aaa-wt
      - path: ../../../outside-wt
  nested:
    url: ../nested
    path: libs/nested
    worktrees:
      - path: ../nested-wt
  sibling:
    url: ../sibling
    path: ../mani2/sibling
  outside:
    url: ../outside
    path: ../../outside
`
	if err := os.WriteFile(configPath, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	updateGitignore(t, configPath)

	want := "# mani #\n/aaa\n/aaa-wt\nlibs/aaa-nested-wt\nlibs/nested\nlibs/nested-wt\n# mani #\n"
	if got := readGitignore(t, dir); got != want {
		t.Errorf(".gitignore =\n%s\nwant\n%s", got, want)
	}
}
