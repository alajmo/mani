package dao

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/sources"
	"gopkg.in/yaml.v3"
)

// fixedFetch returns the same projects regardless of source. For tests with
// multiple sources you can switch on the source's discriminator.
func fixedFetch(projects []Project) fetchFunc {
	return func(_ context.Context, _ sources.Source) (sourceRepos, error) {
		return sourceRepos{Projects: projects}, nil
	}
}

// listRepo adds p to a listing as the providers do: the tags `archived` and
// `fork` of p say what the repo is, and its other tags are its topics.
func listRepo(listed *sourceRepos, src sources.Source, p Project) {
	var topics []string
	for _, tag := range p.Tags {
		if tag != "archived" && tag != "fork" {
			topics = append(topics, tag)
		}
	}
	listed.add(src, p, slices.Contains(p.Tags, "archived"), slices.Contains(p.Tags, "fork"), topics)
}

// excludingFetch is fixedFetch for a source that leaves repos out: what the
// source leaves out is marked as the real listing does.
func excludingFetch(projects []Project) fetchFunc {
	return func(_ context.Context, src sources.Source) (sourceRepos, error) {
		var listed sourceRepos
		for _, p := range projects {
			listRepo(&listed, src, p)
		}
		return listed, nil
	}
}

// notAdded returns the reason that a repo was not added, by its URL.
func notAdded(res *RefreshResult) map[string]string {
	out := map[string]string{}
	for _, c := range res.NotAdded {
		out[c.Project.URL] = c.Reason
	}
	return out
}

// projectsFetch turns a fake that returns projects into a fetchFunc, for a
// source that lists every repo that exists.
func projectsFetch(fetch func(context.Context, sources.Source) ([]Project, error)) fetchFunc {
	return func(ctx context.Context, src sources.Source) (sourceRepos, error) {
		projects, err := fetch(ctx, src)
		return sourceRepos{Projects: projects}, err
	}
}

// TestRefresh_ReadsSourcePathFromConfig proves that a hand-written `path:` on a
// source in mani.yaml is decoded and handed to the fetcher. The path prefix is
// applied inside the real FetchAndMap (covered by TestApplySourcePath); here we
// only need to confirm refresh reads the field off disk and propagates it, which
// is the half that depends on the YAML struct tag rather than init.
func TestRefresh_ReadsSourcePathFromConfig(t *testing.T) {
	input := `sources:
  - source: github/my-org
    path: acme
projects:
tasks:
  hello:
    cmd: echo hi
`
	path := writeConfig(t, input)

	var gotPath string
	capturing := projectsFetch(func(_ context.Context, src sources.Source) ([]Project, error) {
		gotPath = src.Path
		return nil, nil
	})

	if _, err := refreshMani(path, false, false, capturing, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if gotPath != "acme" {
		t.Fatalf("source path = %q, want %q (path: not decoded from mani.yaml)", gotPath, "acme")
	}
}

const inputBasic = `sources:
  - source: github/my-org
projects:
  repo-a:
    url: git@github.com:my-org/repo-a.git
tasks:
  hello:
    cmd: echo hi
`

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "mani.yaml")
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func readConfig(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRefresh_AppendsNewProjects(t *testing.T) {
	path := writeConfig(t, inputBasic)

	fetch := fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:my-org/repo-a.git"},
		{Name: "repo-b", Path: "repo-b", URL: "git@github.com:my-org/repo-b.git"},
	})

	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 1 || res.Added[0].Name != "repo-b" {
		t.Fatalf("added = %+v", res.Added)
	}
	if len(res.Removed) != 0 {
		t.Fatalf("removed should be empty without --prune, got %+v", res.Removed)
	}

	out := readConfig(t, path)
	if !strings.Contains(out, "repo-a:") {
		t.Fatalf("existing repo-a missing from output:\n%s", out)
	}
	if !strings.Contains(out, "repo-b:") {
		t.Fatalf("new repo-b missing from output:\n%s", out)
	}
	if !strings.Contains(out, "git@github.com:my-org/repo-b.git") {
		t.Fatalf("repo-b URL missing:\n%s", out)
	}
	// `tasks:` block must be preserved
	if !strings.Contains(out, "hello:") {
		t.Fatalf("tasks block lost:\n%s", out)
	}
}

func TestRefresh_DedupsRepoAcrossSources(t *testing.T) {
	// Two sources that both surface the same upstream repo (repo-x) must add it
	// once, not once-per-source (which the later name dedup would turn into
	// repo-x and repo-x-2 — two entries for one URL).
	input := `sources:
  - source: github/org-a
  - source: github/org-b
projects:
tasks:
  hello:
    cmd: echo hi
`
	path := writeConfig(t, input)

	fetch := projectsFetch(func(_ context.Context, src sources.Source) ([]Project, error) {
		switch src.Name() {
		case "org-a":
			return []Project{
				{Name: "repo-x", Path: "repo-x", URL: "git@github.com:org-a/repo-x.git"},
				{Name: "repo-a", Path: "repo-a", URL: "git@github.com:org-a/repo-a.git"},
			}, nil
		case "org-b":
			return []Project{
				{Name: "repo-x", Path: "repo-x", URL: "git@github.com:org-a/repo-x.git"},
				{Name: "repo-b", Path: "repo-b", URL: "git@github.com:org-b/repo-b.git"},
			}, nil
		}
		return nil, nil
	})

	noDiscovery := false
	res, err := refreshMani(path, false, false, fetch, &noDiscovery, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 3 {
		t.Fatalf("added = %v, want 3 unique (repo-x once)", names(res.Added))
	}
	out := readConfig(t, path)
	if n := strings.Count(out, "repo-x:"); n != 1 {
		t.Fatalf("repo-x written %d times, want 1:\n%s", n, out)
	}
	// And no spurious suffixed duplicate.
	if strings.Contains(out, "repo-x-2:") {
		t.Fatalf("duplicate repo-x-2 key written:\n%s", out)
	}
}

func TestRefresh_PruneRemovesUpstreamGone(t *testing.T) {
	input := `sources:
  - source: github/my-org
projects:
  repo-a:
    url: git@github.com:my-org/repo-a.git
  repo-gone:
    url: git@github.com:my-org/repo-gone.git
  hand-added:
    url: git@gitlab.com:other/hand-added.git
`
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:my-org/repo-a.git"},
	})

	res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 1 || res.Removed[0].Name != "repo-gone" {
		t.Fatalf("removed = %+v; expected only repo-gone", res.Removed)
	}

	out := readConfig(t, path)
	if strings.Contains(out, "repo-gone") {
		t.Fatalf("repo-gone should be pruned:\n%s", out)
	}
	if !strings.Contains(out, "hand-added") {
		t.Fatalf("hand-added (different remote) must survive --prune:\n%s", out)
	}
}

func TestRefresh_NoChangesIsNoOp(t *testing.T) {
	path := writeConfig(t, inputBasic)
	before := readConfig(t, path)

	fetch := fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:my-org/repo-a.git"},
	})

	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.Removed) != 0 {
		t.Fatalf("expected no changes; got added=%v removed=%v", res.Added, res.Removed)
	}
	if got := readConfig(t, path); got != before {
		t.Fatalf("file should be byte-identical on no-op refresh\nbefore:\n%s\nafter:\n%s", before, got)
	}
}

func TestRefresh_DryRunWritesNothing(t *testing.T) {
	path := writeConfig(t, inputBasic)
	before := readConfig(t, path)

	fetch := fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:my-org/repo-a.git"},
		{Name: "repo-new", Path: "repo-new", URL: "git@github.com:my-org/repo-new.git"},
	})

	res, err := refreshMani(path, false, true, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 1 || res.Added[0].Name != "repo-new" {
		t.Fatalf("expected repo-new in added, got %+v", res.Added)
	}
	if got := readConfig(t, path); got != before {
		t.Fatalf("dry-run must not modify file\nbefore:\n%s\nafter:\n%s", before, got)
	}
}

func TestRefresh_PreservesUserComments(t *testing.T) {
	input := `# top-level comment
sources:
  - source: github/my-org
projects:
  # this is a hand-edited project
  repo-a:
    url: git@github.com:my-org/repo-a.git
    desc: my custom description
    tags: [team=core]    # inline comment
`
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:my-org/repo-a.git"},
		{Name: "repo-new", Path: "repo-new", URL: "git@github.com:my-org/repo-new.git"},
	})

	if _, err := refreshMani(path, false, false, fetch, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	out := readConfig(t, path)
	for _, want := range []string{
		"# top-level comment",
		"# this is a hand-edited project",
		"my custom description",
		"team=core",
		"repo-new:",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected output to contain %q\nactual:\n%s", want, out)
		}
	}
}

func TestRefresh_PruneScopedToSource(t *testing.T) {
	// Two sources, two prefixes. Each --prune should only touch its own.
	input := `sources:
  - source: github/org-a
  - source: github/org-b
projects:
  alpha:
    url: git@github.com:org-a/alpha.git
  beta:
    url: git@github.com:org-b/beta.git
  gone-a:
    url: git@github.com:org-a/gone-a.git
  gone-b:
    url: git@github.com:org-b/gone-b.git
`
	path := writeConfig(t, input)

	fetch := projectsFetch(func(_ context.Context, src sources.Source) ([]Project, error) {
		switch src.Name() {
		case "org-a":
			return []Project{{Name: "alpha", Path: "alpha", URL: "git@github.com:org-a/alpha.git"}}, nil
		case "org-b":
			return []Project{{Name: "beta", Path: "beta", URL: "git@github.com:org-b/beta.git"}}, nil
		}
		t.Fatalf("unexpected source %q", src.Source)
		return nil, nil
	})

	res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	removed := make(map[string]bool, len(res.Removed))
	for _, p := range res.Removed {
		removed[p.Name] = true
	}
	if !removed["gone-a"] || !removed["gone-b"] {
		t.Fatalf("expected gone-a and gone-b in removed; got %+v", res.Removed)
	}
	if removed["alpha"] || removed["beta"] {
		t.Fatalf("alive projects should not be in removed; got %+v", res.Removed)
	}

	out := readConfig(t, path)
	if strings.Contains(out, "gone-a") || strings.Contains(out, "gone-b") {
		t.Fatalf("both stale entries should be pruned:\n%s", out)
	}
	if !strings.Contains(out, "alpha") || !strings.Contains(out, "beta") {
		t.Fatalf("alive projects must survive:\n%s", out)
	}
}

func TestRefresh_NameOfAProjectIsTaken(t *testing.T) {
	// A hand-added project `api` (no url, in another directory) has the name
	// of an upstream repo. The upstream repo must not clobber the existing
	// key, and is not given another name either: it is not added, and is
	// reported with what is in its way.
	input := `sources:
  - source: github/my-org
projects:
  api:
    path: vendor/api
`
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "api", Path: "api", URL: "git@github.com:my-org/api.git"},
	})

	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 {
		t.Fatalf("expected nothing to be added, got %+v", res.Added)
	}
	if len(res.NotAdded) != 1 {
		t.Fatalf("not added = %+v, want the repo of the source", res.NotAdded)
	}
	c := res.NotAdded[0]
	if c.Project.URL != "git@github.com:my-org/api.git" || c.Source != "github/my-org" {
		t.Fatalf("conflict = %+v", c)
	}
	// Its directory (api) is free: it can be added under another name there
	if c.Reason != "the name api is taken by a project without a url" || !c.KeepPath {
		t.Fatalf("conflict = %+v", c)
	}

	if out := readConfig(t, path); out != input {
		t.Fatalf("the config was changed:\n%s", out)
	}
}

func TestRefresh_PruneDoesNotMatchOwnerSubstring(t *testing.T) {
	// Source `bar` must not prune a project owned by `foobar` just because
	// "foobar/" contains "bar/".
	input := `sources:
  - source: github/bar
projects:
  mine:
    url: git@github.com:foobar/mine.git
`
	path := writeConfig(t, input)

	res, err := refreshMani(path, true, false, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 0 {
		t.Fatalf("project owned by foobar must not be pruned by source bar, got %+v", res.Removed)
	}
	if out := readConfig(t, path); !strings.Contains(out, "foobar/mine.git") {
		t.Fatalf("foobar-owned project should survive --prune:\n%s", out)
	}
}

func TestRefresh_PreservesExactFormatting(t *testing.T) {
	// The yamledit write path must leave every untouched byte alone:
	// blank lines, comments, the block scalar, and indentation all survive,
	// and the appended project matches the surrounding indentation.
	input := `sources:
  - source: github/my-org

projects:
  # hand-written
  repo-a:
    url: git@github.com:my-org/repo-a.git
    tags: [core]


tasks:
  hello:
    cmd: |
      echo hi
`
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:my-org/repo-a.git"},
		{Name: "repo-b", Path: "repo-b", URL: "git@github.com:my-org/repo-b.git"},
	})
	if _, err := refreshMani(path, false, false, fetch, nil, nil, nil); err != nil {
		t.Fatal(err)
	}

	want := `sources:
  - source: github/my-org

projects:
  # hand-written
  repo-a:
    url: git@github.com:my-org/repo-a.git
    tags: [core]

  repo-b:
    url: git@github.com:my-org/repo-b.git


tasks:
  hello:
    cmd: |
      echo hi
`
	if got := readConfig(t, path); got != want {
		t.Fatalf("formatting not preserved\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}
}

func TestRefresh_ErrorsWhenNoSourcesAndDiscoveryOff(t *testing.T) {
	// No sources block AND --auto-discovery=false leaves refresh with nothing
	// to do, which is an error. (With discovery on — the default — a missing
	// sources block is fine; see TestRefresh_NoSourcesDiscoversLocalRepos.)
	path := writeConfig(t, "projects:\n  a:\n    url: foo\n")
	off := false
	_, err := refreshMani(path, false, false, fixedFetch(nil), &off, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "no `sources:` block") {
		t.Fatalf("expected nothing-to-refresh error, got %v", err)
	}
}

// withDiscoverLocal swaps the package-level discovery hook for the duration of
// a test and restores it afterwards.
func withDiscoverLocal(t *testing.T, fn func(string) ([]Project, error)) {
	t.Helper()
	prev := discoverLocal
	discoverLocal = fn
	t.Cleanup(func() { discoverLocal = prev })
}

func TestRefresh_NoSourcesDiscoversLocalRepos(t *testing.T) {
	// A config from a plain `mani init` (no sources block) must still pick up
	// repos cloned into the workspace by hand.
	input := "projects:\n  repo-a:\n    url: git@github.com:me/repo-a.git\ntasks:\n  hello:\n    cmd: echo hi\n"
	path := writeConfig(t, input)

	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "repo-a", Path: "repo-a", URL: "git@github.com:me/repo-a.git"}, // already configured
			{Name: "repo-b", Path: "repo-b", URL: "git@github.com:me/repo-b.git"}, // freshly cloned
		}, nil
	})

	res, err := refreshMani(path, false, false, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 1 || res.Added[0].Name != "repo-b" {
		t.Fatalf("added = %+v; expected only repo-b", res.Added)
	}

	out := readConfig(t, path)
	if !strings.Contains(out, "repo-b:") || !strings.Contains(out, "git@github.com:me/repo-b.git") {
		t.Fatalf("discovered repo-b not written:\n%s", out)
	}
	if !strings.Contains(out, "hello:") {
		t.Fatalf("tasks block lost:\n%s", out)
	}
}

func TestRefresh_DiscoveryDoesNotDuplicateSourceRepos(t *testing.T) {
	// A repo returned by a source AND present on disk must be added once, not
	// twice — the on-disk copy is matched by URL against the source addition.
	input := "sources:\n  - source: github/me\nprojects:\ntasks:\n  hello:\n    cmd: echo hi\n"
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:me/repo-a.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "repo-a", Path: "repo-a", URL: "git@github.com:me/repo-a.git"}, // same as the source repo
			{Name: "local-only", Path: "local-only", URL: "git@gitlab.com:me/local-only.git"},
		}, nil
	})

	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 2 {
		t.Fatalf("added = %+v; expected repo-a (source) + local-only (disk)", res.Added)
	}
	out := readConfig(t, path)
	if strings.Count(out, "repo-a:") != 1 {
		t.Fatalf("repo-a should appear exactly once:\n%s", out)
	}
	if !strings.Contains(out, "local-only:") {
		t.Fatalf("local-only repo not added:\n%s", out)
	}
}

func TestRefresh_DiscoveryDisabledSkipsLocalRepos(t *testing.T) {
	input := "sources:\n  - source: github/me\nprojects:\n  repo-a:\n    url: git@github.com:me/repo-a.git\n"
	path := writeConfig(t, input)

	called := false
	withDiscoverLocal(t, func(string) ([]Project, error) {
		called = true
		return []Project{{Name: "repo-b", Path: "repo-b", URL: "git@github.com:me/repo-b.git"}}, nil
	})

	off := false
	res, err := refreshMani(path, false, false, fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:me/repo-a.git"},
	}), &off, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("discoverLocal must not be called when auto-discovery is off")
	}
	if len(res.Added) != 0 {
		t.Fatalf("expected no additions with discovery off, got %+v", res.Added)
	}
}

