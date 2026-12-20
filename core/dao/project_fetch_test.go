package dao

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/provider/github"
	"github.com/alajmo/mani/core/sources"
)

func TestParseRepoRef(t *testing.T) {
	srcs := []sources.Source{
		{Source: "gitlab/acme", HostName: "git.example.com"},
		{Source: "github/mine"},
		{Source: "ado/corp"},
	}

	for _, tt := range []struct {
		arg, provider string
		want          RepoRef
		source        string // the source that lists it
	}{
		// Hosts that are known
		{arg: "https://github.com/alajmo/mani.git", want: RepoRef{Provider: "github", Host: "github.com", Path: "alajmo/mani"}},
		{arg: "git@github.com:Alajmo/Mani.git", want: RepoRef{Provider: "github", Host: "github.com", Path: "Alajmo/Mani"}},
		{arg: "https://gitlab.com/g/sub/api", want: RepoRef{Provider: "gitlab", Host: "gitlab.com", Path: "g/sub/api"}},
		{arg: "https://codeberg.org/joe/x.git", want: RepoRef{Provider: "gitea", Host: "codeberg.org", Path: "joe/x"}},
		{arg: "https://dev.azure.com/org/proj/_git/repo", want: RepoRef{Provider: "ado", Path: "org/proj/repo"}},
		{arg: "https://org@dev.azure.com/org/repo/_git/repo", want: RepoRef{Provider: "ado", Path: "org/repo/repo"}},
		{arg: "git@ssh.dev.azure.com:v3/org/proj/repo", want: RepoRef{Provider: "ado", Path: "org/proj/repo"}},

		// A self-hosted host is told by a source, or by --provider
		{arg: "https://git.example.com/acme/backend/api.git", want: RepoRef{Provider: "gitlab", Host: "git.example.com", Path: "acme/backend/api"}, source: "gitlab/acme"},
		{arg: "https://git.other.com/x/y.git", provider: "gitea", want: RepoRef{Provider: "gitea", Host: "git.other.com", Path: "x/y"}},
		{arg: "https://ghe.corp.com/x/y.git", provider: "github", want: RepoRef{Provider: "github", Host: "ghe.corp.com", Path: "x/y"}},

		// owner/repo: the source of the owner, else GitHub
		{arg: "mine/tool", want: RepoRef{Provider: "github", Path: "mine/tool"}, source: "github/mine"},
		{arg: "acme/backend/api", want: RepoRef{Provider: "gitlab", Host: "git.example.com", Path: "acme/backend/api"}, source: "gitlab/acme"},
		{arg: "corp/proj/repo", want: RepoRef{Provider: "ado", Path: "corp/proj/repo"}, source: "ado/corp"},
		{arg: "someone/else", want: RepoRef{Provider: "github", Path: "someone/else"}},
		{arg: "joe/x", provider: "codeberg", want: RepoRef{Provider: "gitea", Host: "codeberg.org", Path: "joe/x"}},
	} {
		got, err := ParseRepoRef(tt.arg, tt.provider, srcs)
		if err != nil {
			t.Fatalf("%s: %v", tt.arg, err)
		}
		src := got.Source
		got.Source = nil
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %+v; want %+v", tt.arg, got, tt.want)
		}
		if tt.source == "" && src != nil || tt.source != "" && (src == nil || src.Source != tt.source) {
			t.Errorf("%s: source = %v; want %q", tt.arg, src, tt.source)
		}
	}
}

