package dao

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/alajmo/mani/core"
)

func TestAddProject_AppendsPreservingFormatting(t *testing.T) {
	input := `# my workspace
projects:
  # hand-written
  repo-a:
    url: git@github.com:org/repo-a.git
    tags: [core]

tasks:
  hello:
    cmd: |
      echo hi
`
	path := writeConfig(t, input)

	err := AddProject(path, Project{
		Name: "repo-b",
		Path: "repo-b",
		URL:  "git@github.com:org/repo-b.git",
		Tags: []string{"backend"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	want := `# my workspace
projects:
  # hand-written
  repo-a:
    url: git@github.com:org/repo-a.git
    tags: [core]

  repo-b:
    url: git@github.com:org/repo-b.git
    tags: [backend]

tasks:
  hello:
    cmd: |
      echo hi
`
	if got := readConfig(t, path); got != want {
		t.Fatalf("add mismatch\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}
}

func TestAddProject_PathOmittedWhenEqualToName(t *testing.T) {
	path := writeConfig(t, "projects:\n  a:\n    url: x\n")
	if err := AddProject(path, Project{Name: "b", Path: "b"}, nil); err != nil {
		t.Fatal(err)
	}
	// path == name, no url/tags/desc -> bare key, nothing else emitted.
	want := "projects:\n  a:\n    url: x\n\n  b:\n"
	if got := readConfig(t, path); got != want {
		t.Fatalf("mismatch\n--- want ---\n%q\n--- got ---\n%q", want, got)
	}
}

func TestAddProject_CustomPathIsWritten(t *testing.T) {
	path := writeConfig(t, "projects:\n  a:\n    url: x\n")
	if err := AddProject(path, Project{Name: "b", Path: "libs/b", Desc: "lib"}, nil); err != nil {
		t.Fatal(err)
	}
	want := "projects:\n  a:\n    url: x\n\n  b:\n    path: libs/b\n    desc: lib\n"
	if got := readConfig(t, path); got != want {
		t.Fatalf("mismatch\n--- want ---\n%q\n--- got ---\n%q", want, got)
	}
}

func TestAddProject_PopulatesEmptyProjectsBlock(t *testing.T) {
	path := writeConfig(t, "sources:\n  - source: github/org\nprojects:\ntasks:\n  t:\n    cmd: x\n")
	if err := AddProject(path, Project{Name: "a", Path: "a", URL: "u"}, nil); err != nil {
		t.Fatal(err)
	}
	want := "sources:\n  - source: github/org\nprojects:\n  a:\n    url: u\ntasks:\n  t:\n    cmd: x\n"
	if got := readConfig(t, path); got != want {
		t.Fatalf("mismatch\n--- want ---\n%q\n--- got ---\n%q", want, got)
	}
}

func TestAddProject_DuplicateErrors(t *testing.T) {
	path := writeConfig(t, "projects:\n  a:\n    url: x\n")
	err := AddProject(path, Project{Name: "a", Path: "a", URL: "y"}, nil)
	var dup *core.ProjectAlreadyExists
	if !errors.As(err, &dup) {
		t.Fatalf("expected ProjectAlreadyExists, got %v", err)
	}
	// File must be untouched on error.
	if got := readConfig(t, path); got != "projects:\n  a:\n    url: x\n" {
		t.Fatalf("file was modified on duplicate add: %q", got)
	}
}

func TestRemoveProject_KeepsCommentAbove(t *testing.T) {
	input := `projects:
  repo-a:
    url: a

  # belongs to repo-b
  repo-b:
    url: b
  repo-c:
    url: c
tasks:
  t:
    cmd: x
`
	path := writeConfig(t, input)
	if err := RemoveProject(path, "repo-b"); err != nil {
		t.Fatal(err)
	}

	// A comment is never removed, also not the one about the project
	want := `projects:
  repo-a:
    url: a

  # belongs to repo-b
  repo-c:
    url: c
tasks:
  t:
    cmd: x
`
	if got := readConfig(t, path); got != want {
		t.Fatalf("remove mismatch\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}
}

func TestRemoveProject_NotFoundErrors(t *testing.T) {
	path := writeConfig(t, "projects:\n  a:\n    url: x\n")
	err := RemoveProject(path, "missing")
	var nf *core.ProjectNotFound
	if !errors.As(err, &nf) {
		t.Fatalf("expected ProjectNotFound, got %v", err)
	}
	if got := readConfig(t, path); got != "projects:\n  a:\n    url: x\n" {
		t.Fatalf("file was modified on not-found remove: %q", got)
	}
}

func TestIsRemoteURL(t *testing.T) {
	urls := []string{
		"https://github.com/alajmo/mani.git",
		"https://github.com/alajmo/mani",
		"http://example.com/x.git",
		"ssh://git@host:2222/org/repo.git",
		"git://example.com/repo.git",
		"git@github.com:alajmo/mani.git",
		"github.com:alajmo/mani.git",
		"git.example.com:team/tool",
	}
	for _, u := range urls {
		if !IsRemoteURL(u) {
			t.Errorf("IsRemoteURL(%q) = false, want true", u)
		}
	}
	// An ssh host alias without a dot is a name, as is anything without an
	// owner and a repo
	names := []string{"kaka", "my-repo", "my_lib", "mani", "libs-foo", "work:acme/api", "v1.2:x", "a.b/c:d/e", `C:\repos\x`}
	for _, n := range names {
		if IsRemoteURL(n) {
			t.Errorf("IsRemoteURL(%q) = true, want false (plain name)", n)
		}
	}
}

func TestProjectNameFromURL(t *testing.T) {
	cases := map[string]string{
		"https://github.com/alajmo/mani.git":          "mani",
		"https://github.com/alajmo/mani":              "mani",
		"https://github.com/alajmo/mani/":             "mani",
		"git@github.com:alajmo/mani.git":              "mani",
		"ssh://git@host:2222/org/repo.git":            "repo",
		"git://example.com/foo-bar.git":               "foo-bar",
		"https://user:secret@github.com":              "",
		"https://user:secret word@github.com/":        "",
		"https://user:secret word@github.com/a/b.git": "b",
	}
	for in, want := range cases {
		if got := ProjectNameFromURL(in); got != want {
			t.Errorf("ProjectNameFromURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRemoveProject_NoProjectsBlockErrors(t *testing.T) {
	path := writeConfig(t, "tasks:\n  t:\n    cmd: x\n")
	err := RemoveProject(path, "a")
	var nf *core.ProjectNotFound
	if !errors.As(err, &nf) {
		t.Fatalf("expected ProjectNotFound, got %v", err)
	}
}

// A config that uses lists at the indentation of their key, which is how many
// formatters write them. Adding and removing a project must leave everything
// else as it is.
const indentlessConfig = `import:
- shared.yaml

projects:
  foo:
    url: x
    tags:
    - a
    - b
    desc: hello
  bar:
    url: y

tasks:
  t:
    env:
      A: 1
    commands:
    - name: one
      cmd: echo 1
    - cmd: echo 2
    desc: after
`

func TestAddProject_IndentlessSequences(t *testing.T) {
	path := writeConfig(t, indentlessConfig)

	if err := AddProject(path, Project{Name: "new", Path: "new", URL: "u"}, nil); err != nil {
		t.Fatal(err)
	}

	want := strings.Replace(indentlessConfig, "  bar:\n    url: y\n", "  bar:\n    url: y\n\n  new:\n    url: u\n", 1)
	if got := readConfig(t, path); got != want {
		t.Fatalf("unexpected config\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}
}

func TestRemoveProject_IndentlessSequences(t *testing.T) {
	path := writeConfig(t, indentlessConfig)

	if err := RemoveProject(path, "foo"); err != nil {
		t.Fatal(err)
	}

	want := strings.Replace(indentlessConfig, "  foo:\n    url: x\n    tags:\n    - a\n    - b\n    desc: hello\n", "", 1)
	if got := readConfig(t, path); got != want {
		t.Fatalf("unexpected config\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}
}

func TestAddProject_DocumentMarker(t *testing.T) {
	// A config with a document marker is not edited: with only a marker and
	// comments, the project would be added before the marker, as a document
	// of its own
	for _, input := range []string{"---\nprojects:\n  foo:\n    url: x\n", "---\n# workspace\n"} {
		path := writeConfig(t, input)

		err := AddProject(path, Project{Name: "new", Path: "new", URL: "u"}, nil)
		if err == nil || !strings.Contains(err.Error(), "the document marker `---` is not supported (line 1)") {
			t.Fatalf("%q: err = %v; expected the marker to be refused", input, err)
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("%q: the config was modified: %q", input, got)
		}
	}
}

func TestAddProject_MultiLineDescription(t *testing.T) {
	path := writeConfig(t, "projects:\n  foo:\n    url: x\n")

	desc := "line one\nline two: with \"quotes\" and a # hash\n"
	if err := AddProject(path, Project{Name: "new", Path: "new", URL: "u", Desc: desc}, nil); err != nil {
		t.Fatal(err)
	}

	var config struct {
		Projects map[string]struct {
			Desc string `yaml:"desc"`
		} `yaml:"projects"`
	}
	if err := yaml.Unmarshal([]byte(readConfig(t, path)), &config); err != nil {
		t.Fatalf("config is not valid YAML: %v\n%s", err, readConfig(t, path))
	}
	if got := config.Projects["new"].Desc; got != desc {
		t.Fatalf("desc = %q; want %q", got, desc)
	}
}

func TestYamlQuote_SingleLine(t *testing.T) {
	for _, s := range []string{
		"plain",
		"a: b",
		"- dash",
		"line one\nline two",
		"trailing newline\n",
		strings.Repeat("a long description ", 20) + "\nwith a second line",
		"tab\there and \"quotes\" and 'single' and \\ backslash",
		"unicode ü → ✓\nsecond",
		"🚀: launch",
		"x\u0085y",
		"bell\a",
	} {
		quoted := yamlQuote(s)
		if strings.Contains(quoted, "\n") {
			t.Errorf("%q is quoted over several lines: %q", s, quoted)
		}

		var got struct {
			Value string `yaml:"value"`
		}
		if err := yaml.Unmarshal([]byte("value: "+quoted+"\n"), &got); err != nil {
			t.Errorf("%q: quoted as %s, which is not valid YAML: %v", s, quoted, err)
		} else if got.Value != s {
			t.Errorf("%q: quoted as %s, which reads back as %q", s, quoted, got.Value)
		}
	}
}

func TestAddProject_SymlinkedConfig(t *testing.T) {
	target := writeConfig(t, "projects:\n  foo:\n    url: x\n")
	link := filepath.Join(t.TempDir(), "mani.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	if err := AddProject(link, Project{Name: "new", Path: "new", URL: "u"}, nil); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the config is no longer a symlink (%v, %v)", info.Mode(), err)
	}
	if got := readConfig(t, target); !strings.Contains(got, "  new:\n    url: u\n") {
		t.Fatalf("the file the symlink points to was not updated:\n%s", got)
	}
}

// A layout the editor can't follow is refused, and the config left as it is.
func TestAddProject_UnsupportedProjectsLayout(t *testing.T) {
	for _, input := range []string{
		"projects: {foo: {url: x}}\n",
		"projects:\n  foo:\n    url: x\n  ? [a, b]\n  : url: y\n",
	} {
		path := writeConfig(t, input)

		err := AddProject(path, Project{Name: "new", Path: "new", URL: "u"}, nil)
		if err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Errorf("%q: expected an unsupported layout error, got %v", input, err)
		}
		if got := readConfig(t, path); got != input {
			t.Errorf("%q: the config was modified:\n%s", input, got)
		}
	}
}

func TestVerifyProjectEdit(t *testing.T) {
	newProject := []Project{{Name: "new", URL: "u"}}
	before := "shell: bash -c\nprojects:\n  foo:\n    url: x\n    tags:\n    - a\n  bar:\n    url: y\ntasks:\n  t:\n    commands:\n    - cmd: echo 1\n"

	tests := []struct {
		name    string
		after   string
		added   []Project
		removed []string
		wantErr string
	}{
		{name: "nothing changed", after: before},
		{name: "only formatting changed", after: strings.ReplaceAll(before, "    - a", "      - a")},
		{name: "project added", after: strings.Replace(before, "tasks:", "  new:\n    url: u\ntasks:", 1), added: newProject},
		{name: "project removed", after: strings.Replace(before, "  bar:\n    url: y\n", "", 1), removed: []string{"bar"}},
		{
			name:    "list items of another project lost",
			after:   strings.Replace(strings.Replace(before, "    - a\n", "", 1), "tasks:", "  new:\n    url: u\ntasks:", 1),
			added:   newProject,
			wantErr: "project `foo`",
		},
		{
			name:    "task commands lost",
			after:   strings.Replace(strings.Replace(before, "    - cmd: echo 1\n", "", 1), "tasks:", "  new:\n    url: u\ntasks:", 1),
			added:   newProject,
			wantErr: "`tasks`",
		},
		{name: "root key lost", after: strings.Replace(before, "shell: bash -c\n", "", 1), wantErr: "`shell`"},
		{name: "root key added", after: before + "extra: 1\n", wantErr: "`extra`"},
		{name: "unexpected project added", after: strings.Replace(before, "tasks:", "  new:\n    url: u\ntasks:", 1), wantErr: "project `new`"},
		{name: "unexpected project removed", after: strings.Replace(before, "  bar:\n    url: y\n", "", 1), wantErr: "project `bar`"},
		{name: "added project missing", after: before, added: newProject, wantErr: "project `new`"},
		{name: "removed project still there", after: before, removed: []string{"bar"}, wantErr: "project `bar`"},
		{name: "duplicate key", after: strings.Replace(before, "tasks:", "  foo:\n    url: u\ntasks:", 1), added: []Project{{Name: "foo", URL: "u"}}, wantErr: "invalid YAML"},
		{name: "invalid yaml", after: before + "  : :\n - x", wantErr: "invalid YAML"},
		{
			name:  "project added with every field",
			after: strings.Replace(before, "tasks:", "  new:\n    path: libs/new\n    url: u\n    desc: \"a: b\"\n    clone: --depth 1\n    tags: [\"2048\", x]\ntasks:", 1),
			added: []Project{{Name: "new", Path: "libs/new", URL: "u", Desc: "a: b", Clone: "--depth 1", Tags: []string{"2048", "x"}}},
		},
		{name: "project added without fields", after: strings.Replace(before, "tasks:", "  new:\ntasks:", 1), added: []Project{{Name: "new", Path: "new"}}},
		{name: "added project with another url", after: strings.Replace(before, "tasks:", "  new:\n    url: v\ntasks:", 1), added: newProject, wantErr: "can't add project `new` as it is"},
		{name: "added project with a field more", after: strings.Replace(before, "tasks:", "  new:\n    url: u\n    desc: d\ntasks:", 1), added: newProject, wantErr: "can't add project `new` as it is"},
		{name: "added project with a field less", after: strings.Replace(before, "tasks:", "  new:\ntasks:", 1), added: newProject, wantErr: "can't add project `new` as it is"},
		{
			// [2048] is a list with a number
			name:    "added project with a tag that is read as another value",
			after:   strings.Replace(before, "tasks:", "  new:\n    url: u\n    tags: [2048]\ntasks:", 1),
			added:   []Project{{Name: "new", URL: "u", Tags: []string{"2048"}}},
			wantErr: "can't add project `new` as it is",
		},
	}

	for _, tt := range tests {
		err := verifyProjectEdit([]byte(before), []byte(tt.after), tt.added, tt.removed, nil)
		switch {
		case tt.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error: %v", tt.name, err)
		case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
			t.Errorf("%s: got error %v, want one containing %q", tt.name, err, tt.wantErr)
		}
	}
}

func TestEdit_ConfigWithANaN(t *testing.T) {
	// A NaN (.nan) is not equal to itself, and is kept by an edit
	input := "env:\n  X: .nan\ntasks:\n  t:\n    cmd: echo\n    env:\n      Y: [.NaN, 1]\nprojects:\n  a:\n    url: x\n    env:\n      Z: .NAN\n"
	path := writeConfig(t, input)
	if err := AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := RemoveProject(path, "b"); err != nil {
		t.Fatalf("rm: %v", err)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("adding and removing should leave the config as it was:\n%s", got)
	}

	// A NaN that is changed is a change
	after := strings.Replace(input, "X: .nan", "X: 1", 1)
	if err := verifyProjectEdit([]byte(input), []byte(after), nil, nil, nil); err == nil || !strings.Contains(err.Error(), "`env`") {
		t.Fatalf("err = %v; want a change of `env`", err)
	}
}

func TestEdit_KeepsTheGroupOfTheConfig(t *testing.T) {
	// An edit replaces the file: the new one has the owner and the group of
	// the old one
	if runtime.GOOS == "windows" {
		t.Skip("files have no group")
	}
	groups, err := os.Getgroups()
	if err != nil {
		t.Skip(err)
	}
	other := -1
	for _, g := range groups {
		if g != os.Getgid() {
			other = g
			break
		}
	}
	if other < 0 {
		t.Skip("the user is in no group but their own")
	}

	path := writeConfig(t, "projects:\n  a:\n    url: x\n")
	if err := os.Chown(path, -1, other); err != nil {
		t.Skip(err)
	}
	if err := AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if uid, gid, _, ok := fileOwner(fi); !ok || uid != os.Getuid() || gid != other {
		t.Fatalf("owner = %d:%d, want %d:%d", uid, gid, os.Getuid(), other)
	}
}

func TestEdit_ConfigWithHardLinks(t *testing.T) {
	// The other links would keep the old config: nothing is written
	if runtime.GOOS == "windows" {
		t.Skip("hard links are not told")
	}
	input := "projects:\n  a:\n    url: x\n"
	path := writeConfig(t, input)
	link := filepath.Join(t.TempDir(), "shared.yaml")
	if err := os.Link(path, link); err != nil {
		t.Skip(err)
	}

	err := AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil)
	if want := "has 2 hard links"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want one containing %q", err, want)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("the config was modified: %q", got)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("files next to the config: %v, want only the config", entries)
	}
}

func TestEdit_ReadOnlyConfig(t *testing.T) {
	// A config that can't be written to is not edited, as a write to it would
	// fail: an edit replaces the file, which only takes the directory to be
	// writable
	if os.Geteuid() == 0 {
		t.Skip("root can write to any file")
	}
	input := "sources:\n  - source: github/acme\nprojects:\n  a:\n    url: git@github.com:acme/a.git\n"
	path := writeConfig(t, input)
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}

	asked := false
	confirm := func([]Project) (bool, error) { asked = true; return true, nil }
	listed := fixedFetch([]Project{{Name: "b", Path: "b", URL: "git@github.com:acme/b.git"}})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	_, inConfig := ProjectInConfig(path, "a")
	_, refreshErr := refreshMani(path, false, false, listed, nil, nil, nil)
	_, pruneErr := refreshMani(path, true, false, listed, nil, nil, confirm)
	for what, err := range map[string]error{
		"add":       AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil),
		"rm":        RemoveProject(path, "a"),
		"in config": inConfig,
		"refresh":   refreshErr,
		"prune":     pruneErr,
	} {
		if want := "the config can't be written"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want one containing %q", what, err, want)
		}
	}
	if asked {
		t.Error("asked to confirm a prune of a config that can't be written")
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("the config was modified: %q", got)
	}

	// A dry run writes nothing
	if _, err := refreshMani(path, false, true, listed, nil, nil, nil); err != nil {
		t.Fatalf("dry run: %v", err)
	}
}

func TestEdit_ConfigInADirectoryThatIsReadOnly(t *testing.T) {
	// The new file that replaces the config can't be made: that is said
	// before anything is asked
	if os.Geteuid() == 0 {
		t.Skip("root can write to any directory")
	}
	input := "projects:\n  a:\n    url: x\n"
	path := writeConfig(t, input)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	_, inConfig := ProjectInConfig(path, "a")
	for what, err := range map[string]error{
		"add":       AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil),
		"in config": inConfig,
	} {
		if want := "the directory of the config can't be written to"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want one containing %q", what, err, want)
		}
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("the config was modified: %q", got)
	}
}

func TestEdit_TabAfterTheColonOfAKey(t *testing.T) {
	// A tab is a blank after the colon of a key, as a space is
	for _, input := range []string{
		"projects:\t# managed\n  a:\n    url: x\n",
		"projects:\n  a:\t\n    url: x\n    desc:\t|\n      text\n\n      more\n  b:\n    url: y\n",
	} {
		path := writeConfig(t, input)
		if err := AddProject(path, Project{Name: "new", Path: "new", URL: "u"}, nil); err != nil {
			t.Errorf("%q: add: %v", input, err)
			continue
		}
		if err := RemoveProject(path, "new"); err != nil {
			t.Errorf("%q: rm: %v", input, err)
		}
	}
}

func TestYamlQuote_PrintableCharactersAsTheyAre(t *testing.T) {
	// yaml.Marshal escapes an emoji (\U0001F680), which YAML writes as it is
	for s, want := range map[string]string{
		"rocket🚀":          "rocket🚀",
		"café":             "café",
		"launch 🚀 at noon": "launch 🚀 at noon",
		"🚀: launch":        `"🚀: launch"`,
		"yes":              `"yes"`,
		"- 🚀":              `"- 🚀"`,
	} {
		if got := yamlQuote(s); got != want {
			t.Errorf("yamlQuote(%q) = %s, want %s", s, got, want)
		}
	}
}

func TestEdit_ProjectNamesWithEmojiAndEscapes(t *testing.T) {
	// A project with an emoji in its name is written as it is, and a key with
	// escapes (written by mani before) is read as YAML reads it: the config
	// can be edited
	for _, input := range []string{
		"projects:\n  \"rocket\\U0001F680\":\n    url: x\n",
		"projects:\n  \"x\\Ny\":\n    url: x\n",
		"projects:\n  rocket🚀:\n    url: x\n",
	} {
		path := writeConfig(t, input)
		if err := AddProject(path, Project{Name: "new", Path: "new", URL: "u"}, nil); err != nil {
			t.Errorf("%q: add: %v", input, err)
			continue
		}
		if err := RemoveProject(path, "new"); err != nil {
			t.Errorf("%q: rm: %v", input, err)
		}
		if got := readConfig(t, path); got != input {
			t.Errorf("%q: adding and removing changed the config: %q", input, got)
		}
	}

	path := writeConfig(t, "projects:\n")
	if err := AddProject(path, Project{Name: "rocket🚀", Path: "rocket🚀", URL: "u", Desc: "Launch 🚀"}, nil); err != nil {
		t.Fatal(err)
	}
	if got, want := readConfig(t, path), "projects:\n  rocket🚀:\n    url: u\n    desc: Launch 🚀\n"; got != want {
		t.Fatalf("config = %q, want %q", got, want)
	}
	if err := RemoveProject(path, "rocket🚀"); err != nil {
		t.Fatal(err)
	}
}

func TestAddRemoveProject_NameThatNeedsQuoting(t *testing.T) {
	input := "projects:\n  a:\n    url: x\n"
	path := writeConfig(t, input)

	for _, name := range []string{"yes", "2048", "we: ird"} {
		if err := AddProject(path, Project{Name: name, Path: name, URL: "u", Tags: []string{"a]b", "c"}}, nil); err != nil {
			t.Fatalf("add %q: %v", name, err)
		}
		if err := AddProject(path, Project{Name: name, Path: name, URL: "u"}, nil); !errors.As(err, new(*core.ProjectAlreadyExists)) {
			t.Fatalf("add %q again: got %v, want ProjectAlreadyExists", name, err)
		}
	}
	for _, name := range []string{"yes", "2048", "we: ird"} {
		if err := RemoveProject(path, name); err != nil {
			t.Fatalf("remove %q: %v", name, err)
		}
	}

	if got := readConfig(t, path); got != input {
		t.Fatalf("adding and removing should leave the config as it was:\n%s", got)
	}
}

func TestAddProject_NameThatYAMLReadsAsAnotherValue(t *testing.T) {
	// As a key without quotes, YAML reads such a name as another value than
	// the name, as yaml.v3 does when an edit is checked: 1.0: is the number 1
	input := "projects:\n  a:\n    url: x\n"
	path := writeConfig(t, input)
	for name, readAs := range map[string]string{
		"1.0":        "the number 1",
		"0x10":       "the number 16",
		"1e3":        "the number 1000",
		"01":         "the number 1",
		".inf":       "the number +Inf",
		"True":       "the boolean true",
		"null":       "null",
		"~":          "null",
		"2024-01-01": "a timestamp",
		"<<":         "a merge key",
	} {
		err := AddProject(path, Project{Name: name, Path: "b", URL: "y"}, nil)
		var invalid *core.ProjectNameInvalid
		if !errors.As(err, &invalid) || invalid.Name != name || invalid.ReadAs != readAs {
			t.Errorf("name %q: err = %v; want ProjectNameInvalid read as %q", name, err, readAs)
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("name %q: the config was modified: %q", name, got)
		}
	}

	err := AddProject(path, Project{Name: "1.0", Path: "b", URL: "y"}, nil)
	if want := "invalid project name `1.0`: YAML reads it as the number 1, and a project name must be read as itself"; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}

	// A name that is read back as it is, is a name
	for _, name := range []string{"2048", "true", "1.5", "-1", "v1.0", "yes"} {
		if err := AddProject(path, Project{Name: name, Path: "dir-" + name, URL: "y"}, nil); err != nil {
			t.Errorf("name %q: %v", name, err)
		}
	}
}

func TestEdit_ConfigWithAProjectNameThatYAMLReadsAsAnotherValue(t *testing.T) {
	// The keys 1.0 and 1 would be one project to the check of an edit. A
	// config with a project of such a name, quoted or not, can't be edited
	// until the project is renamed.
	for _, key := range []string{"1.0", "True", "0x10", "~", "2024-01-02", `"1.0"`, `'True'`, `"null"`} {
		name := strings.Trim(key, `"'`)
		input := "projects:\n  " + key + ":\n    url: x\n  b:\n    url: y\n"
		path := writeConfig(t, input)

		errs := map[string]error{
			"add": AddProject(path, Project{Name: "new", Path: "new", URL: "u"}, nil),
			"rm":  RemoveProject(path, "b"),
		}
		_, errs["in config"] = ProjectInConfig(path, "b")
		for what, err := range errs {
			if want := "invalid project name `" + name + "`: YAML reads it as"; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s, %s: err = %v; want one containing %q", key, what, err, want)
			}
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("%s: the config was modified: %q", key, got)
		}
	}

	// A name that is read back as it is, quoted or not, is a name
	for _, key := range []string{"2048", `"2048"`, "true", "1.5"} {
		input := "projects:\n  " + key + ":\n    url: x\n  b:\n    url: y\n"
		path := writeConfig(t, input)
		if err := AddProject(path, Project{Name: "new", Path: "new", URL: "u"}, nil); err != nil {
			t.Errorf("%s: add: %v", key, err)
		}
		if err := RemoveProject(path, "b"); err != nil {
			t.Errorf("%s: rm: %v", key, err)
		}
		if err := RemoveProject(path, strings.Trim(key, `"`)); err != nil {
			t.Errorf("%s: rm itself: %v", key, err)
		}
	}
}

func TestFindVCSystems_SkipsUnreadableDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read any directory")
	}

	root := t.TempDir()
	for _, dir := range []string{"repo/.git", "data/pg/inner", "data/other/.git"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	locked := filepath.Join(root, "data", "pg")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0755) })

	projects, err := FindVCSystems(root)
	if err != nil {
		t.Fatalf("an unreadable directory should be skipped, got: %v", err)
	}

	var paths []string
	for _, p := range projects {
		paths = append(paths, filepath.ToSlash(p.Path))
	}
	sort.Strings(paths)
	if want := []string{"data/other", "repo"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("found %v; want %v", paths, want)
	}
}

