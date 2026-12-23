package dao

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/alajmo/mani/core/provider/ado"
	"github.com/alajmo/mani/core/provider/gitea"
	"github.com/alajmo/mani/core/provider/github"
	"github.com/alajmo/mani/core/provider/gitlab"
	"github.com/alajmo/mani/core/sources"
)

// fakeCLI answers the calls of a provider's CLI by their arguments, and records
// them. A call without an answer fails.
type fakeCLI struct {
	answers map[string]string
	calls   []string
}

func (f *fakeCLI) run(_ context.Context, args ...string) ([]byte, error) {
	call := strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if out, ok := f.answers[call]; ok {
		return []byte(out), nil
	}
	return nil, errors.New("no answer for: " + call)
}

// fetchWith runs FetchProject with the CLIs of the providers replaced.
func fetchWith(t *testing.T, cli *fakeCLI, ref RepoRef, defaults SourceDefaults, keepURL string) (Project, []string, error) {
	t.Helper()
	old := providerRunners
	t.Cleanup(func() { providerRunners = old })
	providerRunners.github = cli.run
	providerRunners.gitea = cli.run
	providerRunners.gitlab = cli.run
	providerRunners.ado = cli.run
	return FetchProject(context.Background(), ref, defaults, keepURL)
}

func mustRef(t *testing.T, arg, provider string, srcs []sources.Source) RepoRef {
	t.Helper()
	ref, err := ParseRepoRef(arg, provider, srcs)
	if err != nil {
		t.Fatalf("%s: %v", arg, err)
	}
	return ref
}

const githubAlpha = `{"name":"alpha","ssh_url":"git@github.com:acme/alpha.git","clone_url":"https://github.com/acme/alpha.git","description":"Alpha service","visibility":"public","archived":false,"fork":false,"topics":["go","api"]}`

func TestFetchProject_GitHub(t *testing.T) {
	cli := &fakeCLI{answers: map[string]string{
		"api --hostname github.com /repos/acme/alpha": githubAlpha,
		"api /repos/acme/alpha":                       githubAlpha,
		"config get git_protocol -h github.com":       "ssh",
	}}

	// By owner and name: the URL is the one of the protocol of gh
	p, dropped, err := fetchWith(t, cli, mustRef(t, "acme/alpha", "", nil), SourceDefaults{}, "")
	if err != nil || len(dropped) != 0 {
		t.Fatal(err, dropped)
	}
	if p.URL != "git@github.com:acme/alpha.git" || p.Desc != "Alpha service" || !reflect.DeepEqual(p.Tags, []string{"public", "go", "api"}) {
		t.Errorf("project = %+v", p)
	}
	if !reflect.DeepEqual(cli.calls, []string{"api /repos/acme/alpha", "config get git_protocol -h github.com"}) {
		t.Errorf("calls = %q", cli.calls)
	}

	// From a URL: the URL is the one that was given, and the protocol is not asked
	cli.calls = nil
	p, _, err = fetchWith(t, cli, mustRef(t, "https://github.com/acme/alpha.git", "", nil), SourceDefaults{}, "https://github.com/acme/alpha.git")
	if err != nil || p.URL != "https://github.com/acme/alpha.git" {
		t.Fatalf("project = %+v, err = %v", p, err)
	}
	if !reflect.DeepEqual(cli.calls, []string{"api --hostname github.com /repos/acme/alpha"}) {
		t.Errorf("calls = %q", cli.calls)
	}

	// The settings of the source, and its protocol, which is not asked of gh
	off, kinds := false, []string{"visibility"}
	srcs := []sources.Source{{Source: "github/acme", Protocol: "https", TagsFrom: &kinds}}
	cli.calls = nil
	p, _, err = fetchWith(t, cli, mustRef(t, "acme/alpha", "", srcs), SourceDefaults{FetchDesc: &off}, "")
	if err != nil || p.URL != "https://github.com/acme/alpha.git" || p.Desc != "" || !reflect.DeepEqual(p.Tags, []string{"public"}) {
		t.Fatalf("project = %+v, err = %v", p, err)
	}
	if !reflect.DeepEqual(cli.calls, []string{"api /repos/acme/alpha"}) {
		t.Errorf("calls = %q", cli.calls)
	}
}

