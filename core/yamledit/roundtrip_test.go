package yamledit

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// roundTripCorpus exercises the core invariant: Parse(src) → Bytes() is
// byte-identical to src. Each entry stresses a different formatting trait.
var roundTripCorpus = map[string]string{
	"two-space": `projects:
  repo-a:
    url: git@github.com:org/repo-a.git
tasks:
  hello:
    cmd: echo hi
`,
	"four-space": `projects:
    repo-a:
        url: git@github.com:org/repo-a.git
`,
	"blanks-and-comments": `# top comment

sources:
  - source: github/my-org

# projects below
projects:

  # a hand-edited project
  repo-a:
    url: git@github.com:org/repo-a.git   # inline comment

  repo-b:
    url: git@github.com:org/repo-b.git


tasks:
  hello:
    cmd: echo hi
`,
	"block-scalars": `tasks:
  build:
    cmd: |
      set -e
      go build ./...

      echo done
  doc:
    cmd: >
      folded
      text
projects:
  a:
    desc: x
`,
	"flow-collections": `projects:
  a:
    tags: [private, archived]
  b:
    tags:
      - one
      - two
`,
	"multiline-flow": `projects:
  a:
    tags: [
      private,
      archived,
    ]
  b:
    url: x
`,
	"anchors-opaque": `projects:
  base: &base
    tags: [core]
  a:
    <<: *base
    url: x
`,
	"quoted-values": `projects:
  a:
    desc: "a: tricky value"
    clone: 'single quoted'
`,
	"no-final-newline": "projects:\n  a:\n    url: x",
	"trailing-blanks":  "projects:\n  a:\n    url: x\n\n\n",
}

func TestRoundTrip(t *testing.T) {
	for name, src := range roundTripCorpus {
		t.Run(name, func(t *testing.T) {
			doc, err := Parse([]byte(src))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if got := string(doc.Bytes()); got != src {
				t.Fatalf("round-trip mismatch\n--- want ---\n%q\n--- got ---\n%q", src, got)
			}
		})
	}
}

func TestRoundTrip_CRLF(t *testing.T) {
	src := "projects:\r\n  a:\r\n    url: x\r\n"
	doc, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Bytes()); got != src {
		t.Fatalf("CRLF round-trip mismatch: %q", got)
	}
}

func TestParse_RejectsMultiDoc(t *testing.T) {
	_, err := Parse([]byte("projects:\n  a: x\n---\nfoo: bar\n"))
	if err == nil || !strings.Contains(err.Error(), "the document marker `---` is not supported (line 3)") {
		t.Fatalf("expected a document marker error, got %v", err)
	}
}

func TestParse_RejectsTabIndent(t *testing.T) {
	_, err := Parse([]byte("projects:\n\ta: x\n"))
	if err == nil || !strings.Contains(err.Error(), "tab") {
		t.Fatalf("expected tab error, got %v", err)
	}
}

func TestParse_TabInsideBlockScalarIsFine(t *testing.T) {
	// A tab in block-scalar content is data, not indentation — it must not
	// trip the tab-in-indentation guard.
	src := "tasks:\n  t:\n    cmd: |\n      echo\tindented\n"
	doc, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := string(doc.Bytes()); got != src {
		t.Fatalf("round-trip mismatch: %q", got)
	}
}

// A block sequence may sit at the same indentation as its key. It's still the
// value of that key, and so are the keys that follow it.
var indentlessCorpus = map[string]string{
	"in-project": `projects:
  foo:
    url: x
    tags:
    - a
    - b
    desc: hello
  bar:
    url: y
`,
	"at-root": `import:
- a.yaml
- b.yaml
projects:
  foo:
    url: x
tasks:
  t: echo
`,
	"multi-line-items": `projects:
  foo:
    url: x
tasks:
  t:
    env:
      A: 1
    commands:
    - name: one
      cmd: echo 1
    - cmd: |
        echo 2
        echo 3
    desc: after
`,
	"comments-between-items": `projects:
  foo:
    tags:
    # first
    - a

    - b
    url: x
`,
	"last-without-newline": "projects:\n  foo:\n    tags:\n    - a\n    - b",
	"crlf":                 "projects:\r\n  foo:\r\n    tags:\r\n    - a\r\n    url: x\r\n",
	"nested-twice": `projects:
  foo:
    worktrees:
    - path: a
      branch: b
    remotes:
      origin: x
`,
}

