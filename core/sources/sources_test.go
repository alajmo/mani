package sources

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in      string
		wantSrc string // empty means parse should error
		wantErr string
	}{
		{"github/my-org", "github/my-org", ""},
		{"github-org/my-org", "github-org/my-org", ""},
		{"github-user/joe", "github-user/joe", ""},
		{"gitea/my-org", "gitea/my-org", ""},
		{"gitea-org/my-org", "gitea-org/my-org", ""},
		{"gitea-user/joe", "gitea-user/joe", ""},
		{"forgejo/my-org", "forgejo/my-org", ""},
		{"forgejo-org/my-org", "forgejo-org/my-org", ""},
		{"codeberg/joe", "codeberg/joe", ""},
		{"codeberg-user/joe", "codeberg-user/joe", ""},
		{"", "", "expected <provider>/<name>"},
		{"github", "", "expected <provider>/<name>"},
		{"github/", "", "expected <provider>/<name>"},
		{"/my-org", "", "expected <provider>/<name>"},
		{"gitlab/my-group", "", "unsupported source provider"},
		{"github-team/x", "", "unsupported source provider"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := Parse(tc.in)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got.Source != tc.wantSrc {
				t.Fatalf("got Source=%q, want %q", got.Source, tc.wantSrc)
			}
		})
	}
}

func TestSource_ProviderNameHint(t *testing.T) {
	cases := []struct {
		src                        string
		wantProv, wantNm, wantHint string
	}{
		{"github/my-org", "github", "my-org", ""},
		{"github-org/my-org", "github", "my-org", "org"},
		{"github-user/joe", "github", "joe", "user"},
		{"gitea/my-org", "gitea", "my-org", ""},
		{"gitea-org/my-org", "gitea", "my-org", "org"},
		{"forgejo/my-org", "gitea", "my-org", ""},     // canonicalized
		{"codeberg/joe", "gitea", "joe", ""},          // canonicalized
		{"codeberg-user/joe", "gitea", "joe", "user"}, // canonicalized + hint
		{"", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			s := Source{Source: tc.src}
			if got := s.Provider(); got != tc.wantProv {
				t.Fatalf("Provider() = %q, want %q", got, tc.wantProv)
			}
			if got := s.Name(); got != tc.wantNm {
				t.Fatalf("Name() = %q, want %q", got, tc.wantNm)
			}
			if got := s.Hint(); got != tc.wantHint {
				t.Fatalf("Hint() = %q, want %q", got, tc.wantHint)
			}
		})
	}
}

func TestSource_Label(t *testing.T) {
	// Label preserves what the user typed — codeberg stays codeberg.
	if got := (Source{Source: "codeberg/joe"}).Label(); got != "codeberg/joe" {
		t.Fatalf("got %q, want codeberg/joe", got)
	}
}

func TestSource_ToGitHubListOptions(t *testing.T) {
	// By default archived repos are left out: the provider filter is the
	// non-nil pointer to false (keep only repos where the attribute is false).
	// Forks are included: no filter.
	s := Source{Source: "github/x", Limit: 50}
	opts := s.ToGitHubListOptions()
	if opts.Name != "x" || opts.Limit != 50 {
		t.Fatalf("opts mismatch: %+v", opts)
	}
	if opts.Archived == nil || *opts.Archived != false {
		t.Fatalf("default archived should map to filter=&false, got %v", opts.Archived)
	}
	if opts.Fork != nil {
		t.Fatalf("default fork should map to no filter (nil), got %v", *opts.Fork)
	}

	// Include means NO filter: the provider pointer is nil.
	yes, no := true, false
	incl := Source{Source: "github/x", Exclude: Exclude{Archived: &no}}.ToGitHubListOptions()
	if incl.Archived != nil {
		t.Fatalf("exclude archived:false should map to no filter (nil), got %v", *incl.Archived)
	}
	if incl.Fork != nil {
		t.Fatalf("forks should map to no filter (nil), got %v", *incl.Fork)
	}

	excl := Source{Source: "github/x", Exclude: Exclude{Archived: &yes, Forks: true}}.ToGitHubListOptions()
	if excl.Archived == nil || *excl.Archived != false {
		t.Fatalf("exclude archived:true should map to filter=&false, got %v", excl.Archived)
	}
	if excl.Fork == nil || *excl.Fork != false {
		t.Fatalf("exclude forks:true should map to filter=&false, got %v", excl.Fork)
	}
}

