package github

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

// fakeRunner builds a Runner whose response is keyed off the API path
// embedded in args. It records every call for assertions.
type fakeRunner struct {
	responses map[string]string // path → JSON body
	errors    map[string]error  // path → error
	calls     [][]string
}

func (f *fakeRunner) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	// Two call shapes we care about:
	//   ["api", "--paginate", "<path>"]      → key = <path>
	//   ["api", "user", "-q", ".login"]      → key = "user"
	if len(args) < 2 || args[0] != "api" {
		return nil, errors.New("unexpected args: " + strings.Join(args, " "))
	}
	var key string
	switch args[1] {
	case "--paginate":
		key = args[2]
	default:
		key = args[1]
	}
	if e, ok := f.errors[key]; ok {
		return nil, e
	}
	if body, ok := f.responses[key]; ok {
		return []byte(body), nil
	}
	return nil, errors.New("no fixture for " + key)
}

func TestList_OrgSuccess(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"/orgs/acme/repos?per_page=100": `[
				{"name":"a","ssh_url":"git@github.com:acme/a.git","default_branch":"main"},
				{"name":"b","ssh_url":"git@github.com:acme/b.git","default_branch":"main"}
			]`,
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "a" || got[1].Name != "b" {
		t.Fatalf("unexpected repos: %+v", got)
	}
	if len(f.calls) != 1 {
		t.Fatalf("expected one call, got %d", len(f.calls))
	}
}

func TestList_FallsBackToOtherUserPublicEndpointOn404(t *testing.T) {
	// Name is NOT the auth'd user → falls back to /users/<name>/repos.
	f := &fakeRunner{
		responses: map[string]string{
			"/users/joe/repos?per_page=100": `[{"name":"x","ssh_url":"git@github.com:joe/x.git"}]`,
			"user":                          "someone-else\n", // gh api user -q .login
		},
		errors: map[string]error{
			"/orgs/joe/repos?per_page=100": errors.New("gh api: HTTP 404: Not Found"),
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "joe"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "x" {
		t.Fatalf("unexpected repos: %+v", got)
	}
	// Calls: orgs/joe (404) → gh api user → users/joe = 3 calls
	if len(f.calls) != 3 {
		t.Fatalf("expected 3 calls (org, whoami, user-public), got %d: %+v", len(f.calls), f.calls)
	}
}

func TestList_FallsBackToAuthdUserEndpointForOwnRepos(t *testing.T) {
	// Name matches auth'd user → uses /user/repos (private+public).
	f := &fakeRunner{
		responses: map[string]string{
			"/user/repos?per_page=100&affiliation=owner": `[
				{"name":"pub","ssh_url":"git@github.com:joe/pub.git","visibility":"public"},
				{"name":"priv","ssh_url":"git@github.com:joe/priv.git","visibility":"private"}
			]`,
			"user": "joe\n",
		},
		errors: map[string]error{
			"/orgs/joe/repos?per_page=100": errors.New("gh api: HTTP 404: Not Found"),
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "joe"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 repos (incl. private), got %d", len(got))
	}
	// Verify we didn't hit the public-only endpoint.
	for _, c := range f.calls {
		if c[len(c)-1] == "/users/joe/repos?per_page=100" {
			t.Fatalf("should not have called the public-only user endpoint, calls = %+v", f.calls)
		}
	}
}

func TestList_NonNotFoundErrorPropagates(t *testing.T) {
	f := &fakeRunner{
		errors: map[string]error{
			"/orgs/acme/repos?per_page=100": errors.New("gh api: HTTP 500: server error"),
		},
	}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected 500 error, got %v", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("should not have fallen back, got %d calls", len(f.calls))
	}
}

func TestList_FiltersArchivedAndFork(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"/orgs/acme/repos?per_page=100": `[
				{"name":"a","archived":false,"fork":false},
				{"name":"b","archived":true,"fork":false},
				{"name":"c","archived":false,"fork":true},
				{"name":"d","archived":true,"fork":true}
			]`,
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{
		Name:     "acme",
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
		t.Fatalf("filter mismatch: %v", names)
	}
}

func TestList_LimitTruncates(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"/orgs/acme/repos?per_page=100": `[
				{"name":"a"},{"name":"b"},{"name":"c"},{"name":"d"}
			]`,
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "acme", Limit: 2}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 repos, got %d", len(got))
	}
}

func TestList_RequiresName(t *testing.T) {
	_, _, err := ListAll(context.Background(), ListOptions{}, (&fakeRunner{}).run)
	if err == nil {
		t.Fatal("expected error for empty name")
	}
}