func TestFindVCSystems_SubmodulesAndWorktrees(t *testing.T) {
	// A submodule belongs to the repo that it's a submodule of, and a
	// worktree to its repo: neither is a project of its own. A worktree of a
	// bare repo is not one either. A repo whose git dir is elsewhere is.
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	for _, kv := range [][2]string{{"GIT_AUTHOR_NAME", "t"}, {"GIT_AUTHOR_EMAIL", "t@example.com"}, {"GIT_COMMITTER_NAME", "t"}, {"GIT_COMMITTER_EMAIL", "t@example.com"}, {"GIT_CONFIG_NOSYSTEM", "1"}, {"GIT_CONFIG_GLOBAL", os.DevNull}} {
		t.Setenv(kv[0], kv[1])
	}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "protocol.file.allow=always", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	tmp := t.TempDir()
	upstream := filepath.Join(tmp, "upstream")
	ws := filepath.Join(tmp, "ws")
	for _, dir := range []string{upstream, ws} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	git(upstream, "init", "-q")
	git(upstream, "commit", "-q", "--allow-empty", "-m", "x")

	// The workspace is a repo with submodules, one with a slash in its name
	git(ws, "init", "-q")
	git(ws, "submodule", "-q", "add", upstream, "vendor/lib")
	git(ws, "submodule", "-q", "add", "--name", "libs/b", upstream, "libs/b")

	// A repo, with a worktree next to it
	git(ws, "clone", "-q", upstream, "app")
	git(filepath.Join(ws, "app"), "worktree", "add", "-q", "-b", "feat", "../app-feat")

	// A bare repo, with worktrees next to it
	git(ws, "clone", "-q", "--bare", upstream, "tool.git")
	git(filepath.Join(ws, "tool.git"), "worktree", "add", "-q", "../tool-main", "main")
	git(filepath.Join(ws, "tool.git"), "worktree", "add", "-q", "-b", "feat", "../tool-feat")

	// A repo whose git dir is outside of it
	git(ws, "init", "-q", "--separate-git-dir", filepath.Join(tmp, "elsewhere.git"), "separate")

	projects, err := FindVCSystems(ws)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, p := range projects {
		paths = append(paths, filepath.ToSlash(p.Path))
	}
	sort.Strings(paths)
	if want := []string{"app", "separate"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("found %v; want %v", paths, want)
	}
	for _, p := range projects {
		if p.Path == "app" && (len(p.WorktreeList) != 1 || p.WorktreeList[0].Path != "../app-feat") {
			t.Fatalf("worktrees of app = %+v", p.WorktreeList)
		}
	}
}