func TestRefresh_DiscoveredRepoWithTheNameOfAProject(t *testing.T) {
	// A discovered repo whose basename is the name of an existing project,
	// with a different path/URL, is not renamed, silently dropped or emitted
	// as a duplicate YAML key: it is reported.
	input := "projects:\n  app:\n    path: services/app\n    url: git@github.com:me/app.git\n"
	path := writeConfig(t, input)

	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "app", Path: "vendor/app", URL: "git@github.com:other/app.git"},
		}, nil
	})

	res, err := refreshMani(path, false, false, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.NotAdded) != 1 {
		t.Fatalf("added = %+v, not added = %+v; expected the repo to be not added", res.Added, res.NotAdded)
	}
	c := res.NotAdded[0]
	if c.Project.Path != "vendor/app" || c.Source != "" || !c.KeepPath {
		t.Fatalf("conflict = %+v", c)
	}
	if c.Reason != "the name app is taken by git@github.com:me/app.git" {
		t.Fatalf("conflict = %+v", c)
	}
	if out := readConfig(t, path); out != input {
		t.Fatalf("the config was changed:\n%s", out)
	}
}

// An empty `projects:` key (a null scalar, as `mani init --source` writes
// when a source returns no repos) must be treated as no projects and then
// populated, not rejected as "not a mapping".
func TestRefresh_PopulatesEmptyProjectsBlock(t *testing.T) {
	input := "sources:\n  - source: github/my-org\nprojects:\ntasks:\n  hello:\n    cmd: echo hi\n"
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:my-org/repo-a.git"},
	})

	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 1 || res.Added[0].Name != "repo-a" {
		t.Fatalf("added = %+v", res.Added)
	}

	out := readConfig(t, path)
	if !strings.Contains(out, "repo-a:") {
		t.Fatalf("repo-a not inserted into empty projects block:\n%s", out)
	}
	if !strings.Contains(out, "hello:") {
		t.Fatalf("tasks block lost:\n%s", out)
	}
	var probe yaml.Node
	if err := yaml.Unmarshal([]byte(out), &probe); err != nil {
		t.Fatalf("output is not valid YAML: %v\n%s", err, out)
	}
}

func TestRefresh_DiscoveryWithProjectDir(t *testing.T) {
	// Project paths are relative to project_dir, while discovery reports paths
	// relative to the config. A configured project must be recognized, and a
	// new one written with a path relative to project_dir.
	input := "project_dir: repos\nprojects:\n  app:\n    path: local\n  lib:\n"
	path := writeConfig(t, input)

	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "local", Path: filepath.Join("repos", "local")}, // project app
			{Name: "lib", Path: filepath.Join("repos", "lib")},     // project lib, default path
			{Name: "fresh", Path: filepath.Join("repos", "fresh")}, // new, in project_dir
			{Name: "tool", Path: filepath.Join("other", "tool")},   // new, outside project_dir
		}, nil
	})

	res, err := refreshMani(path, false, false, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}
	for _, p := range res.Added {
		got[p.Name] = p.Path
	}
	want := map[string]string{"fresh": "fresh", "tool": "../other/tool"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("added = %v; expected %v", got, want)
	}

	out := readConfig(t, path)
	if strings.Contains(out, "local:") || strings.Count(out, "lib:") != 1 {
		t.Fatalf("configured projects were added again:\n%s", out)
	}
	if !strings.Contains(out, "  fresh:\n") || strings.Contains(out, "path: fresh") || strings.Contains(out, "repos/fresh") {
		t.Fatalf("fresh should be written without a path, it defaults to its name in project_dir:\n%s", out)
	}
	if !strings.Contains(out, "path: ../other/tool") {
		t.Fatalf("tool should be written with a path relative to project_dir:\n%s", out)
	}
}

func TestRefresh_DiscoverySkipsProjectsOfImportedConfigs(t *testing.T) {
	// The projects of the loaded config include those of imported configs.
	// They are projects already, and must not be added to the refreshed config.
	input := "import:\n  - team/mani.yaml\nprojects:\n  repo-a:\n    url: git@github.com:me/repo-a.git\n"
	path := writeConfig(t, input)
	dir := filepath.Dir(path)

	configured := []Project{
		{Name: "repo-a", Path: filepath.Join(dir, "repo-a"), URL: "git@github.com:me/repo-a.git"},
		{Name: "imported", Path: filepath.Join(dir, "team", "imported")},
		{Name: "tool", Path: filepath.Join(dir, "team", "tool"), URL: "git@github.com:team/tool.git"},
	}

	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "repo-a", Path: "repo-a", URL: "git@github.com:me/repo-a.git"},
			{Name: "imported", Path: filepath.Join("team", "imported")},                          // known by directory
			{Name: "moved", Path: "moved", URL: "git@github.com:team/tool.git"},                  // a second clone of tool
			{Name: "tool", Path: filepath.Join("elsewhere", "tool"), URL: "git@host:other/tool"}, // new, name is taken
		}, nil
	})

	res, err := refreshMani(path, false, false, fixedFetch(nil), nil, &Config{ProjectList: configured}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A second clone of a remote, in another directory, is a project of its
	// own (as for `mani init`), unless the repo is one of a source
	got := map[string]string{}
	for _, p := range res.Added {
		got[p.Name] = p.Path
	}
	if want := map[string]string{"moved": "moved"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("added = %v; expected %v", got, want)
	}

	out := readConfig(t, path)
	if strings.Contains(out, "imported:") || strings.Contains(out, "repo-a-2") {
		t.Fatalf("projects of an imported config were added:\n%s", out)
	}
	// A project with the same name would be combined with the imported one
	if strings.Contains(out, "  tool:\n") {
		t.Fatalf("the new repo has the name of an imported project, and should not be added:\n%s", out)
	}
	if want := map[string]string{"git@host:other/tool": "the name tool is taken by git@github.com:team/tool.git"}; !reflect.DeepEqual(notAdded(res), want) {
		t.Fatalf("not added = %v; expected %v", notAdded(res), want)
	}
}

func TestRefresh_SourceSkipsProjectsOfImportedConfigs(t *testing.T) {
	// A repo of a source that is a project in an imported config isn't added,
	// and since it isn't in the refreshed config it's never stale or pruned.
	input := "sources:\n  - source: github/me\nimport:\n  - team/mani.yaml\nprojects:\n"
	path := writeConfig(t, input)
	dir := filepath.Dir(path)

	configured := []Project{
		{Name: "repo-a", Path: filepath.Join(dir, "team", "repo-a"), URL: "git@github.com:me/repo-a.git"},
		{Name: "gone", Path: filepath.Join(dir, "team", "gone"), URL: "git@github.com:me/gone.git"},
	}
	fetch := fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:me/repo-a.git"},
		{Name: "repo-b", Path: "repo-b", URL: "git@github.com:me/repo-b.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	res, err := refreshMani(path, true, false, fetch, nil, &Config{ProjectList: configured}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 1 || res.Added[0].Name != "repo-b" {
		t.Fatalf("added = %+v; expected only repo-b", res.Added)
	}
	if len(res.Removed) != 0 || len(res.Stale) != 0 {
		t.Fatalf("removed = %+v, stale = %+v; projects of imported configs must be left alone", res.Removed, res.Stale)
	}

	out := readConfig(t, path)
	if strings.Contains(out, "repo-a:") || !strings.Contains(out, "repo-b:") {
		t.Fatalf("expected repo-b only:\n%s", out)
	}
}

func TestRefresh_CreatesProjectsBlock(t *testing.T) {
	// A config without a `projects:` key (only tasks, or projects that are all
	// defined in imported configs) gets one when there is something to add.
	input := "tasks:\n  hello:\n    cmd: echo hi\n"
	path := writeConfig(t, input)

	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "repo-a", Path: "repo-a", URL: "git@github.com:me/repo-a.git"},
			{Name: "repo-b", Path: filepath.Join("libs", "repo-b")},
		}, nil
	})

	res, err := refreshMani(path, false, false, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 2 {
		t.Fatalf("added = %+v; expected both repos", res.Added)
	}

	want := input + "projects:\n  repo-a:\n    url: git@github.com:me/repo-a.git\n\n  repo-b:\n    path: libs/repo-b\n"
	if got := readConfig(t, path); got != want {
		t.Fatalf("unexpected config\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}
}

func TestUrlKey(t *testing.T) {
	same := [][]string{
		{
			"git@github.com:Acme/API.git",
			"https://github.com/acme/api.git",
			"https://github.com/acme/api",
			"https://github.com/acme/api/",
			"ssh://git@github.com/acme/api.git",
			"ssh://git@github.com:22/acme/api.git",
			"git://github.com/acme/api.git",
			"https://user:token@github.com/acme/api.git",
			"github.com:acme/api",
			"https://github.com/Acme/API.GIT",
		},
		{"git@gitlab.com:group/sub/repo.git", "https://gitlab.com/group/sub/repo"},
	}
	for _, urls := range same {
		for _, u := range urls[1:] {
			if urlKey(u) != urlKey(urls[0]) {
				t.Errorf("%q and %q are the same repository, got keys %q and %q", urls[0], u, urlKey(urls[0]), urlKey(u))
			}
		}
	}

	different := []string{
		"git@github.com:acme/api.git",
		"git@gitlab.com:acme/api.git",
		"git@github.com:acme/api-2.git",
		"git@github.com:other/api.git",
		"../local/api",
		"/srv/git/api.git",
		"file:///srv/git/api.git",
		`C:\repos\api`,
	}
	seen := map[string]string{}
	for _, u := range different {
		if other, ok := seen[urlKey(u)]; ok {
			t.Errorf("%q and %q are different repositories, both got key %q", other, u, urlKey(u))
		}
		seen[urlKey(u)] = u
	}

	// Anything that isn't a remote URL is left as it is
	for _, u := range []string{"../local/api", "/srv/git/Api.git", `C:\repos\api`} {
		if urlKey(u) != u {
			t.Errorf("urlKey(%q) = %q; expected it unchanged", u, urlKey(u))
		}
	}
}

func TestRefresh_MatchesUrlsInAnyForm(t *testing.T) {
	// Sources report ssh URLs. A project configured with the https URL of the
	// same repository is the same project: not added again, and not stale.
	input := `sources:
  - source: github/acme
projects:
  api:
    url: https://github.com/acme/api.git
  web:
    url: ssh://git@github.com/Acme/web
`
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"},
		{Name: "web", Path: "web", URL: "git@github.com:acme/web.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "api", Path: "elsewhere/api", URL: "git@github.com:acme/api.git"}}, nil
	})

	res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.Removed) != 0 || len(res.Stale) != 0 {
		t.Fatalf("added = %+v, removed = %+v, stale = %+v; expected no changes", res.Added, res.Removed, res.Stale)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("config was modified:\n%s", got)
	}
}

func TestRefresh_PruneIsScopedToHostAndOwner(t *testing.T) {
	// Only projects of the source's own host and owner can be stale. The owner
	// name appearing on another host, or elsewhere in the path, isn't enough.
	input := `sources:
  - source: github/joe
projects:
  kept:
    url: git@github.com:joe/kept.git
  gone:
    url: https://github.com/joe/gone.git
  other-host:
    url: git@gitlab.com:joe/tool.git
  other-host-https:
    url: https://codeberg.org/joe/tool.git
  owner-in-path:
    url: git@github.com:acme/joe/tool.git
  other-owner:
    url: git@github.com:joey/tool.git
  local:
    path: local
`
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "kept", Path: "kept", URL: "git@github.com:joe/kept.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 1 || res.Removed[0].Name != "gone" {
		t.Fatalf("removed = %+v; expected only gone", res.Removed)
	}

	want := strings.Replace(input, "  gone:\n    url: https://github.com/joe/gone.git\n", "", 1)
	if got := readConfig(t, path); got != want {
		t.Fatalf("unexpected config\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}
}

// filteredFetch returns all for a source that includes archived repos and
// forks and has no limit, and filtered otherwise, as the providers do.
func filteredFetch(all, filtered []Project, calls *int) fetchFunc {
	return projectsFetch(func(_ context.Context, src sources.Source) ([]Project, error) {
		*calls++
		if !src.Filtered() {
			return all, nil
		}
		return filtered, nil
	})
}

func TestRefresh_FilteredReposAreNotStale(t *testing.T) {
	// A repo that is archived, a fork, or beyond the limit is left out of the
	// listing of the source, but it still exists upstream. It is not stale,
	// and must not be pruned.
	input := `sources:
  - source: github/acme
    limit: 2
projects:
  api:
    url: git@github.com:acme/api.git
  archived:
    url: git@github.com:acme/archived.git
  beyond-limit:
    url: git@github.com:acme/beyond-limit.git
  deleted:
    url: git@github.com:acme/deleted.git
`
	path := writeConfig(t, input)

	filtered := []Project{
		{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"},
		{Name: "web", Path: "web", URL: "git@github.com:acme/web.git"},
	}
	all := append([]Project{
		{Name: "archived", Path: "archived", URL: "git@github.com:acme/archived.git"},
		{Name: "beyond-limit", Path: "beyond-limit", URL: "git@github.com:acme/beyond-limit.git"},
	}, filtered...)

	calls := 0
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	res, err := refreshMani(path, true, false, filteredFetch(all, filtered, &calls), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Removed) != 1 || res.Removed[0].Name != "deleted" {
		t.Fatalf("removed = %+v; expected only deleted", res.Removed)
	}
	if len(res.Added) != 1 || res.Added[0].Name != "web" {
		t.Fatalf("added = %+v; expected only web, the filters still apply to what is added", res.Added)
	}
	if calls != 2 {
		t.Fatalf("fetched %d times; expected the listing and one complete listing to check the stale projects", calls)
	}

	out := readConfig(t, path)
	if !strings.Contains(out, "archived:") || !strings.Contains(out, "beyond-limit:") || strings.Contains(out, "deleted:") {
		t.Fatalf("expected only deleted to be pruned:\n%s", out)
	}
}

func TestRefresh_CompleteListingIsFetchedOnce(t *testing.T) {
	// Nothing is left out of the listing of a source that includes archived
	// repos and forks and has no limit, and nothing needs to be checked when
	// no project is stale.
	for name, input := range map[string]string{
		"no filters": "sources:\n  - source: github/acme\n    exclude:\n      archived: false\nprojects:\n  gone:\n    url: git@github.com:acme/gone.git\n",
		"none stale": "sources:\n  - source: github/acme\nprojects:\n  api:\n    url: git@github.com:acme/api.git\n",
	} {
		path := writeConfig(t, input)
		listing := []Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}}

		calls := 0
		withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
		if _, err := refreshMani(path, false, true, filteredFetch(listing, listing, &calls), nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Errorf("%s: fetched %d times; expected 1", name, calls)
		}
	}
}

func TestRefresh_EmptyListingMarksNothingStale(t *testing.T) {
	// An empty listing is more likely a problem with the provider (not logged
	// in, a renamed organization) than every repository being deleted.
	input := "sources:\n  - source: github/acme\nprojects:\n  api:\n    url: git@github.com:acme/api.git\n"
	path := writeConfig(t, input)

	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	res, err := refreshMani(path, true, false, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 0 || len(res.Stale) != 0 {
		t.Fatalf("removed = %+v, stale = %+v; expected none", res.Removed, res.Stale)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("config was modified:\n%s", got)
	}
}

func TestRefresh_SourceRepoInTheDirectoryOfAProject(t *testing.T) {
	// A repo of a source that would be cloned into the directory of a project
	// is that project, also when the URLs can't be matched: an ssh host alias,
	// or a project without a URL. Adding it under another name would give two
	// projects in one directory.
	input := `sources:
  - source: github/acme
projects:
  alpha:
    url: git@gh-work:acme/alpha.git
  beta:
  renamed:
    path: gamma
`
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "alpha", Path: "alpha", URL: "git@github.com:acme/alpha.git"},
		{Name: "beta", Path: "beta", URL: "git@github.com:acme/beta.git"},
		{Name: "gamma", Path: "gamma", URL: "git@github.com:acme/gamma.git"},
		{Name: "delta", Path: "delta", URL: "git@github.com:acme/delta.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 1 || res.Added[0].Name != "delta" {
		t.Fatalf("added = %+v; expected only delta", res.Added)
	}
	if len(res.Removed) != 0 || len(res.Stale) != 0 {
		t.Fatalf("removed = %+v, stale = %+v; expected none", res.Removed, res.Stale)
	}
}