func TestParseRepoRef_Errors(t *testing.T) {
	for arg, want := range map[string]string{
		"https://git.example.com/a/b.git": "can't tell which provider git.example.com is of",
		"https://github.com/onlyowner":    "is not a repository of github",
		"https://github.com/a/b/c":        "is not a repository of github",
		"corp/repo":                       "", // github: fine
		"https://dev.azure.com/org/repo":  "is not an Azure DevOps repository",
		"https://gitlab.com/justgroup":    "is not a repository of gitlab",
		"https:///a/b":                    "is not a repository URL",
		"git@github.com:":                 "is not a repository URL",
	} {
		_, err := ParseRepoRef(arg, "", nil)
		if want == "" {
			if err != nil {
				t.Errorf("%s: %v", arg, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v; want %q", arg, err, want)
		}
	}

	if _, err := ParseRepoRef("a/b", "bitbucket", nil); err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Errorf("unknown provider: err = %v", err)
	}
	if _, err := ParseRepoRef("a/b/c", "ado", nil); err != nil {
		t.Errorf("ado with three segments: %v", err)
	}
	if _, err := ParseRepoRef("a/b", "ado", nil); err == nil {
		t.Error("ado with two segments: expected an error")
	}
}

func TestSourceDefaults(t *testing.T) {
	read := func(body string) (SourceDefaults, error) {
		path := writeConfig(t, body)
		s, err := ReadAddSettings(path)
		return s.Defaults, err
	}

	d, err := read("projects:\n")
	if err != nil || d.TagsFrom != nil || d.FetchDesc != nil {
		t.Fatalf("no settings: %+v, %v", d, err)
	}

	d, err = read("tags_from: [topics, fork]\nfetch_desc: false\n")
	if err != nil || d.TagsFrom == nil || !reflect.DeepEqual(*d.TagsFrom, []string{"topics", "fork"}) || d.FetchDesc == nil || *d.FetchDesc {
		t.Fatalf("settings: %+v, %v", d, err)
	}

	// [] is no tags, which is not the default
	d, err = read("tags_from: []\n")
	if err != nil || d.TagsFrom == nil || len(*d.TagsFrom) != 0 {
		t.Fatalf("tags_from []: %+v, %v", d, err)
	}

	for body, want := range map[string]string{
		"tags_from: topics\n":       "line 1: tags_from is not a list",
		"tags_from: [topic]\n":      `line 1: tags_from has "topic"`,
		"tags_from:\n":              "line 1: tags_from is not a list",
		"fetch_desc: maybe\n":       "line 1: fetch_desc takes true or false",
		"fetch_desc:\n":             "line 1: fetch_desc takes true or false",
		"sources:\n  - source: x\n": "invalid source",
	} {
		if _, err := read(body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v; want %q", body, err, want)
		}
	}
}

func TestSourceDefaults_SourceWins(t *testing.T) {
	off, on := false, true
	d := SourceDefaults{TagsFrom: &[]string{"topics"}, FetchDesc: &off}

	// What the source doesn't set is the default
	got := d.Apply(sources.Source{Source: "github/a"})
	if got.WritesTags("visibility") || !got.WritesTags("topics") || got.FetchesDesc() {
		t.Errorf("defaults not applied: %+v", got)
	}

	// What it sets is its own
	got = d.Apply(sources.Source{Source: "github/a", TagsFrom: &[]string{"visibility"}, FetchDesc: &on})
	if !got.WritesTags("visibility") || got.WritesTags("topics") || !got.FetchesDesc() {
		t.Errorf("source overridden: %+v", got)
	}

	// An empty tags_from of a source is none, and is not replaced
	got = d.Apply(sources.Source{Source: "github/a", TagsFrom: &[]string{}})
	if got.WritesTags("topics") {
		t.Errorf("empty tags_from replaced: %+v", got)
	}
}

func TestRefresh_UsesTopLevelDefaults(t *testing.T) {
	path := writeConfig(t, "tags_from: [topics]\nfetch_desc: false\nsources:\n  - source: github/acme\n  - source: github/other\n    tags_from: [visibility]\n    fetch_desc: true\nprojects:\n")

	got := map[string]sources.Source{}
	fetch := func(_ context.Context, s sources.Source) (sourceRepos, error) {
		got[s.Source] = s
		return sourceRepos{}, nil
	}
	if _, err := refreshMani(path, false, false, fetch, nil, nil, nil); err != nil {
		t.Fatal(err)
	}

	if a := got["github/acme"]; a.WritesTags("visibility") || !a.WritesTags("topics") || a.FetchesDesc() {
		t.Errorf("acme did not get the defaults: %+v", a)
	}
	if o := got["github/other"]; !o.WritesTags("visibility") || o.WritesTags("topics") || !o.FetchesDesc() {
		t.Errorf("other lost its own settings: %+v", o)
	}
}

func TestProjectFromRepo_NoDesc(t *testing.T) {
	r := github.Repo{Name: "a", SSHURL: "git@github.com:o/a.git", Description: "d", Topics: []string{"go"}}
	if p := ProjectFromGitHubRepo(r, github.MapOptions{}); p.Desc != "d" {
		t.Errorf("desc = %q", p.Desc)
	}
	p := ProjectFromGitHubRepo(r, github.MapOptions{NoDesc: true})
	if p.Desc != "" || !reflect.DeepEqual(p.Tags, []string{"go"}) {
		t.Errorf("NoDesc: %+v", p)
	}
}

func TestRepoRef_ProjectNameAndPath(t *testing.T) {
	srcs := []sources.Source{
		{Source: "gitlab/acme", HostName: "git.example.com", Path: "work"},
		{Source: "github/mine", Path: "gh"},
	}

	for _, tt := range []struct {
		arg, provider, name, path string
	}{
		// What a refresh names and places the repository of a source as
		{"https://git.example.com/acme/backend/api.git", "", "backend/api", "work/backend/api"},
		{"acme/backend/api", "", "backend/api", "work/backend/api"},
		{"acme/tool", "", "tool", "work/tool"},
		{"https://github.com/mine/tool.git", "", "tool", "gh/tool"},
		{"mine/tool", "", "tool", "gh/tool"},

		// Of no source: the name of the repository, in its own directory
		{"https://gitlab.com/g/sub/api.git", "", "api", "api"},
		{"someone/else", "", "else", "else"},
		{"corp/proj/repo", "ado", "repo", "repo"},
	} {
		ref, err := ParseRepoRef(tt.arg, tt.provider, srcs)
		if err != nil {
			t.Fatalf("%s: %v", tt.arg, err)
		}
		name := ref.ProjectName()
		if name != tt.name {
			t.Errorf("%s: name = %q; want %q", tt.arg, name, tt.name)
		}
		if got := ref.ProjectPath(name); got != tt.path {
			t.Errorf("%s: path = %q; want %q", tt.arg, got, tt.path)
		}
	}
}

func TestParseRepoRef_ShorthandWithGitSuffix(t *testing.T) {
	ref, err := ParseRepoRef("acme/alpha.git", "", nil)
	if err != nil || ref.Path != "acme/alpha" || ref.Provider != "github" {
		t.Fatalf("ref = %+v, err = %v", ref, err)
	}
}

func TestParseRepoRef_SourceHost(t *testing.T) {
	srcs := []sources.Source{
		{Source: "github/acme", Path: "work"},
		{Source: "gitlab/acme", HostName: "git.example.com", Path: "gl"},
	}

	// A GitHub source has no host, as refresh asks the host that gh is set to,
	// which is not known: a repository of its owner on another GitHub host is
	// of it
	ref, err := ParseRepoRef("https://ghe.corp.com/acme/x.git", "github", srcs)
	if err != nil || ref.Source == nil || ref.Host != "ghe.corp.com" || ref.ProjectPath("x") != "work/x" {
		t.Errorf("enterprise: ref = %+v, err = %v", ref, err)
	}
	// ... and one of another owner is not
	ref, err = ParseRepoRef("https://ghe.corp.com/other/x.git", "github", srcs)
	if err != nil || ref.Source != nil || ref.ProjectPath("x") != "x" {
		t.Errorf("other owner: ref = %+v, err = %v", ref, err)
	}

	ref, err = ParseRepoRef("https://github.com/acme/x.git", "", srcs)
	if err != nil || ref.Source == nil || ref.ProjectPath("x") != "work/x" {
		t.Errorf("github.com: ref = %+v, err = %v", ref, err)
	}

	// A GitLab source of a host is of that host alone
	ref, err = ParseRepoRef("https://gitlab.com/acme/x.git", "", srcs)
	if err != nil || ref.Source != nil {
		t.Errorf("gitlab.com: ref = %+v, err = %v", ref, err)
	}
	ref, err = ParseRepoRef("https://git.example.com/acme/x.git", "", srcs)
	if err != nil || ref.Source == nil || ref.ProjectPath("x") != "gl/x" {
		t.Errorf("git.example.com: ref = %+v, err = %v", ref, err)
	}
}

func TestParseRepoRef_UnknownProvider(t *testing.T) {
	_, err := ParseRepoRef("git@bitbucket.org:team/repo.git", "", nil)
	if !IsUnknownProvider(err) || !strings.Contains(err.Error(), "can't tell which provider bitbucket.org is of") {
		t.Fatalf("err = %v", err)
	}

	// Other errors are not it
	_, err = ParseRepoRef("https://github.com/onlyowner", "", nil)
	if err == nil || IsUnknownProvider(err) {
		t.Errorf("err = %v", err)
	}
}

func TestAddSettings_Wants(t *testing.T) {
	off, none := false, []string{}

	for _, tt := range []struct {
		name                 string
		s                    AddSettings
		ref                  RepoRef
		descGiven, tagsGiven bool
		want                 bool
	}{
		{"defaults", AddSettings{}, RepoRef{}, false, false, true},
		{"both given", AddSettings{}, RepoRef{}, true, true, false},
		{"desc given, tags wanted", AddSettings{}, RepoRef{}, true, false, true},
		{"tags given, desc wanted", AddSettings{}, RepoRef{}, false, true, true},
		{"nothing written, desc given", AddSettings{Defaults: SourceDefaults{TagsFrom: &none}}, RepoRef{}, true, false, false},
		{"nothing written", AddSettings{Defaults: SourceDefaults{TagsFrom: &none, FetchDesc: &off}}, RepoRef{}, false, false, false},
		{"desc off, tags given", AddSettings{Defaults: SourceDefaults{FetchDesc: &off}}, RepoRef{}, false, true, false},
		{
			// The source writes tags, though the top level doesn't
			"source wins", AddSettings{Defaults: SourceDefaults{TagsFrom: &none, FetchDesc: &off}},
			RepoRef{Source: &sources.Source{Source: "github/a", TagsFrom: &[]string{"topics"}}}, true, false, true,
		},
	} {
		if got := tt.s.Wants(tt.ref, tt.descGiven, tt.tagsGiven); got != tt.want {
			t.Errorf("%s: Wants = %v; want %v", tt.name, got, tt.want)
		}
	}
}

func TestParseRepoRef_APIHost(t *testing.T) {
	for _, tt := range []struct {
		arg, provider, host string
	}{
		// The port of an https URL is the one of the instance
		{"https://git.example.com:8443/group/repo.git", "gitlab", "git.example.com:8443"},
		{"https://gitea.example.com:8443/team/repo.git", "gitea", "gitea.example.com:8443"},

		// The port of an ssh URL is the one of ssh, and not of the API
		{"ssh://git@git.example.com:2222/group/repo.git", "gitlab", "git.example.com"},
		{"ssh://git@gitlab.com:22/group/repo.git", "", "gitlab.com"},
		{"ssh://git@gitea.example.com:2222/team/repo.git", "gitea", "gitea.example.com"},
		{"git@git.example.com:group/repo.git", "gitlab", "git.example.com"},

		// An instance of Gitea that is served over http says so
		{"http://gitea.lan:3000/team/repo.git", "gitea", "http://gitea.lan:3000"},
		{"https://gitea.lan:3000/team/repo.git", "gitea", "gitea.lan:3000"},
	} {
		ref, err := ParseRepoRef(tt.arg, tt.provider, nil)
		if err != nil {
			t.Fatalf("%s: %v", tt.arg, err)
		}
		if ref.Host != tt.host {
			t.Errorf("%s: host = %q; want %q", tt.arg, ref.Host, tt.host)
		}
	}
}

func TestCheckProjectPath(t *testing.T) {
	path := writeConfig(t, "projects:\n  alpha:\n    url: git@github.com:acme/alpha.git\n    path: libs/alpha\n")

	err := CheckProjectPath(path, Project{Name: "other", Path: "libs/alpha"}, nil)
	var inUse *core.ProjectPathInUse
	if !errors.As(err, &inUse) || inUse.Project != "alpha" {
		t.Fatalf("err = %v; expected the path of alpha to be in use", err)
	}

	if err := CheckProjectPath(path, Project{Name: "other", Path: "libs/other"}, nil); err != nil {
		t.Errorf("a free path: %v", err)
	}

	// AddProject refuses what it says is in use
	if err := AddProject(path, Project{Name: "other", Path: "libs/alpha", URL: "git@github.com:acme/o.git"}, nil); !errors.As(err, &inUse) {
		t.Errorf("AddProject: err = %v", err)
	}
}

func TestRedactURLs_UnescapedAtInUser(t *testing.T) {
	// A user that is an email address has an @ that is not escaped: the
	// password follows the last one of the authority
	for in, want := range map[string]string{
		"https://me@corp.com:s3cret@github.com/a/b.git":      "https://***@github.com/a/b.git",
		"https://me@corp.com:s3cret word@github.com/a/b.git": "https://***@github.com/a/b.git",
		"https://me@corp.com@github.com/a/b.git":             "https://***@github.com/a/b.git",
		"not fetched: https://me@corp.com:s3cret@host/x: y":  "not fetched: https://***@host/x: y",
		"https://github.com/a/b@c.git":                       "https://github.com/a/b@c.git",
		"https://user:@github.com/a/b.git":                   "https://***@github.com/a/b.git",
		// A message after a URL is not a part of it
		"https://api.example.com: token of user@example.com expired": "https://api.example.com: token of user@example.com expired",
		"post https://x:y@api.example.com: user@example.com expired": "post https://***@api.example.com: user@example.com expired",
		"https://github.com is unreachable, mail admin@corp.com":     "https://github.com is unreachable, mail admin@corp.com",
	} {
		if got := RedactURLs(in); got != want {
			t.Errorf("%q: got %q; want %q", in, got, want)
		}
	}

	// A URL that is not one that can be read is not repeated either
	for _, arg := range []string{
		"https://me@corp.com:s3cret@/a/b.git",
		"https://me@corp.com:s3cret@github.com:badport/a/b.git",
		"https://me@corp.com:s3cret word@github.com/a/b.git",
		"https://me@corp.com:s3cret\nword@github.com/a/b.git",
	} {
		_, err := ParseRepoRef(arg, "", nil)
		if err == nil || strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "://") {
			t.Errorf("%s: err = %v", arg, err)
		}
	}
}

