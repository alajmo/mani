package sources

import (
	"reflect"
	"slices"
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
		{"gitlab/my-group", "gitlab/my-group", ""},
		{"gitlab-group/my-group", "gitlab-group/my-group", ""},
		{"gitlab-user/joe", "gitlab-user/joe", ""},
		{"bitbucket/my-org", "", "unsupported source provider"},
		{"gitlab-org/my-group", "", "unsupported source provider"},
		{"github-team/x", "", "unsupported source provider"},

		// Only the names that the provider allows for a user or organization
		{"github/My-Org2", "github/My-Org2", ""},
		{"gitea/my_org.x-y", "gitea/my_org.x-y", ""},
		{"codeberg/joe.doe", "codeberg/joe.doe", ""},
		{"github/jane_acme", "github/jane_acme", ""},
		{"github/acme/tools", "", `invalid source "github/acme/tools": "acme/tools" is not a user or organization name: it takes letters, digits, - and _, and starts with a letter or a digit`},
		{"github/acme?type=public", "", `"acme?type=public" is not a user or organization name`},
		{"github/acme #x", "", `"acme #x" is not a user or organization name`},
		{"github/my.org", "", `it takes letters, digits, - and _,`},
		{"github/_acme", "", `"_acme" is not a user or organization name`},
		{"github/-acme", "", `"-acme" is not a user or organization name`},
		{"gitea/.acme", "", `it takes letters, digits, -, _ and .,`},
		{"gitea/acme/x", "", `"acme/x" is not a user or organization name`},

		// A group of GitLab may be a subgroup, and a name may start with a _
		{"gitlab/acme/backend", "gitlab/acme/backend", ""},
		{"gitlab-group/acme/backend/api_v2.x", "gitlab-group/acme/backend/api_v2.x", ""},
		{"gitlab/_acme", "gitlab/_acme", ""},
		{"gitlab/acme/", "", `invalid source "gitlab/acme/": "acme/" is not a user or organization name: it takes letters, digits, -, _ and ., and starts with a letter, a digit or _; a subgroup follows its group after a / (acme/backend)`},
		{"gitlab/acme//backend", "", `"acme//backend" is not a user or organization name`},
		{"gitlab/acme/..", "", `"acme/.." is not a user or organization name`},
		{"gitlab/-acme", "", `"-acme" is not a user or organization name`},
		{"gitlab/acme?x=1", "", `"acme?x=1" is not a user or organization name`},
		{"gitlab-user/joe/x", "", `invalid source "gitlab-user/joe/x": "joe/x" is not a user or organization name: it takes letters, digits, -, _ and ., and starts with a letter, a digit or _`},

		// ADO: orgs, and org/project for a single project
		{"ado/acme", "ado/acme", ""},
		{"ado-org/acme", "ado-org/acme", ""},
		{"ado/acme/main", "ado/acme/main", ""},
		{"ado-project/acme/main", "ado-project/acme/main", ""},
		{"ado/my-org", "ado/my-org", ""},
		{"ado/acme/my project", "ado/acme/my project", ""},
		{"ado/acme/my.project-2", "ado/acme/my.project-2", ""},
		{"ado/", "", "expected <provider>/<name>"},
		{"ado/acme/", "", `"acme/" is not a user or organization name`},
		{"ado/acme.x", "", `"acme.x" is not a user or organization name`},

		// ado-org/ takes an organization alone, and ado-project/ a project
		{"ado-org/acme/main", "", "without a project"},
		{"ado-project/acme", "", "an organization and a project"},

		// A project is put in the path of an API request
		{"ado/acme/main?$top=1", "", `"acme/main?$top=1" is not a user or organization name`},
		{"ado/acme/a/b/c", "", "is not a user or organization name"},
		{"ado/acme/..", "", "is not a user or organization name"},
		{"ado/acme/a..b", "", "is not a user or organization name"},
		{"ado/acme/main#x", "", "is not a user or organization name"},
		{"ado/acme/a%2Fb", "", "is not a user or organization name"},
		{"ado/acme/a\\b", "", "is not a user or organization name"},
		{"ado/acme/a\tb", "", "is not a user or organization name"},
		{"ado/acme/-main", "", "is not a user or organization name"},
		{"ado/acme/.main", "", "is not a user or organization name"},
		{"ado/acme/_main", "", "is not a user or organization name"},
		{"ado/acme/main.", "", "is not a user or organization name"},
		{"ado/acme/" + strings.Repeat("x", 65), "", "is not a user or organization name"},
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
		{"gitlab/acme", "gitlab", "acme", ""},
		{"gitlab-group/acme/backend", "gitlab", "acme/backend", "org"},
		{"gitlab-user/joe", "gitlab", "joe", "user"},
		{"ado/acme", "ado", "acme", ""},
		{"ado-org/acme", "ado", "acme", "org"},
		{"ado-project/acme/main", "ado", "acme/main", "project"},
		{"ado/acme/main", "ado", "acme/main", ""},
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

func TestSource_TagsFrom(t *testing.T) {
	// The projects get the kinds of tags that tags_from lists: all of them
	// when it is not written, and none when it is empty
	for yamlText, want := range map[string][]string{
		"source: github/x": {"archived", "fork", "visibility", "topics"},
		"source: github/x\ntags_from: [topics, archived, fork, visibility]": {"archived", "fork", "visibility", "topics"},
		"source: github/x\ntags_from: [visibility]":                         {"visibility"},
		"source: github/x\ntags_from: [archived, topics]":                   {"archived", "topics"},
		"source: github/x\ntags_from: []":                                   {},
	} {
		var s Source
		if err := yaml.Unmarshal([]byte(yamlText), &s); err != nil {
			t.Fatalf("%q: %v", yamlText, err)
		}
		if err := s.Validate(); err != nil {
			t.Fatalf("%q: %v", yamlText, err)
		}
		if got := s.TagKinds(); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: TagKinds() = %v, want %v", yamlText, got, want)
		}

		// What the providers are told to leave out
		gh, gt := s.ToGitHubMapOptions(), s.ToGiteaMapOptions()
		got := map[string][2]bool{
			"archived":   {gh.NoArchivedTag, gt.NoArchivedTag},
			"fork":       {gh.NoForkTag, gt.NoForkTag},
			"visibility": {gh.NoVisibilityTag, gt.NoVisibilityTag},
			"topics":     {gh.NoTopicTags, gt.NoTopicTags},
		}
		for kind, no := range got {
			left := !slices.Contains(want, kind)
			if no != [2]bool{left, left} {
				t.Errorf("%q: %s left out (github, gitea) = %v, want %v", yamlText, kind, no, left)
			}
		}
	}

	// A kind of tag that there is not
	err := Source{Source: "github/x", TagsFrom: &[]string{"visibility", "topic"}}.Validate()
	if err == nil || err.Error() != `source github/x: tags_from has "topic", which is not a kind of tag: it takes archived, fork, visibility and topics` {
		t.Fatalf("Validate() = %v, want an error about topic", err)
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

func TestSource_ExcludesRepoOfASubgroup(t *testing.T) {
	// The name of a repo of a GitLab subgroup is its path in the group
	s := Source{Source: "gitlab/acme", Exclude: Exclude{Repos: []string{"sandbox", "Legacy/*"}}}
	// A pattern of a path matches the path, not the name of the repo, and
	// only the subgroups that the path starts with
	exact := Source{Source: "gitlab/acme", Exclude: Exclude{Repos: []string{"backend/api"}}}
	for repo, want := range map[string]bool{"backend/api": true, "backend/api/x": true, "api": false, "other/backend/api": false} {
		if got := exact.ExcludesRepo(repo); got != want {
			t.Errorf("ExcludesRepo(%q) of backend/api = %v, want %v", repo, got, want)
		}
	}
	// A pattern that ends with a / leaves out what is in the subgroup
	dir := Source{Source: "gitlab/acme", Exclude: Exclude{Repos: []string{"Backend/"}}}
	for repo, want := range map[string]bool{"backend/api": true, "backend/team/api": true, "backend": false, "api": false, "other/backend/api": false} {
		if got := dir.ExcludesRepo(repo); got != want {
			t.Errorf("ExcludesRepo(%q) of backend/ = %v, want %v", repo, got, want)
		}
	}
	for repo, want := range map[string]bool{
		"sandbox":          true,
		"team/sandbox":     true, // by the name of the repo itself
		"legacy/api":       true, // by its path
		"legacy/team/api":  true, // in a subgroup of legacy
		"legacy":           false,
		"api":              false,
		"team/sandbox-two": false,
		"team/legacy/api":  false,
	} {
		if got := s.ExcludesRepo(repo); got != want {
			t.Errorf("ExcludesRepo(%q) = %v, want %v", repo, got, want)
		}
	}
}

func TestSource_HostOfAGitLabSource(t *testing.T) {
	for _, c := range []struct {
		src, host, wantErr string
	}{
		{"gitlab/acme", "gitlab.example.com", ""},
		{"gitlab/acme", "gitlab.example.com:8443", ""},
		{"gitlab/acme", "example.com/gitlab", ""},
		{"gitlab/acme", "https://gitlab.example.com", "without https://"},
		{"gitlab/acme", "gitlab.example.com/", "without https://"},
		{"gitlab/acme", "-x", "without https://"},
		{"gitlab/acme", "gitlab example.com", "without https://"},
		{"gitlab/acme", "gitlab.example.com:abc", "without https://"}, // the port is no number
		{"gitlab/acme", "gitlab.example.com:", "without https://"},
		{"gitlab/acme", "a:b:c", "without https://"},
		{"gitlab/acme", ":8443", "without https://"},
		{"gitlab/acme", "..", "without https://"},
		{"gitlab/acme", "gitlab..example.com", "without https://"},
		{"gitlab/acme", "localhost:8080/gitlab", ""},
		{"github/acme", "github.example.com", "host is only for gitlab sources"},
	} {
		s := Source{Source: c.src, HostName: c.host}
		err := s.Validate()
		if c.wantErr == "" && err != nil || c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("%s with host %q: err = %v, want %q", c.src, c.host, err, c.wantErr)
		}
	}

	s := Source{Source: "gitlab/acme", HostName: "gitlab.example.com"}
	if s.Host() != "gitlab.example.com" || s.ToGitLabListOptions().Host != "gitlab.example.com" {
		t.Errorf("host = %q, list host = %q", s.Host(), s.ToGitLabListOptions().Host)
	}
	if got := (Source{Source: "gitlab/acme"}).ToGitLabListOptions().Host; got != "" {
		t.Errorf("host = %q, want none: the one that glab is set to", got)
	}

	var srcs []Source
	if err := yaml.Unmarshal([]byte("- source: gitlab/acme\n  host:\n"), &srcs); err == nil || !strings.Contains(err.Error(), "host has no value") {
		t.Errorf("err = %v, want that host has no value", err)
	}
	if err := yaml.Unmarshal([]byte("- source: gitlab/acme\n  host: gitlab.example.com\n"), &srcs); err != nil || srcs[0].HostName != "gitlab.example.com" {
		t.Errorf("err = %v, sources = %+v", err, srcs)
	}
}

func TestSource_ToGitLabOptions(t *testing.T) {
	s := Source{Source: "gitlab-group/acme/backend", Limit: 5, Protocol: "https", TagsFrom: &[]string{"topics"}}
	list := s.ToGitLabListOptions()
	if list.Name != "acme/backend" || list.Hint != "org" || list.Limit != 5 || list.Excludes == nil {
		t.Errorf("list options = %+v", list)
	}
	if list.Archived == nil || *list.Archived || list.Fork != nil {
		t.Errorf("archived repos are left out, and forks added: %+v", list)
	}
	m := s.ToGitLabMapOptions()
	if m.Owner != "acme/backend" || m.Protocol != "https" || !m.NoArchivedTag || !m.NoForkTag || !m.NoVisibilityTag || m.NoTopicTags {
		t.Errorf("map options = %+v", m)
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

func TestSource_Host(t *testing.T) {
	// codeberg names a host, whose instance lists its repos. The others are
	// listed from the default instance of their CLI.
	for source, want := range map[string]string{
		"codeberg/joe":      "codeberg.org",
		"codeberg-org/acme": "codeberg.org",
		"codeberg-user/joe": "codeberg.org",
		"gitea/acme":        "",
		"forgejo/acme":      "",
		"github/acme":       "",
	} {
		s := Source{Source: source}
		if got := s.Host(); got != want {
			t.Errorf("%s: Host() = %q, want %q", source, got, want)
		}
		if got := s.ToGiteaListOptions().Host; got != want {
			t.Errorf("%s: gitea list options host = %q, want %q", source, got, want)
		}
	}
}
