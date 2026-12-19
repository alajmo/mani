package gitlab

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

const query = "order_by=id&sort=asc&per_page=100&page="

func groupPage(group string, page int) string {
	return "groups/" + group + "/projects?include_subgroups=true&with_shared=false&" + query + fmt.Sprint(page)
}

func userPage(user string, page int) string {
	return "users/" + user + "/projects?" + query + fmt.Sprint(page)
}

// notFound is the error of a request that GitLab answers with a 404, as glab
// prints it.
func notFound(path, what string) error {
	return &cliError{args: []string{"api", path}, output: "glab: 404 " + what + " Not Found (HTTP 404)"}
}

type fakeRunner struct {
	responses map[string]string
	errors    map[string]error
	calls     [][]string
}

// run answers `glab api [--hostname <host>] <path>` by its path.
func (f *fakeRunner) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	if len(args) < 2 || args[0] != "api" {
		return nil, errors.New("unexpected args: " + strings.Join(args, " "))
	}
	key := args[len(args)-1]
	if e, ok := f.errors[key]; ok {
		return nil, e
	}
	if body, ok := f.responses[key]; ok {
		return []byte(body), nil
	}
	return nil, errors.New("no fixture for " + key)
}

func names(repos []Repo) []string {
	var out []string
	for _, r := range repos {
		out = append(out, r.PathWithNamespace)
	}
	return out
}

func TestListAll_GroupWithSubgroups(t *testing.T) {
	f := &fakeRunner{responses: map[string]string{
		groupPage("acme", 1): `[
			{"name":"API","path":"api","path_with_namespace":"acme/api","ssh_url_to_repo":"git@gitlab.com:acme/api.git"},
			{"name":"api","path":"api","path_with_namespace":"acme/backend/api","ssh_url_to_repo":"git@gitlab.com:acme/backend/api.git"},
			{"name":"shared","path":"shared","path_with_namespace":"other/shared","ssh_url_to_repo":"git@gitlab.com:other/shared.git"}
		]`,
	}}
	got, partial, err := ListAll(context.Background(), ListOptions{Name: "acme", Host: "gitlab.example.com"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	// The repo of another group, shared with acme, is not one of acme
	if want := []string{"acme/api", "acme/backend/api"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("repos = %v, want %v", names(got), want)
	}
	if !partial {
		t.Error("the listing of a group is partial")
	}
	// A short page is the last one, and the request goes to the host
	if len(f.calls) != 1 {
		t.Fatalf("calls = %v, want 1", f.calls)
	}
	if want := []string{"api", "--hostname", "gitlab.example.com", groupPage("acme", 1)}; !reflect.DeepEqual(f.calls[0], want) {
		t.Errorf("call = %v, want %v", f.calls[0], want)
	}
}

func TestListAll_Paginates(t *testing.T) {
	var page1 []string
	for i := range perPage {
		page1 = append(page1, fmt.Sprintf(`{"path":"r%d","path_with_namespace":"acme/r%d"}`, i, i))
	}
	f := &fakeRunner{responses: map[string]string{
		groupPage("acme", 1): "[" + strings.Join(page1, ",") + "]",
		groupPage("acme", 2): `[{"path":"last","path_with_namespace":"acme/last"}]`,
	}}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "acme", Hint: HintGroup}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != perPage+1 {
		t.Errorf("got %d repos, want %d", len(got), perPage+1)
	}
}

func TestListAll_StopsWhenAPageAddsNothing(t *testing.T) {
	// An instance that ignores the page returns the first one again
	var page []string
	for i := range perPage {
		page = append(page, fmt.Sprintf(`{"path":"r%d","path_with_namespace":"acme/r%d"}`, i, i))
	}
	body := "[" + strings.Join(page, ",") + "]"
	f := &fakeRunner{responses: map[string]string{groupPage("acme", 1): body, groupPage("acme", 2): body}}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != perPage || len(f.calls) != 2 {
		t.Errorf("got %d repos in %d calls, want %d in 2", len(got), len(f.calls), perPage)
	}
}

func TestListAll_Subgroup(t *testing.T) {
	// The path of a subgroup is escaped, and a subgroup is never a user
	f := &fakeRunner{
		responses: map[string]string{
			groupPage("acme%2Fbackend", 1): `[{"path":"api","path_with_namespace":"acme/backend/api"},{"path":"web","path_with_namespace":"acme/web"}]`,
		},
		errors: map[string]error{groupPage("acme%2Fmissing", 1): notFound(groupPage("acme%2Fmissing", 1), "Group")},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "acme/backend"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"acme/backend/api"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("repos = %v, want %v", names(got), want)
	}

	for _, hint := range []Hint{HintAuto, HintGroup} {
		f.calls = nil
		_, _, err := ListAll(context.Background(), ListOptions{Name: "acme/missing", Hint: hint, Host: "gitlab.example.com"}, f.run)
		want := "acme/missing is not a group that the account that glab is logged in as can see on gitlab.example.com (glab api groups/acme%2Fmissing/projects"
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "404 Group Not Found") {
			t.Fatalf("err = %v, want %q", err, want)
		}
		if len(f.calls) != 1 {
			t.Errorf("calls = %v, want only the group", f.calls)
		}
	}
}

