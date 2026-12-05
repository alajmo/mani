package yamledit

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// A block scalar that keeps its trailing line breaks (|+, >+) takes every
// blank line after it as part of its value. An edit of the entries around it
// must not add a blank line to it, or take one from it.
func TestEdit_KeepsTheValueOfABlockScalar(t *testing.T) {
	decode := func(t *testing.T, src []byte) map[string]map[string]any {
		t.Helper()
		var out struct {
			Projects map[string]map[string]any `yaml:"projects"`
		}
		if err := yaml.Unmarshal(src, &out); err != nil {
			t.Fatalf("not valid YAML: %v\n%s", err, src)
		}
		return out.Projects
	}

	blank := func(n int) string { return strings.Repeat("\n", n) }

	for _, header := range []string{"|", "|-", "|+", ">+", "|2+", "|+ # kept"} {
		for after := 0; after <= 2; after++ { // blank lines after the scalar
			for between := 0; between <= 2; between++ { // blank lines after each of the other entries
				for _, tail := range []string{"", "tasks:\n  hello:\n    cmd: echo\n", "# the end\n"} {
					for _, eol := range []string{"\n", "\r\n"} {
						src := "projects:\n" +
							"  a:\n    url: x\n    env:\n      X: " + header + "\n        kept\n" + blank(after) +
							"  b:\n    url: y\n" + blank(between) +
							"  c:\n    url: z\n" + blank(between) +
							"  # about d\n  d:\n    url: w\n" + blank(between) +
							tail
						src = strings.ReplaceAll(src, "\n", eol)
						name := fmt.Sprintf("%q after=%d between=%d tail=%q eol=%q", header, after, between, tail, eol)
						before := decode(t, []byte(src))

						check := func(what string, doc *Document, removed []string, added string) {
							t.Helper()
							out := doc.Bytes()
							got := decode(t, out)
							want := map[string]map[string]any{}
							for key, value := range before {
								want[key] = value
							}
							for _, key := range removed {
								delete(want, key)
							}
							if added != "" {
								want[added] = map[string]any{"url": "new"}
							}
							if !reflect.DeepEqual(got, want) {
								t.Fatalf("%s, %s:\ngot  %q\nwant %q\n--- source\n%s--- edited\n%s", name, what, got, want, src, out)
							}
							if !strings.Contains(string(out), "# about d") {
								t.Fatalf("%s, %s: the comment is gone:\n%s", name, what, out)
							}
						}

						doc := mustParse(t, src)
						projectsOf(t, doc).RemoveEntry("b")
						check("remove b", doc, []string{"b"}, "")

						doc = mustParse(t, src)
						projectsOf(t, doc).RemoveEntry("b")
						projectsOf(t, doc).RemoveEntry("c")
						check("remove b and c", doc, []string{"b", "c"}, "")

						doc = mustParse(t, src)
						projectsOf(t, doc).RemoveEntry("c")
						projectsOf(t, doc).RemoveEntry("b")
						check("remove c and b", doc, []string{"b", "c"}, "")

						// d has a comment above it, which stays
						doc = mustParse(t, src)
						for _, key := range []string{"b", "c", "d"} {
							projectsOf(t, doc).RemoveEntry(key)
						}
						check("remove b, c and d", doc, []string{"b", "c", "d"}, "")

						doc = mustParse(t, src)
						for _, key := range []string{"b", "c", "d"} {
							projectsOf(t, doc).RemoveEntry(key)
						}
						projectsOf(t, doc).InsertEntrySpaced("new", []string{"  url: new"})
						check("remove b, c and d, and add one", doc, []string{"b", "c", "d"}, "new")

						doc = mustParse(t, src)
						projectsOf(t, doc).RemoveEntry("b")
						projectsOf(t, doc).InsertEntrySpaced("new", []string{"  url: new"})
						check("remove b, and add one", doc, []string{"b"}, "new")
					}
				}
			}
		}
	}
}