func TestRefresh_PruneFreesNameAndDirectory(t *testing.T) {
	// A project that is gone upstream is pruned, and a new repo of the source
	// with the same name takes its name and directory in the same run.
	input := `sources:
  - source: github/acme
    exclude:
      archived: false
projects:
  alpha:
    url: git@github.com:acme/alpha-old.git
  beta:
    url: git@github.com:acme/beta.git
`
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "alpha", Path: "alpha", URL: "git@github.com:acme/alpha.git"},
		{Name: "beta", Path: "beta", URL: "git@github.com:acme/beta.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 1 || res.Removed[0].URL != "git@github.com:acme/alpha-old.git" {
		t.Fatalf("removed = %+v; expected the old alpha", res.Removed)
	}
	if len(res.Added) != 1 || res.Added[0].Name != "alpha" {
		t.Fatalf("added = %+v; expected the new alpha, under its own name", res.Added)
	}

	out := readConfig(t, path)
	if strings.Contains(out, "alpha-old") || strings.Count(out, "  alpha:\n") != 1 || !strings.Contains(out, "git@github.com:acme/alpha.git") {
		t.Fatalf("expected alpha to be replaced:\n%s", out)
	}

	// Without --prune the old project stays, and keeps its directory
	path = writeConfig(t, input)
	res, err = refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.Stale) != 1 {
		t.Fatalf("added = %+v, stale = %+v; expected alpha to be stale and nothing added", res.Added, res.Stale)
	}
}

func TestRefresh_PrunedCloneIsNotDiscoveredAgain(t *testing.T) {
	// The clone of a pruned project stays on disk. Discovery must not add it
	// back: the next refresh would prune it again, and so on. It is reported,
	// as a repo that the account can't see would be missing from the listing
	// as well.
	input := `sources:
  - source: github/acme
projects:
  api:
    url: git@github.com:acme/api.git
  old:
    url: git@github.com:acme/old.git
`
	path := writeConfig(t, input)

	listing := []Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}}
	complete := append([]Project{{Name: "archived", Path: "archived", URL: "git@github.com:acme/archived.git"}}, listing...)
	calls := 0
	fetch := filteredFetch(complete, listing, &calls)
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"},
			{Name: "old", Path: "old", URL: "https://github.com/acme/old"},                // gone upstream
			{Name: "archived", Path: "archived", URL: "git@github.com:acme/archived.git"}, // left out by the source, but exists
			{Name: "mine", Path: "mine", URL: "git@github.com:me/mine.git"},               // not of the source
			{Name: "scratch", Path: "scratch"},                                            // no remote
		}, nil
	})

	added := func(res *RefreshResult) []string {
		var names []string
		for _, p := range res.Added {
			names = append(names, p.Name)
		}
		sort.Strings(names)
		return names
	}

	res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 1 || res.Removed[0].Name != "old" {
		t.Fatalf("removed = %+v; expected old", res.Removed)
	}
	if got, want := added(res), []string{"archived", "mine", "scratch"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("added = %v; expected %v", got, want)
	}
	if calls != 2 {
		t.Fatalf("fetched %d times; expected the complete listing to be fetched once", calls)
	}

	// The second run has nothing to do
	res, err = refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.Removed) != 0 || len(res.Stale) != 0 {
		t.Fatalf("second run: added = %+v, removed = %+v, stale = %+v; expected no changes", res.Added, res.Removed, res.Stale)
	}
	want := []Conflict{{
		Project:  Project{Name: "old", Path: "old", URL: "https://github.com/acme/old"},
		Source:   "github/acme",
		Reason:   "github/acme doesn't list it, and lists every repository that the account that is logged in can see",
		ClonedIn: "old",
		NameFree: true,
		Gone:     true,
	}}
	if !reflect.DeepEqual(res.GoneClones, want) {
		t.Fatalf("second run: gone clones = %+v\nwant %+v", res.GoneClones, want)
	}
}

func TestRefresh_ProjectNamesAndTagsThatNeedQuoting(t *testing.T) {
	// The name of a project comes from a directory or a repo, and may be
	// anything but a name with a quote or a bracket, or one that YAML reads as
	// another value. It has to be written so that it's read back as that name.
	path := writeConfig(t, "projects:\n  a:\n    url: x\n")

	names := []string{"yes", "we: ird", "@scope", "#archive", "&archive", "!old", "123", "2fa-tool", "plain"}
	withDiscoverLocal(t, func(string) ([]Project, error) {
		var found []Project
		for _, name := range names {
			found = append(found, Project{Name: name, Path: "dir-" + name, Tags: []string{"a]b", "c, d", "{e}", "plain"}})
		}
		return found, nil
	})

	if _, err := refreshMani(path, false, false, fixedFetch(nil), nil, nil, nil); err != nil {
		t.Fatal(err)
	}

	var config struct {
		Projects map[string]struct {
			Path string   `yaml:"path"`
			Tags []string `yaml:"tags"`
		} `yaml:"projects"`
	}
	out := readConfig(t, path)
	if err := yaml.Unmarshal([]byte(out), &config); err != nil {
		t.Fatalf("config is not valid YAML: %v\n%s", err, out)
	}
	for _, name := range names {
		project, ok := config.Projects[name]
		if !ok || project.Path != "dir-"+name {
			t.Errorf("project %q was not read back:\n%s", name, out)
			continue
		}
		if want := []string{"a]b", "c, d", "{e}", "plain"}; !reflect.DeepEqual(project.Tags, want) {
			t.Errorf("project %q: tags = %q; want %q", name, project.Tags, want)
		}
	}
	if !strings.Contains(out, "  plain:\n") || !strings.Contains(out, "  2fa-tool:\n") {
		t.Errorf("names that don't need quotes should be written without them:\n%s", out)
	}
}

func TestRefresh_PartialListingMarksNothingStale(t *testing.T) {
	// The source of a user that isn't the one logged in to the provider's CLI
	// only lists the public repos of that user. A private repo is missing from
	// it, and exists: it is not stale, and its clone is still discovered.
	input := `sources:
  - source: github/me-personal
    exclude:
      archived: false
projects:
  public:
    url: git@github.com:me-personal/public.git
  secret:
    url: git@github.com:me-personal/secret.git
    tags: [hand-written]
`
	fetch := func(partial bool) fetchFunc {
		return func(context.Context, sources.Source) (sourceRepos, error) {
			return sourceRepos{
				Projects: []Project{{Name: "public", Path: "public", URL: "git@github.com:me-personal/public.git"}},
				Partial:  partial,
			}, nil
		}
	}
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "other-secret", Path: "other-secret", URL: "git@github.com:me-personal/other-secret.git"}}, nil
	})

	path := writeConfig(t, input)
	res, err := refreshMani(path, true, false, fetch(true), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 0 || len(res.Stale) != 0 {
		t.Fatalf("removed = %+v, stale = %+v; a partial listing can't tell that a repo is gone", res.Removed, res.Stale)
	}
	// It's reported, so that it can be removed by hand if it is gone
	if len(res.Unconfirmed) != 1 || res.Unconfirmed[0].Name != "secret" {
		t.Fatalf("unconfirmed = %+v; expected secret", res.Unconfirmed)
	}
	if len(res.Added) != 1 || res.Added[0].Name != "other-secret" {
		t.Fatalf("added = %+v; expected the clone of the private repo to be discovered", res.Added)
	}
	if out := readConfig(t, path); !strings.Contains(out, "secret:\n    url: git@github.com:me-personal/secret.git\n    tags: [hand-written]") {
		t.Fatalf("the private project was changed:\n%s", out)
	}

	// The same listing from a source that lists every repo: secret is gone
	path = writeConfig(t, input)
	res, err = refreshMani(path, true, false, fetch(false), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 1 || res.Removed[0].Name != "secret" || len(res.Added) != 0 || len(res.Unconfirmed) != 0 {
		t.Fatalf("removed = %+v, added = %+v, unconfirmed = %+v; expected secret to be pruned and its sibling's clone left alone", res.Removed, res.Added, res.Unconfirmed)
	}
}

func TestRefresh_SameRepoNameInTwoSources(t *testing.T) {
	// A config has one project with a name. The first source in the config
	// keeps it. The repos of the other sources are not renamed: they are not
	// added, and are reported.
	input := "sources:\n  - source: github/org-a\n  - source: github/org-b\n  - source: github/org-c\n    path: c\nprojects:\n"
	path := writeConfig(t, input)

	fetch := projectsFetch(func(_ context.Context, src sources.Source) ([]Project, error) {
		p := Project{Name: "docs", Path: "docs", URL: "git@github.com:" + src.Name() + "/docs.git"}
		if src.Path != "" {
			p.Path = src.Path + "/docs" // as applySourcePath does
		}
		return []Project{p}, nil
	})
	// A clone on disk with that name
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "docs", Path: "vendor/docs", URL: "git@gitlab.com:x/docs.git"}}, nil
	})

	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Added) != 1 || res.Added[0].URL != "git@github.com:org-a/docs.git" || res.Added[0].Name != "docs" {
		t.Fatalf("added = %+v; expected docs of the first source", res.Added)
	}

	taken := "the name docs is taken by git@github.com:org-a/docs.git"
	want := map[string]string{
		"git@github.com:org-b/docs.git": taken,
		"git@github.com:org-c/docs.git": taken,
		"git@gitlab.com:x/docs.git":     taken,
	}
	if got := notAdded(res); !reflect.DeepEqual(got, want) {
		t.Fatalf("not added = %v\nwant        %v", got, want)
	}

	// The directory of org-b's repo is the one that org-a's is cloned into.
	// The other two have a directory of their own, and can keep it.
	for _, c := range res.NotAdded {
		source, keepPath := "", true
		switch c.Project.URL {
		case "git@github.com:org-b/docs.git":
			source, keepPath = "github/org-b", false
		case "git@github.com:org-c/docs.git":
			source = "github/org-c"
		}
		if c.Source != source || c.KeepPath != keepPath {
			t.Fatalf("conflict = %+v; expected source %q, keep path %v", c, source, keepPath)
		}
	}

	// The next refresh adds nothing, and reports them again
	before := readConfig(t, path)
	res, err = refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.NotAdded) != 3 {
		t.Fatalf("second run: added = %+v, not added = %+v", res.Added, res.NotAdded)
	}
	if got := readConfig(t, path); got != before {
		t.Fatalf("the second run changed the config:\n%s", got)
	}
}

func TestRefresh_DryRunFailsLikeTheRealRun(t *testing.T) {
	// A dry run that reports changes which the real run then refuses to write
	// is of no use.
	input := "projects: {a: {url: x}}\n"
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "repo", Path: "repo"}}, nil
	})

	for _, dryRun := range []bool{true, false} {
		path := writeConfig(t, input)
		_, err := refreshMani(path, false, dryRun, fixedFetch(nil), nil, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Errorf("dry run %t: expected an unsupported layout error, got %v", dryRun, err)
		}
		if got := readConfig(t, path); got != input {
			t.Errorf("dry run %t: the config was modified:\n%s", dryRun, got)
		}
	}
}

func TestRefresh_PartialListingStillKnowsWhatItLeavesOut(t *testing.T) {
	// An archived repo is left out of the listing, and is in the complete one:
	// it exists, also when the source can't list every repo. Only what is in
	// neither is reported, as possibly gone.
	input := `sources:
  - source: github/acme
projects:
  api:
    url: git@github.com:acme/api.git
  archived:
    url: git@github.com:acme/archived.git
  private-or-gone:
    url: git@github.com:acme/private-or-gone.git
`
	path := writeConfig(t, input)

	listing := []Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}}
	complete := append([]Project{{Name: "archived", Path: "archived", URL: "git@github.com:acme/archived.git"}}, listing...)
	fetch := func(_ context.Context, src sources.Source) (sourceRepos, error) {
		if !src.Filtered() {
			return sourceRepos{Projects: complete, Partial: true}, nil
		}
		return sourceRepos{Projects: listing, Partial: true}, nil
	}
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 0 || len(res.Stale) != 0 || len(res.Added) != 0 {
		t.Fatalf("removed = %+v, stale = %+v, added = %+v; expected none", res.Removed, res.Stale, res.Added)
	}
	if len(res.Unconfirmed) != 1 || res.Unconfirmed[0].Name != "private-or-gone" {
		t.Fatalf("unconfirmed = %+v; expected private-or-gone", res.Unconfirmed)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("config was modified:\n%s", got)
	}
}

func TestRefresh_PruneBySourceFreesDirectoryForAnotherSource(t *testing.T) {
	// The project that one source removes leaves its directory to a repo of
	// another source in the same run, whichever source comes first.
	for _, order := range [][]string{{"acme", "other"}, {"other", "acme"}} {
		input := "sources:\n  - source: github/" + order[0] + "\n    exclude:\n      archived: false\n  - source: github/" + order[1] + "\n    exclude:\n      archived: false\n" +
			"projects:\n  old:\n    url: git@github.com:acme/old.git\n  keep:\n    url: git@github.com:acme/keep.git\n"
		path := writeConfig(t, input)

		fetch := projectsFetch(func(_ context.Context, src sources.Source) ([]Project, error) {
			if src.Name() == "acme" {
				return []Project{{Name: "keep", Path: "keep", URL: "git@github.com:acme/keep.git"}}, nil
			}
			return []Project{{Name: "old", Path: "old", URL: "git@github.com:other/old.git"}}, nil
		})
		withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

		res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Removed) != 1 || res.Removed[0].URL != "git@github.com:acme/old.git" {
			t.Fatalf("%v: removed = %+v; expected the old project of acme", order, res.Removed)
		}
		if len(res.Added) != 1 || res.Added[0].URL != "git@github.com:other/old.git" || res.Added[0].Name != "old" {
			t.Fatalf("%v: added = %+v; expected old of other, in the same run", order, res.Added)
		}
	}
}

