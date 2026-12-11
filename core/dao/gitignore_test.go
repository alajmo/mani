package dao

import (
	"os"
	"path/filepath"
	"testing"
)

// #158: the projects of the # mani # block follow mani.yaml, not the reverse.
func TestUpdateProjectsToGitignoreKeepsConfigOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(path, []byte("outside\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := UpdateProjectsToGitignore([]string{"alpha", "beta", "gamma"}, path); err != nil {
		t.Fatalf("UpdateProjectsToGitignore: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "outside\n# mani #\nalpha\nbeta\ngamma\n# mani #\n"
	if string(got) != want {
		t.Errorf("gitignore =\n%s\nwant\n%s", got, want)
	}
}

// A second sync rewrites the block in place, still in config order.
func TestUpdateProjectsToGitignoreRewritesBlockInOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".gitignore")
	existing := "outside\n# mani #\ngamma\nbeta\nalpha\n# mani #\ntail\n"
	if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := UpdateProjectsToGitignore([]string{"alpha", "beta", "gamma"}, path); err != nil {
		t.Fatalf("UpdateProjectsToGitignore: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "outside\n# mani #\nalpha\nbeta\ngamma\n# mani #\ntail\n"
	if string(got) != want {
		t.Errorf("gitignore =\n%s\nwant\n%s", got, want)
	}
}