func TestRoundTrip_IndentlessSequence(t *testing.T) {
	for name, src := range indentlessCorpus {
		t.Run(name, func(t *testing.T) {
			doc, err := Parse([]byte(src))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if got := string(doc.Bytes()); got != src {
				t.Fatalf("round-trip mismatch\n--- want ---\n%q\n--- got ---\n%q", src, got)
			}
		})
	}
}

// Keys after an indentless sequence are still entries of the mapping.
func TestParse_IndentlessSequenceKeepsSiblings(t *testing.T) {
	doc := mustParse(t, indentlessCorpus["at-root"])
	if got, want := doc.Root().Keys(), []string{"import", "projects", "tasks"}; !equalStrings(got, want) {
		t.Fatalf("root keys = %v; want %v", got, want)
	}

	doc = mustParse(t, indentlessCorpus["in-project"])
	projects := projectsOf(t, doc)
	if got, want := projects.Keys(), []string{"foo", "bar"}; !equalStrings(got, want) {
		t.Fatalf("project keys = %v; want %v", got, want)
	}
}

func TestParse_DocumentMarkers(t *testing.T) {
	// A mani config is one document, without markers: none is supported, also
	// not one that only starts or ends the document
	for src, want := range map[string]string{
		"---\nprojects:\n  a:\n    url: x\n":                 "the document marker `---` is not supported (line 1)",
		"# comment\n---\nprojects:\n  a:\n    url: x\n":      "the document marker `---` is not supported (line 2)",
		"--- # config\nprojects:\n  a:\n    url: x\n":        "the document marker `---` is not supported (line 1)",
		"projects:\n  a:\n    url: x\n...\n":                 "the document marker `...` is not supported (line 4)",
		"projects:\n  a: x\n---\nfoo: bar\n":                 "the document marker `---` is not supported (line 3)",
		"projects:\n  a: x\n...\nfoo: bar\n":                 "the document marker `...` is not supported (line 3)",
		"--- foo: bar\n":                                     "the document marker `---` is not supported (line 1)",
		"---\n# only a comment\n":                            "the document marker `---` is not supported (line 1)",
		"projects:\n  a:\n    desc: |\n      ---\n      x\n": "",
	} {
		_, err := Parse([]byte(src))
		if want == "" {
			if err != nil {
				t.Fatalf("%q: unexpected error: %v", src, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: err = %v; want %q", src, err, want)
		}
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

// Every config in the repository has to be reproduced byte for byte.
func TestRoundTrip_RepositoryConfigs(t *testing.T) {
	var files []string
	for _, root := range []string{"../../test/fixtures", "../../test/integration/golden", "../../examples"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ext := filepath.Ext(path); !d.IsDir() && (ext == ".yaml" || ext == ".yml") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(files) < 50 {
		t.Fatalf("found %d configs, expected the fixtures and golden files", len(files))
	}

	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := Parse(src)
		if err != nil {
			// A config with a document marker is refused, also by mani when
			// it is loaded: the test of the refusal leaves one
			if !strings.Contains(err.Error(), "the document marker") {
				t.Errorf("%s: %v", file, err)
			}
			continue
		}
		if !bytes.Equal(doc.Bytes(), src) {
			t.Errorf("%s: round-trip mismatch", file)
		}
	}
}

func TestRoundTrip_TrailingComments(t *testing.T) {
	for name, src := range map[string]string{
		"deeper-than-key":   "projects:\n  a:\n    url: x\n    # sync: false\n\n  b:\n    url: y\n      # deeper still\n",
		"only-comments":     "projects:\n  # none yet\n\ntasks:\n  t: echo\n",
		"at-end-of-file":    "projects:\n  a:\n    url: x\n    # last\n",
		"no-final-newline":  "projects:\n  a:\n    url: x\n    # last",
		"between-and-after": "a:\n  b:\n    c: 1\n    # c\n  # b\n# a\nd: 2\n# end\n",
		"with-indentless":   "projects:\n  a:\n    tags:\n    - x\n    # after the list\n  b:\n    url: y\n",
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := Parse([]byte(src))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if got := string(doc.Bytes()); got != src {
				t.Fatalf("round-trip mismatch\n--- want ---\n%q\n--- got ---\n%q", src, got)
			}
		})
	}
}