func TestSource_ExcludeArchivedAndForks(t *testing.T) {
	// Archived repos are left out unless `archived: false`, and forks are
	// added unless `forks: true`
	for yamlText, want := range map[string][2]bool{
		"source: github/x":                                         {false, true},
		"source: github/x\nexclude:\n  repos: [a]":                 {false, true},
		"source: github/x\nexclude:\n  archived: true":             {false, true},
		"source: github/x\nexclude:\n  archived: false":            {true, true},
		"source: github/x\nexclude:\n  forks: false":               {false, true},
		"source: github/x\nexclude:\n  forks: true":                {false, false},
		"source: github/x\nexclude:\n  archived: no\n  forks: yes": {true, false},
	} {
		var s Source
		if err := yaml.Unmarshal([]byte(yamlText), &s); err != nil {
			t.Fatalf("%q: %v", yamlText, err)
		}
		if got := [2]bool{s.IncludesArchived(), s.IncludesForks()}; got != want {
			t.Errorf("%q: includes archived, forks = %v, want %v", yamlText, got, want)
		}
	}

	// A source that lists every repo there is
	yes, no := true, false
	for _, s := range []Source{
		{Source: "github/x"},
		{Source: "github/x", Exclude: Exclude{Archived: &no, Forks: true}},
		{Source: "github/x", Exclude: Exclude{Archived: &no}, Limit: 10},
	} {
		if !s.Filtered() {
			t.Errorf("%+v: Filtered() = false, want true", s)
		}
		c := s.Complete()
		if c.Filtered() || !c.IncludesArchived() || !c.IncludesForks() || c.Limit != 0 {
			t.Errorf("%+v: Complete() = %+v, which leaves repos out", s, c)
		}
		if c.Source != s.Source {
			t.Errorf("Complete() changed the source to %q", c.Source)
		}
	}
	if (Source{Source: "github/x", Exclude: Exclude{Archived: &no}}).Filtered() {
		t.Error("a source that includes archived repos and forks, without a limit, lists every repo")
	}

	// Complete doesn't change the source it is made from
	s := Source{Source: "github/x", Exclude: Exclude{Archived: &yes, Forks: true}}
	s.Complete()
	if s.IncludesArchived() || s.IncludesForks() {
		t.Error("Complete() changed the source")
	}
}

func TestSource_ToGiteaListOptions(t *testing.T) {
	s := Source{Source: "codeberg/y", Limit: 25}
	opts := s.ToGiteaListOptions()
	if opts.Name != "y" || opts.Limit != 25 {
		t.Fatalf("opts mismatch: %+v", opts)
	}
	// Same include→filter mapping as GitHub.
	if opts.Archived == nil || *opts.Archived != false {
		t.Fatalf("default archived should map to filter=&false, got %v", opts.Archived)
	}
	no := false
	incl := Source{Source: "codeberg/y", Exclude: Exclude{Archived: &no}}.ToGiteaListOptions()
	if incl.Archived != nil {
		t.Fatalf("archived:true should map to no filter (nil), got %v", *incl.Archived)
	}
}

func TestIncludeFilter(t *testing.T) {
	// include=true → no filter (nil)
	if got := includeFilter(true); got != nil {
		t.Fatalf("includeFilter(true) = %v, want nil", *got)
	}
	// include=false → &false (keep only attribute==false)
	got := includeFilter(false)
	if got == nil || *got != false {
		t.Fatalf("includeFilter(false) = %v, want &false", got)
	}
}