func TestRefresh_SecondCloneOfARemote(t *testing.T) {
	// Two clones of one remote are two projects, as for `mani init`. A clone of
	// a repo of a source is that repo, which the source lists in its own
	// directory: one that is a project is cloned a second time, and one that
	// is new is not added, as it would be cloned a second time.
	input := `sources:
  - source: github/acme
    path: acme
projects:
  api:
    path: acme/api
    url: git@github.com:acme/api.git
  mine:
    url: git@gitlab.com:me/mine.git
`
	path := writeConfig(t, input)

	fetch := fixedFetch([]Project{
		{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"},
		{Name: "web", Path: "acme/web", URL: "git@github.com:acme/web.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "api", Path: "api", URL: "https://github.com/acme/api.git"},   // the repo of the source, in the config
			{Name: "web", Path: "web", URL: "git@github.com:acme/web.git"},       // the repo of the source, new in this run
			{Name: "mine", Path: "mine", URL: "git@gitlab.com:me/mine.git"},      // the project
			{Name: "mine", Path: "copy/mine", URL: "git@gitlab.com:me/mine.git"}, // a second clone of it
		}, nil
	})

	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range res.Added {
		got[p.Name] = p.Path
	}
	if len(got) != 0 {
		t.Fatalf("added = %v; expected none", got)
	}

	// web is cloned in web, and would be cloned again into acme/web. The
	// second clone of mine is a project of its own, and its name is taken.
	if len(res.NotAdded) != 2 {
		t.Fatalf("not added = %+v; expected web and the second clone of mine", res.NotAdded)
	}
	if c := res.NotAdded[0]; c.Project.Name != "web" || c.ClonedIn != "web" || !c.NameFree {
		t.Fatalf("not added = %+v; expected web, cloned in web", c)
	}
	if c := res.NotAdded[1]; c.Project.Path != "copy/mine" || !c.KeepPath {
		t.Fatalf("not added = %+v; expected the second clone of mine", c)
	}
}

func TestRefresh_PruneAsksBeforeRemoving(t *testing.T) {
	// A new repo of the source has the name of a project that is gone, so the
	// answer also decides who gets the name and the directory.
	input := `sources:
  - source: github/acme
    exclude:
      archived: false
projects:
  # the old one
  alpha:
    url: git@github.com:acme/alpha-old.git
  beta:
    url: git@github.com:acme/beta.git
  legacy:
    url: git@github.com:acme/legacy.git
`
	fetch := fixedFetch([]Project{
		{Name: "alpha", Path: "alpha", URL: "git@github.com:acme/alpha.git"},
		{Name: "beta", Path: "beta", URL: "git@github.com:acme/beta.git"},
		{Name: "gamma", Path: "gamma", URL: "git@github.com:acme/gamma.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	names := func(projects []Project) string {
		var out []string
		for _, p := range projects {
			out = append(out, p.Name)
		}
		return strings.Join(out, ",")
	}

	t.Run("confirmed", func(t *testing.T) {
		path := writeConfig(t, input)
		var asked [][]Project
		res, err := refreshMani(path, true, false, fetch, nil, nil, func(gone []Project) (bool, error) {
			// Nothing is written before the answer
			if got := readConfig(t, path); got != input {
				t.Fatalf("the config was written before the prune was confirmed:\n%s", got)
			}
			asked = append(asked, gone)
			return true, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(asked) != 1 || names(asked[0]) != "alpha,legacy" {
			t.Fatalf("asked = %+v; expected one question, for alpha and legacy", asked)
		}
		if names(res.Removed) != "alpha,legacy" || len(res.Stale) != 0 {
			t.Fatalf("removed = %+v, stale = %+v", res.Removed, res.Stale)
		}
		if names(res.Added) != "alpha,gamma" {
			t.Fatalf("added = %+v; expected the new alpha under its own name, and gamma", res.Added)
		}
		out := readConfig(t, path)
		if strings.Contains(out, "alpha-old") || strings.Contains(out, "legacy") || !strings.Contains(out, "# the old one") {
			t.Fatalf("expected alpha-old and legacy to be removed, and the comment to stay:\n%s", out)
		}
	})

	t.Run("declined", func(t *testing.T) {
		path := writeConfig(t, input)
		asked := 0
		res, err := refreshMani(path, true, false, fetch, nil, nil, func([]Project) (bool, error) {
			asked++
			return false, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if asked != 1 {
			t.Fatalf("asked %d times; expected once", asked)
		}

		// The same as a refresh without prune
		want := writeConfig(t, input)
		wantRes, err := refreshMani(want, false, false, fetch, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Removed) != 0 || names(res.Stale) != "alpha,legacy" || names(res.Stale) != names(wantRes.Stale) {
			t.Fatalf("removed = %+v, stale = %+v; expected nothing removed, alpha and legacy stale", res.Removed, res.Stale)
		}
		if names(res.Added) != "gamma" || names(res.Added) != names(wantRes.Added) {
			t.Fatalf("added = %+v; expected gamma only: the old alpha keeps its name and directory", res.Added)
		}
		if got, expected := readConfig(t, path), readConfig(t, want); got != expected {
			t.Fatalf("a declined prune must write what a refresh without prune writes.\ngot:\n%s\nwant:\n%s", got, expected)
		}
	})

	t.Run("dry run never asks", func(t *testing.T) {
		path := writeConfig(t, input)
		res, err := refreshMani(path, true, true, fetch, nil, nil, func([]Project) (bool, error) {
			t.Fatal("a dry run must not ask")
			return false, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if names(res.Removed) != "alpha,legacy" {
			t.Fatalf("removed = %+v; a dry run reports what a prune would remove", res.Removed)
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("a dry run must not write:\n%s", got)
		}
	})

	t.Run("without prune never asks", func(t *testing.T) {
		path := writeConfig(t, input)
		res, err := refreshMani(path, false, false, fetch, nil, nil, func([]Project) (bool, error) {
			t.Fatal("nothing is pruned, so there is nothing to ask")
			return true, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Removed) != 0 || names(res.Stale) != "alpha,legacy" {
			t.Fatalf("removed = %+v, stale = %+v", res.Removed, res.Stale)
		}
	})
}

func TestRefresh_PruneOnlyAsksAboutWhatIsGone(t *testing.T) {
	never := func([]Project) (bool, error) {
		panic("asked to confirm a prune that removes nothing")
	}

	// Nothing is gone
	path := writeConfig(t, inputBasic)
	fetch := fixedFetch([]Project{
		{Name: "repo-a", Path: "repo-a", URL: "git@github.com:my-org/repo-a.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	if _, err := refreshMani(path, true, false, fetch, nil, nil, never); err != nil {
		t.Fatal(err)
	}

	// A listing that can't show every repo can't tell that one is gone: its
	// projects are possibly gone, never pruned, and not asked about
	input := `sources:
  - source: github/acme
    exclude:
      archived: false
projects:
  public:
    url: git@github.com:acme/public.git
  secret:
    url: git@github.com:acme/secret.git
`
	path = writeConfig(t, input)
	partial := func(context.Context, sources.Source) (sourceRepos, error) {
		return sourceRepos{
			Projects: []Project{{Name: "public", Path: "public", URL: "git@github.com:acme/public.git"}},
			Partial:  true,
		}, nil
	}
	res, err := refreshMani(path, true, false, partial, nil, nil, never)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 0 || len(res.Unconfirmed) != 1 || res.Unconfirmed[0].Name != "secret" {
		t.Fatalf("removed = %+v, unconfirmed = %+v; expected secret to be possibly gone", res.Removed, res.Unconfirmed)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("expected the config to be untouched:\n%s", got)
	}
}

func TestRefresh_PruneAsksOnceForAllSources(t *testing.T) {
	// Two sources that both own the project that is gone, and a third with a
	// project of its own: one question, with each project once.
	input := `sources:
  - source: github/acme
    exclude:
      archived: false
  - source: github/acme
    exclude:
      archived: false
  - source: github/other
    exclude:
      archived: false
projects:
  keep:
    url: git@github.com:acme/keep.git
  old:
    url: git@github.com:acme/old.git
  there:
    url: git@github.com:other/there.git
  dropped:
    url: git@github.com:other/dropped.git
`
	path := writeConfig(t, input)
	fetch := projectsFetch(func(_ context.Context, src sources.Source) ([]Project, error) {
		if src.Name() == "acme" {
			return []Project{{Name: "keep", Path: "keep", URL: "git@github.com:acme/keep.git"}}, nil
		}
		return []Project{{Name: "there", Path: "there", URL: "git@github.com:other/there.git"}}, nil
	})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	var asked [][]Project
	res, err := refreshMani(path, true, false, fetch, nil, nil, func(gone []Project) (bool, error) {
		asked = append(asked, gone)
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || len(asked[0]) != 2 || asked[0][0].Name != "old" || asked[0][1].Name != "dropped" {
		t.Fatalf("asked = %+v; expected one question, for old and dropped", asked)
	}
	if len(res.Removed) != 2 {
		t.Fatalf("removed = %+v", res.Removed)
	}
	out := readConfig(t, path)
	if strings.Contains(out, "old:") || strings.Contains(out, "dropped:") || !strings.Contains(out, "keep:") || !strings.Contains(out, "there:") {
		t.Fatalf("expected old and dropped to be removed:\n%s", out)
	}
}

func TestRefresh_PruneThatCantBeConfirmed(t *testing.T) {
	// There is no one to ask: the refresh stops, and nothing is written, also
	// not the projects that are added
	input := `sources:
  - source: github/acme
projects:
  keep:
    url: git@github.com:acme/keep.git
  old:
    url: git@github.com:acme/old.git
`
	path := writeConfig(t, input)
	fetch := fixedFetch([]Project{
		{Name: "keep", Path: "keep", URL: "git@github.com:acme/keep.git"},
		{Name: "new", Path: "new", URL: "git@github.com:acme/new.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	noTerminal := errors.New("there is no terminal to confirm on")
	var asked []string
	_, err := refreshMani(path, true, false, fetch, nil, nil, func(gone []Project) (bool, error) {
		asked = names(gone)
		return false, noTerminal
	})
	if !errors.Is(err, noTerminal) {
		t.Fatalf("err = %v, want %v", err, noTerminal)
	}
	if !reflect.DeepEqual(asked, []string{"old"}) {
		t.Fatalf("asked about %v, want [old]", asked)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("the config was modified:\n%s", got)
	}
}

func TestRefresh_DoesNotOverwriteAnEditMadeMeanwhile(t *testing.T) {
	// The config is read before the sources are fetched and the prune is
	// confirmed. What is written to it in the meantime must not be lost.
	input := `sources:
  - source: github/acme
    exclude:
      archived: false
projects:
  keep:
    url: git@github.com:acme/keep.git
  old:
    url: git@github.com:acme/old.git
`
	path := writeConfig(t, input)
	fetch := fixedFetch([]Project{{Name: "keep", Path: "keep", URL: "git@github.com:acme/keep.git"}})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	edited := input + "  mine:\n    url: git@gitlab.com:me/mine.git\n"
	_, err := refreshMani(path, true, false, fetch, nil, nil, func([]Project) (bool, error) {
		if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
		return true, nil
	})
	if err == nil || !strings.Contains(err.Error(), "was changed while it was being refreshed") {
		t.Fatalf("err = %v; expected the refresh to refuse to write", err)
	}
	if got := readConfig(t, path); got != edited {
		t.Fatalf("the edit was overwritten:\n%s", got)
	}
}

func TestRefresh_SameRepoNameInTwoSourcesAndOneIsCloned(t *testing.T) {
	// Two sources have a repo `api`, and ./api is a clone of one of them. That
	// one is the project `api`, whichever source comes first: the clone is in
	// its directory. The other one is not added.
	fetch := projectsFetch(func(_ context.Context, src sources.Source) ([]Project, error) {
		return []Project{{Name: "api", Path: "api", URL: "git@github.com:" + src.Name() + "/api.git"}}, nil
	})

	for _, cloned := range []string{"org-a", "org-b"} {
		other := map[string]string{"org-a": "org-b", "org-b": "org-a"}[cloned]
		clonedURL := "git@github.com:" + cloned + "/api.git"
		otherURL := "git@github.com:" + other + "/api.git"

		path := writeConfig(t, "sources:\n  - source: github/org-a\n  - source: github/org-b\nprojects:\n")
		withDiscoverLocal(t, func(string) ([]Project, error) {
			return []Project{{Name: "api", Path: "api", URL: clonedURL}}, nil
		})

		res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Added) != 1 || res.Added[0].Name != "api" || res.Added[0].Path != "api" || res.Added[0].URL != clonedURL {
			t.Fatalf("clone of %s: added = %+v; expected api to be the repo that is cloned", cloned, res.Added)
		}
		if len(res.NotAdded) != 1 || res.NotAdded[0].Project.URL != otherURL || res.NotAdded[0].Source != "github/"+other {
			t.Fatalf("clone of %s: not added = %+v; expected the repo of %s", cloned, res.NotAdded, other)
		}

		out := readConfig(t, path)
		if strings.Contains(out, "api-2") || strings.Count(out, "\n  api:\n") != 1 {
			t.Fatalf("clone of %s: expected one project api, and none renamed:\n%s", cloned, out)
		}
	}
}

func TestRefresh_SourceRepoWhoseDirectoryHoldsAnotherRepo(t *testing.T) {
	// The directory that a repo of the source is to be cloned into holds a
	// clone of something else. That clone is not the repo of the source, which
	// would never be cloned: the repo is not added. The clone is a project as
	// any other clone on disk.
	fakeSSHConfig(t, map[string]string{"work": "github.com"}, true)
	input := "sources:\n  - source: github/acme\nprojects:\n"
	fetch := fixedFetch([]Project{
		{Name: "alpha", Path: "alpha", URL: "git@github.com:acme/alpha.git"},
		{Name: "beta", Path: "beta", URL: "git@github.com:acme/beta.git"},
		{Name: "gamma", Path: "gamma", URL: "git@github.com:acme/gamma.git"},
		{Name: "delta", Path: "delta", URL: "git@github.com:acme/delta.git"},
		{Name: "omega", Path: "omega", URL: "git@github.com:acme/omega.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "alpha", Path: "alpha", URL: "git@github.com:me/alpha.git"},   // a fork
			{Name: "beta", Path: "beta"},                                         // no remote
			{Name: "gamma", Path: "gamma", URL: "git@work:acme/gamma.git"},       // the repo, cloned through an ssh host alias
			{Name: "delta", Path: "delta", URL: "https://github.com/acme/delta"}, // the repo, cloned over https
			{Name: "omega", Path: "omega", URL: "git@github.com:acme/delta.git"}, // another repo of the source
		}, nil
	})

	added := func(res *RefreshResult) map[string]string {
		got := map[string]string{}
		for _, p := range res.Added {
			got[p.Name] = p.URL + " in " + p.Path
		}
		return got
	}
	want := map[string]string{
		"alpha": "git@github.com:me/alpha.git in alpha",
		"beta":  " in beta",
		"gamma": "git@github.com:acme/gamma.git in gamma",
		"delta": "git@github.com:acme/delta.git in delta",
	}
	// The clone in omega is delta, which is a project already. It is not added
	// again, and omega is not cloned into its directory.
	wantNotAdded := map[string]string{
		"git@github.com:acme/alpha.git": "the directory alpha holds a clone of git@github.com:me/alpha.git",
		"git@github.com:acme/beta.git":  "the directory beta holds a repository without a remote",
		"git@github.com:acme/omega.git": "the directory omega holds a clone of git@github.com:acme/delta.git",
	}

	// A dry run reports what the run does
	path := writeConfig(t, input)
	res, err := refreshMani(path, false, true, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := added(res); !reflect.DeepEqual(got, want) {
		t.Fatalf("dry run: added = %v\nwant           %v", got, want)
	}
	if got := notAdded(res); !reflect.DeepEqual(got, wantNotAdded) {
		t.Fatalf("dry run: not added = %v\nwant               %v", got, wantNotAdded)
	}

	res, err = refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := added(res); !reflect.DeepEqual(got, want) {
		t.Fatalf("added = %v\nwant    %v", got, want)
	}
	if got := notAdded(res); !reflect.DeepEqual(got, wantNotAdded) {
		t.Fatalf("not added = %v\nwant        %v", got, wantNotAdded)
	}
	if out := readConfig(t, path); strings.Contains(out, "-2:") {
		t.Fatalf("a repo was renamed:\n%s", out)
	}

	// The next refresh has nothing to do, with or without prune. The clones
	// are projects now: alpha has the name of the repo of the source, and a
	// project without a URL in the directory of a repo is that repo.
	wantNotAdded = map[string]string{
		"git@github.com:acme/alpha.git": "the name alpha is taken by git@github.com:me/alpha.git",
		"git@github.com:acme/omega.git": "the directory omega holds a clone of git@github.com:acme/delta.git",
	}
	before := readConfig(t, path)
	for _, prune := range []bool{false, true} {
		res, err = refreshMani(path, prune, false, fetch, nil, nil, func([]Project) (bool, error) {
			t.Fatal("nothing is gone")
			return false, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Added) != 0 || len(res.Removed) != 0 || len(res.Stale) != 0 || len(res.Unconfirmed) != 0 {
			t.Fatalf("second run (prune %v): %+v; expected nothing to do", prune, res)
		}
		if got := notAdded(res); !reflect.DeepEqual(got, wantNotAdded) {
			t.Fatalf("second run (prune %v): not added = %v\nwant %v", prune, got, wantNotAdded)
		}
	}
	if got := readConfig(t, path); got != before {
		t.Fatalf("the second run changed the config:\n%s", got)
	}
}

func TestSameRepository(t *testing.T) {
	// ssh connects to github.com for the aliases work and github.com-work, and
	// the listing of gitea.example.com shows that it is reached on
	// ssh.gitea.example.com over ssh
	fakeSSHConfig(t, map[string]string{"work": "github.com", "github.com-work": "github.com", "github-443": "ssh.github.com"}, true)
	resetInstancePaths()
	t.Cleanup(resetInstancePaths)
	learnInstances(sourceRepos{SSHHosts: map[string]string{"ssh.gitea.example.com": "gitea.example.com"}})

	cases := []struct {
		a, b string
		want bool
		// what it is when ssh can't tell what a host is, if that is another
		// answer: two hosts that sources list from are two instances, and any
		// other host may be an alias of the one of the source
		withoutSSH *bool
	}{
		{"git@github.com:acme/api.git", "git@github.com:acme/api.git", true, nil},
		{"git@github.com:acme/api.git", "https://github.com/Acme/API", true, nil},
		{"git@github.com:me/api.git", "git@github.com:acme/api.git", false, nil},
		{"git@github.com:acme/api-2.git", "git@github.com:acme/api.git", false, nil},
		{"", "git@github.com:acme/api.git", false, nil},
		{"", "", false, nil},
		{"/srv/git/api", "/srv/git/api", true, nil},
		{"/srv/git/api", "git@github.com:acme/api.git", false, nil},
		{"git@github.com:acme/api.git", "git@codeberg.org:acme/api.git", false, nil},
		{"https://github.com/acme/api", "https://codeberg.org/acme/api.git", false, nil},
		{"git@gitlab.com:acme/api.git", "git@github.com:acme/api.git", false, nil},

		// ssh host aliases of github.com
		{"git@work:acme/api.git", "git@github.com:acme/api.git", true, nil},
		{"git@github.com-work:acme/api.git", "git@github.com:acme/api.git", true, nil},
		{"ssh://git@work/acme/api.git", "https://github.com/acme/api", true, nil},
		{"git@work:acme/api.git", "https://git.example.com/acme/api", false, ptrTrue},
		// The ssh host of an instance
		{"git@ssh.gitea.example.com:acme/api.git", "https://gitea.example.com/acme/api", true, nil},
		// The ssh endpoints of public hosts on port 443, and an alias of one
		{"ssh://git@ssh.github.com:443/acme/api.git", "git@github.com:acme/api.git", true, nil},
		{"ssh://git@altssh.gitlab.com:443/acme/api.git", "https://gitlab.com/acme/api", true, nil},
		{"ssh://git@altssh.bitbucket.org:443/acme/api.git", "git@bitbucket.org:acme/api.git", true, nil},
		{"git@github-443:acme/api.git", "https://github.com/acme/api", true, nil},
		{"ssh://git@ssh.github.com:443/acme/api.git", "git@gitlab.com:acme/api.git", false, nil},

		// The ssh and https URLs of an Azure DevOps repository, also on the
		// legacy visualstudio.com hosts
		{"git@ssh.dev.azure.com:v3/acme/main/repo.git", "https://dev.azure.com/acme/main/_git/repo", true, nil},
		{"git@ssh.dev.azure.com:v3/acme/main/repo.git", "https://acme@dev.azure.com/acme/main/_git/repo", true, nil},
		{"git@ssh.dev.azure.com:v3/acme/main/a", "https://dev.azure.com/acme/main/_git/b", false, nil},
		{"git@ssh.dev.azure.com:v3/acme/main/repo", "https://dev.azure.com/acme/other/_git/repo", false, nil},
		{"git@ssh.dev.azure.com:v3/acme/my%20project/repo", "https://dev.azure.com/acme/my%20project/_git/repo", true, nil},
		{"git@ssh.dev.azure.com:v3/acme/repo/repo", "https://dev.azure.com/acme/_git/repo", true, nil},
		{"acme@vs-ssh.visualstudio.com:v3/acme/main/repo", "https://dev.azure.com/acme/main/_git/repo", true, nil},
		{"git@ssh.dev.azure.com:v3/acme/main/repo", "https://acme.visualstudio.com/main/_git/repo", true, nil},
		{"git@ssh.dev.azure.com:v3/acme/main/repo", "https://acme.visualstudio.com/DefaultCollection/main/_git/repo", true, nil},
		{"git@ssh.dev.azure.com:v3/acme/repo/repo", "https://acme.visualstudio.com/_git/repo", true, nil},
		{"git@ssh.dev.azure.com:v3/acme/main/repo", "https://other.visualstudio.com/main/_git/repo", false, nil},

		// A host that is no alias: another instance
		{"git@gitlab.example.com:acme/api.git", "git@github.com:acme/api.git", false, ptrTrue},
		// The host of an https URL is never an alias, also not without ssh
		{"https://gitlab.example.com/acme/api", "git@github.com:acme/api.git", false, nil},
		{"https://work/acme/api", "git@github.com:acme/api.git", false, nil},
		{"https://git.internal.example/acme/api.git", "https://github.com/acme/api", false, nil},
		{"ssh://git@work/acme/api.git", "https://git.internal.example/acme/api", false, ptrTrue},
	}
	hosts := map[string]bool{"github.com": true, "codeberg.org": true, "gitea.example.com": true, "dev.azure.com": true}
	known := func(host string) bool { return hosts[host] }
	for _, c := range cases {
		if got := sameRepository(c.a, c.b, known); got != c.want {
			t.Errorf("sameRepository(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}

	fakeSSHConfig(t, nil, false)
	for _, c := range cases {
		want := c.want
		if c.withoutSSH != nil {
			want = *c.withoutSSH
		}
		if got := sameRepository(c.a, c.b, known); got != want {
			t.Errorf("without ssh: sameRepository(%q, %q) = %v, want %v", c.a, c.b, got, want)
		}
	}
}

func TestParseSSHConfigHostName(t *testing.T) {
	// The output of `ssh -G`
	out := "user git\nhostname GitHub.com\nport 22\naddressfamily any\n"
	if name, ok := parseSSHConfigHostName(out); name != "github.com" || !ok {
		t.Errorf("parseSSHConfigHostName = %q, %v; want github.com", name, ok)
	}
	if name, ok := parseSSHConfigHostName("user git\nhostnamex y\nport 22\n"); ok {
		t.Errorf("parseSSHConfigHostName without a hostname line = %q, %v", name, ok)
	}
}

func TestNormalizeADO(t *testing.T) {
	tests := []struct {
		host, repo string
		wantHost   string
		wantRepo   string
	}{
		{"ssh.dev.azure.com", "v3/acme/main/repo", "dev.azure.com", "acme/main/repo"},
		{"ssh.dev.azure.com", "v3/acme/my%20project/repo", "dev.azure.com", "acme/my project/repo"},
		{"vs-ssh.visualstudio.com", "v3/acme/main/repo", "dev.azure.com", "acme/main/repo"},
		{"dev.azure.com", "acme/main/_git/repo", "dev.azure.com", "acme/main/repo"},
		{"dev.azure.com", "acme/_git/repo", "dev.azure.com", "acme/repo/repo"},
		{"dev.azure.com", "acme/main/repo", "dev.azure.com", "acme/main/repo"},
		{"acme.visualstudio.com", "main/_git/repo", "dev.azure.com", "acme/main/repo"},
		{"acme.visualstudio.com", "defaultcollection/main/_git/repo", "dev.azure.com", "acme/main/repo"},
		{"acme.visualstudio.com", "_git/repo", "dev.azure.com", "acme/repo/repo"},
		// Other hosts are left as they are
		{"github.com", "acme/repo", "github.com", "acme/repo"},
		{"gitlab.com", "acme/backend/api", "gitlab.com", "acme/backend/api"},
	}
	for _, tt := range tests {
		gotHost, gotRepo := normalizeADO(tt.host, tt.repo)
		if gotHost != tt.wantHost || gotRepo != tt.wantRepo {
			t.Errorf("normalizeADO(%q, %q) = %q, %q; want %q, %q",
				tt.host, tt.repo, gotHost, gotRepo, tt.wantHost, tt.wantRepo)
		}
	}
}

var ptrTrue = func() *bool { b := true; return &b }()

func TestSSHHostName(t *testing.T) {
	// ssh is asked once for a host, and never for what isn't a host name
	var asked []string
	prev := lookupSSHHostName
	resetSSHHostNames()
	lookupSSHHostName = func(host string) (string, bool) {
		asked = append(asked, host)
		return "github.com", true
	}
	t.Cleanup(func() {
		lookupSSHHostName = prev
		resetSSHHostNames()
	})

	for _, host := range []string{"work", "work", "-oproxycommand=x", "a b", ".work"} {
		sshHostName(host)
	}
	if !reflect.DeepEqual(asked, []string{"work"}) {
		t.Errorf("ssh is asked for %q, want [work]", asked)
	}
	if name, ok := sshHostName("-oproxycommand=x"); name != "-oproxycommand=x" || !ok {
		t.Errorf("sshHostName(-oproxycommand=x) = %q, %v", name, ok)
	}
}

func TestRefresh_Exclude(t *testing.T) {
	// What a source excludes is never added: by name, by glob pattern, or by a
	// topic of the repo. A project that is there already is kept. Archived
	// repos are left out by default, and forks are added.
	input := `sources:
  - source: github/acme
    exclude:
      repos: [Sandbox, "legacy-*"]
      topics: [Deprecated]
projects:
  legacy-app:
    url: git@github.com:acme/legacy-app.git
`
	path := writeConfig(t, input)

	repo := func(name string, tags ...string) Project {
		return Project{Name: name, Path: name, URL: "git@github.com:acme/" + name + ".git", Tags: tags}
	}
	fetch := excludingFetch([]Project{
		repo("api", "public"),
		repo("sandbox", "public"),           // by name, whatever its case
		repo("legacy-app", "public"),        // a project already
		repo("legacy-web", "public"),        // by pattern
		repo("old", "archived", "public"),   // archived
		repo("theirs", "fork", "public"),    // a fork, which is added
		repo("v1", "public", "deprecated"),  // by a topic, whatever its case
		repo("sandbox-tools", "deprecates"), // neither
	})
	// Clones of repos that are left out: one that is listed, and one that is
	// not. And a repo of someone else with an excluded name.
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "old", Path: "old", URL: "git@github.com:acme/old.git"},
			{Name: "legacy-cli", Path: "legacy-cli", URL: "https://github.com/acme/legacy-cli"},
			{Name: "sandbox", Path: "mine/sandbox", URL: "git@github.com:me/sandbox.git"},
		}, nil
	})

	for _, prune := range []bool{false, true} {
		res, err := refreshMani(path, prune, true, fetch, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		got := map[string]string{}
		for _, p := range res.Added {
			got[p.Name] = p.Path
		}
		want := map[string]string{"api": "api", "theirs": "theirs", "sandbox-tools": "sandbox-tools", "sandbox": "mine/sandbox"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("prune %v: added = %v\nwant    %v", prune, got, want)
		}

		// The project that is excluded exists upstream: it is not stale
		if len(res.Removed) != 0 || len(res.Stale) != 0 || len(res.Unconfirmed) != 0 || len(res.NotAdded) != 0 {
			t.Fatalf("prune %v: %+v; expected only additions", prune, res)
		}
	}
}

func TestRefresh_ExcludeEndsAConflict(t *testing.T) {
	// A repo that is not added because its name is in use is reported on every
	// refresh, until it is excluded.
	projects := "projects:\n  api:\n    url: git@gitlab.com:me/api.git\n"
	fetch := excludingFetch([]Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}})

	path := writeConfig(t, "sources:\n  - source: github/acme\n"+projects)
	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NotAdded) != 1 || len(res.Added) != 0 {
		t.Fatalf("added = %+v, not added = %+v; expected a conflict", res.Added, res.NotAdded)
	}

	path = writeConfig(t, "sources:\n  - source: github/acme\n    exclude:\n      repos: [api]\n"+projects)
	res, err = refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NotAdded) != 0 || len(res.Added) != 0 {
		t.Fatalf("added = %+v, not added = %+v; expected nothing", res.Added, res.NotAdded)
	}
}

func TestRefresh_ExcludeThatCantBeUsed(t *testing.T) {
	for body, want := range map[string]string{
		"exclude:\n      repos: [\"[a\"]":       `exclude.repos has "[a", which is not a valid pattern`,
		"exclude:\n      repos: [\"\"]":         "an entry of exclude.repos is empty",
		"exclude:\n      topics: [\" \"]":       "an entry of exclude.topics is empty",
		"exclude: [api]":                        "line 3: exclude is not a mapping: it takes `archived` and `forks`, each true or false, and `repos` and `topics`, each a list",
		"exclude: api":                          "line 3: exclude is not a mapping",
		"exclude:\n      repos: api":            "line 4: exclude.repos is not a list of strings",
		"exclude:\n      topics:\n        a: b": "line 5: exclude.topics is not a list of strings",
		"exclude:\n      tags: [deprecated]":    "line 4: exclude has no `tags`: it takes `archived` and `forks`",
		"exclude:\n      archived: [a]":         "line 4: exclude.archived is not true or false",
		"exclude:\n      forks: maybe":          "line 4: exclude.forks is not true or false",
		"exclude:\n      archived:":             "line 4: exclude.archived has no value: it takes true or false",
		"exclude:\n      archived: ~":           "line 4: exclude.archived has no value",
		"exclude:\n      forks: null":           "line 4: exclude.forks has no value",
		"exclude:\n      fork: true":            "line 4: exclude has no `fork`",

		// What a source doesn't have, also what goes under exclude
		"archived: true": "line 3: a source has no `archived`: archived repos are left out with `exclude: archived:`, which is true unless it is set to false",
		"fork: false":    "line 3: a source has no `fork`: forks are left out with `exclude: forks: true`",
		"no_tag: true":   "line 3: a source has no `no_tag`: it takes `source`, `host`, `path`, `limit`, `protocol`, `tags_from`, `fetch_desc` and `exclude`",
		"no_tags: true":  "line 3: a source has no `no_tags`: the tags that its projects get are listed in `tags_from`",

		// Which tags the projects get
		"tags_from: [visibility, topic]": `source github/acme: tags_from has "topic", which is not a kind of tag: it takes archived, fork, visibility and topics`,
		"tags_from: topics":              "line 3: tags_from is not a list: it takes archived, fork, visibility and topics, or [] for no tags",
		"tags_from:":                     "line 3: tags_from is not a list",

		// Whether the projects get the description
		"fetch_desc: maybe": "line 3: fetch_desc takes true or false",
		"fetch_desc:":       "line 3: fetch_desc takes true or false",

		// Which URL the projects get
		"protocol: git": `source github/acme: protocol is "git": it takes ssh or https`,
		"protocol: SSH": `source github/acme: protocol is "SSH": it takes ssh or https`,
		"protocol:":     "line 3: protocol has no value: it takes ssh or https",
		`protocol: ""`:  "line 3: protocol has no value: it takes ssh or https",
	} {
		path := writeConfig(t, "sources:\n  - source: github/acme\n    "+body+"\nprojects:\n")
		before := readConfig(t, path)

		_, err := refreshMani(path, false, false, fixedFetch(nil), nil, nil, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: err = %v; expected %q", body, err, want)
		}
		if readConfig(t, path) != before {
			t.Fatalf("%q: the config was changed", body)
		}
	}

	// A source whose name is not one that the provider allows is not fetched
	path := writeConfig(t, "sources:\n  - source: \"github/acme #x\"\nprojects:\n")
	_, err := refreshMani(path, false, false, func(context.Context, sources.Source) (sourceRepos, error) {
		t.Fatal("the source was fetched")
		return sourceRepos{}, nil
	}, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), `invalid source "github/acme #x": "acme #x" is not a user or organization name`) {
		t.Fatalf("err = %v; expected the source to be invalid", err)
	}
}

func TestRefresh_PruneLeavesTheCloneOfAProjectInItsDirectory(t *testing.T) {
	// old-api is gone upstream and pruned, and its clone stays in api/. The
	// repo api of the source is not added into it: it would never be cloned.
	input := "sources:\n  - source: github/me\n    exclude:\n      archived: false\nprojects:\n  old-api:\n    path: api\n    url: git@github.com:me/old-api.git\n"
	path := writeConfig(t, input)
	fetch := fixedFetch([]Project{{Name: "api", Path: "api", URL: "git@github.com:me/api.git"}})
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "api", Path: "api", URL: "git@github.com:me/old-api.git"}}, nil
	})

	res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 1 || res.Removed[0].Name != "old-api" || len(res.Added) != 0 {
		t.Fatalf("removed = %+v, added = %+v; expected old-api to be removed, and nothing added", res.Removed, res.Added)
	}
	if got := notAdded(res)["git@github.com:me/api.git"]; got != "the directory api holds a clone of git@github.com:me/old-api.git" {
		t.Fatalf("not added = %+v; expected api, for the clone in its directory", res.NotAdded)
	}
	if out := readConfig(t, path); strings.Contains(out, "api:") {
		t.Fatalf("expected no project in api/:\n%s", out)
	}
}

func TestRefresh_PruneRemovesEveryProjectOfARepoThatIsGone(t *testing.T) {
	// Two projects with the URL of one repo, in two forms. When the repo is
	// gone, both are.
	input := `sources:
  - source: github/acme
    exclude:
      archived: false
projects:
  api:
    url: git@github.com:acme/api.git
  old-a:
    url: git@github.com:acme/old.git
  old-b:
    path: copy/old
    url: https://github.com/acme/old
`
	fetch := fixedFetch([]Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	names := func(projects []Project) []string {
		var out []string
		for _, p := range projects {
			out = append(out, p.Name)
		}
		return out
	}

	path := writeConfig(t, input)
	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Stale); !reflect.DeepEqual(got, []string{"old-a", "old-b"}) {
		t.Fatalf("stale = %v; expected both projects of the repo", got)
	}

	var asked []string
	res, err = refreshMani(path, true, false, fetch, nil, nil, func(gone []Project) (bool, error) {
		asked = names(gone)
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(asked, []string{"old-a", "old-b"}) || !reflect.DeepEqual(names(res.Removed), asked) {
		t.Fatalf("asked about %v, removed %v; expected both projects of the repo", asked, names(res.Removed))
	}
	if out := readConfig(t, path); strings.Contains(out, "old") || !strings.Contains(out, "  api:\n") {
		t.Fatalf("expected both projects to be removed, and nothing else:\n%s", out)
	}
}

func TestRefresh_CompleteListingThatIsPartial(t *testing.T) {
	// The listing leaves out archived repos, so a project that is missing from
	// it is looked up in the complete listing. When that one can't show every
	// repo (the first one could), the project is not known to be gone.
	input := "sources:\n  - source: github/me\nprojects:\n  api:\n    url: git@github.com:me/api.git\n  secret:\n    url: git@github.com:me/secret.git\n"
	path := writeConfig(t, input)

	listed := []Project{{Name: "api", Path: "api", URL: "git@github.com:me/api.git"}}
	fetch := func(_ context.Context, src sources.Source) (sourceRepos, error) {
		// The complete listing is the one that includes archived repos
		return sourceRepos{Projects: listed, Partial: src.IncludesArchived()}, nil
	}
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })

	res, err := refreshMani(path, true, false, fetch, nil, nil, func([]Project) (bool, error) {
		t.Fatal("nothing is known to be gone")
		return false, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 0 || len(res.Stale) != 0 {
		t.Fatalf("removed = %+v, stale = %+v; expected neither", res.Removed, res.Stale)
	}
	if len(res.Unconfirmed) != 1 || res.Unconfirmed[0].Name != "secret" {
		t.Fatalf("unconfirmed = %+v; expected secret", res.Unconfirmed)
	}
	if readConfig(t, path) != input {
		t.Fatal("the config was changed")
	}
}

func TestRefresh_ClonesOfReposThatTheSourceLeavesOut(t *testing.T) {
	// A clone on disk of a repo that the source leaves out is not added: an
	// archived repo, unless the source includes them, a fork, when it doesn't,
	// or a repo that it excludes. The listing doesn't have them: what they are
	// is known from the complete listing. A repo beyond the limit of the source
	// is not left out, only not listed.
	all := []Project{
		{Name: "api", Path: "api", URL: "git@github.com:acme/api.git", Tags: []string{"public"}},
		{Name: "old", Path: "old", URL: "git@github.com:acme/old.git", Tags: []string{"archived", "public"}},
		{Name: "theirs", Path: "theirs", URL: "git@github.com:acme/theirs.git", Tags: []string{"fork", "public"}},
		{Name: "late", Path: "late", URL: "git@github.com:acme/late.git", Tags: []string{"public", "deprecated"}},
		{Name: "later", Path: "later", URL: "git@github.com:acme/later.git", Tags: []string{"public"}},
	}
	fetch := func(_ context.Context, src sources.Source) (sourceRepos, error) {
		var listed sourceRepos
		for _, p := range all {
			if !src.IncludesArchived() && slices.Contains(p.Tags, "archived") || !src.IncludesForks() && slices.Contains(p.Tags, "fork") {
				continue
			}
			if src.Limit > 0 && len(listed.Projects) == src.Limit {
				break
			}
			listRepo(&listed, src, p)
		}
		return listed, nil
	}
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "old", Path: "old", URL: "git@github.com:acme/old.git"},
			{Name: "theirs", Path: "theirs", URL: "https://github.com/acme/theirs"},
			{Name: "late", Path: "late", URL: "git@github.com:acme/late.git"},
			{Name: "later", Path: "later", URL: "git@github.com:acme/later.git"},
		}, nil
	})

	for _, tt := range []struct {
		exclude string
		want    []string
	}{
		// Archived repos are left out by default, forks are added
		{"", []string{"api", "theirs", "later"}},
		{"      archived: true\n      forks: false\n", []string{"api", "theirs", "later"}},
		{"      forks: true\n", []string{"api", "later"}},
		{"      archived: false\n      forks: true\n", []string{"api", "old", "later"}},
		{"      archived: false\n", []string{"api", "old", "theirs", "later"}},
	} {
		path := writeConfig(t, "sources:\n  - source: github/acme\n    limit: 1\n    exclude:\n"+tt.exclude+"      topics: [deprecated]\nprojects:\n")
		res, err := refreshMani(path, false, true, fetch, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		var got []string
		for _, p := range res.Added {
			got = append(got, p.Name)
		}
		if !reflect.DeepEqual(got, tt.want) || len(res.NotAdded) != 0 {
			t.Errorf("%q: added = %v, not added = %+v; want %v", tt.exclude, got, res.NotAdded, tt.want)
		}
	}
}

func TestRefresh_ClonesOfASourceThatListsNoRepos(t *testing.T) {
	// Every repo of the source is archived, and archived repos are left out:
	// its listing is empty, and doesn't tell the host of the source. That is
	// known from the complete listing, which is fetched once. A clone of an
	// archived repo is left out, and a clone of a repo that is gone is not
	// added back. A clone of a repo of another owner is added.
	archived := []Project{
		{Name: "old", Path: "old", URL: "git@github.com:acme/old.git", Tags: []string{"archived"}},
		{Name: "older", Path: "older", URL: "git@github.com:acme/older.git", Tags: []string{"archived"}},
	}
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "old", Path: "old", URL: "git@github.com:acme/old.git"},
			{Name: "older", Path: "older", URL: "https://github.com/acme/older"},
			{Name: "gone", Path: "gone", URL: "git@github.com:acme/gone.git"},
			{Name: "theirs", Path: "theirs", URL: "git@github.com:other/theirs.git"},
		}, nil
	})

	for _, tt := range []struct {
		upstream []Project
		want     []string
	}{
		{archived, []string{"theirs"}},
		// A source without repos doesn't know its host: nothing on disk is
		// known to be one of its repos
		{nil, []string{"old", "older", "gone", "theirs"}},
	} {
		calls := 0
		fetch := func(_ context.Context, src sources.Source) (sourceRepos, error) {
			calls++
			var listed sourceRepos
			for _, p := range tt.upstream {
				if src.IncludesArchived() {
					listRepo(&listed, src, p)
				}
			}
			return listed, nil
		}

		path := writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n  api:\n    url: git@github.com:acme/api.git\n")
		res, err := refreshMani(path, false, true, fetch, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := names(res.Added); !reflect.DeepEqual(got, tt.want) || len(res.NotAdded) != 0 {
			t.Errorf("added = %v, not added = %+v; want %v", got, res.NotAdded, tt.want)
		}
		// The listing, and the complete listing once
		if calls != 2 {
			t.Errorf("the source was listed %d times, want 2", calls)
		}
		// An empty listing tells nothing about what is gone
		if len(res.Stale) != 0 || len(res.Unconfirmed) != 0 {
			t.Errorf("stale = %v, unconfirmed = %v; want none", res.Stale, res.Unconfirmed)
		}
	}
}

func TestRefresh_CloneInADirectoryWithAQuoteOrABracket(t *testing.T) {
	// The name of a clone is the name of its directory, and a project name
	// can't have a quote or a bracket: the clone is reported, not renamed
	path := writeConfig(t, "projects:\n  api:\n    url: git@github.com:me/api.git\n")
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "api", Path: "api", URL: "git@github.com:me/api.git"},
			{Name: "joe's-tools", Path: "joe's-tools", URL: "git@github.com:joe/tools.git"},
			{Name: "web", Path: "web", URL: "git@github.com:me/web.git"},
		}, nil
	})

	res, err := refreshMani(path, false, false, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"web"}) {
		t.Fatalf("added = %v, want [web]", got)
	}
	want := "the name joe's-tools has a `'`, and a project name can't have a quote or a bracket"
	if len(res.NotAdded) != 1 || res.NotAdded[0].Reason != want || !res.NotAdded[0].KeepPath {
		t.Fatalf("not added = %+v, want one with %q", res.NotAdded, want)
	}

	// It can be added under another name, in its directory, and the config can
	// be edited after that
	if err := AddProject(path, Project{Name: "joes-tools", Path: "joe's-tools", URL: "git@github.com:joe/tools.git"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := RemoveProject(path, "web"); err != nil {
		t.Fatal(err)
	}
}

func TestRefresh_RepoWithANameThatYAMLReadsAsAnotherValue(t *testing.T) {
	// A repo of a source, and a clone: they are reported, not renamed
	path := writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n")
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "True", Path: "True", URL: "git@github.com:joe/true.git"}}, nil
	})
	listed := []Project{
		{Name: "1.0", Path: "1.0", URL: "git@github.com:acme/1.0.git"},
		{Name: "web", Path: "web", URL: "git@github.com:acme/web.git"},
	}

	res, err := refreshMani(path, false, false, fixedFetch(listed), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"web"}) {
		t.Fatalf("added = %v, want [web]", got)
	}
	var reasons []string
	for _, c := range res.NotAdded {
		if !c.KeepPath {
			t.Errorf("conflict = %+v, want one that keeps its path", c)
		}
		reasons = append(reasons, c.Reason)
	}
	want := []string{
		"the name 1.0 is read by YAML as the number 1, and a project name must be read as itself",
		"the name True is read by YAML as the boolean true, and a project name must be read as itself",
	}
	if !reflect.DeepEqual(reasons, want) {
		t.Fatalf("reasons = %q, want %q", reasons, want)
	}
}