func TestParseRepoRef_SelectsTheSourceOfTheNamespace(t *testing.T) {
	// Two instances of one host, by port, each with a group
	srcs := []sources.Source{
		{Source: "gitlab/other", HostName: "git.example.com:8442", Path: "o"},
		{Source: "gitlab/acme", HostName: "git.example.com:8443", Path: "a"},
	}

	// An ssh URL has no port: the group says which
	ref := mustRef(t, "git@git.example.com:acme/backend/api.git", "", srcs)
	if ref.Host != "git.example.com:8443" || ref.Source == nil || ref.Source.Source != "gitlab/acme" {
		t.Fatalf("ref = %+v", ref)
	}
	if ref.ProjectName() != "backend/api" || ref.ProjectPath(ref.ProjectName()) != "a/backend/api" {
		t.Errorf("name = %q, path = %q", ref.ProjectName(), ref.ProjectPath(ref.ProjectName()))
	}

	// The base path of an instance goes before the root of its host
	srcs = []sources.Source{
		{Source: "gitlab/gitlab", HostName: "git.example.com", Path: "root"},
		{Source: "gitlab/acme", HostName: "git.example.com/gitlab", Path: "base"},
	}
	ref = mustRef(t, "https://git.example.com/gitlab/acme/api.git", "", srcs)
	if ref.Host != "git.example.com/gitlab" || ref.Path != "acme/api" || ref.Source == nil || ref.Source.Source != "gitlab/acme" {
		t.Fatalf("base path: ref = %+v", ref)
	}

	// A source of the host goes before one of no host
	srcs = []sources.Source{
		{Source: "gitlab/acme", Path: "default"},
		{Source: "gitlab/acme", HostName: "git.example.com", Path: "self"},
	}
	ref = mustRef(t, "https://git.example.com/acme/api.git", "", srcs)
	if ref.Source == nil || ref.Source.Path != "self" {
		t.Fatalf("explicit host: ref = %+v", ref)
	}
}

