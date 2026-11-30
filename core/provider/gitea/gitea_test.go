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
			"/orgs/joe/repos?page=1&limit=50": errors.New("tea api: HTTP 404 Not Found"),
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
			"/orgs/joe/repos?page=1&limit=50": errors.New("tea api: HTTP 404 Not Found"),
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
			"/orgs/joe/repos?page=1&limit=50": errors.New("tea api: HTTP 404 Not Found"),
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
		&cliError{args: []string{"api", "/orgs/acme/repos"}, output: "gh: Not Found (HTTP 404)"},
		&cliError{args: []string{"api", "/orgs/acme/repos"}, output: "404 Not Found"},
		fmt.Errorf("wrapped: %w", &cliError{args: []string{"api", "/orgs/acme/repos"}, output: "HTTP 404: Not Found"}),
		errors.New("tea api: HTTP 404 Not Found"), // an error of another runner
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

func TestListAll_FallsBackToUserWhenTheAPIErrorIsPrinted(t *testing.T) {
	// Some versions of `tea api` print the error of the API and exit with 0.
	// The status isn't known then, so the user endpoint is tried.
	f := &fakeRunner{responses: map[string]string{
		"/orgs/jane/repos?page=1&limit=50":  `{"message":"GetOrgByName","url":"https://gitea.example.com/api/swagger"}`,
		"user":                              `{"login":"joe"}`,
		"/users/jane/repos?page=1&limit=50": `[{"name":"x","full_name":"jane/x"}]`,
		"/users/jane/repos?page=2&limit=50": `[]`,
	}}
	repos, _, err := ListAll(context.Background(), ListOptions{Name: "jane"}, f.run)
	if err != nil || len(repos) != 1 {
		t.Fatalf("repos = %v, err = %v; expected the repo of the user", repos, err)
	}

	// Neither an organization nor a user: both errors are reported
	f = &fakeRunner{responses: map[string]string{
		"/orgs/nobody/repos?page=1&limit=50":  `{"message":"token is required"}`,
		"user":                                `{"login":"joe"}`,
		"/users/nobody/repos?page=1&limit=50": `{"message":"token is required"}`,
	}}
	_, _, err = ListAll(context.Background(), ListOptions{Name: "nobody"}, f.run)
	if err == nil || !strings.Contains(err.Error(), "/users/nobody/repos") || !strings.Contains(err.Error(), "as an organization") || !strings.Contains(err.Error(), "token is required") {
		t.Fatalf("got error %v; expected both the user and the organization error", err)
	}

	// An explicit organization doesn't fall back
	f = &fakeRunner{responses: map[string]string{"/orgs/jane/repos?page=1&limit=50": `{"message":"GetOrgByName"}`}}
	if _, _, err := ListAll(context.Background(), ListOptions{Name: "jane", Hint: HintOrg}, f.run); err == nil {
		t.Fatal("expected the error of the organization endpoint")
	}
}

func TestList_HostIsListedWithItsLogin(t *testing.T) {
	// A source of a host (codeberg.org) is listed with the tea login of that
	// host, and not with the default login, which is another server here
	logins := `[
		{"Name":"work","URL":"https://gitea.example.com","Default":"true"},
		{"Name":"cb","URL":"https://codeberg.org/","Default":"false"},
		{"Name":"cb2","URL":"https://codeberg.org","Default":"false"}
	]`
	var calls [][]string
	run := func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		switch strings.Join(args, " ") {
		case "logins list --output json":
			return []byte(logins), nil
		case "api --login cb /orgs/joe/repos?page=1&limit=50":
			return []byte(`[{"name":"x","full_name":"joe/x"}]`), nil
		case "api --login cb /orgs/joe/repos?page=2&limit=50":
			return []byte(`[]`), nil
		}
		return nil, errors.New("unexpected args: " + strings.Join(args, " "))
	}

	repos, _, err := ListAll(context.Background(), ListOptions{Name: "joe", Hint: HintOrg, Host: "codeberg.org"}, run)
	if err != nil || len(repos) != 1 {
		t.Fatalf("repos = %v, err = %v; calls = %v", repos, err, calls)
	}

	// Lower-case keys, and a URL without a scheme
	logins = `[{"name":"cb","url":"codeberg.org"}]`
	if _, _, err := ListAll(context.Background(), ListOptions{Name: "joe", Hint: HintOrg, Host: "codeberg.org"}, run); err != nil {
		t.Fatalf("err = %v; calls = %v", err, calls)
	}

	// No login of the host
	logins = `[{"Name":"work","URL":"https://gitea.example.com"}]`
	_, _, err = ListAll(context.Background(), ListOptions{Name: "joe", Hint: HintOrg, Host: "codeberg.org"}, run)
	if err == nil || err.Error() != "tea has no login for codeberg.org: add one with `tea login add --url https://codeberg.org`" {
		t.Fatalf("err = %v; expected that there is no login for codeberg.org", err)
	}

	// Without a host, no login is chosen: tea's default one is used
	calls = nil
	f := &fakeRunner{responses: map[string]string{
		"/orgs/joe/repos?page=1&limit=50": `[]`,
	}}
	if _, _, err := ListAll(context.Background(), ListOptions{Name: "joe", Hint: HintOrg}, f.run); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if slices.Contains(c, "--login") || c[0] == "logins" {
			t.Fatalf("calls = %v; expected the default login", f.calls)
		}
	}
}