func TestRefresh_ConfigWithAProjectNameThatYAMLReadsAsAnotherValue(t *testing.T) {
	// The config can't be edited: that is said before the sources are fetched
	input := "sources:\n  - source: github/acme\nprojects:\n  True:\n    url: git@github.com:acme/true.git\n"
	path := writeConfig(t, input)
	fetch := func(context.Context, sources.Source) (sourceRepos, error) {
		t.Fatal("the source is fetched")
		return sourceRepos{}, nil
	}

	_, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if want := "invalid project name `True`: YAML reads it as the boolean true"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want one containing %q", err, want)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("the config was modified: %q", got)
	}
}

func TestRefresh_AutoDiscovery(t *testing.T) {
	// auto_discovery is true or false. Anything else is an error, also when
	// --auto-discovery is given: a typo would add the clones that were to be
	// kept out.
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "web", Path: "web", URL: "git@github.com:me/web.git"}}, nil
	})
	on := true

	for _, tt := range []struct {
		value string
		added []string
		err   string
	}{
		{"true", []string{"web"}, ""},
		{"false", []string{}, ""},
		{"fasle", nil, "line 3: auto_discovery is not true or false"},
		{`"false"`, nil, "line 3: auto_discovery is not true or false"},
		{"[false]", nil, "line 3: auto_discovery is not true or false"},
		{"", nil, "line 3: auto_discovery has no value: it takes true or false"},
	} {
		path := writeConfig(t, "sources:\n  - source: github/me\nauto_discovery: "+tt.value+"\nprojects:\n")
		res, err := refreshMani(path, false, true, fixedFetch(nil), nil, nil, nil)
		if tt.err != "" {
			if want := path + ": " + tt.err; err == nil || err.Error() != want {
				t.Errorf("%q: err = %v, want %q", tt.value, err, want)
			}
			if _, err := refreshMani(path, false, true, fixedFetch(nil), &on, nil, nil); err == nil {
				t.Errorf("%q: no error with --auto-discovery", tt.value)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q: %v", tt.value, err)
		}
		if got := names(res.Added); !reflect.DeepEqual(got, tt.added) {
			t.Errorf("%q: added = %v, want %v", tt.value, got, tt.added)
		}
	}
}