// addSettings reads the settings of a config of these sources
func addSettings(t *testing.T, config, arg, provider string) AddSettings {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mani.yaml")
	if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := ReadAddSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	s.ResolveHosts(arg, provider)
	return s
}

func TestReadAddSettings_GitLabSourceOfNoHostIsOfTheHostOfGlab(t *testing.T) {
	const config = "sources:\n  - source: gitlab/acme\n    path: work\nprojects:\n"
	// glab says no host of its own
	providerRunners.gitlab = func(context.Context, ...string) ([]byte, error) { return nil, errors.New("no config") }
	t.Cleanup(func() { providerRunners.gitlab = nil })

	for _, tt := range []struct {
		env, arg, host string
	}{
		{"git.example.com:8443", "git@git.example.com:acme/backend/api.git", "git.example.com:8443"},
		{"git.example.com:8443", "https://git.example.com:8443/acme/backend/api.git", "git.example.com:8443"},
		{"git.example.com/gitlab", "https://git.example.com/gitlab/acme/backend/api.git", "git.example.com/gitlab"},
		{"https://git.example.com/gitlab/", "https://git.example.com/gitlab/acme/backend/api.git", "git.example.com/gitlab"},
		{"", "https://gitlab.com/acme/backend/api.git", "gitlab.com"},
	} {
		t.Setenv("GITLAB_HOST", tt.env)
		settings := addSettings(t, config, tt.arg, "gitlab")
		ref := mustRef(t, tt.arg, "gitlab", settings.Sources)
		if ref.Source == nil || ref.Host != tt.host || ref.ProjectName() != "backend/api" || ref.ProjectPath("backend/api") != "work/backend/api" {
			t.Errorf("%s with GITLAB_HOST=%q: ref = %+v", tt.arg, tt.env, ref)
		}
	}

	// A server that glab is not set to is not of the source, for a group of the
	// same name
	t.Setenv("GITLAB_HOST", "git.example.com:8443")
	settings := addSettings(t, config, "acme/backend/api", "")
	for _, arg := range []string{
		"https://gitlab.com/acme/backend/api.git",
		"https://other.example.com/acme/backend/api.git",
		"git@git.example.com:other/api.git",
	} {
		if ref := mustRef(t, arg, "gitlab", settings.Sources); ref.Source != nil {
			t.Errorf("%s: ref = %+v", arg, ref)
		}
	}

	// The name of a repository by owner and name is of the host too
	ref := mustRef(t, "acme/backend/api", "", settings.Sources)
	if ref.Source == nil || ref.Host != "git.example.com:8443" {
		t.Errorf("shorthand: ref = %+v", ref)
	}
}

