package dao

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/provider/gitlab"
	"github.com/alajmo/mani/core/sources"
)

func TestProjectFromGitLabRepo(t *testing.T) {
	r := gitlab.Repo{
		Name:              "Backend API",
		Path:              "api",
		PathWithNamespace: "acme/backend/api",
		SSHURL:            "git@gitlab.com:acme/backend/api.git",
		CloneURL:          "https://gitlab.com/acme/backend/api.git",
		Description:       "the api",
		Visibility:        "internal",
		Archived:          true,
		ForkedFrom:        []byte(`{"id":1}`),
		Topics:            []string{"go", "reproducible builds", "it's", "go"},
	}
	p := ProjectFromGitLabRepo(r, gitlab.MapOptions{Owner: "acme"})
	// Named after its path in the group, and not its display name
	if p.Name != "backend/api" || p.Path != "backend/api" || p.URL != r.SSHURL || p.Desc != "the api" {
		t.Fatalf("project = %+v", p)
	}
	// A topic that can't be written as a tag is left out
	if want := []string{"archived", "fork", "internal", "go", "reproducible builds"}; !reflect.DeepEqual(p.Tags, want) {
		t.Errorf("tags = %v, want %v", p.Tags, want)
	}

	p = ProjectFromGitLabRepo(r, gitlab.MapOptions{Owner: "acme/backend", Protocol: "https", NoArchivedTag: true, NoForkTag: true, NoTopicTags: true})
	if p.Name != "api" || p.URL != r.CloneURL || !reflect.DeepEqual(p.Tags, []string{"internal"}) {
		t.Errorf("project = %+v", p)
	}
}

