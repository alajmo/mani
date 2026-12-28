package dao

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/alajmo/mani/core"
)

func TestGitignoreEntry(t *testing.T) {
	tests := []struct {
		rel  string
		want string
	}{
		{"aaa", "/aaa"},
		{"libs/nested", "libs/nested"},
		{filepath.Join("libs", "deep", "nested"), "libs/deep/nested"},
	}
	for _, tt := range tests {
		if got := GitignoreEntry(tt.rel); got != tt.want {
			t.Errorf("GitignoreEntry(%q) = %q, want %q", tt.rel, got, tt.want)
		}
	}
}

// mani init writes a repository at the root of the mani directory to
// .gitignore anchored, as mani sync does (#166).
func TestInitMani_GitignoreAnchorsReposAtTheRoot(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	for _, repo := range []string{"aaa", filepath.Join("libs", "nested")} {
		repoDir := filepath.Join(dir, repo)
		if err := os.MkdirAll(repoDir, 0o755); err != nil {
			t.Fatal(err)
		}
		gitIn(t, repoDir, "init", "-q")
		gitIn(t, repoDir, "remote", "add", "origin", "https://example.com/"+filepath.Base(repo)+".git")
	}

	if _, _, err := InitMani([]string{dir}, core.InitFlags{AutoDiscovery: true, SyncGitignore: true}); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	want := "# mani #\n/aaa\nlibs/nested\n# mani #\n"
	if string(got) != want {
		t.Errorf(".gitignore =\n%s\nwant\n%s", got, want)
	}
}
