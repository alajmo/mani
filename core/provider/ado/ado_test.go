package ado

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

// fakeRunner builds a Runner whose response is keyed off the first
// argument after "invoke". It records every call for assertions.
type fakeRunner struct {
	responses map[string]string // "git" | "git project=main" → JSON body
	errors    map[string]error
	calls     [][]string
}

func (f *fakeRunner) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	// Calls have the shape:
	//   ["devops", "invoke", "--area", "<area>", ..., "--route-parameters", "project=<p>", ...]
	var key string
	for i, a := range args {
		if a == "--area" && i+1 < len(args) {
			key = args[i+1]
		}
		if a == "--route-parameters" && i+1 < len(args) {
			key += " " + args[i+1]
		}
	}
	if e, ok := f.errors[key]; ok {
		return nil, e
	}
	if body, ok := f.responses[key]; ok {
		return []byte(body), nil
	}
	return nil, errors.New("no fixture for " + key)
}

func wrapRepos(repos string) string {
	return `{"count":1,"value":` + repos + `}`
}

func TestList_OrgSuccess(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"git": wrapRepos(`[
				{"name":"a","sshUrl":"git@ssh.dev.azure.com:v3/acme/main/a","remoteUrl":"https://acme@dev.azure.com/acme/main/_git/a"},
				{"name":"b","sshUrl":"git@ssh.dev.azure.com:v3/acme/main/b","remoteUrl":"https://acme@dev.azure.com/acme/main/_git/b"}
			]`),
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

func TestList_SingleProject(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"git project=main": wrapRepos(`[
				{"name":"x","sshUrl":"git@ssh.dev.azure.com:v3/acme/main/x","remoteUrl":"https://acme@dev.azure.com/acme/main/_git/x"}
			]`),
		},
	}
	got, _, err := ListAll(context.Background(), ListOptions{Name: "acme/main"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "x" {
		t.Fatalf("unexpected repos: %+v", got)
	}
}

func TestList_RequiresName(t *testing.T) {
	_, _, err := ListAll(context.Background(), ListOptions{}, (&fakeRunner{}).run)
	if err == nil {
		t.Fatal("expected error for empty name")
	}
}

func TestList_FiltersArchivedAndFork(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"git": wrapRepos(`[
				{"name":"a","isDisabled":false,"isFork":false},
				{"name":"b","isDisabled":true,"isFork":false},
				{"name":"c","isDisabled":false,"isFork":true},
				{"name":"d","isDisabled":true,"isFork":true}
			]`),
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
			"git": wrapRepos(`[
				{"name":"a"},{"name":"b"},{"name":"c"},{"name":"d"}
			]`),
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

func TestList_DecodeError(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"git": `not json`,
		},
	}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("expected decode error, got %v", err)
	}
}

func TestList_NotFoundError(t *testing.T) {
	f := &fakeRunner{
		errors: map[string]error{
			"git": &cliError{args: []string{"devops", "invoke"}, output: "The resource cannot be found. Operation returned a 404 status code."},
		},
	}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err == nil || err.Error() != "acme is not an organization that az can see" {
		t.Fatalf("err = %v, want a short not-found error", err)
	}
}

func TestList_ProjectNotFound(t *testing.T) {
	f := &fakeRunner{
		errors: map[string]error{
			"git project=missing": &cliError{args: []string{"devops", "invoke"}, output: "TF200016: The following project does not exist: missing. Verify that the name of the project is correct."},
		},
	}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "acme/missing"}, f.run)
	if err == nil || err.Error() != "acme has no project missing that az can see, or is not an organization that az can see" {
		t.Fatalf("err = %v, want a short not-found error", err)
	}
}

func TestList_OtherErrorsPropagate(t *testing.T) {
	f := &fakeRunner{
		errors: map[string]error{
			"git": &cliError{args: []string{"devops", "invoke"}, output: "401 Unauthorized"},
		},
	}
	_, _, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err == nil || !strings.Contains(err.Error(), "401 Unauthorized") {
		t.Fatalf("err = %v, want the error of az", err)
	}
}

func TestList_HintMustMatchTheName(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"git":              wrapRepos(`[{"name":"a"}]`),
			"git project=main": wrapRepos(`[{"name":"a"}]`),
		},
	}
	for _, tt := range []struct {
		name string
		hint Hint
		fail string
	}{
		{"acme", HintAuto, ""},
		{"acme/main", HintAuto, ""},
		{"acme", HintOrg, ""},
		{"acme/main", HintProject, ""},
		{"acme/main", HintOrg, "is not an organization"},
		{"acme", HintProject, "is not a project"},
	} {
		_, _, err := ListAll(context.Background(), ListOptions{Name: tt.name, Hint: tt.hint}, f.run)
		if tt.fail == "" && err != nil {
			t.Errorf("%s %q: %v", tt.name, tt.hint, err)
		}
		if tt.fail != "" && (err == nil || !strings.Contains(err.Error(), tt.fail)) {
			t.Errorf("%s %q: err = %v, want %q", tt.name, tt.hint, err, tt.fail)
		}
	}
}

func TestCheckExtension(t *testing.T) {
	var args []string
	ok := func(_ context.Context, a ...string) ([]byte, error) {
		args = a
		return nil, nil
	}
	if err := checkExtension(ok); err != nil {
		t.Fatal(err)
	}
	if want := []string{"extension", "show", "--name", "azure-devops", "--only-show-errors", "-o", "none"}; !reflect.DeepEqual(args, want) {
		t.Errorf("args = %q, want %q", args, want)
	}

	missing := func(_ context.Context, a ...string) ([]byte, error) {
		return nil, &cliError{args: a, output: "ERROR: The extension azure-devops is not installed."}
	}
	err := checkExtension(missing)
	if err == nil || !strings.Contains(err.Error(), "az extension add --name azure-devops") {
		t.Fatalf("err = %v, want the install hint", err)
	}
}