func TestParseRepoRef_SourceOfNoHostIsOfTheHostOfTheCLI(t *testing.T) {
	// A source of a host goes before one of no host
	srcs := []sources.Source{
		{Source: "gitlab/acme", Path: "any"},
		{Source: "gitlab/acme", HostName: "git.example.com:8443", Path: "work"},
	}
	ref := mustRef(t, "https://git.example.com:8443/acme/api.git", "gitlab", srcs)
	if ref.ProjectPath("api") != "work/api" {
		t.Errorf("explicit: ref = %+v", ref)
	}

	// Of GitHub and Gitea, whose CLIs keep their host in their own config, it is
	// of a repository of the owner of the source on any host
	srcs = []sources.Source{{Source: "gitea/acme", Path: "tea"}}
	ref = mustRef(t, "https://gitea.example.com/acme/tea-one.git", "gitea", srcs)
	if ref.Source == nil || ref.ProjectPath("tea-one") != "tea/tea-one" {
		t.Errorf("gitea: ref = %+v", ref)
	}
	ref = mustRef(t, "https://gitea.example.com/other/tea-one.git", "gitea", srcs)
	if ref.Source != nil {
		t.Errorf("gitea, other owner: ref = %+v", ref)
	}
}

func TestParseRepoRef_SourcesOfHostsWithTheDefaultPort(t *testing.T) {
	// The longest host wins, with the default port left out of both
	a := sources.Source{Source: "gitlab/gl", HostName: "git.example.com:443", Path: "root"}
	b := sources.Source{Source: "gitlab/acme", HostName: "git.example.com/gl", Path: "work"}
	for name, srcs := range map[string][]sources.Source{"root first": {a, b}, "base path first": {b, a}} {
		for _, arg := range []string{
			"https://git.example.com/gl/acme/backend/api.git",
			"https://git.example.com:443/gl/acme/backend/api.git",
		} {
			ref := mustRef(t, arg, "", srcs)
			if ref.Source == nil || ref.Path != "acme/backend/api" || ref.ProjectPath("backend/api") != "work/backend/api" {
				t.Errorf("%s, %s: ref = %+v", name, arg, ref)
			}
		}
	}
}

