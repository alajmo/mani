package dao

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestEditProjectTag(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		tag     string
		names   []string // nil: every project
		add     bool
		want    string
		changed []string
	}{
		{
			name:    "add to a flow list, keeping a comment after it",
			input:   "projects:\n  a:\n    path: x\n    tags: [b, 'c d']  # mine\n    url: u\n",
			tag:     "active",
			names:   []string{"a"},
			add:     true,
			want:    "projects:\n  a:\n    path: x\n    tags: [b, 'c d', active]  # mine\n    url: u\n",
			changed: []string{"a"},
		},
		{
			name:    "add to an empty flow list",
			input:   "projects:\n  a:\n    tags: []\n",
			tag:     "active",
			names:   []string{"a"},
			add:     true,
			want:    "projects:\n  a:\n    tags: [active]\n",
			changed: []string{"a"},
		},
		{
			name:    "add a tag that has to be quoted",
			input:   "projects:\n  a:\n    tags: [b]\n",
			tag:     "x,y",
			names:   []string{"a"},
			add:     true,
			want:    "projects:\n  a:\n    tags: [b, \"x,y\"]\n",
			changed: []string{"a"},
		},
		{
			name:    "add to a block list, keeping its comments",
			input:   "projects:\n  a:\n    tags:\n      # the team\n      - b  # main one\n      # - old\n    url: u\n",
			tag:     "active",
			names:   []string{"a"},
			add:     true,
			want:    "projects:\n  a:\n    tags:\n      # the team\n      - b  # main one\n      - active\n      # - old\n    url: u\n",
			changed: []string{"a"},
		},
		{
			name:    "add to a list at the indentation of its key",
			input:   "projects:\n  a:\n    tags:\n    - b\n",
			tag:     "active",
			names:   []string{"a"},
			add:     true,
			want:    "projects:\n  a:\n    tags:\n    - b\n    - active\n",
			changed: []string{"a"},
		},
		{
			name:    "add to a block list at the end of a file without a final newline",
			input:   "projects:\n  a:\n    tags:\n      - b",
			tag:     "active",
			names:   []string{"a"},
			add:     true,
			want:    "projects:\n  a:\n    tags:\n      - b\n      - active\n",
			changed: []string{"a"},
		},
		{
			name:    "add to a project without tags, after its other fields",
			input:   "projects:\n  a:\n    url: u\n\n  b:\n    url: v\n",
			tag:     "active",
			names:   []string{"a", "b"},
			add:     true,
			want:    "projects:\n  a:\n    url: u\n    tags: [active]\n\n  b:\n    url: v\n    tags: [active]\n",
			changed: []string{"a", "b"},
		},
		{
			name:    "add to a project without fields",
			input:   "projects:\n  a:\n  b:\n    url: v\n",
			tag:     "active",
			names:   []string{"a"},
			add:     true,
			want:    "projects:\n  a:\n    tags: [active]\n  b:\n    url: v\n",
			changed: []string{"a"},
		},
		{
			name:    "add to a `tags:` without a value",
			input:   "projects:\n  a:\n    tags:\n    url: u\n",
			tag:     "active",
			names:   []string{"a"},
			add:     true,
			want:    "projects:\n  a:\n    tags: [active]\n    url: u\n",
			changed: []string{"a"},
		},
		{
			name:  "a tag that the project has already is not added",
			input: "projects:\n  a:\n    tags: [active]\n",
			tag:   "active",
			names: []string{"a"},
			add:   true,
			want:  "projects:\n  a:\n    tags: [active]\n",
		},
		{
			name:    "the line endings of the config are kept",
			input:   "projects:\r\n  a:\r\n    tags:\r\n      - b\r\n  c:\r\n    url: u\r\n",
			tag:     "active",
			names:   []string{"a", "c"},
			add:     true,
			want:    "projects:\r\n  a:\r\n    tags:\r\n      - b\r\n      - active\r\n  c:\r\n    url: u\r\n    tags: [active]\r\n",
			changed: []string{"a", "c"},
		},
		{
			name:    "remove from a flow list, keeping how the others are written",
			input:   "projects:\n  a:\n    tags: ['b',active,  \"c\"]\n",
			tag:     "active",
			names:   []string{"a"},
			want:    "projects:\n  a:\n    tags: ['b', \"c\"]\n",
			changed: []string{"a"},
		},
		{
			name:    "remove from a block list, keeping its comments",
			input:   "projects:\n  a:\n    tags:\n      # the team\n      - b\n      - active  # for now\n      - c\n",
			tag:     "active",
			names:   []string{"a"},
			want:    "projects:\n  a:\n    tags:\n      # the team\n      - b\n      - c\n",
			changed: []string{"a"},
		},
		{
			name:    "remove the last tag of a list, with its key",
			input:   "projects:\n  a:\n    # tags\n    tags: [active]\n    url: u\n",
			tag:     "active",
			names:   []string{"a"},
			want:    "projects:\n  a:\n    # tags\n    url: u\n",
			changed: []string{"a"},
		},
		{
			name:    "remove the only field of a project",
			input:   "projects:\n  a:\n    tags:\n      - active\n  b:\n    url: u\n",
			tag:     "active",
			names:   []string{"a"},
			want:    "projects:\n  a:\n  b:\n    url: u\n",
			changed: []string{"a"},
		},
		{
			name:    "remove the last tag of a file without a final newline",
			input:   "projects:\n  a:\n    tags:\n      - b\n      - active",
			tag:     "active",
			names:   []string{"a"},
			want:    "projects:\n  a:\n    tags:\n      - b\n",
			changed: []string{"a"},
		},
		{
			name:    "clear: remove from every project that has it",
			input:   "projects:\n  a:\n    tags: [active, b]\n  b:\n    url: u\n  c:\n    tags:\n      - active\n",
			tag:     "active",
			want:    "projects:\n  a:\n    tags: [b]\n  b:\n    url: u\n  c:\n",
			changed: []string{"a", "c"},
		},
		{
			// Their layout is one that can't be edited, which doesn't
			// matter as they don't have the tag
			name:    "clear: projects without the tag are not edited",
			input:   "base: &base\n  url: b\nprojects:\n  a: {url: u}\n  b:\n    <<: *base\n  c:\n    tags: [active]\n",
			tag:     "active",
			want:    "base: &base\n  url: b\nprojects:\n  a: {url: u}\n  b:\n    <<: *base\n  c:\n",
			changed: []string{"c"},
		},
		{
			name:  "a tag that a project in a flow mapping has already is not added",
			input: "projects:\n  a: {tags: [active]}\n",
			tag:   "active",
			names: []string{"a"},
			add:   true,
			want:  "projects:\n  a: {tags: [active]}\n",
		},
		{
			name:  "a tag that the project doesn't have is not removed",
			input: "projects:\n  a:\n    tags: [b]\n",
			tag:   "active",
			names: []string{"a"},
			want:  "projects:\n  a:\n    tags: [b]\n",
		},
		{
			// mani reads them as they are written: 1.0 is the tag 1.0
			name:    "remove tags that YAML reads as numbers",
			input:   "projects:\n  a:\n    tags: [1.0, 0x10, b]\n  c:\n    tags:\n      - 1e3\n      - d\n",
			tag:     "1.0",
			names:   []string{"a", "c"},
			want:    "projects:\n  a:\n    tags: [0x10, b]\n  c:\n    tags:\n      - 1e3\n      - d\n",
			changed: []string{"a"},
		},
		{
			name:    "a tag that is a number another way is another tag",
			input:   "projects:\n  a:\n    tags: [1.0]\n",
			tag:     "1",
			names:   []string{"a"},
			add:     true,
			want:    "projects:\n  a:\n    tags: [1.0, \"1\"]\n",
			changed: []string{"a"},
		},
		{
			name:    "a flow list with a quote in a tag",
			input:   "projects:\n  a:\n    tags: [don't, b]\n",
			tag:     "b",
			names:   []string{"a"},
			want:    "projects:\n  a:\n    tags: [don't]\n",
			changed: []string{"a"},
		},
		{
			name:    "a flow list with an anchor",
			input:   "projects:\n  a:\n    tags: &t [x]\n  b:\n    tags: !!seq [y]\n",
			tag:     "z",
			names:   []string{"a", "b"},
			add:     true,
			want:    "projects:\n  a:\n    tags: &t [x, z]\n  b:\n    tags: !!seq [y, z]\n",
			changed: []string{"a", "b"},
		},
		{
			name:    "remove a tag before the last line of a file without a final newline",
			input:   "projects:\n  a:\n    tags:\n      - x\n      - y",
			tag:     "x",
			names:   []string{"a"},
			want:    "projects:\n  a:\n    tags:\n      - y",
			changed: []string{"a"},
		},
		{
			name:  "a tag that is merged in already is not added",
			input: "base: &base\n  tags: [active]\nprojects:\n  a:\n    <<: *base\n",
			tag:   "active",
			names: []string{"a"},
			add:   true,
			want:  "base: &base\n  tags: [active]\nprojects:\n  a:\n    <<: *base\n",
		},
		{
			name:    "a tag that YAML reads as a number",
			input:   "projects:\n  a:\n    tags: [2024, b]\n",
			tag:     "2024",
			names:   []string{"a"},
			want:    "projects:\n  a:\n    tags: [b]\n",
			changed: []string{"a"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.input)
			changed, err := editTag(path, tt.tag, tt.names, tt.add)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(changed, tt.changed) {
				t.Errorf("changed %v, want %v", changed, tt.changed)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got:\n%q\nwant:\n%q", got, tt.want)
			}
		})
	}
}

