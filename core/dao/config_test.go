package dao

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/sources"
	"gopkg.in/yaml.v3"
)

// noDisk is a directory of a config that doesn't exist: nothing is on disk but
// the repositories that are discovered.
func noDisk(t *testing.T) string {
	return filepath.Join(t.TempDir(), "workspace")
}

func names(ps []Project) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Name
	}
	return out
}

func TestReconcileDiscovered_NameWithAQuoteOrABracket(t *testing.T) {
	// A repo whose name can't be a project name is not added, and not renamed:
	// it is reported, and can be added under another name in its directory
	discovered := []Project{
		{Name: "api", Path: "api", URL: "git@github.com:me/api.git"},
		{Name: "joe's-tools", Path: "joe's-tools", URL: "git@github.com:joe/tools.git"},
		{Name: "a[b", Path: "a[b"},
	}

	got, conflicts := reconcileDiscovered(nil, discovered, false, "", noDisk(t), nil)
	if g := names(got); !equalStrings(g, []string{"api"}) {
		t.Fatalf("names = %v, want [api]", g)
	}
	var reasons []string
	for _, c := range conflicts {
		if !c.KeepPath || c.Source != "" {
			t.Errorf("conflict = %+v, want one that keeps its path", c)
		}
		reasons = append(reasons, c.Reason)
	}
	want := []string{
		"the name joe's-tools has a `'`, and a project name can't have a quote or a bracket",
		"the name a[b has a `[`, and a project name can't have a quote or a bracket",
	}
	if !reflect.DeepEqual(reasons, want) {
		t.Fatalf("reasons = %q, want %q", reasons, want)
	}
}

func TestKeepValidNames(t *testing.T) {
	// The root project is named after the directory of the config
	kept, conflicts := keepValidNames([]Project{
		{Name: "work", Path: "."},
		{Name: `joe"s`, Path: ".", URL: "git@github.com:joe/x.git"},
	}, "github/joe")
	if g := names(kept); !equalStrings(g, []string{"work"}) {
		t.Fatalf("kept = %v, want [work]", g)
	}
	if len(conflicts) != 1 || conflicts[0].Project.Name != `joe"s` || conflicts[0].Source != "github/joe" || !conflicts[0].KeepPath {
		t.Fatalf("conflicts = %+v", conflicts)
	}
}

func TestReconcileDiscovered(t *testing.T) {
	// Collected = what a remote --source fetch produced. `alpha` uses a source
	// path, so its path differs from where it'd be cloned on disk.
	collected := []Project{
		{Name: "alpha", Path: "acme/alpha", URL: "git@github.com:acme/alpha.git"},
		{Name: "beta", Path: "acme/beta", URL: "git@github.com:acme/beta.git"},
	}
	discovered := []Project{
		// Same repo as a source repo by URL, cloned flat at ./alpha: added, it
		// would be cloned a second time into acme/alpha. It is reported.
		{Name: "alpha", Path: "alpha", URL: "git@github.com:acme/alpha.git"},
		// Genuinely new on-disk repo — kept verbatim.
		{Name: "gamma", Path: "gamma", URL: "git@github.com:acme/gamma.git"},
		// Distinct repo whose name is the one of source `beta` — not added.
		{Name: "beta", Path: "vendor/beta", URL: "git@example.com:other/beta.git"},
	}

	got, conflicts := reconcileDiscovered(collected, discovered, true, "github/acme", noDisk(t), nil)

	want := []string{"beta", "gamma"}
	if g := names(got); !equalStrings(g, want) {
		t.Fatalf("reconcileDiscovered names = %v, want %v", g, want)
	}

	// Nothing is renamed or moved: the repos are reported, with what is in
	// their way
	if len(conflicts) != 2 {
		t.Fatalf("conflicts = %+v, want two", conflicts)
	}
	c := conflicts[0]
	if c.Project.Path != "acme/alpha" || c.Source != "github/acme" || c.ClonedIn != "alpha" || !c.NameFree || c.KeepPath {
		t.Fatalf("conflict = %+v", c)
	}
	if c.Reason != "it is cloned in alpha, and would be cloned again into acme/alpha" {
		t.Fatalf("conflict = %+v", c)
	}
	c = conflicts[1]
	if c.Project.Path != "vendor/beta" || c.Project.URL != "git@example.com:other/beta.git" || c.Source != "" {
		t.Fatalf("conflict = %+v", c)
	}
	if c.Reason != "the name beta is taken by git@github.com:acme/beta.git" || !c.KeepPath {
		t.Fatalf("conflict = %+v", c)
	}
}