func TestListAll_FallsBackToUser(t *testing.T) {
	for _, c := range []struct {
		me          string
		wantPartial bool
	}{
		{"joe", false},
		{"JOE", false},
		{"someone-else", true},
		{"", true},
	} {
		user := `{"username":"` + c.me + `"}`
		f := &fakeRunner{
			responses: map[string]string{
				"user":             user,
				userPage("joe", 1): `[{"path":"dots","path_with_namespace":"joe/dots"}]`,
			},
			errors: map[string]error{groupPage("joe", 1): notFound(groupPage("joe", 1), "Group")},
		}
		if c.me == "" {
			f.errors["user"] = errors.New("glab: 401 Unauthorized (HTTP 401)")
		}
		got, partial, err := ListAll(context.Background(), ListOptions{Name: "joe"}, f.run)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"joe/dots"}; !reflect.DeepEqual(names(got), want) {
			t.Errorf("repos = %v, want %v", names(got), want)
		}
		if partial != c.wantPartial {
			t.Errorf("logged in as %q: partial = %v, want %v", c.me, partial, c.wantPartial)
		}
	}
}

func TestListAll_NoUser(t *testing.T) {
	f := &fakeRunner{errors: map[string]error{
		userPage("nobody", 1): notFound(userPage("nobody", 1), "User"),
	}}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "nobody", Hint: HintUser, Host: "gitlab.example.com"}, f.run)
	for _, want := range []string{"nobody is not a user that the account that glab is logged in as can see on gitlab.example.com", "404 User Not Found"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
}

func TestListAll_NeitherAGroupNorAUser(t *testing.T) {
	f := &fakeRunner{errors: map[string]error{
		groupPage("acme", 1): notFound(groupPage("acme", 1), "Group"),
		userPage("acme", 1):  notFound(userPage("acme", 1), "User"),
		"user":               errors.New("glab: 401 Unauthorized (HTTP 401)"),
	}}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "acme", Host: "gitlab.example.com"}, f.run)
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"acme is neither a group nor a user that the account that glab is logged in as can see on gitlab.example.com", "404 Group Not Found", "404 User Not Found"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
}

func TestListAll_FallsBackToUserOnlyOnA404(t *testing.T) {
	f := &fakeRunner{errors: map[string]error{
		groupPage("team404", 1): &cliError{args: []string{"api", groupPage("team404", 1)}, output: "glab: 401 Unauthorized (HTTP 401)"},
	}}
	if _, _, err := ListAll(context.Background(), ListOptions{Name: "team404"}, f.run); err == nil {
		t.Fatal("want the error of the group listing")
	}
	if len(f.calls) != 1 {
		t.Errorf("calls = %v, want only the group", f.calls)
	}
}