func TestRefresh_ProjectsOfAnotherProtocol(t *testing.T) {
	// A source that lists https URLs, for projects that have ssh URLs: they
	// are the same repos. Nothing is added, and nothing is stale.
	input := "sources:\n  - source: github/acme\n    protocol: https\nprojects:\n  api:\n    url: git@github.com:acme/api.git\n  web:\n    url: ssh://git@github.com/acme/web.git\n"
	path := writeConfig(t, input)
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}}, nil
	})
	fetch := fixedFetch([]Project{
		{Name: "api", Path: "api", URL: "https://github.com/acme/api.git"},
		{Name: "web", Path: "web", URL: "https://github.com/acme/web.git"},
		{Name: "new", Path: "new", URL: "https://github.com/acme/new.git"},
	})

	res, err := refreshMani(path, true, true, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"new"}) || len(res.Removed) != 0 || len(res.Stale) != 0 || len(res.NotAdded) != 0 {
		t.Fatalf("added = %v, removed = %v, stale = %v, not added = %+v", got, res.Removed, res.Stale, res.NotAdded)
	}
	if res.Added[0].URL != "https://github.com/acme/new.git" {
		t.Fatalf("url = %q", res.Added[0].URL)
	}
}

func TestRefresh_SSHHostThatIsNotTheWebHost(t *testing.T) {
	// An instance can have another host for ssh (gt's ssh_host) than for
	// https: the projects with ssh URLs are still the repos of the source, by
	// their owner and name, and are neither added again nor stale
	input := "sources:\n  - source: gitea/acme\n    protocol: https\nprojects:\n  api:\n    url: git@ssh.gitea.example.com:acme/api.git\n"
	path := writeConfig(t, input)
	off := false
	// The listing has the ssh URLs of the repos as well
	fetch := func(context.Context, sources.Source) (sourceRepos, error) {
		return sourceRepos{
			Projects: []Project{{Name: "api", Path: "api", URL: "https://gitea.example.com/acme/api.git"}},
			SSHHosts: map[string]string{"ssh.gitea.example.com": "gitea.example.com"},
		}, nil
	}

	res, err := refreshMani(path, true, true, fetch, &off, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.Removed) != 0 || len(res.Stale) != 0 || len(res.Unconfirmed) != 0 || len(res.NotAdded) != 0 {
		t.Fatalf("added = %v, removed = %v, stale = %v, unconfirmed = %v, not added = %+v", res.Added, res.Removed, res.Stale, res.Unconfirmed, res.NotAdded)
	}
}

// gitIn runs git in dir, without the configs of the system and the user.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	cmd := exec.Command("git", append([]string{"-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestRefresh_DirectoryOfARepoThatIsThereAlready(t *testing.T) {
	// The directory of a repo of a source holds something already. A clone of
	// the repo is the repo. Anything else would be taken for it, and it would
	// never be cloned: a directory of the workspace repo, files, a clone of
	// another repo. Also without discovery, which would find the clones.
	path := writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n")
	ws := filepath.Dir(path)
	gitIn(t, ws, "init", "-q") // the workspace is a repo
	for _, dir := range []string{"api", "docs", "lib", "bare"} {
		if err := os.MkdirAll(filepath.Join(ws, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, filepath.Join(ws, "api"), "init", "-q")
	gitIn(t, filepath.Join(ws, "api"), "remote", "add", "origin", "https://github.com/acme/api")
	gitIn(t, filepath.Join(ws, "lib"), "init", "-q")
	gitIn(t, filepath.Join(ws, "lib"), "remote", "add", "origin", "git@github.com:other/lib.git")
	gitIn(t, filepath.Join(ws, "bare"), "init", "-q")
	if err := os.WriteFile(filepath.Join(ws, "docs", "README"), []byte("docs\n"), 0644); err != nil {
		t.Fatal(err)
	}

	repo := func(name string) Project {
		return Project{Name: name, Path: name, URL: "git@github.com:acme/" + name + ".git"}
	}
	fetch := fixedFetch([]Project{repo("api"), repo("docs"), repo("lib"), repo("bare"), repo("new")})
	off := false
	res, err := refreshMani(path, false, true, fetch, &off, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"api", "new"}) {
		t.Errorf("added = %v, want [api new]", got)
	}
	want := map[string]string{
		"git@github.com:acme/docs.git": "the directory docs holds something that is not a git repository",
		"git@github.com:acme/lib.git":  "the directory lib holds a clone of git@github.com:other/lib.git",
		"git@github.com:acme/bare.git": "the directory bare holds a repository without a remote",
	}
	if got := notAdded(res); !reflect.DeepEqual(got, want) {
		t.Errorf("not added = %v\nwant %v", got, want)
	}
}

func TestRefresh_ARepoOfAnotherHostWithATakenName(t *testing.T) {
	// Two sources on two hosts list a repo of one owner and name: they are
	// two repos. The second is not added, and is reported on every refresh.
	path := writeConfig(t, "sources:\n  - source: github/acme\n  - source: codeberg/acme\nprojects:\n")
	fetch := func(_ context.Context, s sources.Source) (sourceRepos, error) {
		if s.Provider() == "github" {
			return sourceRepos{Projects: []Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}}}, nil
		}
		return sourceRepos{Projects: []Project{{Name: "api", Path: "api", URL: "git@codeberg.org:acme/api.git"}}}, nil
	}
	off := false
	for run := 1; run <= 2; run++ {
		res, err := refreshMani(path, false, false, fetch, &off, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.NotAdded) != 1 || res.NotAdded[0].Project.URL != "git@codeberg.org:acme/api.git" {
			t.Fatalf("refresh %d: not added = %+v, want the api of codeberg.org", run, res.NotAdded)
		}
	}

	// A project of the repo through an ssh host alias is that repo
	fakeSSHConfig(t, map[string]string{"github.com-work": "github.com"}, true)
	path = writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n  api:\n    url: git@github.com-work:acme/api.git\n")
	res, err := refreshMani(path, false, false, fetch, &off, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.NotAdded) != 0 {
		t.Fatalf("added = %v, not added = %+v; want none", res.Added, res.NotAdded)
	}
}