func TestFetchProject_GitHubEnterprise(t *testing.T) {
	cli := &fakeCLI{answers: map[string]string{"api --hostname ghe.corp.com /repos/acme/alpha": githubAlpha}}
	ref := mustRef(t, "https://ghe.corp.com/acme/alpha.git", "github", nil)

	if _, _, err := fetchWith(t, cli, ref, SourceDefaults{}, "https://ghe.corp.com/acme/alpha.git"); err != nil {
		t.Fatal(err)
	}
}

func TestFetchProject_NoCloneURL(t *testing.T) {
	// The answer has no URL for the protocol that is asked for
	cli := &fakeCLI{answers: map[string]string{
		"api /repos/acme/alpha":                 `{"name":"alpha","clone_url":"https://github.com/acme/alpha.git"}`,
		"config get git_protocol -h github.com": "ssh",
	}}
	_, _, err := fetchWith(t, cli, mustRef(t, "acme/alpha", "", nil), SourceDefaults{}, "")
	if err == nil || !strings.Contains(err.Error(), "no clone URL") {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchProject_GitLab(t *testing.T) {
	const alpha = `{"name":"API","path":"api","path_with_namespace":"acme/backend/api","ssh_url_to_repo":"git@git.example.com:acme/backend/api.git","http_url_to_repo":"https://git.example.com/gitlab/acme/backend/api.git","description":"The api","visibility":"internal","topics":["go","it's","ok"]}`
	cli := &fakeCLI{answers: map[string]string{
		"api --hostname git.example.com:8443 projects/acme%2Fbackend%2Fapi":   alpha,
		"api --hostname git.example.com/gitlab projects/acme%2Fbackend%2Fapi": alpha,
		"config get git_protocol --host git.example.com:8443":                 "https",
	}}

	// A source of a host with a port: the URL is matched with it, and the
	// repository is the path after it
	srcs := []sources.Source{{Source: "gitlab/acme", HostName: "git.example.com:8443", Path: "work"}}
	ref := mustRef(t, "https://git.example.com:8443/acme/backend/api.git", "", srcs)
	if ref.Host != "git.example.com:8443" || ref.Path != "acme/backend/api" || ref.Source == nil {
		t.Fatalf("ref = %+v", ref)
	}
	p, dropped, err := fetchWith(t, cli, ref, SourceDefaults{}, "https://git.example.com:8443/acme/backend/api.git")
	if err != nil {
		t.Fatal(err)
	}
	if p.Desc != "The api" || !reflect.DeepEqual(p.Tags, []string{"internal", "go", "ok"}) {
		t.Errorf("project = %+v", p)
	}
	// A topic that can't be a tag is left out, and said
	if !reflect.DeepEqual(dropped, []string{"it's"}) {
		t.Errorf("dropped = %q", dropped)
	}
	if ref.ProjectName() != "backend/api" || ref.ProjectPath(ref.ProjectName()) != "work/backend/api" {
		t.Errorf("name = %q, path = %q", ref.ProjectName(), ref.ProjectPath(ref.ProjectName()))
	}

	// By owner and name: the URL is the one of the protocol of the host
	cli.calls = nil
	p, _, err = fetchWith(t, cli, mustRef(t, "acme/backend/api", "", srcs), SourceDefaults{}, "")
	if err != nil || p.URL != "https://git.example.com/gitlab/acme/backend/api.git" {
		t.Fatalf("project = %+v, err = %v", p, err)
	}
	if !reflect.DeepEqual(cli.calls, []string{"api --hostname git.example.com:8443 projects/acme%2Fbackend%2Fapi", "config get git_protocol --host git.example.com:8443"}) {
		t.Errorf("calls = %q", cli.calls)
	}

	// A source of a base path: it is not a part of the repository's path, whose
	// ssh URL doesn't have it
	srcs = []sources.Source{{Source: "gitlab/acme", HostName: "git.example.com/gitlab"}}
	ref = mustRef(t, "https://git.example.com/gitlab/acme/backend/api.git", "", srcs)
	if ref.Host != "git.example.com/gitlab" || ref.Path != "acme/backend/api" {
		t.Fatalf("base path: ref = %+v", ref)
	}
	if _, _, err := fetchWith(t, cli, ref, SourceDefaults{}, "x"); err != nil {
		t.Fatal(err)
	}
	ref = mustRef(t, "git@git.example.com:acme/backend/api.git", "", srcs)
	if ref.Host != "git.example.com/gitlab" || ref.Path != "acme/backend/api" || ref.Source == nil {
		t.Fatalf("ssh: ref = %+v", ref)
	}

	// Without a source the port is kept, and the path is all of the URL's
	ref = mustRef(t, "https://git.example.com:8443/acme/backend/api.git", "gitlab", nil)
	if ref.Host != "git.example.com:8443" || ref.Path != "acme/backend/api" || ref.Source != nil {
		t.Errorf("no source: ref = %+v", ref)
	}
}

func TestFetchProject_Gitea(t *testing.T) {
	cli := &fakeCLI{answers: map[string]string{
		"api --host https://codeberg.org /repos/joe/x":        `{"name":"x","full_name":"joe/x","ssh_url":"git@codeberg.org:joe/x.git","clone_url":"https://codeberg.org/joe/x.git","description":"An x","private":true,"topics":["go"]}`,
		"config get git_protocol --host https://codeberg.org": "https",
	}}

	p, _, err := fetchWith(t, cli, mustRef(t, "joe/x", "codeberg", nil), SourceDefaults{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.URL != "https://codeberg.org/joe/x.git" || p.Desc != "An x" || !reflect.DeepEqual(p.Tags, []string{"private", "go"}) {
		t.Errorf("project = %+v", p)
	}

	// A URL of codeberg is of it without --provider, and its URL is kept
	cli.calls = nil
	p, _, err = fetchWith(t, cli, mustRef(t, "git@codeberg.org:joe/x.git", "", nil), SourceDefaults{}, "git@codeberg.org:joe/x.git")
	if err != nil || p.URL != "git@codeberg.org:joe/x.git" {
		t.Fatalf("project = %+v, err = %v", p, err)
	}
	if !reflect.DeepEqual(cli.calls, []string{"api --host https://codeberg.org /repos/joe/x"}) {
		t.Errorf("calls = %q", cli.calls)
	}
}

func TestFetchProject_ADO(t *testing.T) {
	const repo = `{"id":"1","name":"api","remoteUrl":"https://acme@dev.azure.com/acme/Malmö/_git/api","sshUrl":"git@ssh.dev.azure.com:v3/acme/Malmö/api","project":{"name":"Malmö","visibility":"private","description":"The project, and not the repository"}}`
	call := "devops invoke --area git --resource repositories --org https://dev.azure.com/acme --route-parameters project=Malmö repositoryId=api --api-version 7.1 --only-show-errors -o json --detect false"
	cli := &fakeCLI{answers: map[string]string{call: repo}}

	for _, arg := range []string{
		"acme/Malmö/api",
		"https://dev.azure.com/acme/Malm%C3%B6/_git/api",
		"git@ssh.dev.azure.com:v3/acme/Malm%C3%B6/api",
	} {
		ref := mustRef(t, arg, "ado", nil)
		if ref.Path != "acme/Malmö/api" {
			t.Fatalf("%s: path = %q", arg, ref.Path)
		}
		p, _, err := fetchWith(t, cli, ref, SourceDefaults{}, "")
		if err != nil {
			t.Fatalf("%s: %v", arg, err)
		}
		// A repository has no description: the one of its project is not it
		if p.Desc != "" || p.URL != "https://dev.azure.com/acme/Malm%C3%B6/_git/api" || !reflect.DeepEqual(p.Tags, []string{"private"}) {
			t.Errorf("%s: project = %+v", arg, p)
		}
	}
}

func TestRedactURLs(t *testing.T) {
	for in, want := range map[string]string{
		"https://user:secret@github.com/a/b.git":                  "https://***@github.com/a/b.git",
		"https://ghp_token@github.com/a/b.git":                    "https://***@github.com/a/b.git",
		"warning: https://u:p@h/x and ssh://git:pw@h:22/y failed": "warning: https://***@h/x and ssh://***@h:22/y failed",
		"https://github.com/a/b.git":                              "https://github.com/a/b.git",
		"git@github.com:a/b.git":                                  "git@github.com:a/b.git",
		"https://github.com/a/b@c.git":                            "https://github.com/a/b@c.git",
	} {
		if got := RedactURLs(in); got != want {
			t.Errorf("%q: got %q; want %q", in, got, want)
		}
	}

	// A URL that can't be read is not repeated with its secret
	_, err := ParseRepoRef("https://user:secret@/a/b.git", "", nil)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("err = %v", err)
	}
}

// The runners are of the types of the providers.
var (
	_ github.Runner = (&fakeCLI{}).run
	_ gitea.Runner  = (&fakeCLI{}).run
	_ gitlab.Runner = (&fakeCLI{}).run
	_ ado.Runner    = (&fakeCLI{}).run
)