func TestSource_MapOptions(t *testing.T) {
	// Tags, and the tags of topics, are written unless they are left out.
	// Without tags there are no tags of topics either.
	for yamlText, want := range map[string][2]bool{ // no tags, no topic tags
		"source: github/x": {false, false},
		"source: github/x\ninclude_tags: true\ninclude_topic_tags: true":   {false, false},
		"source: github/x\ninclude_topic_tags: false":                      {false, true},
		"source: github/x\ninclude_tags: false":                            {true, true},
		"source: github/x\ninclude_tags: false\ninclude_topic_tags: false": {true, true},
	} {
		var s Source
		if err := yaml.Unmarshal([]byte(yamlText), &s); err != nil {
			t.Fatalf("%q: %v", yamlText, err)
		}
		if err := s.Validate(); err != nil {
			t.Fatalf("%q: %v", yamlText, err)
		}
		gh := s.ToGitHubMapOptions()
		if got := [2]bool{gh.NoTags, gh.NoTopicTags}; got != want {
			t.Errorf("%q: github no tags, no topic tags = %v, want %v", yamlText, got, want)
		}
		gt := s.ToGiteaMapOptions()
		if got := [2]bool{gt.NoTags, gt.NoTopicTags}; got != want {
			t.Errorf("%q: gitea no tags, no topic tags = %v, want %v", yamlText, got, want)
		}
	}

	// Tags of topics, and no tags
	yes, no := true, false
	err := Source{Source: "github/x", IncludeTags: &no, IncludeTopicTags: &yes}.Validate()
	if err == nil || !strings.Contains(err.Error(), "include_topic_tags is true and include_tags is false") {
		t.Fatalf("Validate() = %v, want an error", err)
	}
}

func TestSource_Excludes(t *testing.T) {
	s := Source{Source: "github/x", Exclude: Exclude{
		Repos:  []string{"Sandbox", "legacy-*", "v[0-9]"},
		Topics: []string{"Experimental", "deprecated"},
	}}

	for _, tt := range []struct {
		repo   string
		topics []string
		want   bool
	}{
		{"sandbox", nil, true},
		{"SANDBOX", nil, true}, // names are compared without regard to case
		{"sandbox-2", nil, false},
		{"legacy-", nil, true},
		{"legacy-api", nil, true},
		{"my-legacy-api", nil, false}, // a pattern matches the whole name
		{"v1", nil, true},
		{"v10", nil, false},
		{"api", nil, false},
		{"api", []string{"go", "experimental"}, true}, // topics are compared without regard to case
		{"api", []string{"deprecated"}, true},
		{"api", []string{"deprecated-soon", "go"}, false}, // a topic is matched whole
		{"deprecated", []string{"go"}, false},             // a topic is not a name
	} {
		if got := s.Excludes(tt.repo, tt.topics); got != tt.want {
			t.Errorf("Excludes(%q, %v) = %v, want %v", tt.repo, tt.topics, got, tt.want)
		}
	}

	if (Source{Source: "github/x"}).Excludes("api", []string{"deprecated"}) {
		t.Error("a source without exclude should exclude nothing")
	}
	if !s.ExcludesRepo("legacy-api") || s.ExcludesRepo("deprecated") {
		t.Error("ExcludesRepo should only match by name")
	}
}

func TestSource_Validate(t *testing.T) {
	for _, s := range []Source{
		{Source: "github/x"},
		{Source: "github/x", Exclude: Exclude{Repos: []string{"a", "b-*", "[a-c]?"}, Topics: []string{"go"}}},
	} {
		if err := s.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v, want no error", s.Exclude, err)
		}
	}

	for _, e := range []Exclude{
		{Repos: []string{""}},
		{Repos: []string{"a", " "}},
		{Repos: []string{"[a"}},
		{Topics: []string{""}},
	} {
		if err := (Source{Source: "github/x", Exclude: e}).Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want an error", e)
		}
	}
}