func TestIsNotFound(t *testing.T) {
	notFound := []error{
		&cliError{args: []string{"devops", "invoke"}, output: "The resource cannot be found. Operation returned a 404 status code."},
		&cliError{args: []string{"devops", "invoke"}, output: "TF200016: The following project does not exist: missing."},
		errors.New("HTTP 404: Not Found"),
	}
	for _, err := range notFound {
		if !isNotFound(err) {
			t.Errorf("%v: expected not found", err)
		}
	}

	other := []error{
		nil,
		&cliError{args: []string{"devops", "invoke"}, output: "401 Unauthorized"},
		errors.New("connection refused"),
	}
	for _, err := range other {
		if isNotFound(err) {
			t.Errorf("%v: not a 404", err)
		}
	}
}

func TestAdoEnv(t *testing.T) {
	got := adoEnv([]string{
		"PATH=/usr/bin",
		"CLICOLOR_FORCE=1",
		"FORCE_COLOR=1",
		"NO_COLOR=",
		"AZURE_DEVOPS_EXT_PAT=secret",
	})
	want := []string{"PATH=/usr/bin", "AZURE_DEVOPS_EXT_PAT=secret", "NO_COLOR=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("adoEnv = %q\nwant    %q", got, want)
	}
}

func TestRepo_URL(t *testing.T) {
	r := Repo{
		SSHURL:    "git@ssh.dev.azure.com:v3/acme/main/repo",
		RemoteURL: "https://acme@dev.azure.com/acme/main/_git/repo",
	}
	if got := r.URL("https"); got != "https://dev.azure.com/acme/main/_git/repo" {
		t.Errorf("https: %q", got)
	}
	if got := r.URL("ssh"); got != r.SSHURL {
		t.Errorf("ssh: %q", got)
	}
	// The default protocol is https
	if got := r.URL(""); got != "https://dev.azure.com/acme/main/_git/repo" {
		t.Errorf("none: %q", got)
	}
}

func TestRepo_Visibility(t *testing.T) {
	r := Repo{}
	r.Project.Visibility = "private"
	if r.Visibility() != "private" {
		t.Errorf("visibility = %q, want private", r.Visibility())
	}
}

func TestStripUserFromURL(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"https://acme@dev.azure.com/acme/main/_git/repo", "https://dev.azure.com/acme/main/_git/repo"},
		{"https://dev.azure.com/acme/main/_git/repo", "https://dev.azure.com/acme/main/_git/repo"},
		{"not-a-url", "not-a-url"},
	} {
		if got := stripUserFromURL(tt.in); got != tt.want {
			t.Errorf("stripUserFromURL(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestList_ReportsPartial(t *testing.T) {
	f := &fakeRunner{
		responses: map[string]string{
			"git": wrapRepos(`[{"name":"x"}]`),
		},
	}
	_, partial, err := ListAll(context.Background(), ListOptions{Name: "acme"}, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if !partial {
		t.Error("ado listings are always partial")
	}
}

func TestTruncate_ExcludedReposDontCount(t *testing.T) {
	repos := []Repo{
		{Name: "sandbox-1"}, {Name: "api"}, {Name: "sandbox-2"},
		{Name: "web"}, {Name: "cli"}, {Name: "sandbox-3"},
	}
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
		return []byte(`{"id":"1","name":"repo","remoteUrl":"https://org@dev.azure.com/org/proj/_git/repo","project":{"name":"proj","visibility":"private","description":"d"}}`), nil
	}

	r, err := GetRepo(context.Background(), "org", "My Project", "repo", run)
	if err != nil || r.Name != "repo" || r.Visibility() != "private" {
		t.Fatalf("repo = %+v, err = %v", r, err)
	}
	joined := strings.Join(calls[0], " ")
	for _, want := range []string{"--org https://dev.azure.com/org", "--route-parameters project=My Project repositoryId=repo"} {
		if !strings.Contains(joined, want) {
			t.Errorf("call %q lacks %q", joined, want)
		}
	}

	never := func(context.Context, ...string) ([]byte, error) {
		t.Fatal("az was called")
		return nil, nil
	}
	for _, c := range [][3]string{{"", "p", "r"}, {"o", "", "r"}, {"o", "p", ""}, {"o r", "p", "r"}, {"o", "p/q", "r"}, {"o", "p", ".."}, {"o", "p", "r?x"}} {
		if _, err := GetRepo(context.Background(), c[0], c[1], c[2], never); err == nil {
			t.Errorf("%v: expected an error", c)
		}
	}
}

func TestGetRepo_Names(t *testing.T) {
	run := func(context.Context, ...string) ([]byte, error) { return []byte(`{"name":"api"}`), nil }

	// Names of other alphabets, and with spaces, as the sources take them
	for _, c := range [][3]string{{"acme", "Malmö", "api"}, {"acme", "Projekt Östra", "api"}, {"acme", "プロジェクト", "リポジトリ"}} {
		if _, err := GetRepo(context.Background(), c[0], c[1], c[2], run); err != nil {
			t.Errorf("%v: %v", c, err)
		}
	}

	for _, c := range [][3]string{
		{"acme", " lead", "api"},
		{"acme", "trail ", "api"},
		{"acme", "a;b", "api"},
		{"acme", "a\nb", "api"},
		{"acme", "p", ".hidden"},
		{"acme", "p", strings.Repeat("ö", 65)},
		{"ac me", "p", "api"},
		{"acmé", "p", "api"},
	} {
		if _, err := GetRepo(context.Background(), c[0], c[1], c[2], run); err == nil {
			t.Errorf("%q: expected an error", c)
		}
	}
}