func TestParseRepoRef_ShorthandOfNoSourceHintsAtTheProvider(t *testing.T) {
	_, err := ParseRepoRef("acme/backend/api", "", nil)
	if err == nil || !strings.Contains(err.Error(), "--provider") {
		t.Errorf("err = %v", err)
	}
	// With the provider given, there is nothing to hint at
	_, err = ParseRepoRef("acme/backend/api/x", "github", nil)
	if err == nil || strings.Contains(err.Error(), "--provider") {
		t.Errorf("err = %v", err)
	}
}

func TestParseRepoRef_SourceHostWithTheDefaultPort(t *testing.T) {
	srcs := []sources.Source{{Source: "gitlab/acme", HostName: "git.example.com:443", Path: "work"}}
	for _, arg := range []string{
		"https://git.example.com:443/acme/backend/api.git",
		"https://git.example.com/acme/backend/api.git",
		"git@git.example.com:acme/backend/api.git",
	} {
		ref := mustRef(t, arg, "", srcs)
		if ref.Source == nil || ref.ProjectPath(ref.ProjectName()) != "work/backend/api" {
			t.Errorf("%s: ref = %+v", arg, ref)
		}
	}

	if got := trimDefaultPort("git.example.com:443/gitlab", "https"); got != "git.example.com/gitlab" {
		t.Errorf("base path: %q", got)
	}
	for spec, scheme := range map[string]string{
		"git.example.com:8443":   "https",
		"git.example.com:443":    "http",
		"git.example.com:80/gl":  "https",
		"git.example.com/gitlab": "https",
	} {
		if got := trimDefaultPort(spec, scheme); got != spec {
			t.Errorf("%s over %s: %q", spec, scheme, got)
		}
	}
}