func TestList_HintOrgSkipsUserFallback(t *testing.T) {
	// With HintOrg, a 404 should propagate rather than fall back to /users.
	f := &fakeRunner{
		errors: map[string]error{
			"/orgs/joe/repos?per_page=100": errors.New("gh api: HTTP 404: Not Found"),
		},
	}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "joe", Hint: HintOrg}, f.run)
	if err == nil {
		t.Fatal("expected error to propagate when HintOrg and org returns 404")
	}
	if len(f.calls) != 1 {
		t.Fatalf("HintOrg should only make 1 call; got %d: %+v", len(f.calls), f.calls)
	}
}

func TestList_HintUserSkipsOrgProbe(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"user":                          "someone-else\n",
			"/users/joe/repos?per_page=100": `[{"name":"x"}]`,
		},
	}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "joe", Hint: HintUser}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		last := c[len(c)-1]
		if strings.HasPrefix(last, "/orgs/") {
			t.Fatalf("HintUser should not probe /orgs/; got calls %+v", f.calls)
		}
	}
}

func TestList_DecodeError(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"/orgs/acme/repos?per_page=100": `not json`,
		},
	}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("expected decode error, got %v", err)
	}
}

func TestIsNotFound_OnlyLooksAtWhatTheCLIPrinted(t *testing.T) {
	notFound := []error{
		&cliError{args: []string{"api", "/orgs/acme/repos"}, output: "gh: Not Found (HTTP 404)"},
		&cliError{args: []string{"api", "/orgs/acme/repos"}, output: "404 Not Found"},
		fmt.Errorf("wrapped: %w", &cliError{args: []string{"api", "/orgs/acme/repos"}, output: "HTTP 404: Not Found"}),
		errors.New("HTTP 404 Not Found"), // an error of another runner
	}
	for _, err := range notFound {
		if !isNotFound(err) {
			t.Errorf("%v: expected not found", err)
		}
	}

	// The name of the source is part of the call, not of what went wrong
	other := []error{
		nil,
		&cliError{args: []string{"api", "/orgs/team404/repos?page=1"}, output: "401 Unauthorized"},
		&cliError{args: []string{"api", "/orgs/notfound/repos"}, output: "dial tcp: connection refused"},
	}
	for _, err := range other {
		if isNotFound(err) {
			t.Errorf("%v: not a 404", err)
		}
	}
}