// Project names that YAML doesn't read as strings (a number, a boolean, a
// date) are common, `mani init` wrote them without quotes. They must not keep
// other projects from being edited.
func TestAddRemoveProject_NonStringProjectKeys(t *testing.T) {
	// Keys that are read back as they are written. A timestamp is not: see
	// TestEdit_ConfigWithAProjectNameThatYAMLReadsAsAnotherValue.
	input := "projects:\n  2048:\n    url: git@github.com:me/2048.git\n  true:\n    url: x\n  1.5:\n    url: y\n  other:\n    url: z\n    env:\n      1: one\n"
	path := writeConfig(t, input)

	if err := AddProject(path, Project{Name: "new", Path: "new", URL: "u"}, nil); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := RemoveProject(path, "other"); err != nil {
		t.Fatalf("remove another project: %v", err)
	}
	if err := RemoveProject(path, "2048"); err != nil {
		t.Fatalf("remove the project with the numeric name: %v", err)
	}

	want := "projects:\n  true:\n    url: x\n  1.5:\n    url: y\n\n  new:\n    url: u\n"
	if got := readConfig(t, path); got != want {
		t.Fatalf("unexpected config\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}
}

func TestAddProject_ExplicitNullProjects(t *testing.T) {
	// `projects:` without a value can be filled in. An explicit null can't: the
	// projects would be written after the `~`.
	path := writeConfig(t, "projects:\ntasks:\n  t: echo\n")
	if err := AddProject(path, Project{Name: "new", Path: "new", URL: "u"}, nil); err != nil {
		t.Fatalf("empty projects: %v", err)
	}

	for _, input := range []string{"projects: ~\ntasks:\n  t: echo\n", "projects: null\n"} {
		path := writeConfig(t, input)
		err := AddProject(path, Project{Name: "new", Path: "new", URL: "u"}, nil)
		if err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Errorf("%q: expected an unsupported layout error, got %v", input, err)
		}
		if got := readConfig(t, path); got != input {
			t.Errorf("%q: the config was modified:\n%s", input, got)
		}
	}
}

func TestAddProject_TagCantStartWithQuestionMark(t *testing.T) {
	// `tags: [?wip]` is a list with a mapping in it, which mani can't load
	input := "projects:\n  a:\n    url: x\n"
	path := writeConfig(t, input)

	for _, tag := range []string{"?wip", "?", "? wip"} {
		err := AddProject(path, Project{Name: "b", Path: "b", URL: "y", Tags: []string{"ok", tag}}, nil)
		var invalid *core.TagInvalid
		if !errors.As(err, &invalid) || invalid.Name != tag {
			t.Fatalf("tag %q: expected TagInvalid, got %v", tag, err)
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("tag %q: the config was modified: %q", tag, got)
		}
	}

	// Other tags that YAML doesn't read back as they are written
	for _, tag := range []string{":x"} {
		err := AddProject(path, Project{Name: "b", Path: "b", URL: "y", Tags: []string{tag}}, nil)
		var invalid *core.TagInvalid
		if !errors.As(err, &invalid) || invalid.Name != tag {
			t.Fatalf("tag %q: expected TagInvalid, got %v", tag, err)
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("tag %q: the config was modified: %q", tag, got)
		}
	}

	want := []string{"a b", "#x", "x: y", "-x", "a,b", "[x]", "null", "123", "c++", "a?", "what ?"}
	if err := AddProject(path, Project{Name: "b", Path: "b", URL: "y", Tags: want}, nil); err != nil {
		t.Fatal(err)
	}
	var config struct {
		Projects map[string]struct {
			Tags []string `yaml:"tags"`
		} `yaml:"projects"`
	}
	if err := yaml.Unmarshal([]byte(readConfig(t, path)), &config); err != nil {
		t.Fatal(err)
	}
	if got := config.Projects["b"].Tags; !reflect.DeepEqual(got, want) {
		t.Fatalf("tags = %q", got)
	}
}

func TestEdit_BlockScalarWithoutFinalNewline(t *testing.T) {
	// What is appended needs a newline before it, which becomes part of the
	// block scalar that the file ends in: its value would change.
	wantErr := "ends in a multi-line value without a newline at the end of the file"

	input := "projects:\n  a:\n    url: x\n    desc: |\n      first\n      last"
	path := writeConfig(t, input)
	err := AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil)
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("err = %v; expected it to say how to fix the config", err)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("the config was modified: %q", got)
	}

	// A config without a projects block, which is created at the end
	input = "tasks:\n  hello:\n    cmd: |\n      echo hi"
	path = writeConfig(t, input)
	err = AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil)
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("err = %v; expected it to say how to fix the config", err)
	}

	// The same for refresh
	input = "sources:\n  - source: github/acme\nprojects:\n  a:\n    url: git@github.com:acme/a.git\n    desc: |\n      first\n      last"
	path = writeConfig(t, input)
	fetch := fixedFetch([]Project{
		{Name: "a", Path: "a", URL: "git@github.com:acme/a.git"},
		{Name: "b", Path: "b", URL: "git@github.com:acme/b.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	if _, err := refreshMani(path, false, false, fetch, nil, nil, nil); err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("refresh: err = %v; expected it to say how to fix the config", err)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("refresh modified the config: %q", got)
	}

	// With the newline that the error asks for, the edit is made
	path = writeConfig(t, "projects:\n  a:\n    url: x\n    desc: |\n      first\n      last\n")
	if err := AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil); err != nil {
		t.Fatal(err)
	}

	// Not every edit of such a config appends to it: those are made as before
	input = "projects:\n  a:\n    url: x\n  c:\n    url: z\ntasks:\n  hello:\n    cmd: |\n      echo hi"
	path = writeConfig(t, input)
	if err := AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := RemoveProject(path, "a"); err != nil {
		t.Fatal(err)
	}
	if got := readConfig(t, path); !strings.HasSuffix(got, "cmd: |\n      echo hi") || !strings.Contains(got, "  b:\n") || strings.Contains(got, "  a:\n") {
		t.Fatalf("unexpected config: %q", got)
	}

	// A config without a final newline that ends in anything else is edited
	path = writeConfig(t, "projects:\n  a:\n    url: x")
	if err := AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestEdit_DuplicateKeyOutsideProjects(t *testing.T) {
	// mani loads this config: the second FOO wins. An edit is checked on the
	// decoded config, which can't hold both, so the config is not edited. The
	// error says which key it is, and what to do.
	input := "env:\n  FOO: a\n  FOO: b\nprojects:\n  a:\n    url: x\n"
	path := writeConfig(t, input)

	check := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "defined twice") || !strings.Contains(err.Error(), `line 3: mapping key "FOO" already defined at line 2`) {
			t.Fatalf("%s: err = %v; expected it to name the duplicate key", what, err)
		}
		if strings.Contains(err.Error(), "not valid YAML") {
			t.Fatalf("%s: err = %v; the config is one that mani loads", what, err)
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("%s: the config was modified: %q", what, got)
		}
	}
	check("add", AddProject(path, Project{Name: "b", Path: "b", URL: "y"}, nil))
	check("remove", RemoveProject(path, "a"))
}

