package gitea

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

// notFound is the error of a request that gt answers with a 404.
func notFound(path string) error {
	return &cliError{args: []string{"api", path}, output: "not found (HTTP 404 GET /api/v1" + path + ")", status: 404}
}

type fakeRunner struct {
	responses map[string]string
	errors    map[string]error
	calls     [][]string
}

func (f *fakeRunner) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	if len(args) < 2 || args[0] != "api" {
		return nil, errors.New("unexpected args: " + strings.Join(args, " "))
	}
	key := args[1]
	if e, ok := f.errors[key]; ok {
		return nil, e
	}
	if body, ok := f.responses[key]; ok {
		return []byte(body), nil
	}
	return nil, errors.New("no fixture for " + key)
}

func TestList_OrgSinglePage(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"/orgs/acme/repos?page=1&limit=50": `[
				{"name":"a","ssh_url":"git@gitea.com:acme/a.git","default_branch":"main"},
				{"name":"b","ssh_url":"git@gitea.com:acme/b.git","default_branch":"main"}
			]`,
			// A short page no longer ends pagination by itself; the server must
			// hand back an empty page to terminate (so an instance whose page
			// cap is below our limit isn't mistaken for "no more repos").
			"/orgs/acme/repos?page=2&limit=50": `[]`,
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d, want 2: %+v", len(got), got)
	}
	// 2 calls: page 1 had repos, page 2 was empty → stop.
	if len(f.calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(f.calls))
	}
}