func TestReconcileDiscovered_DropsSamePath(t *testing.T) {
	// A URL-less collected project (e.g. the root repo, or a path-only entry)
	// still shadows an on-disk repo at the same path.
	collected := []Project{{Name: "root", Path: ".", URL: ""}, {Name: "lib", Path: "lib"}}
	discovered := []Project{
		{Name: "lib", Path: "lib", URL: "git@github.com:x/lib.git"}, // same path -> dropped
		{Name: "app", Path: "app", URL: "git@github.com:x/app.git"},
	}
	got, conflicts := reconcileDiscovered(collected, discovered, true, "github/x", noDisk(t), nil)
	if g := names(got); !equalStrings(g, []string{"root", "lib", "app"}) || len(conflicts) != 0 {
		t.Fatalf("names = %v, want [root lib app], conflicts = %+v", g, conflicts)
	}
}

func TestReconcileDiscovered_KeepsLocalCloneSiblings(t *testing.T) {
	// Two on-disk clones of one remote are distinct projects — intra-discovered
	// URLs are NOT deduped (matches plain `mani init`).
	discovered := []Project{
		{Name: "a", Path: "a", URL: "git@github.com:x/repo.git"},
		{Name: "b", Path: "b", URL: "git@github.com:x/repo.git"},
	}
	got, conflicts := reconcileDiscovered(nil, discovered, false, "", noDisk(t), nil)
	if g := names(got); !equalStrings(g, []string{"a", "b"}) || len(conflicts) != 0 {
		t.Fatalf("names = %v, want [a b], conflicts = %+v", g, conflicts)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestYamlQuote(t *testing.T) {
	// Safe scalars round-trip bare (preserving mani's plain `mani init` output);
	// only values that would otherwise be mis-parsed get quoted.
	cases := []struct {
		in   string
		want string
	}{
		{"git@github.com:acme/alpha.git", "git@github.com:acme/alpha.git"}, // colon, no space → bare
		{"acme/alpha", "acme/alpha"},
		{"go", "go"},
		{"my-org", "my-org"},
	}
	for _, c := range cases {
		if got := yamlQuote(c.in); got != c.want {
			t.Errorf("yamlQuote(%q) = %q, want bare %q", c.in, got, c.want)
		}
	}

	// These MUST be quoted, else they break or change meaning in YAML. We don't
	// pin the exact quoting style (single vs double), only that the value
	// survives a round-trip as the original string.
	for _, in := range []string{
		"weird: value", // ": " would start a nested mapping
		"- dashy",      // leading "-" looks like a sequence item
		"# hashy",      // leading "#" is a comment
		"path with: colon and #hash",
		"123",  // would decode as int without quoting
		"true", // would decode as bool
		"",     // empty
	} {
		out := yamlQuote(in)
		var got string
		if err := yaml.Unmarshal([]byte("v: "+out), &struct{ V *string }{&got}); err != nil {
			t.Errorf("yamlQuote(%q) = %q produced unparseable YAML: %v", in, out, err)
			continue
		}
		if got != in {
			t.Errorf("yamlQuote(%q) = %q round-tripped to %q", in, out, got)
		}
	}
}

func TestReconcileDiscovered_RepoThatIsClonedInAnotherDirectory(t *testing.T) {
	// `mani init --source … --auto-discovery`: a repo of the source is cloned
	// through an ssh host alias, in another directory than its own. Added, it
	// would be cloned a second time: it is reported, and its clone is no
	// project of its own.
	fakeSSHConfig(t, map[string]string{"work": "github.com"}, true)
	collected := []Project{
		{Name: "api", Path: "acme/api", URL: "git@github.com:acme/api.git"},
		{Name: "web", Path: "acme/web", URL: "git@github.com:acme/web.git"},
	}
	discovered := []Project{{Name: "api", Path: "api", URL: "git@work:acme/api.git"}}

	got, conflicts := reconcileDiscovered(collected, discovered, true, "github/acme", noDisk(t), nil)
	if g := names(got); !equalStrings(g, []string{"web"}) {
		t.Fatalf("names = %v, want [web]", g)
	}
	if len(conflicts) != 1 || conflicts[0].ClonedIn != "api" || !conflicts[0].NameFree || conflicts[0].Project.URL != "git@github.com:acme/api.git" {
		t.Fatalf("conflicts = %+v", conflicts)
	}

	// A name that a clone of another repo takes is not free
	discovered = append(discovered, Project{Name: "api", Path: "vendor/api", URL: "git@github.com:other/api.git"})
	_, conflicts = reconcileDiscovered(collected, discovered, true, "github/acme", noDisk(t), nil)
	if len(conflicts) != 1 || conflicts[0].ClonedIn != "api" || conflicts[0].NameFree {
		t.Fatalf("conflicts = %+v", conflicts)
	}
}

func TestReconcileDiscovered_SecondCloneOfTheRootRemote(t *testing.T) {
	// Plain `mani init`: the root repo is the only collected project. A clone
	// of the same remote in a sub-directory is a project of its own, and must
	// be in the config (as before sources were added).
	collected := []Project{{Name: "root", Path: ".", URL: "git@github.com:me/root.git"}}
	discovered := []Project{
		{Name: "copy", Path: "copy", URL: "https://github.com/me/root.git"},
		{Name: "other", Path: "other", URL: "git@github.com:me/other.git"},
	}
	got, _ := reconcileDiscovered(collected, discovered, false, "", noDisk(t), nil)
	if g := names(got); !equalStrings(g, []string{"root", "copy", "other"}) {
		t.Fatalf("names = %v, want [root copy other]", g)
	}

	// With a source, a clone of one of its repos is that repo, cloned in
	// another directory than its own: it is reported, and not added twice
	got, conflicts := reconcileDiscovered(collected, discovered, true, "github/me", noDisk(t), nil)
	if g := names(got); !equalStrings(g, []string{"other"}) {
		t.Fatalf("names = %v, want [other]", g)
	}
	if len(conflicts) != 1 || conflicts[0].Project.Name != "root" || conflicts[0].ClonedIn != "copy" {
		t.Fatalf("conflicts = %+v", conflicts)
	}
}

func TestReconcileDiscovered_RootNameIsTaken(t *testing.T) {
	// Plain `mani init` in a repo `app`, with another repo `app` below it: the
	// config can't have two projects `app`. The second one is not renamed.
	collected := []Project{{Name: "app", Path: ".", URL: "git@github.com:me/app.git"}}
	discovered := []Project{{Name: "app", Path: "vendor/app", URL: "git@github.com:other/app.git"}}

	got, conflicts := reconcileDiscovered(collected, discovered, false, "", noDisk(t), nil)
	if g := names(got); !equalStrings(g, []string{"app"}) || got[0].Path != "." {
		t.Fatalf("projects = %+v", got)
	}
	if len(conflicts) != 1 || conflicts[0].Reason != "the name app is taken by git@github.com:me/app.git" {
		t.Fatalf("conflicts = %+v", conflicts)
	}
}

func TestReconcileDiscovered_SourcePathHoldsAnotherRepo(t *testing.T) {
	// `mani init --source … --auto-discovery`: the path of a repo of the source
	// holds a clone of another repo. The clone is the project. The repo of the
	// source is not moved out of its way: it is not added, and is reported.
	fakeSSHConfig(t, map[string]string{"work": "github.com"}, true)
	collected := []Project{
		{Name: "alpha", Path: "acme/alpha", URL: "git@github.com:acme/alpha.git"},
		{Name: "beta", Path: "acme/beta", URL: "git@github.com:acme/beta.git"},
		{Name: "gamma", Path: "acme/gamma", URL: "git@github.com:acme/gamma.git"},
	}
	discovered := []Project{
		{Name: "alpha", Path: "acme/alpha", URL: "git@github.com:me/alpha.git"}, // a fork
		{Name: "beta", Path: "acme/beta", URL: "git@work:acme/beta.git"},        // the repo itself
		{Name: "gamma", Path: "acme/gamma"},                                     // no remote
	}

	projects, conflicts := reconcileDiscovered(collected, discovered, true, "github/acme", noDisk(t), nil)

	got := map[string]string{}
	for _, p := range projects {
		if _, ok := got[p.Name]; ok {
			t.Fatalf("the name %s is used twice", p.Name)
		}
		got[p.Name] = p.URL + " in " + p.Path
	}
	want := map[string]string{
		"alpha": "git@github.com:me/alpha.git in acme/alpha",
		"beta":  "git@github.com:acme/beta.git in acme/beta",
		"gamma": " in acme/gamma",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("projects = %v\nwant       %v", got, want)
	}

	reasons := map[string]string{}
	for _, c := range conflicts {
		if c.Source != "github/acme" || c.KeepPath {
			t.Fatalf("conflict = %+v", c)
		}
		reasons[c.Project.URL] = c.Reason
	}
	wantReasons := map[string]string{
		"git@github.com:acme/alpha.git": "the directory acme/alpha holds a clone of git@github.com:me/alpha.git",
		"git@github.com:acme/gamma.git": "the directory acme/gamma holds a repository without a remote",
	}
	if !reflect.DeepEqual(reasons, wantReasons) {
		t.Fatalf("conflicts = %v\nwant        %v", reasons, wantReasons)
	}
}

func TestInitItems_AreReadBackAsTheyAre(t *testing.T) {
	// Every value that init writes is read back as it is: also a worktree
	// path with a comment character, and a branch that YAML would take for
	// another type
	p := Project{
		Name: "app", Path: "app", URL: "git@github.com:acme/app.git",
		WorktreeList: []Worktree{
			{Path: "../wt #2", Branch: "null"},
			{Path: "wt: x", Branch: "true"},
			{Path: "123", Branch: "0x10"},
		},
	}
	var projects map[string]struct {
		Worktrees []Worktree `yaml:"worktrees"`
	}
	if err := yaml.Unmarshal([]byte(initProjectItem(p)+"\n"), &projects); err != nil {
		t.Fatalf("%v\n%s", err, initProjectItem(p))
	}
	if got := projects["app"].Worktrees; !reflect.DeepEqual(got, p.WorktreeList) {
		t.Fatalf("worktrees = %+v, want %+v\n%s", got, p.WorktreeList, initProjectItem(p))
	}

	var srcs []map[string]any
	s := sources.Source{Source: "github/acme"}
	// init writes a source two spaces in, under `sources:`
	if err := yaml.Unmarshal([]byte("  "+initSourceItem(s)+"\n"), &srcs); err != nil || len(srcs) != 1 || srcs[0]["source"] != "github/acme" {
		t.Fatalf("source = %v, %v\n%s", srcs, err, initSourceItem(s))
	}
	if _, ok := srcs[0]["protocol"]; ok {
		t.Fatalf("a protocol is written without one:\n%s", initSourceItem(s))
	}

	// With the protocol that the projects got, it's written, and read back
	s.Protocol = "https"
	var read []sources.Source
	if err := yaml.Unmarshal([]byte("  "+initSourceItem(s)+"\n"), &read); err != nil || len(read) != 1 || read[0].Protocol != "https" {
		t.Fatalf("source = %+v, %v\n%s", read, err, initSourceItem(s))
	}
}

func TestCheckDocumentMarkers(t *testing.T) {
	for dat, want := range map[string]string{
		"projects:\n  a:\n    url: x\n":             "",
		"# --- projects ---\nprojects: {}\n":        "",
		"projects:\n  a:\n    desc: |\n      ---\n": "", // in a value, it is indented
		"projects:\n  a:\n    desc: ---x\n":         "",
		"---\nprojects: {}\n":                       "line 1: a mani config can't have the YAML document marker `---`: remove the line",
		"---\r\nprojects: {}\r\n":                   "line 1: a mani config can't have the YAML document marker `---`",
		"# comment\n--- # start\nprojects: {}\n":    "line 2: a mani config can't have the YAML document marker `---`",
		"projects: {}\n...\n":                       "line 2: a mani config can't have the YAML document marker `...`",
		"projects: {}\n---\ntasks: {}\n":            "line 2: a mani config can't have the YAML document marker `---`",
		"projects: {}\n---\t\n":                     "line 2: a mani config can't have the YAML document marker `---`",
		// After a byte order mark
		"\xef\xbb\xbf---\nprojects: {}\n": "line 1: a mani config can't have the YAML document marker `---`",
	} {
		err := checkDocumentMarkers([]byte(dat))
		if want == "" {
			if err != nil {
				t.Errorf("%q: unexpected error: %v", dat, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v; want %q", dat, err, want)
		}
	}
}

func TestYamlQuoteFlow(t *testing.T) {
	// The exclude patterns and tags that `mani init` writes as `[a, b]` must
	// be read back as they are
	values := []string{"alp*", "*-old", "?x", "x?", "[a-c]?", "v[0-9]", "a,b", "{a}", "&x", "!x", "#x", "x #y", "go", "123", "true"}
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = yamlQuoteFlow(v)
	}

	var got []any
	written := "[" + strings.Join(quoted, ", ") + "]"
	if err := yaml.Unmarshal([]byte(written), &got); err != nil {
		t.Fatalf("%s is not valid YAML: %v", written, err)
	}
	want := make([]any, len(values))
	for i, v := range values {
		want[i] = v
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s is read as %v", written, got)
	}
}

func TestReconcileDiscovered_DirectoryOfARepoOfTheSource(t *testing.T) {
	// `mani init --source` without discovery: the directory of a repo of the
	// source holds something that is not a clone of it. It is not added.
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".github", "workflows"), 0755); err != nil {
		t.Fatal(err)
	}
	collected := []Project{
		{Name: ".github", Path: ".github", URL: "git@github.com:acme/.github.git"},
		{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"},
	}
	got, conflicts := reconcileDiscovered(collected, nil, true, "github/acme", root, nil)
	if g := names(got); !equalStrings(g, []string{"api"}) {
		t.Fatalf("names = %v, want [api]", g)
	}
	if len(conflicts) != 1 || conflicts[0].Reason != "the directory .github holds something that is not a git repository" || conflicts[0].Source != "github/acme" {
		t.Fatalf("conflicts = %+v", conflicts)
	}
}

func TestInitMani_DiscoveredClonesOfASource(t *testing.T) {
	// As for `mani refresh`: a clone of a repo that the source leaves out is
	// not added, one of a repo that is gone upstream is reported, and a second
	// clone of a repo of the source is not a project of its own, also through
	// an ssh host alias
	fakeGH(t)
	fakeSSHConfig(t, map[string]string{"work": "github.com"}, true)

	ws := t.TempDir()
	for dir, url := range map[string]string{
		"alpha":        "git@github.com:mani-bot/alpha.git",
		"misc/alpha-w": "git@work:mani-bot/alpha.git",      // a second clone
		"beta":         "git@github.com:mani-bot/beta.git", // excluded
		"beta-w":       "git@work:mani-bot/beta.git",
		"gamma-w":      "git@work:mani-bot/gamma.git",     // archived
		"old":          "git@github.com:mani-bot/old.git", // gone
		"old-w":        "git@work:mani-bot/old.git",
	} {
		clone := filepath.Join(ws, dir)
		if err := os.MkdirAll(clone, 0o755); err != nil {
			t.Fatal(err)
		}
		gitIn(t, clone, "init", "-q")
		gitIn(t, clone, "remote", "add", "origin", url)
	}

	projects, conflicts, err := InitMani([]string{ws}, core.InitFlags{
		Source: "github/mani-bot", AutoDiscovery: true, AutoDiscoverySet: true,
		ExcludeArchived: true, ExcludeRepos: []string{"beta"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(projects); !reflect.DeepEqual(got, []string{"alpha"}) {
		t.Fatalf("projects = %v, want [alpha]", got)
	}
	gone := map[string]string{}
	for _, c := range conflicts {
		if !c.Gone || !c.NameFree || c.Source != "github/mani-bot" {
			t.Errorf("conflict = %+v, want a clone of a repo that is gone", c)
		}
		gone[c.Project.URL] = c.ClonedIn
	}
	if want := map[string]string{"git@github.com:mani-bot/old.git": "old", "git@work:mani-bot/old.git": "old-w"}; !reflect.DeepEqual(gone, want) {
		t.Fatalf("gone = %v, want %v", gone, want)
	}
}

func TestWriteNewFile(t *testing.T) {
	// A config that is made while `mani init` fetches a listing is not
	// overwritten
	path := filepath.Join(t.TempDir(), "mani.yaml")
	if err := writeNewFile(path, []byte("a: 1\n")); err != nil {
		t.Fatal(err)
	}
	if err := writeNewFile(path, []byte("b: 2\n")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err = %v, want fs.ErrExist", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "a: 1\n" {
		t.Fatalf("the file was overwritten: %q", got)
	}
}

// fakeGH puts the gh of the integration tests on PATH, which lists the repos
// of github-org/acme and of the user mani-bot.
func fakeGH(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("gh is faked with a shell script")
	}
	bin := t.TempDir()
	gh, err := os.ReadFile(filepath.Join("..", "..", "test", "scripts", "gh"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), gh, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestInitMani_SourcePathWithAVariable(t *testing.T) {
	// The directory of a repo is its path as mani resolves it: $CODE/alpha
	// holds a clone of another repo, and alpha is not added
	fakeGH(t)
	code := t.TempDir()
	t.Setenv("CODE", code)
	alpha := filepath.Join(code, "alpha")
	if err := os.MkdirAll(alpha, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, alpha, "init", "-q")
	gitIn(t, alpha, "remote", "add", "origin", "git@github.com:other/thing.git")

	projects, conflicts, err := InitMani([]string{t.TempDir()}, core.InitFlags{
		Source: "github-org/acme", SourcePath: "$CODE", ExcludeArchived: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(projects); !reflect.DeepEqual(got, []string{"beta"}) {
		t.Fatalf("projects = %v, want [beta]", got)
	}
	want := "the directory $CODE/alpha holds a clone of git@github.com:other/thing.git"
	if len(conflicts) != 1 || conflicts[0].Reason != want {
		t.Fatalf("conflicts = %+v, want one with %q", conflicts, want)
	}
}

func TestInitMani_ExcludesWithBlanks(t *testing.T) {
	// --exclude-repos 'alpha, beta' is alpha and beta, as pflag gives the
	// blank after the comma with beta
	fakeGH(t)
	dir := t.TempDir()
	projects, _, err := InitMani([]string{dir}, core.InitFlags{
		Source: "github-org/acme", ExcludeArchived: true,
		ExcludeRepos: []string{"alpha", " beta "}, ExcludeTopics: []string{" go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 0 {
		t.Fatalf("projects = %v, want none", names(projects))
	}
	config, err := os.ReadFile(filepath.Join(dir, "mani.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), "repos: [alpha, beta]") || !strings.Contains(string(config), "topics: [go]") {
		t.Fatalf("the exclusions are not written trimmed:\n%s", config)
	}
}

func TestInitMani_TagsFromWithBlanks(t *testing.T) {
	fakeGH(t)
	dir := t.TempDir()
	if _, _, err := InitMani([]string{dir}, core.InitFlags{Source: "github-org/acme", ExcludeArchived: true, TagsFrom: []string{"topics", " fork "}}); err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(filepath.Join(dir, "mani.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), "tags_from: [fork, topics]") {
		t.Fatalf("tags_from is not written trimmed:\n%s", config)
	}
}

func TestInitMani_GitignoreOfPathsOutsideTheRepo(t *testing.T) {
	// Only the directories of projects in the repo are written to its
	// .gitignore, relative to it
	fakeGH(t)
	for sourcePath, want := range map[string][]string{
		filepath.Join(t.TempDir(), "code"): nil,
		"../code":                          nil,
		"libs":                             {"libs/alpha", "libs/beta"},
	} {
		dir := t.TempDir()
		gitIn(t, dir, "init", "-q")
		if _, _, err := InitMani([]string{dir}, core.InitFlags{Source: "github-org/acme", SourcePath: sourcePath, ExcludeArchived: true, SyncGitignore: true}); err != nil {
			t.Fatal(err)
		}
		gitignore, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
		var got []string
		for _, line := range strings.Split(string(gitignore), "\n") {
			if line != "" && !strings.HasPrefix(line, "#") {
				got = append(got, line)
			}
		}
		slices.Sort(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("--source-path %s: .gitignore has %q, want %q", sourcePath, got, want)
		}
	}
}

func TestReconcileDiscovered_PathsThatManiExpands(t *testing.T) {
	// mani expands the path of a project: a `$` is an environment variable,
	// and ~ the home directory. A clone in such a directory is reported, as
	// it would be taken for another directory.
	discovered := []Project{
		{Name: "fine", Path: "fine"},
		{Name: "a$b", Path: "a$b"},
		{Name: "y", Path: "we$ird/y"},
		{Name: "q", Path: "~/z/q"},
		{Name: "~", Path: "~"},
		{Name: "tilde~", Path: "x/tilde~"},
	}
	got, conflicts := reconcileDiscovered(nil, discovered, false, "", noDisk(t), nil)
	if g := names(got); !equalStrings(g, []string{"fine", "tilde~"}) {
		t.Fatalf("names = %v, want [fine tilde~]", g)
	}
	var reasons []string
	for _, c := range conflicts {
		if !c.Rename {
			t.Errorf("conflict = %+v, want one to rename", c)
		}
		reasons = append(reasons, c.Reason)
	}
	want := []string{
		"its path a$b has a `$`, which mani reads as an environment variable",
		"its path we$ird/y has a `$`, which mani reads as an environment variable",
		"its path ~/z/q starts with `~`, which mani reads as the home directory",
		"its path ~ starts with `~`, which mani reads as the home directory",
	}
	if !reflect.DeepEqual(reasons, want) {
		t.Fatalf("reasons = %q\nwant %q", reasons, want)
	}
}

func TestReconcileDiscovered_RepoOfASourceClonedInAPathThatManiExpands(t *testing.T) {
	// The repo of the source can't be added where it is cloned, which mani
	// would read as another directory: once its directory is renamed
	collected := []Project{{Name: "api", Path: "api", URL: "git@github.com:acme/api.git"}}
	discovered := []Project{{Name: "api", Path: "we$ird/api", URL: "git@github.com:acme/api.git"}}
	known := func(host string) bool { return host == "github.com" }
	got, conflicts := reconcileDiscovered(collected, discovered, true, "github/acme", noDisk(t), known)
	if len(got) != 0 || len(conflicts) != 1 {
		t.Fatalf("projects = %v, conflicts = %+v; want one conflict", names(got), conflicts)
	}
	want := "it is cloned in we$ird/api, whose path has a `$`, which mani reads as an environment variable"
	if c := conflicts[0]; !c.Rename || c.Reason != want {
		t.Fatalf("conflict = %+v, want one to rename with %q", c, want)
	}
}

func TestInitMani_NextToAConfigOfAnotherName(t *testing.T) {
	// mani.yaml would be found before the config that is there, which would
	// no longer be used
	for _, name := range ACCEPTABLE_FILE_NAMES {
		dir := t.TempDir()
		input := "projects:\n  keep:\n    path: keep\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(input), 0o644); err != nil {
			t.Fatal(err)
		}
		_, _, err := InitMani([]string{dir}, core.InitFlags{AutoDiscovery: true})
		var already *core.AlreadyManiDirectory
		if !errors.As(err, &already) || already.File != name {
			t.Errorf("%s: err = %v, want AlreadyManiDirectory with it", name, err)
		}
		entries, _ := os.ReadDir(dir)
		if len(entries) != 1 {
			t.Errorf("%s: files = %v, want only it", name, entries)
		}
	}
}

func TestReadConfig_ProjectsThatTargetsAndTasksName(t *testing.T) {
	// A target or a task that names a project that doesn't exist would fail
	// when it runs. One of the user config, which every workspace imports,
	// may name a project of another workspace.
	_, _, err := readTestConfig(t, map[string]string{
		"mani.yaml": `projects:
  alpha:
    path: alpha
targets:
  backend:
    projects: [delta, alpha]
  ok:
    projects: [alpha]
tasks:
  hi:
    cmd: echo hi
    target:
      projects: [delta, gamma]
  ho:
    cmd: echo ho
    target: backend
`,
	})
	if err == nil {
		t.Fatal("no error for projects that don't exist")
	}
	for _, want := range []string{"cannot find projects `delta`\\n", "cannot find projects `delta`, `gamma`"} {
		if !strings.Contains(core.Strip(err.Error()), strings.TrimSuffix(want, "\\n")) {
			t.Errorf("err = %v, want one containing %q", err, want)
		}
	}
	if n := strings.Count(core.Strip(err.Error()), "cannot find projects"); n != 2 {
		t.Errorf("err = %v, want 2 errors, of the target and of the task", err)
	}

	// Of the user config
	_, _, err = readTestConfig(t, map[string]string{
		"mani.yaml":        "projects:\n  alpha:\n    path: alpha\n",
		"user-config.yaml": "targets:\n  elsewhere:\n    projects: [delta]\ntasks:\n  there:\n    cmd: echo\n    target:\n      projects: [delta]\n",
	})
	if err != nil {
		t.Fatalf("user config: %v", err)
	}
}

func TestGetUserConfigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "user.yaml")
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}

	got, err := getUserConfigFile(path)
	if err != nil || got == nil || *got != path {
		t.Fatalf("got %v, %v", got, err)
	}

	// Relative to the current directory, and returned absolute
	t.Chdir(dir)
	got, err = getUserConfigFile("user.yaml")
	if err != nil || got == nil || *got != path {
		t.Fatalf("relative: got %v, %v", got, err)
	}

	// A `~` at the start is the home directory
	t.Setenv("HOME", dir)
	got, err = getUserConfigFile("~/user.yaml")
	if err != nil || got == nil || *got != path {
		t.Fatalf("with ~: got %v, %v", got, err)
	}

	// A typo isn't taken for no user config
	if _, err := getUserConfigFile(filepath.Join(dir, "persnal.yaml")); err == nil || !strings.Contains(err.Error(), "doesn't exist") {
		t.Fatalf("err = %v", err)
	}
}

func TestReadConfig_ConfigPathWithADollar(t *testing.T) {
	// A `$` is a character of the path: the shell expands what it should
	dir := filepath.Join(t.TempDir(), "a$b")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mani.yaml"), []byte("projects:\n  app:\n    path: .\n"), 0644); err != nil {
		t.Fatal(err)
	}
	userConfig := filepath.Join(t.TempDir(), "user.yaml")
	if err := os.WriteFile(userConfig, nil, 0644); err != nil {
		t.Fatal(err)
	}

	config, err := ReadConfig(filepath.Join(dir, "mani.yaml"), userConfig, false)
	if err != nil {
		t.Fatal(err)
	}
	if config.Path != filepath.Join(dir, "mani.yaml") {
		t.Errorf("path %s", config.Path)
	}
}