// Where no scalar keeps its line breaks, blank lines are left as they are.
func TestRemoveEntry_BlankLinesAfterAnOrdinaryBlockScalar(t *testing.T) {
	src := "projects:\n  a:\n    desc: |\n      text\n  b:\n    url: y\n\n  c:\n    url: z\n"
	doc := mustParse(t, src)
	projectsOf(t, doc).RemoveEntry("b")
	want := "projects:\n  a:\n    desc: |\n      text\n\n  c:\n    url: z\n"
	if got := string(doc.Bytes()); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRemoveEntry_AfterAScalarThatKeepsItsLineBreaks(t *testing.T) {
	// The blank line after b would be the third line break of X
	src := "projects:\n  a:\n    env:\n      X: |+\n        hi\n\n  b:\n    url: y\n\n  c:\n    url: z\n"
	doc := mustParse(t, src)
	projectsOf(t, doc).RemoveEntry("b")
	want := "projects:\n  a:\n    env:\n      X: |+\n        hi\n\n  c:\n    url: z\n"
	if got := string(doc.Bytes()); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The blank lines after a block scalar that doesn't keep its line breaks are
// not part of its value: they set apart what comes after it
func TestEdit_BlankLinesAfterABlockScalarAtTheEndOfAMapping(t *testing.T) {
	src := "projects:\n  a:\n    url: y\n    desc: |\n      hello\n\n      world\n\ntasks:\n  t: echo\n"

	doc := mustParse(t, src)
	projectsOf(t, doc).InsertEntrySpaced("new", []string{"  url: u"})
	want := "projects:\n  a:\n    url: y\n    desc: |\n      hello\n\n      world\n\n  new:\n    url: u\n\ntasks:\n  t: echo\n"
	if got := string(doc.Bytes()); got != want {
		t.Fatalf("add: got:\n%q\nwant:\n%q", got, want)
	}

	src = "projects:\n  b:\n    url: x\n  a:\n    desc: |\n      hello\n\ntasks:\n  t: echo\n"
	doc = mustParse(t, src)
	projectsOf(t, doc).RemoveEntry("a")
	want = "projects:\n  b:\n    url: x\n\ntasks:\n  t: echo\n"
	if got := string(doc.Bytes()); got != want {
		t.Fatalf("remove: got:\n%q\nwant:\n%q", got, want)
	}
}

// A quoted scalar over several lines, in a flow collection over several lines:
// the lines after it are of the collection
func TestParse_QuotedScalarInAMultiLineFlowCollection(t *testing.T) {
	for _, tags := range []string{
		"[\"one\n two\", three,\n four]",
		"['one\n two', three,\n four]",
		"[three, \"one\n two\"\n , four]",
		"{a: \"one\n two\", b: [c,\n d]}",
	} {
		src := "projects:\n  a:\n    tags: " + tags + "\n  b:\n    url: y\n"
		doc := mustParse(t, src)
		if got := projectsOf(t, doc).Keys(); len(got) != 2 || got[0] != "a" || got[1] != "b" {
			t.Errorf("%q: keys = %q, want [a b]", tags, got)
		}
		if got := string(doc.Bytes()); got != src {
			t.Errorf("%q: round trip changed the source:\n%q", tags, got)
		}
	}
}

// The blank line that set an entry apart from the one before it goes with that
// one, when it is removed and the entry becomes the first one
func TestRemoveEntry_TheFirstOne(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"projects:\n  a:\n    url: x\n\n  b:\n    url: y\n", "projects:\n  b:\n    url: y\n"},
		{"projects:\n  a:\n    url: x\n\n\n  # about b\n  b:\n    url: y\n", "projects:\n  # about b\n  b:\n    url: y\n"},
		// The mapping is set apart from its key
		{"projects:\n\n  a:\n    url: x\n\n  b:\n    url: y\n", "projects:\n\n  b:\n    url: y\n"},
		// A comment of the removed one stays, and so does what follows it
		{"projects:\n  # all of them\n\n  a:\n    url: x\n\n  b:\n    url: y\n", "projects:\n  # all of them\n\n  b:\n    url: y\n"},
	} {
		doc := mustParse(t, tt.src)
		projectsOf(t, doc).RemoveEntry("a")
		if got := string(doc.Bytes()); got != tt.want {
			t.Errorf("%q:\n got: %q\nwant: %q", tt.src, got, tt.want)
		}
	}
}