func TestRefresh_InstanceUnderAPath(t *testing.T) {
	// An instance at https://host.example.com/gitea has its repos at
	// https://host.example.com/gitea/<owner>/<name>, and at
	// git@host.example.com:<owner>/<name>: the same repos, of the owner
	path := writeConfig(t, "sources:\n  - source: gitea/acme\n    protocol: https\nprojects:\n  api:\n    url: git@host.example.com:acme/api.git\n  gone:\n    url: git@host.example.com:acme/gone.git\n")
	fetch := func(context.Context, sources.Source) (sourceRepos, error) {
		return sourceRepos{
			Projects: []Project{
				{Name: "api", Path: "api", URL: "https://host.example.com/gitea/acme/api.git"},
				{Name: "new", Path: "new", URL: "https://host.example.com/gitea/acme/new.git"},
			},
			Paths: map[string]string{"host.example.com": "gitea"},
		}, nil
	}
	off := false
	res, err := refreshMani(path, false, true, fetch, &off, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"new"}) || len(res.NotAdded) != 0 {
		t.Fatalf("added = %v, not added = %+v; want [new]", got, res.NotAdded)
	}
	if got := names(res.Stale); !reflect.DeepEqual(got, []string{"gone"}) {
		t.Fatalf("stale = %v, want [gone]", got)
	}

	// The path is learned per refresh
	resetInstancePaths()
	if key := urlKey("https://host.example.com/gitea/acme/api.git"); key != "host.example.com/gitea/acme/api" {
		t.Fatalf("key = %q", key)
	}
}

func TestInstancePathOf(t *testing.T) {
	for _, tt := range []struct{ url, full, host, path string }{
		{"https://host.example.com/gitea/acme/api.git", "acme/api", "host.example.com", "gitea"},
		{"https://Host.example.com/a/b/Acme/API.git", "acme/api", "host.example.com", "a/b"},
		{"https://gitea.example.com/acme/api.git", "acme/api", "", ""},
		{"https://gitea.example.com/acme/api.git", "", "", ""},
	} {
		host, path := instancePathOf(tt.url, tt.full)
		if host != tt.host || path != tt.path {
			t.Errorf("instancePathOf(%q, %q) = %q, %q; want %q, %q", tt.url, tt.full, host, path, tt.host, tt.path)
		}
	}
}

func TestRefresh_InstanceUnderAPathLeavesOutWhatItExcludes(t *testing.T) {
	// The repos of an instance under a path that the source excludes, by name
	// or by topic, are left out: the path is known when they are looked up
	t.Cleanup(resetInstancePaths)
	path := writeConfig(t, "sources:\n  - source: gitea/acme\n    exclude:\n      repos: [sandbox]\n      topics: [deprecated]\nprojects:\n")
	fetch := func(_ context.Context, src sources.Source) (sourceRepos, error) {
		var listed sourceRepos
		listRepo(&listed, src, Project{Name: "api", Path: "api", URL: "https://host.example.com/gitea/acme/api.git"})
		listRepo(&listed, src, Project{Name: "sandbox", Path: "sandbox", URL: "https://host.example.com/gitea/acme/sandbox.git"})
		listRepo(&listed, src, Project{Name: "old", Path: "old", URL: "https://host.example.com/gitea/acme/old.git", Tags: []string{"deprecated"}})
		listed.Paths = map[string]string{"host.example.com": "gitea"}
		return listed, nil
	}
	off := false
	res, err := refreshMani(path, false, true, fetch, &off, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"api"}) {
		t.Fatalf("added = %v, want [api]", got)
	}
}

func TestRefresh_TheNameOfARepoIsHeldOnAnotherPublicHost(t *testing.T) {
	// A project with the repo of one owner and name on gitlab.com holds the
	// name: the repo of github.com is another repo, and is reported
	path := writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n  alpha:\n    path: gl/alpha\n    url: git@gitlab.com:acme/alpha.git\n")
	fetch := fixedFetch([]Project{
		{Name: "alpha", Path: "alpha", URL: "git@github.com:acme/alpha.git"},
		{Name: "beta", Path: "beta", URL: "git@github.com:acme/beta.git"},
	})
	off := false
	res, err := refreshMani(path, false, true, fetch, &off, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"git@github.com:acme/alpha.git": "the name alpha is taken by git@gitlab.com:acme/alpha.git"}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"beta"}) || !reflect.DeepEqual(notAdded(res), want) {
		t.Fatalf("added = %v, not added = %v", got, notAdded(res))
	}
}

func TestRefresh_PruneOfAProjectThatAnImportDefines(t *testing.T) {
	// api is in the config and in a config that it imports. Pruned from the
	// config, it is a project still: its name and directory stay taken.
	path := writeConfig(t, "sources:\n  - source: github/acme\n  - source: github/beta\nprojects:\n  api:\n    url: git@github.com:acme/api.git\n")
	dir := filepath.Dir(path)
	configured := []Project{{
		Name: "api", Path: filepath.Join(dir, "api"), URL: "git@github.com:acme/api.git",
		definedIn: []string{path, filepath.Join(dir, "shared.yaml")},
	}}
	fetch := func(_ context.Context, s sources.Source) (sourceRepos, error) {
		if s.Name() == "beta" {
			return sourceRepos{Projects: []Project{{Name: "api", Path: "api", URL: "git@github.com:beta/api.git"}}}, nil
		}
		return sourceRepos{Projects: []Project{{Name: "web", Path: "web", URL: "git@github.com:acme/web.git"}}}, nil
	}
	off := false
	res, err := refreshMani(path, true, true, fetch, &off, &Config{ProjectList: configured}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Removed); !reflect.DeepEqual(got, []string{"api"}) {
		t.Fatalf("removed = %v, want [api]", got)
	}
	if want := map[string][]string{"api": {filepath.Join(dir, "shared.yaml")}}; !reflect.DeepEqual(res.DefinedElsewhere, want) {
		t.Fatalf("defined elsewhere = %v, want %v", res.DefinedElsewhere, want)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"web"}) {
		t.Fatalf("added = %v, want [web]", got)
	}
	if got := notAdded(res)["git@github.com:beta/api.git"]; !strings.HasPrefix(got, "the name api is taken by") {
		t.Fatalf("not added = %v", notAdded(res))
	}

	// Defined in the config only, the name is free
	configured[0].definedIn = []string{path}
	res, err = refreshMani(path, true, true, fetch, &off, &Config{ProjectList: configured}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.DefinedElsewhere != nil {
		t.Fatalf("defined elsewhere = %v, want none", res.DefinedElsewhere)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"web", "api"}) {
		t.Fatalf("added = %v, want [web api]", got)
	}
}

func TestRefresh_RepoThatIsClonedInAnotherDirectory(t *testing.T) {
	// A new repo of a source that is cloned, but not in its own directory:
	// added, it would be cloned a second time. It is reported with the
	// directory that it is cloned in, relative to project_dir as a path in the
	// config is. A clone through an ssh host alias is a clone of it, and of
	// two clones, the one in the directory that sorts first is reported. Added
	// as reported, the config is up to date.
	fakeSSHConfig(t, map[string]string{"work": "github.com"}, true)
	path := writeConfig(t, "project_dir: repos\nsources:\n  - source: github/acme\n    path: acme\nprojects:\n")
	fetch := fixedFetch([]Project{
		{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"},
		{Name: "web", Path: "acme/web", URL: "git@github.com:acme/web.git"},
		{Name: "new", Path: "acme/new", URL: "git@github.com:acme/new.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "api", Path: "repos/old/api", URL: "https://github.com/acme/api"},
			{Name: "api", Path: "repos/b/api", URL: "git@github.com:acme/api.git"},
			{Name: "web", Path: "repos/web", URL: "git@work:acme/web.git"},
		}, nil
	})

	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"new"}) {
		t.Fatalf("added = %v, want [new]", got)
	}
	cloned := map[string]string{}
	for _, c := range res.NotAdded {
		if !c.NameFree || c.KeepPath || c.Source != "github/acme" {
			t.Errorf("not added = %+v", c)
		}
		cloned[c.Project.Name] = c.ClonedIn
	}
	if want := map[string]string{"api": "b/api", "web": "web"}; !reflect.DeepEqual(cloned, want) {
		t.Fatalf("cloned in = %v, want %v", cloned, want)
	}
	if want := map[string]string{
		"git@github.com:acme/api.git": "it is cloned in b/api, and would be cloned again into acme/api",
		"git@github.com:acme/web.git": "it is cloned in web, and would be cloned again into acme/web",
	}; !reflect.DeepEqual(notAdded(res), want) {
		t.Fatalf("not added = %v\nwant %v", notAdded(res), want)
	}

	// Added where they are cloned, with the command that is printed
	for _, c := range res.NotAdded {
		if err := AddProject(path, Project{Name: c.Project.Name, Path: c.ClonedIn, URL: c.Project.URL}, nil); err != nil {
			t.Fatal(err)
		}
	}
	res, err = refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.NotAdded) != 0 {
		t.Fatalf("second run: added = %v, not added = %+v; want none", res.Added, res.NotAdded)
	}
}

func TestRefresh_RepoThatIsClonedInAnotherDirectoryAndCantBeAddedInItsOwn(t *testing.T) {
	// A new repo of a source is cloned in another directory, and its own
	// directory or its name is in use as well. It is reported with the
	// directory that it is cloned in, and what else is in its way: it is
	// added where it is cloned, under another name if its own is not free.
	path := writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n  gamma:\n    path: joe-gamma\n    url: git@github.com:joe/gamma.git\n  d:\n    path: delta\n    url: git@github.com:joe/d.git\n")
	ws := filepath.Dir(path)
	if err := os.WriteFile(filepath.Join(ws, "beta"), []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	fetch := fixedFetch([]Project{
		{Name: "beta", Path: "beta", URL: "git@github.com:acme/beta.git"},
		{Name: "gamma", Path: "gamma", URL: "git@github.com:acme/gamma.git"},
		{Name: "delta", Path: "delta", URL: "git@github.com:acme/delta.git"},
		{Name: "1.0", Path: "1.0", URL: "git@github.com:acme/1.0.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "beta-clone", Path: "misc/beta-clone", URL: "git@github.com:acme/beta.git"},
			{Name: "gamma", Path: "misc/gamma", URL: "git@github.com:acme/gamma.git"},
			{Name: "delta", Path: "misc/delta", URL: "git@github.com:acme/delta.git"},
			{Name: "one", Path: "misc/one", URL: "git@github.com:acme/1.0.git"},
		}, nil
	})

	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 {
		t.Fatalf("added = %v, want none", names(res.Added))
	}
	if want := map[string]string{
		"git@github.com:acme/beta.git":  "it is cloned in misc/beta-clone, and the directory beta holds something that is not a git repository",
		"git@github.com:acme/gamma.git": "it is cloned in misc/gamma, and the name gamma is taken by git@github.com:joe/gamma.git",
		"git@github.com:acme/delta.git": "it is cloned in misc/delta, and the directory delta is the directory of the project d",
		"git@github.com:acme/1.0.git":   "it is cloned in misc/one, and the name 1.0 is read by YAML as the number 1, and a project name must be read as itself",
	}; !reflect.DeepEqual(notAdded(res), want) {
		t.Fatalf("not added = %v\nwant %v", notAdded(res), want)
	}
	nameFree := map[string]bool{}
	for _, c := range res.NotAdded {
		if c.KeepPath {
			t.Errorf("not added = %+v, want one that is added where it is cloned", c)
		}
		nameFree[c.Project.Name] = c.NameFree
	}
	if want := map[string]bool{"beta": true, "gamma": false, "delta": true, "1.0": false}; !reflect.DeepEqual(nameFree, want) {
		t.Fatalf("name free = %v, want %v", nameFree, want)
	}

	// Added where they are cloned, the config is up to date
	for _, c := range res.NotAdded {
		name := c.Project.Name
		if !c.NameFree {
			name = "acme-" + filepath.Base(c.ClonedIn)
		}
		if err := AddProject(path, Project{Name: name, Path: c.ClonedIn, URL: c.Project.URL}, nil); err != nil {
			t.Fatal(err)
		}
	}
	res, err = refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.NotAdded) != 0 {
		t.Fatalf("second run: added = %v, not added = %+v; want none", res.Added, res.NotAdded)
	}
}

func TestRefresh_ProjectThroughAnSSHHostAliasInAnotherDirectory(t *testing.T) {
	// A project whose URL is of a repo of a source through an ssh host alias
	// is that repo, whatever its name and directory: of this config, or of
	// one that it imports. So is a clone through an alias of a project.
	fakeSSHConfig(t, map[string]string{"work": "github.com"}, true)
	listed := fixedFetch([]Project{
		{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"},
		{Name: "web", Path: "web", URL: "git@github.com:acme/web.git"},
	})
	noClones := func(string) ([]Project, error) { return nil, nil }

	// A project of the config
	path := writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n  my-api:\n    path: services/api\n    url: git@work:acme/api.git\n  web:\n    url: git@github.com:acme/web.git\n")
	withDiscoverLocal(t, noClones)
	res, err := refreshMani(path, false, false, listed, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.NotAdded) != 0 {
		t.Fatalf("added = %v, not added = %+v; want none", names(res.Added), res.NotAdded)
	}

	// A project of an imported config
	path = writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n  web:\n    url: git@github.com:acme/web.git\n")
	imported := []Project{{Name: "my-api", Path: filepath.Join(filepath.Dir(path), "lib", "api"), URL: "ssh://git@work/acme/api.git"}}
	res, err = refreshMani(path, false, false, listed, nil, &Config{ProjectList: imported}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.NotAdded) != 0 {
		t.Fatalf("imported: added = %v, not added = %+v; want none", names(res.Added), res.NotAdded)
	}

	// A clone through an alias of a project, and a clone of a project that
	// is through an alias, in other directories: they are not added as
	// projects of their own
	path = writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n  my-api:\n    path: services/api\n    url: git@work:acme/api.git\n  web:\n    url: git@github.com:acme/web.git\n")
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "api-2", Path: "other/api-2", URL: "git@github.com:acme/api.git"},
			{Name: "web-work", Path: "other/web-work", URL: "git@work:acme/web.git"},
		}, nil
	})
	res, err = refreshMani(path, false, false, listed, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.NotAdded) != 0 {
		t.Fatalf("clones: added = %v, not added = %+v; want none", names(res.Added), res.NotAdded)
	}

	// When ssh can't tell what a host is, any host of an ssh URL that the
	// sources don't list from may be an alias: a repo of a source that a
	// project on it may be is not added on a guess, and is reported
	fakeSSHConfig(t, nil, false)
	path = writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n  my-api:\n    path: services/api\n    url: git@git.example.com:acme/api.git\n  mirror:\n    url: https://git.example.com/acme/web\n")
	withDiscoverLocal(t, noClones)
	res, err = refreshMani(path, false, false, listed, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The host of an https URL is no alias
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"web"}) {
		t.Fatalf("without ssh: added = %v, want [web]", got)
	}
	want := "it may be the project my-api, git@git.example.com:acme/api.git: ssh can't tell whether git.example.com is an alias of github.com"
	if len(res.NotAdded) != 1 || res.NotAdded[0].Reason != want || !res.NotAdded[0].KeepPath {
		t.Fatalf("without ssh: not added = %+v, want api with %q", res.NotAdded, want)
	}
}

func TestRefresh_CloneThroughAnSSHHostAliasOfARepoThatIsLeftOutOrGone(t *testing.T) {
	// A clone through an ssh host alias is looked up with the host of the
	// source: what the source leaves out (archived, excluded) is not added,
	// and a repo that is gone upstream is reported, as they are with the URL
	// of the source. A clone through an alias of a project through an alias,
	// in another directory, is that project.
	fakeSSHConfig(t, map[string]string{"work": "github.com"}, true)
	listing := []Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}}
	archived := Project{Name: "archived", Path: "archived", URL: "git@github.com:acme/archived.git"}
	fetch := func(_ context.Context, src sources.Source) (sourceRepos, error) {
		if !src.Filtered() {
			return sourceRepos{Projects: append([]Project{archived}, listing...), Archived: []Project{archived}}, nil
		}
		return sourceRepos{Projects: listing}, nil
	}
	path := writeConfig(t, "sources:\n  - source: github/acme\n    exclude:\n      repos: [skip]\nprojects:\n  my-api:\n    path: services/api\n    url: git@work:acme/api.git\n")
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "archived-w", Path: "archived-w", URL: "git@work:acme/archived.git"},
			{Name: "skip-w", Path: "skip-w", URL: "git@work:acme/skip.git"},
			{Name: "gone-w", Path: "gone-w", URL: "git@work:acme/gone.git"},
			{Name: "api-w", Path: "other/api-w", URL: "git@work:acme/api.git"},
			{Name: "mine", Path: "mine", URL: "git@work:me/mine.git"},
		}, nil
	})

	res, err := refreshMani(path, false, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"mine"}) || len(res.NotAdded) != 0 {
		t.Fatalf("added = %v, not added = %+v; want [mine]", got, res.NotAdded)
	}
	if len(res.GoneClones) != 1 || res.GoneClones[0].Project.URL != "git@work:acme/gone.git" || res.GoneClones[0].ClonedIn != "gone-w" {
		t.Fatalf("gone clones = %+v, want gone-w", res.GoneClones)
	}
}