func TestListAll_ReportsAPartialListing(t *testing.T) {
	list := func(responses map[string]string, name string) bool {
		t.Helper()
		// Not an organization: the user endpoints are tried
		f := &fakeRunner{responses: responses, errors: map[string]error{orgReposKey(name): errors.New("HTTP 404: Not Found")}}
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

func orgReposKey(name string) string { return "/orgs/" + name + "/repos?per_page=100" }

var ownReposResponses = map[string]string{
	"user": "joe\n",
	"/user/repos?per_page=100&affiliation=owner": `[{"name":"x","ssh_url":"git@github.com:joe/x.git"}]`,
}

var otherUserResponses = map[string]string{
	"user":                           "joe\n",
	"/users/jane/repos?per_page=100": `[{"name":"x","ssh_url":"git@github.com:jane/x.git"}]`,
}

func TestListAll_OrganizationListingIsPartial(t *testing.T) {
	// An organization lists what the account can see: its private repos only
	// for a member whose token is authorized. What is missing may still exist.
	responses := map[string]string{orgReposKey("acme"): `[{"name":"x","ssh_url":"git@github.com:acme/x.git"}]`}
	f := &fakeRunner{responses: responses}
	repos, partial, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 1 || !partial {
		t.Fatalf("repos = %d, partial = %t; want 1 repo of a partial listing", len(repos), partial)
	}
}

func TestGhEnv(t *testing.T) {
	// With these two `gh` colours its JSON also when it writes to a pipe.
	// Everything else is passed on: the token, the host, PATH.
	got := ghEnv([]string{
		"PATH=/usr/bin",
		"CLICOLOR_FORCE=1",
		"GH_TOKEN=secret",
		"GH_FORCE_TTY=100",
		"GH_HOST=github.example.com",
		"CLICOLOR=1",
		"NO_COLOR=",
	})
	want := []string{"PATH=/usr/bin", "GH_TOKEN=secret", "GH_HOST=github.example.com", "CLICOLOR=1", "NO_COLOR="}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ghEnv = %q\nwant    %q", got, want)
	}
}

func TestGitProtocol(t *testing.T) {
	// The protocol of the host: `gh auth login` sets it per host, and the
	// one without -h can be another
	for _, tt := range []struct {
		out  string
		err  error
		want string
		fail string
	}{
		{out: "ssh\n", want: "ssh"},
		{out: "https\n", want: "https"},
		{out: "git\n", fail: `gh config get git_protocol -h github.com: "git" is not ssh or https`},
		{out: "\n", fail: `"" is not ssh or https`},
		{err: errors.New("gh: unknown command"), fail: "gh: unknown command"},
	} {
		var args []string
		run := func(_ context.Context, a ...string) ([]byte, error) {
			args = a
			return []byte(tt.out), tt.err
		}
		got, err := GitProtocol(context.Background(), "github.com", run)
		if want := []string{"config", "get", "git_protocol", "-h", "github.com"}; !reflect.DeepEqual(args, want) {
			t.Errorf("args = %q, want %q", args, want)
		}
		if tt.fail != "" {
			if err == nil || !strings.Contains(err.Error(), tt.fail) {
				t.Errorf("%q: err = %v, want %q", tt.out, err, tt.fail)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("%q: got %q, %v; want %q", tt.out, got, err, tt.want)
		}
	}
}

func TestRepo_URL(t *testing.T) {
	r := Repo{SSHURL: "git@github.com:acme/api.git", CloneURL: "https://github.com/acme/api.git"}
	if got := r.URL("https"); got != r.CloneURL {
		t.Errorf("https: %q", got)
	}
	if got := r.URL("ssh"); got != r.SSHURL {
		t.Errorf("ssh: %q", got)
	}
	if got := r.URL(""); got != r.SSHURL {
		t.Errorf("none: %q", got)
	}
}

func TestDecodePages(t *testing.T) {
	// One array, as gh merges the pages, or one array per page
	for _, tt := range []struct {
		out  string
		want []string
		fail bool
	}{
		{out: `[{"name":"a"},{"name":"b"}]`, want: []string{"a", "b"}},
		{out: `[{"name":"a"}][{"name":"b"}]`, want: []string{"a", "b"}},
		{out: "[{\"name\":\"a\"}]\n[{\"name\":\"b\"}]\n", want: []string{"a", "b"}},
		{out: `[]`, want: nil},
		{out: ``, fail: true},
		{out: `{"message":"Not Found"}`, fail: true},
		{out: `[{"name":"a"}`, fail: true},
	} {
		repos, err := decodePages([]byte(tt.out))
		if tt.fail {
			if err == nil {
				t.Errorf("%s: no error", tt.out)
			}
			continue
		}
		var names []string
		for _, r := range repos {
			names = append(names, r.Name)
		}
		if err != nil || !reflect.DeepEqual(names, tt.want) {
			t.Errorf("%s: got %v, %v; want %v", tt.out, names, err, tt.want)
		}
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
		return []byte(`{"name":"mani","description":"d","visibility":"public","topics":["go"]}`), nil
	}

	r, err := GetRepo(context.Background(), "", "alajmo/mani", run)
	if err != nil || r.Name != "mani" || r.Description != "d" || !reflect.DeepEqual(r.Topics, []string{"go"}) {
		t.Fatalf("repo = %+v, err = %v", r, err)
	}
	if want := []string{"api", "/repos/alajmo/mani"}; !reflect.DeepEqual(calls[0], want) {
		t.Errorf("call = %v; want %v", calls[0], want)
	}

	// The host that is given is passed to gh
	_, _ = GetRepo(context.Background(), "github.com", "a/b", run)
	_, _ = GetRepo(context.Background(), "ghe.corp.com", "a/b", run)
	// Also github.com is given: gh would take the host of GH_HOST without it
	if want := []string{"api", "--hostname", "github.com", "/repos/a/b"}; !reflect.DeepEqual(calls[1], want) {
		t.Errorf("github.com call = %v; want %v", calls[1], want)
	}
	if want := []string{"api", "--hostname", "ghe.corp.com", "/repos/a/b"}; !reflect.DeepEqual(calls[2], want) {
		t.Errorf("enterprise call = %v; want %v", calls[2], want)
	}
}

func TestGetRepo_Errors(t *testing.T) {
	never := func(context.Context, ...string) ([]byte, error) {
		t.Fatal("gh was called")
		return nil, nil
	}
	// A name is put in the path of a request
	for _, name := range []string{"", "a", "a/b/c", "../x", "a/..", "a/b?x=1", "a/b#c", "a b/c"} {
		if _, err := GetRepo(context.Background(), "", name, never); err == nil {
			t.Errorf("%q: expected an error", name)
		}
	}

	notFound := func(context.Context, ...string) ([]byte, error) {
		return nil, &cliError{args: []string{"api"}, output: "gh: Not Found (HTTP 404)"}
	}
	if _, err := GetRepo(context.Background(), "", "a/b", notFound); !IsNotFound(err) {
		t.Errorf("err = %v; expected not found", err)
	}

	bad := func(context.Context, ...string) ([]byte, error) { return []byte("<html>"), nil }
	if _, err := GetRepo(context.Background(), "", "a/b", bad); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Errorf("err = %v; expected a decode error", err)
	}
}
