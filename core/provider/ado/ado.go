// Package ado fetches repository metadata from Azure DevOps by shelling out
// to the `az` CLI (azure-devops extension). We don't take a Go SDK dependency:
// `az` already handles auth and the REST API.
package ado

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// DefaultProtocol is the protocol of the URLs of a source without one. `az`
// has no git_protocol to read it from, and gh's default is https.
const DefaultProtocol = "https"

type Repo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	RemoteURL     string `json:"remoteUrl"`
	SSHURL        string `json:"sshUrl"`
	WebURL        string `json:"webUrl"`
	DefaultBranch string `json:"defaultBranch"`
	IsFork        bool   `json:"isFork"`
	IsDisabled    bool   `json:"isDisabled"`
	Project       struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Visibility  string `json:"visibility"`
		Description string `json:"description"`
	} `json:"project"`
}

// URL returns the clone URL for a protocol: the ssh URL for "ssh", and the
// remote URL without its userinfo otherwise (DefaultProtocol).
func (r Repo) URL(protocol string) string {
	if protocol == "ssh" {
		return r.SSHURL
	}
	return stripUserFromURL(r.RemoteURL)
}

// stripUserFromURL returns rawURL without its userinfo:
// https://user@dev.azure.com/org/project/_git/repo →
// https://dev.azure.com/org/project/_git/repo.
func stripUserFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.User = nil
	return u.String()
}

// Visibility returns the project-level visibility.
func (r Repo) Visibility() string {
	return r.Project.Visibility
}

// Hint tells ListAll whether the name is an organization, a project of one,
// or (default) either.
type Hint string

const (
	HintAuto    Hint = ""
	HintOrg     Hint = "org"
	HintProject Hint = "project"
)

type ListOptions struct {
	Name     string // org, or org/project for a single project
	Hint     Hint
	Limit    int
	Archived *bool
	Fork     *bool
	Excludes func(name string, topics []string) bool
}

type MapOptions struct {
	Protocol        string
	NoArchivedTag   bool
	NoForkTag       bool
	NoVisibilityTag bool
}

// Runner shells out to `az`. Tests inject a fake.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// DefaultRunner invokes the real `az` binary.
func DefaultRunner(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "az", args...)
	cmd.Env = adoEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return nil, &cliError{args: args, output: strings.TrimSpace(string(exitErr.Stderr))}
		}
		return nil, fmt.Errorf("az %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// adoEnv returns the environment that `az` is run in: the given one, without
// the variables that make it colour its output, and with NO_COLOR=1.
func adoEnv(environ []string) []string {
	env := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, "CLICOLOR_FORCE") || strings.EqualFold(name, "FORCE_COLOR") || strings.EqualFold(name, "NO_COLOR") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "NO_COLOR=1")
}

const azRequired = "`az` CLI with `azure-devops` extension is required for ADO sources"

const azInstall = "Install it from https://docs.microsoft.com/en-us/cli/azure/install-azure-cli\nThen run: az extension add --name azure-devops\nThen run: az devops login --org https://dev.azure.com/<org>"

// CheckAzAvailable returns nil if `az` is on PATH and has the azure-devops
// extension, else a friendly error.
func CheckAzAvailable() error {
	if _, err := exec.LookPath("az"); err != nil {
		return fmt.Errorf("%s but was not found on PATH.\n%s", azRequired, azInstall)
	}
	return checkExtension(DefaultRunner)
}

// checkExtension returns an error if `az` doesn't have the azure-devops
// extension: without it, `az devops` fails with a generic error.
func checkExtension(run Runner) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := run(ctx, "extension", "show", "--name", "azure-devops", "--only-show-errors", "-o", "none"); err != nil {
		return fmt.Errorf("%s, but the extension is not installed.\n%s", azRequired, azInstall)
	}
	return nil
}

// ListAll fetches repos for opts.Name. Name is the organization, or
// "org/project" for a single project.
//
// All repos in an org are fetched with one `az devops invoke` call.
// For a single project the call is scoped with a route parameter.
//
// The listing is always partial: the PAT sees only what it is authorized
// for.
func ListAll(ctx context.Context, opts ListOptions, run Runner) ([]Repo, bool, error) {
	if opts.Name == "" {
		return nil, false, errors.New("ado: source name is required")
	}
	if run == nil {
		run = DefaultRunner
	}

	org, project, hasProject := strings.Cut(opts.Name, "/")
	switch {
	case opts.Hint == HintOrg && hasProject:
		return nil, false, fmt.Errorf("ado: %s is not an organization: ado-org/ takes an organization without a project", opts.Name)
	case opts.Hint == HintProject && !hasProject:
		return nil, false, fmt.Errorf("ado: %s is not a project: ado-project/ takes <org>/<project>", opts.Name)
	}

	repos, err := fetchRepos(ctx, org, project, run)
	if err != nil && isNotFound(err) {
		if hasProject {
			return nil, false, fmt.Errorf("%s has no project %s that az can see, or is not an organization that az can see", org, project)
		}
		return nil, false, fmt.Errorf("%s is not an organization that az can see", org)
	}
	if err != nil {
		return nil, false, err
	}

	repos = filter(repos, opts)
	return truncate(repos, opts.Limit, opts.Excludes), true, nil
}