func TestListAll_FiltersAndLimits(t *testing.T) {
	f := &fakeRunner{responses: map[string]string{
		groupPage("acme", 1): `[
			{"path":"old","path_with_namespace":"acme/old","archived":true},
			{"path":"fork","path_with_namespace":"acme/fork","forked_from_project":{"id":1}},
			{"path":"a","path_with_namespace":"acme/a","forked_from_project":null},
			{"path":"legacy","path_with_namespace":"acme/backend/legacy"},
			{"path":"b","path_with_namespace":"acme/b"},
			{"path":"c","path_with_namespace":"acme/c"}
		]`,
	}}
	excludes := func(name string, _ []string) bool { return name == "backend/legacy" }
	opts := ListOptions{Name: "acme", Archived: boolPtr(false), Fork: boolPtr(false), Limit: 2, Excludes: excludes}
	got, _, err := ListAll(context.Background(), opts, f.run)
	if err != nil {
		t.Fatal(err)
	}
	// The excluded repo doesn't count towards the limit
	if want := []string{"acme/a", "acme/backend/legacy", "acme/b"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("repos = %v, want %v", names(got), want)
	}
}

func TestListAll_GroupThatIsRenamed(t *testing.T) {
	// GitLab lists the repos of a renamed group on its old path, at their new
	// one
	f := &fakeRunner{responses: map[string]string{
		groupPage("acme", 1): `[{"path":"web","path_with_namespace":"acme-corp/web"},{"path":"api","path_with_namespace":"acme-corp/backend/api"}]`,
	}}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	want := "none of the repositories that GitLab lists for acme are in acme, as acme-corp/web is: the group may be renamed or moved"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}

	// A group without repos is no error
	f = &fakeRunner{responses: map[string]string{groupPage("acme", 1): `[]`}}
	if repos, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run); err != nil || len(repos) != 0 {
		t.Fatalf("repos = %v, err = %v; want none, and no error", repos, err)
	}
}

func TestListAll_NameOfDigits(t *testing.T) {
	// GitLab takes a name of digits for an ID: the group or the user of that
	// name is listed by its ID
	group := `query=query { group(fullPath: "2048") { id } }`
	f := &fakeRunner{responses: map[string]string{
		group:                   `{"data":{"group":{"id":"gid://gitlab/Group/28397"}}}`,
		groupPage("28397", 1):   `[{"path":"web","path_with_namespace":"2048/web"}]`,
		"users?username=123456": `[{"id":86614,"username":"123456"}]`,
		userPage("86614", 1):    `[{"path":"dots","path_with_namespace":"123456/dots"}]`,
		"user":                  `{"username":"me"}`,
		`query=query { group(fullPath: "123456") { id } }`: `{"data":{"group":null}}`,
		`query=query { group(fullPath: "999") { id } }`:    `{"data":{"group":null}}`,
		"users?username=999":                               `[]`,
		`query=query { group(fullPath: "4242") { id } }`:   `{"errors":[{"message":"Field 'group' doesn't exist"}],"data":null}`,
	}}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "2048"}, f.run)
	if err != nil || !reflect.DeepEqual(names(got), []string{"2048/web"}) {
		t.Fatalf("group: repos = %v, err = %v", names(got), err)
	}
	if want := []string{"api", "graphql", "-f", group}; !reflect.DeepEqual(f.calls[0], want) {
		t.Errorf("call = %v, want %v", f.calls[0], want)
	}

	// Not a group: the user of that name
	got, _, err = ListAll(context.Background(), ListOptions{Name: "123456"}, f.run)
	if err != nil || !reflect.DeepEqual(names(got), []string{"123456/dots"}) {
		t.Fatalf("user: repos = %v, err = %v", names(got), err)
	}

	// Neither
	_, _, err = ListAll(context.Background(), ListOptions{Name: "999"}, f.run)
	if err == nil || !strings.Contains(err.Error(), "999 is neither a group nor a user") || !strings.Contains(err.Error(), "there is no group 999; there is no user 999") {
		t.Fatalf("err = %v, want that 999 is neither a group nor a user", err)
	}

	// A query that fails is no group that isn't there: the user is not
	// looked up
	_, _, err = ListAll(context.Background(), ListOptions{Name: "4242"}, f.run)
	if err == nil || !strings.Contains(err.Error(), "looking up the group 4242 failed: Field 'group' doesn't exist") || strings.Contains(err.Error(), "neither") {
		t.Fatalf("err = %v, want that the query failed", err)
	}

	// A name with digits and others is a path, as is a subgroup of digits
	if ref, err := groupRef(context.Background(), "acme/2048", nil); err != nil || ref != "acme%2F2048" {
		t.Errorf("ref = %q, err = %v", ref, err)
	}
}