func TestParseRepoRef_SSHEndpointsOfPublicHosts(t *testing.T) {
	srcs := []sources.Source{{Source: "gitlab/acme", Path: "gl"}, {Source: "github/acme", Path: "gh"}}

	for arg, want := range map[string]struct{ host, name, path string }{
		"ssh://git@altssh.gitlab.com:443/acme/backend/api.git": {"gitlab.com", "backend/api", "gl/backend/api"},
		"ssh://git@ssh.github.com:443/acme/api.git":            {"github.com", "api", "gh/api"},
	} {
		ref := mustRef(t, arg, "", srcs)
		if ref.Host != want.host || ref.Source == nil || ref.ProjectName() != want.name || ref.ProjectPath(ref.ProjectName()) != want.path {
			t.Errorf("%s: ref = %+v, name = %q", arg, ref, ref.ProjectName())
		}
	}
}

func TestParseRepoRef_OlderAzureDevOpsURLs(t *testing.T) {
	srcs := []sources.Source{{Source: "ado/acme/main", Path: "az"}}

	for _, arg := range []string{
		"https://acme.visualstudio.com/main/_git/alpha",
		"https://acme.visualstudio.com/DefaultCollection/main/_git/alpha",
		"https://acme@dev.azure.com/acme/main/_git/alpha",
		"org@vs-ssh.visualstudio.com:v3/acme/main/alpha",
	} {
		for _, provider := range []string{"", "ado"} {
			ref := mustRef(t, arg, provider, srcs)
			if ref.Provider != "ado" || ref.Path != "acme/main/alpha" || ref.Source == nil || ref.ProjectPath("alpha") != "az/alpha" {
				t.Errorf("%s (%q): ref = %+v", arg, provider, ref)
			}
		}
	}

	// The project of the name of the repository is not in the URL
	if ref := mustRef(t, "https://acme.visualstudio.com/_git/alpha", "", nil); ref.Path != "acme/alpha/alpha" {
		t.Errorf("no project: path = %q", ref.Path)
	}
}

func TestParseRepoRef_GitHubEnterpriseWithAPort(t *testing.T) {
	ref := mustRef(t, "https://ghe.corp.com:8443/acme/api.git", "github", nil)
	if ref.Host != "ghe.corp.com:8443" {
		t.Errorf("host = %q", ref.Host)
	}
}