func TestAddProject_NameIsRequired(t *testing.T) {
	input := "projects:\n  a:\n    url: x\n"
	path := writeConfig(t, input)
	for _, name := range []string{"", " ", "\t"} {
		if err := AddProject(path, Project{Name: name, Path: name, URL: "y"}, nil); err == nil || !strings.Contains(err.Error(), "name is required") {
			t.Fatalf("name %q: err = %v; expected the name to be required", name, err)
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("name %q: the config was modified: %q", name, got)
		}
	}
}

func TestAddProject_NameWithAQuoteOrABracket(t *testing.T) {
	// A quote or a bracket in a key is read as the start of a quoted or a flow
	// key when the projects are edited: with such a project in it, no project
	// could be added to the config or removed from it
	input := "projects:\n  a:\n    url: x\n"
	path := writeConfig(t, input)
	for _, name := range []string{"bob's", `a"b`, "a[b", "a]b", "a{b", "a}b", "'a'"} {
		err := AddProject(path, Project{Name: name, Path: "b", URL: "y"}, nil)
		var invalid *core.ProjectNameInvalid
		if !errors.As(err, &invalid) || invalid.Name != name {
			t.Fatalf("name %q: err = %v; want ProjectNameInvalid", name, err)
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("name %q: the config was modified: %q", name, got)
		}
	}

	err := AddProject(path, Project{Name: "bob's", Path: "b", URL: "y"}, nil)
	if want := "invalid project name `bob's`: it has a `'`, and a project name can't have a quote or a bracket (' \" [ ] { })"; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}

	// The path of a project may have them: it's not a key
	if err := AddProject(path, Project{Name: "bobs", Path: "bob's", URL: "y"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := AddProject(path, Project{Name: "c", URL: "z"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := RemoveProject(path, "bobs"); err != nil {
		t.Fatal(err)
	}
}

func TestEdit_ProjectAfterAValueThatKeepsItsLineBreaks(t *testing.T) {
	// `|+` takes the blank lines after it as part of the value. Removing the
	// project after it, or adding one, must not change that value: the edit
	// would be refused as one that changes another project.
	input := "projects:\n  a:\n    url: x\n    env:\n      X: |+\n        hi\n\n  b:\n    url: y\n\n  zzz:\n    url: z\n"
	value := func(path string) string {
		var config struct {
			Projects map[string]struct {
				Env map[string]string `yaml:"env"`
			} `yaml:"projects"`
		}
		if err := yaml.Unmarshal([]byte(readConfig(t, path)), &config); err != nil {
			t.Fatal(err)
		}
		return config.Projects["a"].Env["X"]
	}

	path := writeConfig(t, input)
	if err := RemoveProject(path, "b"); err != nil {
		t.Fatal(err)
	}
	if got := readConfig(t, path); strings.Contains(got, "  b:") || value(path) != "hi\n\n" {
		t.Fatalf("expected b to be removed, and X to be kept as it is:\n%s", got)
	}
	if err := RemoveProject(path, "zzz"); err != nil {
		t.Fatal(err)
	}
	if err := AddProject(path, Project{Name: "new", Path: "new", URL: "new.git"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := readConfig(t, path); !strings.Contains(got, "  new:\n    url: new.git\n") || value(path) != "hi\n\n" {
		t.Fatalf("expected new to be added, and X to be kept as it is:\n%s", got)
	}

	// The same for a refresh that prunes the two projects after it
	input = "sources:\n  - source: github/acme\n    exclude:\n      archived: false\nprojects:\n  a:\n    url: git@github.com:acme/a.git\n    env:\n      X: |+\n        hi\n\n  b:\n    url: git@github.com:acme/b.git\n\n  c:\n    url: git@github.com:acme/c.git\n\ntasks:\n  hello:\n    cmd: echo\n"
	path = writeConfig(t, input)
	fetch := fixedFetch([]Project{
		{Name: "a", Path: "a", URL: "git@github.com:acme/a.git"},
		{Name: "d", Path: "d", URL: "git@github.com:acme/d.git"},
	})
	withDiscoverLocal(t, func(string) ([]Project, error) { return nil, nil })
	res, err := refreshMani(path, true, false, fetch, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 2 || len(res.Added) != 1 || value(path) != "hi\n\n" {
		t.Fatalf("removed = %+v, added = %+v, X = %q:\n%s", res.Removed, res.Added, value(path), readConfig(t, path))
	}
}

func TestAddProject_PathOfAnotherProject(t *testing.T) {
	// Two projects in one directory would be one clone
	input := "project_dir: work\nprojects:\n  a:\n    url: x\n  b:\n    path: libs/b\n    url: y\n"
	path := writeConfig(t, input)

	for _, p := range []Project{
		{Name: "c", Path: "a", URL: "z"},                // the default path of a
		{Name: "c", Path: "./libs/../libs/b", URL: "z"}, // the path of b, written differently
		{Name: "c", Path: filepath.Join(filepath.Dir(path), "work", "a"), URL: "z"},
	} {
		err := AddProject(path, p, nil)
		var inUse *core.ProjectPathInUse
		if !errors.As(err, &inUse) {
			t.Fatalf("path %q: err = %v; expected the path to be in use", p.Path, err)
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("path %q: the config was modified: %q", p.Path, got)
		}
	}

	// A path that is free, also one that only looks like the one of a project
	if err := AddProject(path, Project{Name: "c", Path: "libs/a", URL: "z"}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAddProject_PathOfAProjectInAnImportedConfig(t *testing.T) {
	// The directory of a project of an imported config is in use too, also
	// when the config has no projects yet
	for _, input := range []string{"import: [shared.yaml]\nprojects:\n  a:\n    url: x\n", "import: [shared.yaml]\n"} {
		path := writeConfig(t, input)
		dir := filepath.Dir(path)
		shared := filepath.Join(dir, "shared.yaml")
		configured := []Project{{Name: "lib", Path: filepath.Join(dir, "libs", "lib"), URL: "y", context: shared}}

		err := AddProject(path, Project{Name: "other", Path: "libs/lib", URL: "z"}, configured)
		var inUse *core.ProjectPathInUse
		if !errors.As(err, &inUse) || inUse.Project != "lib" || inUse.Config != shared {
			t.Fatalf("%q: err = %v; expected the path to be the one of lib in %s", input, err, shared)
		}
		if want := "the path `libs/lib` is the directory of project `lib` in " + shared + ": pass another --path"; err.Error() != want {
			t.Fatalf("err = %q\nwant  %q", err, want)
		}
		if got := readConfig(t, path); got != input {
			t.Fatalf("%q: the config was modified: %q", input, got)
		}

		if err := AddProject(path, Project{Name: "other", Path: "libs/other", URL: "z"}, configured); err != nil {
			t.Fatalf("%q: %v", input, err)
		}
	}
}

func TestEdit_EmptyFlowMappingOfProjects(t *testing.T) {
	// `projects: {}` is an empty mapping: a project is added to it as a
	// block mapping, and what else is on its line is kept
	for in, want := range map[string]string{
		"projects: {}\ntasks: {}\n":            "projects:\n  b:\n    url: u\ntasks: {}\n",
		"projects: { }\n":                      "projects:\n  b:\n    url: u\n",
		"projects: {} # none yet\n":            "projects: # none yet\n  b:\n    url: u\n",
		"projects: {}\r\ntasks: {}\r\n":        "projects:\r\n  b:\r\n    url: u\r\ntasks: {}\r\n",
		"tasks: {}\nprojects: {}":              "tasks: {}\nprojects:\n  b:\n    url: u\n",
		"# ws\nprojects:   {}  \nimport: []\n": "# ws\nprojects:  \n  b:\n    url: u\nimport: []\n",
	} {
		path := writeConfig(t, in)
		if err := AddProject(path, Project{Name: "b", Path: "b", URL: "u"}, nil); err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if got := readConfig(t, path); got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
		}
	}

	// Nothing can be removed from it
	path := writeConfig(t, "projects: {}\n")
	if err := RemoveProject(path, "b"); !errors.As(err, new(*core.ProjectNotFound)) {
		t.Fatalf("remove: err = %v, want ProjectNotFound", err)
	}

	// A flow mapping with projects in it is not edited
	path = writeConfig(t, "projects: {a: {url: x}}\n")
	if err := AddProject(path, Project{Name: "b", Path: "b", URL: "u"}, nil); err == nil || !strings.Contains(err.Error(), "not supported for editing") {
		t.Fatalf("add: err = %v", err)
	}
}

func TestEdit_QuotesAndCommentsInFlowCollections(t *testing.T) {
	// A quote starts a quoted scalar only where a scalar starts: one in a
	// plain scalar is a character of it. A comment can be in a flow
	// collection. Neither keeps the projects after it from being edited.
	for _, value := range []string{
		"tags: [frontend, it's-fine]",
		`tags: [say "hi", x]`,
		"tags: ['a, b', c]",
		"tags: ['it''s']",
		`tags: ["a\"b", c]`,
		"env: {K: 'v', L: it's}",
		"tags: [\n      a, # don't\n      b\n    ]",
		"tags: [\n      a, # see: 'x\n      b\n    ]",
		"tags: [a, 'b # c']",
	} {
		input := "projects:\n  web:\n    url: x\n    " + value + "\n  api:\n    url: y\n"
		path := writeConfig(t, input)
		if err := AddProject(path, Project{Name: "z", Path: "z", URL: "u"}, nil); err != nil {
			t.Errorf("%q: add: %v", value, err)
			continue
		}
		if err := RemoveProject(path, "api"); err != nil {
			t.Errorf("%q: remove: %v", value, err)
			continue
		}
		if err := RemoveProject(path, "z"); err != nil {
			t.Errorf("%q: remove: %v", value, err)
			continue
		}
		if got, want := readConfig(t, path), "projects:\n  web:\n    url: x\n    "+value+"\n"; got != want {
			t.Errorf("%q:\n got %q\nwant %q", value, got, want)
		}
	}
}

func TestAddProject_TagWithAnApostrophe(t *testing.T) {
	input := "projects:\n  a:\n    url: x\n"
	path := writeConfig(t, input)
	err := AddProject(path, Project{Name: "b", Path: "b", URL: "u", Tags: []string{"ok", "it's"}}, nil)
	var invalid *core.TagInvalid
	if !errors.As(err, &invalid) || invalid.Name != "it's" {
		t.Fatalf("err = %v, want TagInvalid for it's", err)
	}
	if got := readConfig(t, path); got != input {
		t.Fatalf("the config was modified: %q", got)
	}
}

func TestEdit_ByteOrderMark(t *testing.T) {
	// A config that starts with a byte order mark, as some editors write it,
	// is edited, and keeps it
	const bom = "\ufeff"
	for in, want := range map[string]string{
		bom + "projects:\n  a:\n    url: x\n":    bom + "projects:\n  a:\n    url: x\n\n  b:\n    url: u\n",
		bom + "projects: {}\r\ntasks: {}\r\n":    bom + "projects:\r\n  b:\r\n    url: u\r\ntasks: {}\r\n",
		bom + "projects: {} # none\ntasks: {}\n": bom + "projects: # none\n  b:\n    url: u\ntasks: {}\n",
		bom + "# ws\n":                           bom + "# ws\nprojects:\n  b:\n    url: u\n",
		bom:                                      bom + "projects:\n  b:\n    url: u\n",
	} {
		path := writeConfig(t, in)
		if err := AddProject(path, Project{Name: "b", Path: "b", URL: "u"}, nil); err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		got := readConfig(t, path)
		if got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
			continue
		}
		if err := RemoveProject(path, "b"); err != nil {
			t.Errorf("%q: remove: %v", in, err)
			continue
		}
		if got := readConfig(t, path); !strings.HasPrefix(got, bom) {
			t.Errorf("%q: the byte order mark is lost: %q", in, got)
		}
	}

	// And by refresh
	edited, err := applyProjectEdits([]byte(bom+"projects:\n  a:\n    url: x\n"), []Project{{Name: "b", Path: "b", URL: "u"}}, []Project{{Name: "a"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(edited), bom+"projects:\n  b:\n    url: u\n"; got != want {
		t.Fatalf("refresh:\n got %q\nwant %q", got, want)
	}
}

func TestEdit_ProjectNameWithAQuote(t *testing.T) {
	// A quote in a plain key is a character of it: the projects of a config
	// with one, written by hand, can be edited
	input := "projects:\n  it's:\n    url: x\n  say \"hi\":\n    url: y\n  'quoted':\n    url: z\n"
	path := writeConfig(t, input)
	if err := AddProject(path, Project{Name: "b", Path: "b", URL: "u"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"it's", `say "hi"`, "quoted", "b"} {
		if err := RemoveProject(path, name); err != nil {
			t.Fatalf("remove %s: %v", name, err)
		}
	}
	if got, want := readConfig(t, path), "projects:\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// And by refresh
	edited, err := applyProjectEdits([]byte(input), []Project{{Name: "b", Path: "b", URL: "u"}}, []Project{{Name: "it's"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(edited), "projects:\n  say \"hi\":\n    url: y\n  'quoted':\n    url: z\n\n  b:\n    url: u\n"; got != want {
		t.Fatalf("refresh:\n got %q\nwant %q", got, want)
	}
}

func TestAddProject_IndentationOfTheConfig(t *testing.T) {
	// A project is indented as the projects in the config are, else as its
	// other mappings are, else by two spaces
	p := Project{Name: "b", Path: "b", URL: "u", Tags: []string{"t"}}
	for in, want := range map[string]string{
		"projects:\n  a:\n    url: x\n":                       "projects:\n  a:\n    url: x\n\n  b:\n    url: u\n    tags: [t]\n",
		"projects:\n    a:\n        url: x\n":                 "projects:\n    a:\n        url: x\n\n    b:\n        url: u\n        tags: [t]\n",
		"projects:\n  a:\n      url: x\n":                     "projects:\n  a:\n      url: x\n\n  b:\n      url: u\n      tags: [t]\n",
		"tasks:\n    hi:\n        cmd: x\nprojects:\n":        "tasks:\n    hi:\n        cmd: x\nprojects:\n    b:\n        url: u\n        tags: [t]\n",
		"tasks:\n    hi:\n        cmd: x\n":                   "tasks:\n    hi:\n        cmd: x\nprojects:\n    b:\n        url: u\n        tags: [t]\n",
		"projects: {}\ntasks:\n    hi:\n        cmd: x\n":     "projects:\n    b:\n        url: u\n        tags: [t]\ntasks:\n    hi:\n        cmd: x\n",
		"projects:\n  a:\n    url: x\ntasks:\n    hi: {}\n":   "projects:\n  a:\n    url: x\n\n  b:\n    url: u\n    tags: [t]\ntasks:\n    hi: {}\n",
		"projects:\n    a: {url: x}\n":                        "projects:\n    a: {url: x}\n\n    b:\n        url: u\n        tags: [t]\n",
		"tasks:\n   hi:\n      cmd: x\nprojects:\n   a: {}\n": "tasks:\n   hi:\n      cmd: x\nprojects:\n   a: {}\n\n   b:\n      url: u\n      tags: [t]\n",
	} {
		path := writeConfig(t, in)
		if err := AddProject(path, p, nil); err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if got := readConfig(t, path); got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
		}
	}

	// And by refresh, also when it makes the `projects:` block
	edited, err := applyProjectEdits([]byte("tasks:\n    hi:\n        cmd: x\n"), []Project{{Name: "a", Path: "a", URL: "u"}, {Name: "b", Path: "b", URL: "v"}}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(edited), "tasks:\n    hi:\n        cmd: x\nprojects:\n    a:\n        url: u\n\n    b:\n        url: v\n"; got != want {
		t.Fatalf("refresh:\n got %q\nwant %q", got, want)
	}
}

func TestAddProject_ConfigOfOnlyComments(t *testing.T) {
	// The projects are added after the comments, which are about the config
	for in, want := range map[string]string{
		"# ws\n":         "# ws\nprojects:\n  b:\n    url: u\n",
		"# ws":           "# ws\nprojects:\n  b:\n    url: u\n",
		"# ws\n\n# x\n":  "# ws\n\n# x\nprojects:\n  b:\n    url: u\n",
		"# ws\r\n\r\n":   "# ws\r\n\r\nprojects:\r\n  b:\r\n    url: u\r\n",
		"\n":             "\nprojects:\n  b:\n    url: u\n",
		"":               "projects:\n  b:\n    url: u\n",
		"  # indented\n": "  # indented\nprojects:\n  b:\n    url: u\n",
	} {
		path := writeConfig(t, in)
		if err := AddProject(path, Project{Name: "b", Path: "b", URL: "u"}, nil); err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if got := readConfig(t, path); got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestProjectInConfig_ReadOnlyConfig(t *testing.T) {
	// A project that only an imported config defines is not removed from
	// the config, which isn't edited: that it can't be written to is no
	// reason. One that the config defines is removed from it, which must be
	// writable.
	if os.Geteuid() == 0 {
		t.Skip("root can write to any file")
	}
	path := writeConfig(t, "import:\n  - shared.yaml\nprojects:\n  a:\n    url: x\n")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	if defined, err := ProjectInConfig(path, "lib"); defined || err != nil {
		t.Fatalf("lib: defined = %v, err = %v; want not defined", defined, err)
	}
	if _, err := ProjectInConfig(path, "a"); err == nil || !strings.Contains(err.Error(), "the config can't be written") {
		t.Fatalf("a: err = %v, want the config can't be written", err)
	}
}