func TestListAll_RequiresName(t *testing.T) {
	if _, _, err := ListAll(context.Background(), ListOptions{}, nil); err == nil {
		t.Fatal("want an error")
	}
}

func TestRepo(t *testing.T) {
	r := Repo{Path: "api", PathWithNamespace: "Acme/Backend/api", SSHURL: "git@gitlab.com:Acme/Backend/api.git", CloneURL: "https://gitlab.com/Acme/Backend/api.git"}
	for owner, want := range map[string]string{"acme": "Backend/api", "acme/backend": "api", "other": "api"} {
		if got := r.PathIn(owner); got != want {
			t.Errorf("PathIn(%q) = %q, want %q", owner, got, want)
		}
	}
	if r.URL("https") != r.CloneURL || r.URL("ssh") != r.SSHURL {
		t.Error("URL takes the clone URL for https, else the ssh URL")
	}
	if r.Fork() {
		t.Error("a repo without forked_from_project is no fork")
	}
	if !(Repo{ForkedFrom: []byte(`{"id":1}`)}).Fork() {
		t.Error("a repo with forked_from_project is a fork")
	}
	if got := (Repo{TagList: []string{"go"}}).RepoTopics(); !slices.Equal(got, []string{"go"}) {
		t.Errorf("topics = %v, want the tag_list of an older GitLab", got)
	}
	if got := (Repo{Topics: []string{"api"}, TagList: []string{"go"}}).RepoTopics(); !slices.Equal(got, []string{"api"}) {
		t.Errorf("topics = %v, want the topics", got)
	}
}

func TestHost(t *testing.T) {
	config := func(out string, err error) Runner {
		return func(_ context.Context, args ...string) ([]byte, error) {
			if want := []string{"config", "get", "host", "--global"}; !slices.Equal(args, want) {
				t.Errorf("args = %v, want %v", args, want)
			}
			return []byte(out), err
		}
	}
	for _, env := range []string{"GITLAB_HOST", "GITLAB_URI", "GL_HOST", "GITLAB_URL"} {
		t.Setenv(env, "")
	}

	if got := Host(context.Background(), config("gitlab.example.com\n", nil)); got != "gitlab.example.com" {
		t.Errorf("host = %q, want the host of glab's config", got)
	}
	if got := Host(context.Background(), config("\n", nil)); got != "gitlab.com" {
		t.Errorf("host = %q, want gitlab.com when none is set", got)
	}
	if got := Host(context.Background(), config("", errors.New("no config"))); got != "gitlab.com" {
		t.Errorf("host = %q, want gitlab.com when the config can't be read", got)
	}

	// glab doesn't read GITLAB_URL
	t.Setenv("GITLAB_URL", "https://other.example")
	if got := Host(context.Background(), config("gitlab.example.com", nil)); got != "gitlab.example.com" {
		t.Errorf("host = %q, want the host of glab's config", got)
	}

	t.Setenv("GL_HOST", "gl.example")
	if got := Host(context.Background(), config("gitlab.example.com", nil)); got != "gl.example" {
		t.Errorf("host = %q, want the one of GL_HOST", got)
	}
	t.Setenv("GITLAB_URI", "https://gitlab.corp.example/")
	if got := Host(context.Background(), config("gitlab.example.com", nil)); got != "gitlab.corp.example" {
		t.Errorf("host = %q, want the one of GITLAB_URI, before GL_HOST", got)
	}
}