func TestFetchListing_GitLab(t *testing.T) {
	// A self-managed instance under a path, reached on another host over ssh.
	// glab is set to it in its config.
	if runtime.GOOS == "windows" {
		t.Skip("the CLIs are faked with shell scripts")
	}
	for _, env := range []string{"GITLAB_HOST", "GITLAB_URI", "GL_HOST"} {
		t.Setenv(env, "")
	}
	dir := t.TempDir()
	repo := func(path string, topics string) string {
		return `{"name":"x","path":"` + filepath.Base(path) + `","path_with_namespace":"acme/` + path + `",` +
			`"ssh_url_to_repo":"git@ssh.example.com:acme/` + path + `.git","http_url_to_repo":"https://example.com/gitlab/acme/` + path + `.git",` +
			`"visibility":"private","archived":false,"topics":[` + topics + `]}`
	}
	listing := "[" + repo("web", `"go"`) + "," + repo("backend/api", "") + "," + repo("backend/legacy", "") + "]"
	script := "#!/bin/sh\ncase \"$*\" in\n" +
		"  'config get host --global') [ -n \"$NO_HOST\" ] && exit 1; echo example.com/ ;;\n" +
		"  'config get git_protocol --host example.com') echo ;;\n" +
		"  'api --hostname example.com groups/acme/projects?'*page=1) echo '" + listing + "' ;;\n" +
		"  *) echo \"unexpected: $*\" >&2; exit 1 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "glab"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	src := sources.Source{Source: "gitlab/acme", Path: "acme", Exclude: sources.Exclude{Repos: []string{"backend/legacy"}}}
	listed, err := fetchListing(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range listed.Projects {
		got = append(got, p.Name+" "+p.Path+" "+p.URL+" "+strings.Join(p.Tags, ","))
	}
	want := []string{
		"web acme/web git@ssh.example.com:acme/web.git private,go",
		"backend/api acme/backend/api git@ssh.example.com:acme/backend/api.git private",
		"backend/legacy acme/backend/legacy git@ssh.example.com:acme/backend/legacy.git private",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("projects =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if listed.Protocol != "ssh" || !listed.Partial {
		t.Errorf("protocol = %q, partial = %v: want ssh, and a partial listing of a group", listed.Protocol, listed.Partial)
	}
	if want := map[string]string{"example.com": "gitlab"}; !reflect.DeepEqual(listed.Paths, want) {
		t.Errorf("paths = %v, want %v", listed.Paths, want)
	}
	if want := map[string]string{"ssh.example.com": "example.com"}; !reflect.DeepEqual(listed.SSHHosts, want) {
		t.Errorf("ssh hosts = %v, want %v", listed.SSHHosts, want)
	}
	if len(listed.Excluded) != 1 || listed.Excluded[0].Name != "backend/legacy" {
		t.Errorf("excluded = %+v, want backend/legacy", listed.Excluded)
	}

	// The host of the source is listed from, whatever glab is set to
	t.Setenv("NO_HOST", "1")
	src.HostName = "example.com"
	if listed, err = fetchListing(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if len(listed.Projects) != 3 {
		t.Errorf("projects = %d, want 3", len(listed.Projects))
	}
}

func TestNamespaceOfASubgroup(t *testing.T) {
	hosts := map[string]bool{"gitlab.com": true}
	for url, want := range map[string]bool{
		"git@gitlab.com:acme/backend/api.git":      true,
		"https://gitlab.com/Acme/Backend/team/api": true,
		"git@gitlab.com:acme/backendx/api.git":     false,
		"git@gitlab.com:acme/api.git":              false,
		"git@github.com:acme/backend/api.git":      false,
	} {
		if got := urlOwnedBy(url, "Acme/backend", hosts); got != want {
			t.Errorf("urlOwnedBy(%q) = %v, want %v", url, got, want)
		}
	}

	for _, c := range []struct{ repo, owner, want string }{
		{"acme/backend/api", "acme", "backend/api"},
		{"acme/backend/api", "Acme/Backend", "api"},
		{"acme/api", "acme", "api"},
		{"other/api", "acme", "api"},
	} {
		if got := pathInNamespace(c.repo, c.owner); got != c.want {
			t.Errorf("pathInNamespace(%q, %q) = %q, want %q", c.repo, c.owner, got, c.want)
		}
	}
}

func TestRefresh_GitLabSubgroup(t *testing.T) {
	// A source of a subgroup prunes the projects of the subgroup that are gone,
	// and no others. A clone of a repo that it excludes by path is not added.
	input := `sources:
  - source: gitlab/acme/backend
    exclude:
      repos: [legacy/*]
projects:
  old:
    url: git@gitlab.com:acme/backend/old.git
  web:
    url: git@gitlab.com:acme/web.git
  other:
    url: git@gitlab.com:acme/backendx/other.git
`
	path := writeConfig(t, input)
	fetch := func(_ context.Context, src sources.Source) (sourceRepos, error) {
		var listed sourceRepos
		listRepo(&listed, src, Project{Name: "api", Path: "api", URL: "git@gitlab.com:acme/backend/api.git"})
		listRepo(&listed, src, Project{Name: "team/api", Path: "team/api", URL: "git@gitlab.com:acme/backend/team/api.git"})
		listRepo(&listed, src, Project{Name: "legacy/db", Path: "legacy/db", URL: "git@gitlab.com:acme/backend/legacy/db.git"})
		return listed, nil
	}
	off := false
	res, err := refreshMani(path, true, false, fetch, &off, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"api", "team/api"}) {
		t.Errorf("added = %v, want [api team/api]", got)
	}
	if got := names(res.Removed); !reflect.DeepEqual(got, []string{"old"}) {
		t.Errorf("removed = %v, want [old]", got)
	}

	out := readConfig(t, path)
	for _, line := range []string{"  team/api:\n    url: git@gitlab.com:acme/backend/team/api.git\n", "  web:\n", "  other:\n"} {
		if !strings.Contains(out, line) {
			t.Errorf("config has no %q:\n%s", line, out)
		}
	}
	// old is pruned, and legacy/db, which the source excludes, is not added
	for _, key := range []string{"  old:\n", "  legacy/db:\n"} {
		if strings.Contains(out, key) {
			t.Errorf("config has %q:\n%s", key, out)
		}
	}

	// The project named team/api is read back, in its directory
	config, err := ReadConfig(path, "", true)
	if err != nil {
		t.Fatal(err)
	}
	project, err := config.GetProject("team/api")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.Dir(path), "team", "api"); project.Path != want {
		t.Errorf("path = %q, want %q", project.Path, want)
	}
}

func TestLeavesOut_RepoOfASubgroup(t *testing.T) {
	// A clone of a repo that the source excludes by its path in the group
	src := sources.Source{Source: "gitlab/acme", Exclude: sources.Exclude{Repos: []string{"legacy/*"}}}
	var listed sourceRepos
	listRepo(&listed, src, Project{Name: "api", Path: "api", URL: "git@gitlab.com:acme/api.git"})
	listRepo(&listed, src, Project{Name: "legacy/db", Path: "legacy/db", URL: "git@gitlab.com:acme/legacy/db.git"})
	fetch := func(context.Context, sources.Source) (sourceRepos, error) { return listed, nil }
	l := newSourceListing(src, listed, fetch)

	for url, want := range map[string]bool{
		"git@gitlab.com:acme/legacy/db.git":       true,
		"git@gitlab.com:acme/legacy/web.wiki.git": true,
		"git@gitlab.com:acme/api.git":             false,
		"git@gitlab.com:other/legacy/db.git":      false,
	} {
		got, err := l.leavesOut(url)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("leavesOut(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestInitMani_HostThatCantBeWritten(t *testing.T) {
	// The host of GITLAB_HOST, with a blank in it, would be written to the
	// config, which every refresh refuses: init fails before it lists
	// anything, and writes nothing. A refresh of a source without a host
	// doesn't give it to glab either.
	if runtime.GOOS == "windows" {
		t.Skip("the CLIs are faked with shell scripts")
	}
	for _, env := range []string{"GITLAB_URI", "GL_HOST"} {
		t.Setenv(env, "")
	}
	t.Setenv("GITLAB_HOST", "gitlab example.com")
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in\n" +
		"  'config get git_protocol'*) echo ssh ;;\n" +
		"  *) echo \"unexpected: $*\" >&2; exit 1 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "glab"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ws := t.TempDir()
	_, _, err := InitMani([]string{ws}, core.InitFlags{Source: "gitlab/acme", ExcludeArchived: true})
	if err == nil || !strings.Contains(err.Error(), `the host that gitlab/acme is listed from is not valid: source gitlab/acme: host is "gitlab example.com"`) {
		t.Fatalf("err = %v, want that the host can't be written", err)
	}
	// It says where the host comes from
	if !strings.Contains(err.Error(), "GITLAB_HOST, GITLAB_URI, GL_HOST, else 'glab config get host --global'") {
		t.Errorf("err = %v, want where the host is set", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "mani.yaml")); !os.IsNotExist(err) {
		t.Errorf("mani.yaml is written: %v", err)
	}

	// A source without a host, as written by hand, is not listed from it on
	// refresh either
	_, err = fetchListing(context.Background(), sources.Source{Source: "gitlab/acme"})
	if err == nil || !strings.Contains(err.Error(), "the host that gitlab/acme is listed from is not valid") {
		t.Errorf("err = %v, want that the host is not valid", err)
	}
}
