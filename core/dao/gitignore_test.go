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

// A marker that is never closed doesn't make the lines after it mani's: they
// are the user's, and stay, below the block, through every sync after it.
func TestUpdateProjectsToGitignoreKeepsLinesAfterAnUnclosedMarker(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		want     string
	}{
		{
			"marker with lines after it",
			"before\n# mani #\n.env\nnode_modules\n",
			"before\n# mani #\nalpha\nbeta\n# mani #\n.env\nnode_modules\n",
		},
		{
			"marker on the first line",
			"# mani #\n.env\n",
			"# mani #\nalpha\nbeta\n# mani #\n.env\n",
		},
		{
			"marker on the last line",
			"before\n# mani #\n",
			"before\n# mani #\nalpha\nbeta\n# mani #\n",
		},
		{
			"no marker",
			"before\n.env\n",
			"before\n.env\n# mani #\nalpha\nbeta\n# mani #\n",
		},
		{
			"closed block",
			"before\n# mani #\nold\n# mani #\n.env\n",
			"before\n# mani #\nalpha\nbeta\n# mani #\n.env\n",
		},
		{
			"empty file",
			"",
			"# mani #\nalpha\nbeta\n# mani #\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".gitignore")
			if err := os.WriteFile(path, []byte(tt.existing), 0o600); err != nil {
				t.Fatal(err)
			}

			// A second sync changes nothing
			for sync := 1; sync <= 2; sync++ {
				if err := UpdateProjectsToGitignore([]string{"alpha", "beta"}, path); err != nil {
					t.Fatalf("sync %d: UpdateProjectsToGitignore: %v", sync, err)
				}

				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != tt.want {
					t.Errorf("sync %d: gitignore =\n%s\nwant\n%s", sync, got, tt.want)
				}
			}
		})
	}
}