func TestHostOf(t *testing.T) {
	for value, want := range map[string]string{
		"gitlab.example.com":                        "gitlab.example.com",
		" https://gitlab.example.com/\n":            "gitlab.example.com",
		"http://gitlab.example.com:8080":            "gitlab.example.com:8080",
		"https://user:pw@gitlab.example.com/?x=1#y": "gitlab.example.com",
		"user@gitlab.example.com":                   "gitlab.example.com",
		"https://example.com/gitlab/":               "example.com/gitlab",
		"":                                          "",
		"gitlab example.com":                        "gitlab example.com",
	} {
		if got := hostOf(value); got != want {
			t.Errorf("hostOf(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestGitProtocol(t *testing.T) {
	for _, c := range []struct {
		out, want string
		wantErr   bool
	}{
		{"https\n", "https", false},
		{"ssh\n", "ssh", false},
		{"http\n", "https", false}, // the http URL of the repo
		{"\n", "ssh", false},       // not set: glab clones with ssh
		{"git\n", "", true},
	} {
		run := func(_ context.Context, args ...string) ([]byte, error) {
			if want := []string{"config", "get", "git_protocol", "--host", "gitlab.com"}; !slices.Equal(args, want) {
				t.Errorf("args = %v, want %v", args, want)
			}
			return []byte(c.out), nil
		}
		got, err := GitProtocol(context.Background(), "gitlab.com", run)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("GitProtocol of %q = %q, %v; want %q, error %v", c.out, got, err, c.want, c.wantErr)
		}
	}
}

func TestIsNotFound_OnlyLooksAtWhatTheCLIPrinted(t *testing.T) {
	if !isNotFound(notFound("groups/acme/projects", "Group")) {
		t.Error("a 404 is not found")
	}
	if isNotFound(&cliError{args: []string{"api", "groups/team404/projects"}, output: "glab: 401 Unauthorized (HTTP 401)"}) {
		t.Error("the name of the source is no status")
	}
	if !isNotFound(&cliError{output: "glab: HTTP 404"}) {
		t.Error("a 404 without a message is not found")
	}
	// Only the status says what is not found: not a message of GitLab
	if isNotFound(&cliError{output: "glab: 403 Forbidden - Project Not Found In Scope (HTTP 403)"}) {
		t.Error("a 403 is no 404")
	}
}

func TestGlabEnv(t *testing.T) {
	got := glabEnv([]string{"PATH=/bin", "CLICOLOR_FORCE=1", "FORCE_COLOR=1", "NO_COLOR=", "HOME=/home/me"})
	if want := []string{"PATH=/bin", "HOME=/home/me", "NO_COLOR=1"}; !slices.Equal(got, want) {
		t.Errorf("env = %v, want %v", got, want)
	}
}

func TestGetRepo(t *testing.T) {
	var calls [][]string
	run := func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		return []byte(`{"name":"API","path":"api","path_with_namespace":"acme/backend/api","description":"d","visibility":"internal","topics":["go"]}`), nil
	}

	r, err := GetRepo(context.Background(), "git.example.com", "acme/backend/api", run)
	if err != nil || r.PathWithNamespace != "acme/backend/api" || r.Visibility != "internal" {
		t.Fatalf("repo = %+v, err = %v", r, err)
	}
	// The path is one segment of the URL: its slashes are escaped
	if want := []string{"api", "--hostname", "git.example.com", "projects/acme%2Fbackend%2Fapi"}; !reflect.DeepEqual(calls[0], want) {
		t.Errorf("call = %v; want %v", calls[0], want)
	}

	for _, name := range []string{"", "api", "a//b", "a/../b", "a/-b", "a/b?c", "a/b c"} {
		if _, err := GetRepo(context.Background(), "git.example.com", name, run); err == nil {
			t.Errorf("%q: expected an error", name)
		}
	}
}