func TestRefresh_WikiOfARepo(t *testing.T) {
	// No listing shows the wiki of a repo: it exists with the repo, and is
	// gone with it. So is a clone of one.
	path := writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n  api:\n    url: git@github.com:acme/api.git\n  api-wiki:\n    url: git@github.com:acme/api.wiki.git\n  old-wiki:\n    url: https://github.com/acme/old.wiki.git\n")
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "wiki", Path: "docs/wiki", URL: "git@github.com:acme/api.wiki.git"}}, nil
	})
	listed := fixedFetch([]Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}})

	res, err := refreshMani(path, true, true, listed, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Removed); !reflect.DeepEqual(got, []string{"old-wiki"}) {
		t.Fatalf("removed = %v, want [old-wiki]", got)
	}
	if len(res.GoneClones) != 0 {
		t.Fatalf("gone clones = %+v, want none", res.GoneClones)
	}
}

func TestRefresh_ProjectThroughAnSSHHostAliasThatIsGone(t *testing.T) {
	// A project through an alias is of the repo on the host of the source: it
	// is gone with it, and kept while it is listed
	fakeSSHConfig(t, map[string]string{"work": "github.com"}, true)
	path := writeConfig(t, "sources:\n  - source: github/acme\nprojects:\n  my-api:\n    path: services/api\n    url: git@work:acme/api.git\n  old:\n    url: git@work:acme/old.git\n  old2:\n    url: ssh://git@ssh.github.com:443/acme/old2.git\n")
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	listed := fixedFetch([]Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}})

	res, err := refreshMani(path, false, true, listed, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Stale); !reflect.DeepEqual(got, []string{"old", "old2"}) {
		t.Fatalf("stale = %v, want [old old2]", got)
	}
	if len(res.Added) != 0 || len(res.NotAdded) != 0 {
		t.Fatalf("added = %v, not added = %+v; want none", names(res.Added), res.NotAdded)
	}

	res, err = refreshMani(path, true, false, listed, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Removed); !reflect.DeepEqual(got, []string{"old", "old2"}) {
		t.Fatalf("removed = %v, want [old old2]", got)
	}
	if got := readConfig(t, path); strings.Contains(got, "old") || !strings.Contains(got, "my-api:") {
		t.Fatalf("config:\n%s", got)
	}
}

func TestDiscoveryRoots(t *testing.T) {
	ws := filepath.Join(string(filepath.Separator), "ws")
	cfg := filepath.Join(ws, "cfg")
	for _, tt := range []struct {
		projectDir string
		want       []string
	}{
		{cfg, []string{cfg}},
		{filepath.Join(cfg, "repos"), []string{cfg}},
		{filepath.Join(ws, "repos"), []string{cfg, filepath.Join(ws, "repos")}},
		{filepath.Join(ws, "cfg-repos"), []string{cfg, filepath.Join(ws, "cfg-repos")}},
		// One that holds the directory of the config holds more than the
		// workspace
		{ws, []string{cfg}},
	} {
		if got := discoveryRoots(cfg, tt.projectDir); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("discoveryRoots(%s) = %v, want %v", tt.projectDir, got, tt.want)
		}
	}
}

func TestRefresh_ClonesInAProjectDirOutsideTheDirectoryOfTheConfig(t *testing.T) {
	// project_dir is next to the directory of the config: the clones under
	// both are found, with paths relative to project_dir
	path := writeConfig(t, "project_dir: ../repos\nprojects:\n  a:\n    url: git@github.com:me/a.git\n")
	configDir := filepath.Dir(path)
	repos := filepath.Join(filepath.Dir(configDir), "repos")
	if err := os.Mkdir(repos, 0o755); err != nil {
		t.Fatal(err)
	}
	var roots []string
	withDiscoverLocal(t, func(root string) ([]Project, error) {
		roots = append(roots, root)
		if root == repos {
			return []Project{{Name: "new", Path: "new", URL: "git@github.com:me/new.git"}}, nil
		}
		return []Project{{Name: "side", Path: "side", URL: "git@github.com:me/side.git"}}, nil
	})

	res, err := refreshMani(path, false, false, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(roots, []string{configDir, repos}) {
		t.Fatalf("discovered under %v, want %v", roots, []string{configDir, repos})
	}
	paths := map[string]string{}
	for _, p := range res.Added {
		paths[p.Name] = p.Path
	}
	if want := map[string]string{"new": "new", "side": "../" + filepath.Base(configDir) + "/side"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("added = %v, want %v", paths, want)
	}
}

func TestRefresh_HostThatSSHCantTell(t *testing.T) {
	// When ssh can't tell what a host is, it may be an alias of the host of
	// the source, or another server: a project on it that is not listed is
	// possibly gone, and is not pruned. A clone on it is not taken for one of
	// a repo that is gone either.
	fakeSSHConfig(t, nil, false)
	path := writeConfig(t, "sources:\n  - source: github/joe\nprojects:\n  kept:\n    url: git@github.com:joe/kept.git\n  selfhosted:\n    url: git@git.example.com:joe/tool.git\n")
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "old", Path: "old", URL: "git@git.example.com:joe/old.git"}}, nil
	})
	listed := fixedFetch([]Project{{Name: "kept", Path: "kept", URL: "git@github.com:joe/kept.git"}})

	res, err := refreshMani(path, true, false, listed, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 0 || len(res.GoneClones) != 0 {
		t.Fatalf("removed = %v, gone clones = %+v; want none", names(res.Removed), res.GoneClones)
	}
	if got := names(res.Unresolved); !reflect.DeepEqual(got, []string{"selfhosted"}) {
		t.Fatalf("unresolved = %v, want [selfhosted]", got)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"old"}) {
		t.Fatalf("added = %v, want [old]", got)
	}
	if got := readConfig(t, path); !strings.Contains(got, "selfhosted:") {
		t.Fatalf("selfhosted was pruned:\n%s", got)
	}
}

func TestRefresh_ProjectDirThatIsNotMadeYet(t *testing.T) {
	// project_dir is cloned into on the first sync: before that, it holds no
	// clones
	path := writeConfig(t, "project_dir: ../repos\nsources:\n  - source: github/acme\nprojects:\n")
	withDiscoverLocal(t, func(root string) ([]Project, error) {
		if root != filepath.Dir(path) {
			t.Errorf("discovered under %s", root)
		}
		return nil, nil
	})
	res, err := refreshMani(path, false, false, fixedFetch([]Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}}), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"api"}) {
		t.Fatalf("added = %v, want [api]", got)
	}
}

func TestRefresh_PruneOfAConfigThatCantBeEdited(t *testing.T) {
	// Nothing is asked about a config whose projects can't be removed
	input := "sources:\n  - source: github/acme\nprojects: {old: {url: git@github.com:acme/old.git}}\n"
	path := writeConfig(t, input)
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	asked := false
	_, err := refreshMani(path, true, false, fixedFetch([]Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}}), nil, nil, func([]Project) (bool, error) {
		asked = true
		return true, nil
	})
	if err == nil || !strings.Contains(err.Error(), "not supported for editing") {
		t.Fatalf("err = %v, want an unsupported layout", err)
	}
	if asked {
		t.Fatal("asked to confirm a prune that can't be made")
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("the config was modified:\n%s", got)
	}
}

func TestReconcileDiscovered_CloneOnAHostThatSSHCantTell(t *testing.T) {
	// A clone on a host that may be an alias of the host of the source is not
	// taken for the repo of the source on a guess: it is a repo of its own
	fakeSSHConfig(t, nil, false)
	collected := []Project{{Name: "beta", Path: "beta", URL: "git@github.com:acme/beta.git"}}
	discovered := []Project{{Name: "corp-beta", Path: "corp-beta", URL: "git@git.corp.example:acme/beta.git"}}
	known := func(host string) bool { return host == "github.com" }

	got, conflicts := reconcileDiscovered(collected, discovered, true, "github-org/acme", noDisk(t), known)
	if g := names(got); !equalStrings(g, []string{"beta", "corp-beta"}) || len(conflicts) != 0 {
		t.Fatalf("projects = %v, conflicts = %+v; want beta and corp-beta", g, conflicts)
	}
}

func TestCaseInsensitiveFileSystem(t *testing.T) {
	// On macOS and Windows, Foo and foo are one directory: two projects can't
	// have it
	prev := caseInsensitiveFS
	caseInsensitiveFS = true
	t.Cleanup(func() { caseInsensitiveFS = prev })

	path := writeConfig(t, "projects:\n  foo:\n    url: git@github.com:acme/foo.git\n")
	err := AddProject(path, Project{Name: "Foo", Path: "Foo", URL: "git@github.com:other/Foo.git"}, nil)
	if !errors.As(err, new(*core.ProjectPathInUse)) {
		t.Fatalf("add Foo: err = %v, want ProjectPathInUse", err)
	}

	// Two sources with a repo of a name in other cases
	path = writeConfig(t, "sources:\n  - source: github/acme\n  - source: github/other\nprojects:\n")
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	fetch := projectsFetch(func(_ context.Context, src sources.Source) ([]Project, error) {
		name := map[string]string{"acme": "Tools", "other": "tools"}[src.Name()]
		return []Project{{Name: name, Path: name, URL: "git@github.com:" + src.Name() + "/" + name + ".git"}}, nil
	})
	res, err := refreshMani(path, false, true, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"Tools"}) || len(res.NotAdded) != 1 {
		t.Fatalf("added = %v, not added = %+v; want Tools, and tools not added", got, res.NotAdded)
	}
}

func TestRefresh_WikiOfARepoThatIsLeftOut(t *testing.T) {
	// The clone of the wiki of a repo that the source leaves out (archived,
	// excluded) is left out with it
	listing := []Project{{Name: "alpha", Path: "alpha", URL: "git@github.com:acme/alpha.git"}}
	archived := Project{Name: "gamma", Path: "gamma", URL: "git@github.com:acme/gamma.git"}
	excluded := Project{Name: "beta", Path: "beta", URL: "git@github.com:acme/beta.git"}
	fetch := func(_ context.Context, src sources.Source) (sourceRepos, error) {
		if !src.Filtered() {
			return sourceRepos{Projects: append([]Project{archived, excluded}, listing...), Archived: []Project{archived}}, nil
		}
		return sourceRepos{Projects: listing}, nil
	}
	path := writeConfig(t, "sources:\n  - source: github/acme\n    exclude:\n      repos: [beta]\nprojects:\n  alpha:\n    url: git@github.com:acme/alpha.git\n")
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "gamma.wiki", Path: "gamma.wiki", URL: "git@github.com:acme/gamma.wiki.git"},
			{Name: "beta.wiki", Path: "beta.wiki", URL: "git@github.com:acme/beta.wiki.git"},
			{Name: "alpha.wiki", Path: "alpha.wiki", URL: "git@github.com:acme/alpha.wiki.git"},
		}, nil
	})
	res, err := refreshMani(path, false, true, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"alpha.wiki"}) {
		t.Fatalf("added = %v, want [alpha.wiki]", got)
	}
}

func TestRefresh_PruneOfAProjectThatTargetsAndTasksName(t *testing.T) {
	// A target and a task name delta: removed, they would name a project that
	// doesn't exist. Nothing is pruned, also not in a dry run, and nothing is
	// asked. A project that an imported config defines as well stays a
	// project, and is pruned.
	input := `import:
  - shared.yaml
sources:
  - source: github/acme
projects:
  alpha:
    url: git@github.com:acme/alpha.git
  delta:
    url: git@github.com:acme/delta.git
  lib:
    url: git@github.com:acme/lib.git
targets:
  backend:
    projects: [delta, lib, alpha]
tasks:
  hi:
    cmd: echo hi
    target:
      projects: [delta]
  ho:
    cmd: echo ho
    target: backend
`
	config, dir, err := readTestConfig(t, map[string]string{
		"mani.yaml":   input,
		"shared.yaml": "projects:\n  lib:\n    url: git@github.com:acme/lib.git\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mani.yaml")
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	listed := fixedFetch([]Project{{Name: "alpha", Path: "alpha", URL: "git@github.com:acme/alpha.git"}})

	asked := false
	confirm := func([]Project) (bool, error) { asked = true; return true, nil }
	for _, dryRun := range []bool{true, false} {
		_, err := refreshMani(path, true, dryRun, listed, nil, &config, confirm)
		want := "project `delta` is named by target `backend`, task `hi`: remove it from there first. Nothing is removed"
		if !strings.HasSuffix(fmt.Sprint(err), want) {
			t.Fatalf("dry run %v: err = %v, want %q", dryRun, err, want)
		}
	}
	if asked {
		t.Fatal("asked to confirm a prune that can't be made")
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("the config was modified:\n%s", got)
	}

	// Not named, lib is pruned from the config
	if err := config.CheckRemovable([]string{"lib"}, path); err != nil {
		t.Fatalf("lib: %v", err)
	}
}

func TestRefresh_ClonesInAProjectDirThatIsASymlink(t *testing.T) {
	// project_dir is a symlink, in the directory of the config, to a
	// directory elsewhere: a walk of the directory of the config doesn't
	// follow it, and it is walked on its own
	path := writeConfig(t, "project_dir: repos\nprojects:\n")
	configDir := filepath.Dir(path)
	data := filepath.Join(t.TempDir(), "repos")
	if err := os.Mkdir(data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(data, filepath.Join(configDir, "repos")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	withDiscoverLocal(t, func(root string) ([]Project, error) {
		if root == filepath.Join(configDir, "repos") {
			return []Project{{Name: "zeta", Path: "zeta", URL: "git@github.com:me/zeta.git"}}, nil
		}
		return nil, nil
	})

	res, err := refreshMani(path, false, true, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 1 || res.Added[0].Name != "zeta" || res.Added[0].Path != "zeta" {
		t.Fatalf("added = %+v, want zeta in zeta", res.Added)
	}
}

func TestRefresh_ConfigOfOnlyComments(t *testing.T) {
	// A config that has nothing yet is refreshed as one without projects
	path := writeConfig(t, "# my workspace\n")
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{{Name: "api", Path: "api", URL: "git@github.com:me/api.git"}}, nil
	})
	res, err := refreshMani(path, false, false, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"api"}) {
		t.Fatalf("added = %v, want [api]", got)
	}
	if got, want := readConfig(t, path), "# my workspace\nprojects:\n  api:\n    url: git@github.com:me/api.git\n"; got != want {
		t.Fatalf("config:\n%q\nwant:\n%q", got, want)
	}
}

func TestRefresh_HostThatSSHCantTellOfARepoThatAnotherSourceLists(t *testing.T) {
	// Two sources have an owner of one name. The project through a host that
	// ssh can't tell may be of the repo of either: one lists it, and it is
	// not possibly gone.
	fakeSSHConfig(t, nil, false)
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	path := writeConfig(t, "sources:\n  - source: codeberg/acme\n  - source: github/acme\nprojects:\n  api:\n    url: git@work:acme/api.git\n  old:\n    url: git@work:acme/old.git\n")
	fetch := projectsFetch(func(_ context.Context, src sources.Source) ([]Project, error) {
		if src.Label() == "github/acme" {
			return []Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}}, nil
		}
		return []Project{{Name: "web", Path: "web", URL: "git@codeberg.org:acme/web.git"}}, nil
	})
	res, err := refreshMani(path, false, true, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Unresolved); !reflect.DeepEqual(got, []string{"old"}) {
		t.Fatalf("possibly gone = %v, want [old]", got)
	}
}

func TestRefresh_CloneInAPathThatManiExpands(t *testing.T) {
	path := writeConfig(t, "projects:\n")
	withDiscoverLocal(t, func(string) ([]Project, error) {
		return []Project{
			{Name: "y", Path: "we$ird/y", URL: "git@github.com:me/y.git"},
			{Name: "web", Path: "web", URL: "git@github.com:me/web.git"},
		}, nil
	})
	res, err := refreshMani(path, false, false, fixedFetch(nil), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res.Added); !reflect.DeepEqual(got, []string{"web"}) {
		t.Fatalf("added = %v, want [web]", got)
	}
	if len(res.NotAdded) != 1 || !res.NotAdded[0].Rename || res.NotAdded[0].Project.Name != "y" {
		t.Fatalf("not added = %+v, want y to rename", res.NotAdded)
	}
	if got := readConfig(t, path); strings.Contains(got, "$") {
		t.Fatalf("the path is written:\n%s", got)
	}
}

func TestGoneClone_PathThatManiExpands(t *testing.T) {
	c := goneClone(Project{Name: "old", Path: "we$ird/old", URL: "git@github.com:acme/old.git"}, "github/acme")
	if !c.Rename || !strings.HasSuffix(c.Reason, "and its path has a `$`, which mani reads as an environment variable") {
		t.Fatalf("gone clone = %+v, want one to rename", c)
	}
	if c := goneClone(Project{Name: "old", Path: "old"}, "github/acme"); c.Rename {
		t.Fatalf("gone clone = %+v, want none to rename", c)
	}
}