// fetchRepos fetches the repos of an organization, or of one of its projects
// when project is set.
func fetchRepos(ctx context.Context, org, project string, run Runner) ([]Repo, error) {
	args := []string{
		"devops", "invoke",
		"--area", "git",
		"--resource", "repositories",
		"--org", "https://dev.azure.com/" + org,
	}
	if project != "" {
		args = append(args, "--route-parameters", "project="+project)
	}
	args = append(args, "--api-version", "7.1", "--only-show-errors", "-o", "json", "--detect", "false")

	out, err := run(ctx, args...)
	if err != nil {
		return nil, err
	}
	// The repos are wrapped in {"count": N, "value": [...]}
	var resp struct {
		Value []Repo `json:"value"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, fmt.Errorf("ado: decode response: %w", err)
	}
	return resp.Value, nil
}

// truncate keeps the repos up to the limit. The repos that excludes leaves
// out don't count towards it: they are kept, before the last repo that
// counts, so that what they are is known.
func truncate(repos []Repo, limit int, excludes func(name string, topics []string) bool) []Repo {
	if limit <= 0 {
		return repos
	}
	counted := 0
	for i, r := range repos {
		if excludes != nil && excludes(r.Name, nil) {
			continue
		}
		counted++
		if counted == limit {
			return repos[:i+1]
		}
	}
	return repos
}

func filter(repos []Repo, opts ListOptions) []Repo {
	if opts.Archived == nil && opts.Fork == nil {
		return repos
	}
	out := repos[:0]
	for _, r := range repos {
		if opts.Archived != nil && r.IsDisabled != *opts.Archived {
			continue
		}
		if opts.Fork != nil && r.IsFork != *opts.Fork {
			continue
		}
		out = append(out, r)
	}
	return out
}

// isNotFound checks if an `az` call failed with a 404, which is what `az`
// says of an org that doesn't exist, or TF200016, which it says of a project.
func isNotFound(err error) bool {
	if err == nil {
		return false
	}

	// Only what the CLI printed says what went wrong. The call itself
	// holds the name of the source, and a name such as `team404` is not a
	// status.
	msg := err.Error()
	var cliErr *cliError
	if errors.As(err, &cliErr) {
		msg = cliErr.output
	}
	msg = strings.ToLower(msg)

	return strings.Contains(msg, "404") ||
		strings.Contains(msg, "not found") ||
		strings.Contains(msg, "does not exist") ||
		strings.Contains(msg, "tf200016")
}

// cliError is a failed call of the `az` CLI: what was called, and what it
// printed on stderr.
type cliError struct {
	args   []string
	output string
}

func (e *cliError) Error() string {
	return fmt.Sprintf("az %s: %s", strings.Join(e.args, " "), e.output)
}

// GetRepo fetches a single repo of a project of an organization.
func GetRepo(ctx context.Context, org, project, repo string, run Runner) (Repo, error) {
	if run == nil {
		run = DefaultRunner
	}
	if !validOrgName(org) || !validSegmentName(project) || !validSegmentName(repo) {
		return Repo{}, fmt.Errorf("ado: %s/%s/%s is not a repository: it takes <org>/<project>/<repo>", org, project, repo)
	}

	out, err := run(ctx,
		"devops", "invoke",
		"--area", "git",
		"--resource", "repositories",
		"--org", "https://dev.azure.com/"+org,
		"--route-parameters", "project="+project, "repositoryId="+repo,
		"--api-version", "7.1", "--only-show-errors", "-o", "json", "--detect", "false",
	)
	if err != nil {
		return Repo{}, err
	}
	var r Repo
	if err := json.Unmarshal(out, &r); err != nil {
		return Repo{}, fmt.Errorf("ado: decode response: %w", err)
	}
	return r, nil
}

// validOrgName reports whether name is an organization, which has letters,
// digits, - and _ alone: it is put in the host path of a request.
func validOrgName(name string) bool {
	if name == "" || len(name) > 50 || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		alnum := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !alnum && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// validSegmentName reports whether name is a project or a repository, as
// Azure DevOps names them: up to 64 characters, also of other alphabets and
// with spaces, and none of /\?#%:*"<>|;${},+=[] nor a control character. It
// doesn't start with - . or _, or with a space, and doesn't end with . or a
// space. It is put in a route parameter of a request.
func validSegmentName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.Contains(name, "..") {
		return false
	}
	if strings.ContainsAny(name[:1], "-._ ") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || strings.ContainsRune(`/\?#%:*"<>|;${},+=[]`, r) {
			return false
		}
	}
	return true
}

// IsNotFound reports whether a call failed with a 404: the repo doesn't exist,
// or the account can't see it.
func IsNotFound(err error) bool { return isNotFound(err) }
