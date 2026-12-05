package dao

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/alajmo/mani/core/sources"
)

func TestApplySourcePath(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		in       Project
		wantPath string
	}{
		{
			name:     "no path leaves project flat",
			path:     "",
			in:       Project{Name: "alpha", Path: "alpha"},
			wantPath: "alpha",
		},
		{
			name:     "path prefixes project path",
			path:     "acme",
			in:       Project{Name: "alpha", Path: "alpha"},
			wantPath: "acme/alpha",
		},
		{
			name:     "nested path prefix",
			path:     "team/acme",
			in:       Project{Name: "alpha", Path: "alpha"},
			wantPath: "team/acme/alpha",
		},
		{
			name:     "trailing slash is cleaned",
			path:     "acme/",
			in:       Project{Name: "alpha", Path: "alpha"},
			wantPath: "acme/alpha",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := sources.Source{Source: "github-org/acme", Path: tt.path}
			got := applySourcePath(s, tt.in)
			if got.Path != tt.wantPath {
				t.Errorf("applySourcePath path = %q, want %q", got.Path, tt.wantPath)
			}
			// The project key (Name) must never change — refresh keys its
			// diff on URL/Name, and the YAML mapping key stays the repo name.
			if got.Name != tt.in.Name {
				t.Errorf("applySourcePath mutated Name = %q, want %q", got.Name, tt.in.Name)
			}
		})
	}
}

func TestSourceRepos_AddSSHHost(t *testing.T) {
	// The host that an instance is reached on over ssh, when it isn't the host
	// of its https URLs
	for _, c := range []struct {
		ssh, clone string
		want       map[string]string
	}{
		{"git@ssh.gitea.example.com:acme/api.git", "https://gitea.example.com/acme/api.git", map[string]string{"ssh.gitea.example.com": "gitea.example.com"}},
		{"ssh://git@ssh.gitea.example.com:2222/acme/api.git", "https://gitea.example.com/acme/api.git", map[string]string{"ssh.gitea.example.com": "gitea.example.com"}},
		{"git@SSH.Example.com:acme/api.git", "https://example.com/gitea/acme/api.git", map[string]string{"ssh.example.com": "example.com"}},
		{"git@github.com:acme/api.git", "https://github.com/acme/api.git", nil},
		{"git@example.com:acme/api.git", "https://example.com/gitea/acme/api.git", nil},
		{"", "https://github.com/acme/api.git", nil},
		{"git@ssh.example.com:acme/api.git", "", nil},
	} {
		var l sourceRepos
		l.addSSHHost(c.ssh, c.clone)
		if !reflect.DeepEqual(l.SSHHosts, c.want) {
			t.Errorf("addSSHHost(%q, %q) = %v, want %v", c.ssh, c.clone, l.SSHHosts, c.want)
		}
	}
}

func TestFetchListing_SSHHostOfAnInstance(t *testing.T) {
	// The listing of a source has the host that its instance is reached on
	// over ssh, from the ssh URLs of its repos, which gh and gt return
	if runtime.GOOS == "windows" {
		t.Skip("the CLIs are faked with shell scripts")
	}
	dir := t.TempDir()
	repo := `{"name":"api","full_name":"acme/api","ssh_url":"git@ssh.git.example.com:acme/api.git","clone_url":"https://git.example.com/acme/api.git","default_branch":"main","archived":false,"fork":false,"topics":[]}`
	fake := map[string]string{
		"gt": "#!/bin/sh\ncase \"$*\" in\n  *page=1*) echo '[" + repo + "]' ;;\n  *) echo '[]' ;;\nesac\n",
		"gh": "#!/bin/sh\necho '[" + repo + "]'\n",
	}
	for name, script := range fake {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, source := range []string{"gitea/acme", "github/acme"} {
		src, err := sources.Parse(source)
		if err != nil {
			t.Fatal(err)
		}
		src.Protocol = "https"
		listed, err := fetchListing(context.Background(), src)
		if err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		if len(listed.Projects) != 1 || listed.Projects[0].URL != "https://git.example.com/acme/api.git" {
			t.Fatalf("%s: projects = %+v", source, listed.Projects)
		}
		if want := map[string]string{"ssh.git.example.com": "git.example.com"}; !reflect.DeepEqual(listed.SSHHosts, want) {
			t.Errorf("%s: ssh hosts = %v, want %v", source, listed.SSHHosts, want)
		}
		// The instance that gt listed from, and none for gh
		if want := map[string]string{"gitea/acme": "git.example.com", "github/acme": ""}[source]; listed.Host != want {
			t.Errorf("%s: host = %q, want %q", source, listed.Host, want)
		}
	}
}

func TestInstanceOf(t *testing.T) {
	for _, c := range []struct{ clone, fullName, want string }{
		{"https://Git.Example.com/acme/api.git", "acme/api", "git.example.com"},
		{"https://git.example.com:3000/acme/api.git", "acme/api", "git.example.com:3000"},
		{"https://example.com/gitea/acme/api.git", "acme/api", "example.com/gitea"},
		{"", "acme/api", ""},
		{"not a url", "acme/api", ""},
	} {
		if got := instanceOf(c.clone, c.fullName); got != c.want {
			t.Errorf("instanceOf(%q) = %q, want %q", c.clone, got, c.want)
		}
	}
}