func TestList_OrgPaginates(t *testing.T) {
	// First page is full (50 distinct repos) → keep paging until an empty page.
	page1 := "["
	for i := 0; i < 50; i++ {
		if i > 0 {
			page1 += ","
		}
		page1 += fmt.Sprintf(`{"name":"r%d","full_name":"acme/r%d","ssh_url":"git@gitea.com:acme/r%d.git"}`, i, i, i)
	}
	page1 += "]"

	f := &fakeRunner{
		responses: map[string]string{
			"/orgs/acme/repos?page=1&limit=50": page1,
			"/orgs/acme/repos?page=2&limit=50": `[{"name":"last","full_name":"acme/last","ssh_url":"git@gitea.com:acme/last.git"}]`,
			"/orgs/acme/repos?page=3&limit=50": `[]`,
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 51 {
		t.Fatalf("expected 51 repos across pages, got %d", len(got))
	}
	if len(f.calls) != 3 {
		t.Fatalf("expected 3 paginated calls (incl. empty terminator), got %d", len(f.calls))
	}
}

func TestList_OrgStopsWhenPageCapBelowLimit(t *testing.T) {
	// Regression for the under-fetch bug: an instance that caps every page at
	// 2 items (below our requested 50) must NOT be mistaken for "done" after
	// the first short page — every repo across the capped pages is returned.
	f := &fakeRunner{
		responses: map[string]string{
			"/orgs/acme/repos?page=1&limit=50": `[{"name":"a","full_name":"acme/a"},{"name":"b","full_name":"acme/b"}]`,
			"/orgs/acme/repos?page=2&limit=50": `[{"name":"c","full_name":"acme/c"},{"name":"d","full_name":"acme/d"}]`,
			"/orgs/acme/repos?page=3&limit=50": `[]`,
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("expected 4 repos across capped pages, got %d: %+v", len(got), got)
	}
}

func TestList_OrgTerminatesWhenServerIgnoresPaging(t *testing.T) {
	// A server that ignores `page` and returns the same repos forever must
	// still terminate: a page with no NEW repos ends the walk.
	f := &fakeRunner{
		responses: map[string]string{
			"/orgs/acme/repos?page=1&limit=50": `[{"name":"a","full_name":"acme/a"},{"name":"b","full_name":"acme/b"}]`,
			"/orgs/acme/repos?page=2&limit=50": `[{"name":"a","full_name":"acme/a"},{"name":"b","full_name":"acme/b"}]`,
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 deduped repos, got %d: %+v", len(got), got)
	}
	if len(f.calls) != 2 {
		t.Fatalf("expected to stop after the repeated page, got %d calls", len(f.calls))
	}
}

func TestList_FallsBackToUserPublicEndpointOn404(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"user":                             `{"login":"someone-else"}`,
			"/users/joe/repos?page=1&limit=50": `[{"name":"x","ssh_url":"git@gitea.com:joe/x.git"}]`,
			"/users/joe/repos?page=2&limit=50": `[]`,
		},
		errors: map[string]error{
			"/orgs/joe/repos?page=1&limit=50": notFound("/orgs/joe/repos"),
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "joe"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "x" {
		t.Fatalf("got %+v", got)
	}
}

func TestList_FallsBackToAuthdUserEndpoint(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"user": `{"login":"joe"}`,
			"/user/repos?page=1&limit=50": `[
				{"name":"pub","private":false},
				{"name":"priv","private":true}
			]`,
			"/user/repos?page=2&limit=50": `[]`,
		},
		errors: map[string]error{
			"/orgs/joe/repos?page=1&limit=50": notFound("/orgs/joe/repos"),
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "joe"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 repos, got %d", len(got))
	}
	for _, c := range f.calls {
		// We must NOT have called the public-only path.
		if last := c[len(c)-1]; last == "/users/joe/repos?page=1&limit=50" {
			t.Fatalf("should not have hit public-only endpoint; calls=%+v", f.calls)
		}
	}
}

func TestList_FiltersAndLimits(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"/orgs/acme/repos?page=1&limit=50": `[
				{"name":"a","archived":false,"fork":false},
				{"name":"b","archived":true,"fork":false},
				{"name":"c","archived":false,"fork":true},
				{"name":"d","archived":false,"fork":false}
			]`,
			"/orgs/acme/repos?page=2&limit=50": `[]`,
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{
		Name:     "acme",
		Limit:    1,
		Archived: boolPtr(false),
		Fork:     boolPtr(false),
	}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(got))
	for i, r := range got {
		names[i] = r.Name
	}
	if !reflect.DeepEqual(names, []string{"a"}) {
		t.Fatalf("got %v, want [a]", names)
	}
}

func TestRepo_Visibility(t *testing.T) {
	cases := []struct {
		name string
		repo Repo
		want string
	}{
		{"public", Repo{}, "public"},
		{"private", Repo{Private: true}, "private"},
		{"internal", Repo{Internal: true}, "internal"},
		{"internal wins over private", Repo{Internal: true, Private: true}, "internal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.repo.Visibility(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestList_RequiresName(t *testing.T) {
	_, _, err := ListAll(context.Background(), ListOptions{}, (&fakeRunner{}).run)
	if err == nil {
		t.Fatal("expected error for empty name")
	}
}

func TestList_AuthdUserEndpointKeepsOnlyOwnedRepos(t *testing.T) {
	// /user/repos also lists the repos of others that the user has access to.
	// Only the repos of the source's owner are repos of the source.
	f := &fakeRunner{
		responses: map[string]string{
			"user": `{"login":"joe"}`,
			"/user/repos?page=1&limit=50": `[
				{"name":"mine","full_name":"joe/mine"},
				{"name":"tool","full_name":"Joe/tool"},
				{"name":"tool","full_name":"acme/tool"},
				{"name":"shared","full_name":"friend/shared"},
				{"name":"unknown-owner"}
			]`,
			"/user/repos?page=2&limit=50": `[]`,
		},
		errors: map[string]error{
			"/orgs/joe/repos?page=1&limit=50": notFound("/orgs/joe/repos"),
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "joe"}, f.run)
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, r := range got {
		names = append(names, r.FullName+"|"+r.Name)
	}
	want := []string{"joe/mine|mine", "Joe/tool|tool", "|unknown-owner"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v; want %v", names, want)
	}
}

func TestIsNotFound_OnlyLooksAtWhatTheCLIPrinted(t *testing.T) {
	notFound := []error{
		&cliError{args: []string{"api", "/orgs/acme/repos"}, output: "not found (HTTP 404 GET /api/v1/orgs/acme/repos)", status: 404},
		fmt.Errorf("wrapped: %w", &cliError{args: []string{"api", "/orgs/acme/repos"}, output: "gone", status: 404}),
		// Without a status, what the CLI printed
		&cliError{args: []string{"api", "/orgs/acme/repos"}, output: "404 Not Found"},
		errors.New("HTTP 404 Not Found"), // an error of another runner
	}
	for _, err := range notFound {
		if !isNotFound(err) {
			t.Errorf("%v: expected not found", err)
		}
	}

	// The name of the source is part of the call, not of what went wrong. And
	// a status that gt says is the one there is, whatever the message says.
	other := []error{
		nil,
		&cliError{args: []string{"api", "/orgs/team404/repos?page=1"}, output: "401 Unauthorized"},
		&cliError{args: []string{"api", "/orgs/notfound/repos"}, output: "dial tcp: connection refused"},
		&cliError{args: []string{"api", "/orgs/acme/repos"}, output: "user not found", status: 401},
	}
	for _, err := range other {
		if isNotFound(err) {
			t.Errorf("%v: not a 404", err)
		}
	}
}

func TestNewCLIError_ReadsTheJSONOfGt(t *testing.T) {
	args := []string{"api", "/orgs/acme/repos"}
	for stderr, want := range map[string]cliError{
		`{"error":{"code":1,"kind":"failure","message":"not found (HTTP 404 GET /api/v1/orgs/acme/repos)","status":404}}` + "\n": {
			output: "not found (HTTP 404 GET /api/v1/orgs/acme/repos)", status: 404,
		},
		`{"error":{"code":4,"kind":"authentication","message":"authentication rejected; run gt auth login","status":401}}`: {
			output: "authentication rejected; run gt auth login", status: 401,
		},
		`{"error":{"code":2,"kind":"usage","message":"unknown flag: --bogus"}}`: {output: "unknown flag: --bogus"},
		"gt: something went wrong\n": {output: "gt: something went wrong"},
	} {
		got := newCLIError(args, []byte(stderr))
		if got.output != want.output || got.status != want.status {
			t.Errorf("%q: output %q, status %d; want %q, %d", stderr, got.output, got.status, want.output, want.status)
		}
	}
	if got := newCLIError(args, []byte(`{"error":{"message":"m","status":404}}`)).Error(); got != "gt api /orgs/acme/repos: m" {
		t.Errorf("Error() = %q", got)
	}
}

func TestListAll_ReportsAPartialListing(t *testing.T) {
	list := func(responses map[string]string, name string) bool {
		t.Helper()
		// Not an organization: the user endpoints are tried
		f := &fakeRunner{responses: responses, errors: map[string]error{orgReposKey(name): notFound("/orgs/" + name + "/repos")}}
		_, partial, err := ListAll(context.Background(), ListOptions{Name: name}, f.run)
		if err != nil {
			t.Fatal(err)
		}
		return partial
	}

	// The authenticated user: every repo is listed
	if list(ownReposResponses, "joe") {
		t.Error("the listing of the authenticated user is complete")
	}
	// Another user: only the public repos
	if !list(otherUserResponses, "jane") {
		t.Error("the listing of another user is partial")
	}
}

func orgReposKey(name string) string { return "/orgs/" + name + "/repos?page=1&limit=50" }

var ownReposResponses = map[string]string{
	"user":                        `{"login":"joe"}`,
	"/user/repos?page=1&limit=50": `[{"name":"x","full_name":"joe/x"}]`,
	"/user/repos?page=2&limit=50": `[]`,
}

var otherUserResponses = map[string]string{
	"user":                              `{"login":"joe"}`,
	"/users/jane/repos?page=1&limit=50": `[{"name":"x","full_name":"jane/x"}]`,
	"/users/jane/repos?page=2&limit=50": `[]`,
}

func TestListAll_OrganizationListingIsPartial(t *testing.T) {
	// An organization lists what the account can see: its private repos only
	// for a member whose token is authorized. What is missing may still exist.
	responses := map[string]string{orgReposKey("acme"): `[{"name":"x","full_name":"acme/x"}]`}
	responses["/orgs/acme/repos?page=2&limit=50"] = `[]`
	f := &fakeRunner{responses: responses}
	repos, partial, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 1 || !partial {
		t.Fatalf("repos = %d, partial = %t; want 1 repo of a partial listing", len(repos), partial)
	}
}

func TestListAll_FallsBackToUserOnlyOnA404(t *testing.T) {
	// Not an organization: the name is of a user
	f := &fakeRunner{
		responses: map[string]string{
			"user":                              `{"login":"joe"}`,
			"/users/jane/repos?page=1&limit=50": `[{"name":"x","full_name":"jane/x"}]`,
			"/users/jane/repos?page=2&limit=50": `[]`,
		},
		errors: map[string]error{"/orgs/jane/repos?page=1&limit=50": notFound("/orgs/jane/repos")},
	}
	repos, _, err := ListAll(context.Background(), ListOptions{Name: "jane"}, f.run)
	if err != nil || len(repos) != 1 {
		t.Fatalf("repos = %v, err = %v; expected the repo of the user", repos, err)
	}

	// Any other error of the organization is reported as it is
	rejected := &cliError{args: []string{"api", "/orgs/acme/repos"}, output: "authentication rejected; run gt auth login", status: 401}
	f = &fakeRunner{errors: map[string]error{"/orgs/acme/repos?page=1&limit=50": rejected}}
	if _, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run); !errors.Is(err, rejected) {
		t.Fatalf("err = %v; expected the error of the organization", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %v; expected no fallback", f.calls)
	}

	// An explicit organization doesn't fall back
	f = &fakeRunner{errors: map[string]error{"/orgs/jane/repos?page=1&limit=50": notFound("/orgs/jane/repos")}}
	if _, _, err := ListAll(context.Background(), ListOptions{Name: "jane", Hint: HintOrg}, f.run); !isNotFound(err) {
		t.Fatalf("err = %v; expected the 404 of the organization endpoint", err)
	}
}

func TestList_HostIsListedFromItsInstance(t *testing.T) {
	// A source of a host (codeberg.org) is listed from the instance of that
	// host, with --host, and not from the default instance of gt
	var calls [][]string
	run := func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		switch strings.Join(args, " ") {
		case "api --host https://codeberg.org /orgs/joe/repos?page=1&limit=50":
			return []byte(`[{"name":"x","full_name":"joe/x"}]`), nil
		case "api --host https://codeberg.org /orgs/joe/repos?page=2&limit=50":
			return []byte(`[]`), nil
		}
		return nil, errors.New("unexpected args: " + strings.Join(args, " "))
	}
	repos, _, err := ListAll(context.Background(), ListOptions{Name: "joe", Hint: HintOrg, Host: "codeberg.org"}, run)
	if err != nil || len(repos) != 1 {
		t.Fatalf("repos = %v, err = %v; calls = %v", repos, err, calls)
	}

	// Without a host, the default instance of gt is
	f := &fakeRunner{responses: map[string]string{"/orgs/joe/repos?page=1&limit=50": `[]`}}
	if _, _, err := ListAll(context.Background(), ListOptions{Name: "joe", Hint: HintOrg}, f.run); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if slices.Contains(c, "--host") {
			t.Fatalf("calls = %v; expected the default instance", f.calls)
		}
	}
}

func TestGitProtocol(t *testing.T) {
	// The protocol of the instance that is listed: codeberg.org for a
	// codeberg source, the default instance of gt otherwise
	for _, tt := range []struct {
		host string
		out  string
		args []string
		want string
		fail string
	}{
		{"", "https\n", []string{"config", "get", "git_protocol"}, "https", ""},
		{"codeberg.org", "ssh\n", []string{"config", "get", "git_protocol", "--host", "https://codeberg.org"}, "ssh", ""},
		{"", "nope\n", []string{"config", "get", "git_protocol"}, "", `gt config get git_protocol: "nope" is not ssh or https`},
	} {
		var args []string
		run := func(_ context.Context, a ...string) ([]byte, error) {
			args = a
			return []byte(tt.out), nil
		}
		got, err := GitProtocol(context.Background(), tt.host, run)
		if !reflect.DeepEqual(args, tt.args) {
			t.Errorf("args = %q, want %q", args, tt.args)
		}
		if tt.fail != "" {
			if err == nil || err.Error() != tt.fail {
				t.Errorf("err = %v, want %q", err, tt.fail)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("got %q, %v; want %q", got, err, tt.want)
		}
	}

	// An instance that gt has no account for
	run := func(_ context.Context, a ...string) ([]byte, error) {
		return nil, errors.New("gt config get git_protocol --host https://codeberg.org: instance is not configured")
	}
	if _, err := GitProtocol(context.Background(), "codeberg.org", run); err == nil {
		t.Error("no error")
	}
}

func TestTruncate_ExcludedReposDontCount(t *testing.T) {
	// The repos that the source excludes don't count towards its limit, and
	// are kept up to the last repo that counts, for the source to know them
	repos := []Repo{{Name: "sandbox-1"}, {Name: "api"}, {Name: "sandbox-2"}, {Name: "web"}, {Name: "cli"}, {Name: "sandbox-3"}}
	sandbox := func(name string, _ []string) bool { return strings.HasPrefix(name, "sandbox-") }
	for _, tt := range []struct {
		limit    int
		excludes func(string, []string) bool
		want     []string
	}{
		{2, sandbox, []string{"sandbox-1", "api", "sandbox-2", "web"}},
		{3, sandbox, []string{"sandbox-1", "api", "sandbox-2", "web", "cli"}},
		{9, sandbox, []string{"sandbox-1", "api", "sandbox-2", "web", "cli", "sandbox-3"}},
		{0, sandbox, []string{"sandbox-1", "api", "sandbox-2", "web", "cli", "sandbox-3"}},
		{2, nil, []string{"sandbox-1", "api"}},
	} {
		var got []string
		for _, r := range truncate(repos, tt.limit, tt.excludes) {
			got = append(got, r.Name)
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("limit %d: got %v, want %v", tt.limit, got, tt.want)
		}
	}
}

func TestGetRepo(t *testing.T) {
	var calls [][]string
	run := func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		return []byte(`{"name":"x","full_name":"joe/x","description":"d","private":true,"topics":["go"]}`), nil
	}

	r, err := GetRepo(context.Background(), "codeberg.org", "joe/x", run)
	if err != nil || r.FullName != "joe/x" || r.Visibility() != "private" {
		t.Fatalf("repo = %+v, err = %v", r, err)
	}
	if want := []string{"api", "--host", "https://codeberg.org", "/repos/joe/x"}; !reflect.DeepEqual(calls[0], want) {
		t.Errorf("call = %v; want %v", calls[0], want)
	}

	// Without a host it is the default instance of gt
	_, _ = GetRepo(context.Background(), "", "joe/x", run)
	if want := []string{"api", "/repos/joe/x"}; !reflect.DeepEqual(calls[1], want) {
		t.Errorf("call = %v; want %v", calls[1], want)
	}

	for _, name := range []string{"", "x", "a/b/c", "a/../b", "a/b?c"} {
		if _, err := GetRepo(context.Background(), "", name, run); err == nil {
			t.Errorf("%q: expected an error", name)
		}
	}
}

func TestHostURL(t *testing.T) {
	for host, want := range map[string]string{
		"codeberg.org":          "https://codeberg.org",
		"gitea.lan:3000":        "https://gitea.lan:3000",
		"http://gitea.lan:3000": "http://gitea.lan:3000",
	} {
		if got := hostURL(host); got != want {
			t.Errorf("%s: got %s; want %s", host, got, want)
		}
	}

	// An instance served over http is asked over http
	var calls [][]string
	run := func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		return []byte(`{"name":"x","full_name":"a/x"}`), nil
	}
	if _, err := GetRepo(context.Background(), "http://gitea.lan:3000", "a/x", run); err != nil {
		t.Fatal(err)
	}
	if want := []string{"api", "--host", "http://gitea.lan:3000", "/repos/a/x"}; !reflect.DeepEqual(calls[0], want) {
		t.Errorf("call = %v; want %v", calls[0], want)
	}
	calls = nil
	run = func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		return []byte("https"), nil
	}
	if _, err := GitProtocol(context.Background(), "http://gitea.lan:3000", run); err != nil {
		t.Fatal(err)
	}
	if want := []string{"config", "get", "git_protocol", "--host", "http://gitea.lan:3000"}; !reflect.DeepEqual(calls[0], want) {
		t.Errorf("protocol call = %v; want %v", calls[0], want)
	}
}