// editTag edits a tag, and returns the projects that were changed.
func editTag(path string, tag string, names []string, add bool) ([]string, error) {
	changes, err := EditProjectTags(path, []string{tag}, names, add)
	if err != nil || len(changes) == 0 {
		return nil, err
	}
	return changes[0].Projects, nil
}

func TestEditProjectTags_Several(t *testing.T) {
	path := writeConfig(t, "projects:\n  a:\n    tags:\n      - b  # main\n  c:\n    tags: [active]\n")

	changes, err := EditProjectTags(path, []string{"active", "wip"}, []string{"a", "c"}, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []TagChange{{Tag: "active", Projects: []string{"a"}}, {Tag: "wip", Projects: []string{"a", "c"}}}
	if !reflect.DeepEqual(changes, want) {
		t.Errorf("changes %v, want %v", changes, want)
	}
	got, _ := os.ReadFile(path)
	if w := "projects:\n  a:\n    tags:\n      - b  # main\n      - active\n      - wip\n  c:\n    tags: [active, wip]\n"; string(got) != w {
		t.Errorf("got:\n%q\nwant:\n%q", got, w)
	}

	changes, err = EditProjectTags(path, []string{"active", "wip", "b"}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 3 {
		t.Errorf("changes %v", changes)
	}
	got, _ = os.ReadFile(path)
	if w := "projects:\n  a:\n  c:\n"; string(got) != w {
		t.Errorf("got:\n%q\nwant:\n%q", got, w)
	}
}

func TestTagSetIn(t *testing.T) {
	path := writeConfig(t, "base: &base\n  tags: [active]\nlist: &l [wip]\nprojects:\n  a:\n    <<: *base\n  b:\n    tags: *l\n  c:\n    tags: [active]\n")
	for name, tag := range map[string]string{"a": "active", "b": "wip", "c": "active"} {
		if got := TagSetIn([]string{path}, name, tag); len(got) != 1 {
			t.Errorf("TagSetIn(%s, %s) = %v", name, tag, got)
		}
	}
	if got := TagSetIn([]string{path}, "c", "wip"); len(got) != 0 {
		t.Errorf("TagSetIn(c, wip) = %v", got)
	}
}

func TestEditProjectTag_EmptyTag(t *testing.T) {
	path := writeConfig(t, "projects:\n  a:\n")
	for _, tag := range []string{"", " "} {
		if _, err := editTag(path, tag, []string{"a"}, true); err == nil {
			t.Errorf("tag %q was added", tag)
		}
	}
}

func TestEditProjectTag_Refused(t *testing.T) {
	tests := []struct {
		name  string
		input string
		names []string
		add   bool
		err   string
	}{
		{
			name:  "fields in a flow mapping",
			input: "projects:\n  a: {url: u, tags: [b]}\n",
			names: []string{"a"},
			add:   true,
			err:   "flow mapping",
		},
		{
			name:  "fields merged in",
			input: "base: &base\n  tags: [b]\nprojects:\n  a:\n    <<: *base\n    url: u\n",
			names: []string{"a"},
			add:   true,
			err:   "merged in",
		},
		{
			name:  "tags from an alias",
			input: "x: &t [b]\nprojects:\n  a:\n    tags: *t\n",
			names: []string{"a"},
			add:   true,
			err:   "not a list",
		},
		{
			name:  "a flow list on several lines",
			input: "projects:\n  a:\n    tags: [b,\n      c]\n",
			names: []string{"a"},
			add:   true,
			err:   "more than one line",
		},
		{
			name:  "a project written as null",
			input: "projects:\n  a: ~\n",
			names: []string{"a"},
			add:   true,
			err:   "written as `~`, which is null",
		},
		{
			name:  "tags written as null",
			input: "projects:\n  a:\n    tags: null\n",
			names: []string{"a"},
			add:   true,
			err:   "written as `null`, which is null",
		},
		{
			name:  "a project that isn't in the config",
			input: "projects:\n  a:\n",
			names: []string{"z"},
			add:   true,
			err:   "z",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.input)
			_, err := editTag(path, "active", tt.names, tt.add)
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Fatalf("err = %v, want one with %q", err, tt.err)
			}
			got, _ := os.ReadFile(path)
			if string(got) != tt.input {
				t.Errorf("the config was written:\n%q", got)
			}
		})
	}
}