func TestAddSettings_Wants_AzureDevOps(t *testing.T) {
	none, topics, visibility := []string{}, []string{"topics"}, []string{"visibility"}
	ado := RepoRef{Provider: "ado"}

	// A repository of Azure DevOps has no description and no topics
	for name, tt := range map[string]struct {
		s                    AddSettings
		descGiven, tagsGiven bool
		want                 bool
	}{
		"defaults":            {AddSettings{}, false, false, true},
		"tags given":          {AddSettings{}, false, true, false},
		"no tags written":     {AddSettings{Defaults: SourceDefaults{TagsFrom: &none}}, false, false, false},
		"only topics written": {AddSettings{Defaults: SourceDefaults{TagsFrom: &topics}}, false, false, false},
		"visibility written":  {AddSettings{Defaults: SourceDefaults{TagsFrom: &visibility}}, true, false, true},
	} {
		if got := tt.s.Wants(ado, tt.descGiven, tt.tagsGiven); got != tt.want {
			t.Errorf("%s: Wants = %v; want %v", name, got, tt.want)
		}
	}

	// The others have a description and topics
	if !(AddSettings{Defaults: SourceDefaults{TagsFrom: &none}}).Wants(RepoRef{Provider: "github"}, false, false) {
		t.Error("github: the description is wanted")
	}
	if !(AddSettings{Defaults: SourceDefaults{TagsFrom: &topics}}).Wants(RepoRef{Provider: "github"}, true, false) {
		t.Error("github: topics are wanted")
	}
}

func TestCheckProjectPath_Name(t *testing.T) {
	path := writeConfig(t, "projects:\n")
	if err := CheckProjectPath(path, Project{Name: "it's", Path: "x"}, nil); err == nil {
		t.Error("a name with a quote: expected an error")
	}
}

func TestValidProvider(t *testing.T) {
	for _, name := range Providers {
		if !ValidProvider(name) {
			t.Errorf("%s is a provider", name)
		}
	}
	if ValidProvider("gitlabb") || ValidProvider("") {
		t.Error("not a provider")
	}
}

func TestParseRepoRef_DefaultPort(t *testing.T) {
	for arg, want := range map[string]string{
		"https://github.com:443/acme/api.git":  "github.com",
		"http://github.com:80/acme/api.git":    "github.com",
		"https://ghe.corp.com:8443/acme/api":   "ghe.corp.com:8443",
		"http://ghe.corp.com:443/acme/api.git": "ghe.corp.com:443",
	} {
		if ref := mustRef(t, arg, "github", nil); ref.Host != want {
			t.Errorf("%s: host = %q; want %q", arg, ref.Host, want)
		}
	}
}

func TestIsPlainGitHost(t *testing.T) {
	_, err := ParseRepoRef("git@bitbucket.org:team/repo.git", "", nil)
	if !IsPlainGitHost(err) {
		t.Errorf("bitbucket.org: %v", err)
	}
	_, err = ParseRepoRef("git@ghe.corp.example:team/repo.git", "", nil)
	if !IsUnknownProvider(err) || IsPlainGitHost(err) {
		t.Errorf("ghe.corp.example: %v", err)
	}
	if IsPlainGitHost(nil) || IsPlainGitHost(errors.New("x")) {
		t.Error("other errors are not it")
	}
}

func TestAddSettings_ResolveHostsStartsGlabOnlyForGitLab(t *testing.T) {
	const config = "sources:\n  - source: gitlab/acme\n    path: work\nprojects:\n"
	calls := 0
	providerRunners.gitlab = func(context.Context, ...string) ([]byte, error) {
		calls++
		return []byte("git.example.com\n"), nil
	}
	t.Cleanup(func() { providerRunners.gitlab = nil })
	t.Setenv("GITLAB_HOST", "")

	for _, tt := range []struct {
		arg, provider string
		glab          bool
	}{
		{"https://github.com/acme/api.git", "", false},
		{"git@github.com:acme/api.git", "", false},
		{"https://codeberg.org/acme/api.git", "", false},
		{"https://acme.visualstudio.com/main/_git/api", "", false},
		{"https://git.example.com/acme/api.git", "github", false},
		{"acme/api", "gitea", false},
		{"https://git.example.com/acme/api.git", "gitlab", true},
		{"https://git.example.com/acme/api.git", "", true},
		{"acme/api", "", true},
	} {
		calls = 0
		settings := addSettings(t, config, tt.arg, tt.provider)
		if got := calls > 0; got != tt.glab {
			t.Errorf("%s (%q): glab asked = %v; want %v", tt.arg, tt.provider, got, tt.glab)
		}
		if resolved := settings.Sources[0].HostName != ""; resolved != tt.glab {
			t.Errorf("%s (%q): host resolved = %v; want %v", tt.arg, tt.provider, resolved, tt.glab)
		}
	}
}
