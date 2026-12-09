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
)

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

// URL returns the clone URL for a protocol: the remote URL without its
// userinfo for "https", and the ssh URL otherwise.
func (r Repo) URL(protocol string) string {
	if protocol == "https" {
		return stripUserFromURL(r.RemoteURL)
	}
	return r.SSHURL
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

// GitProtocol returns the protocol that mani clones ADO repos with when none
// is set on the source. ADO has no git_protocol config, so we default to https,
// like gh.
func GitProtocol(ctx context.Context, _ string, run Runner) (string, error) {
	return "https", nil
}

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
	NoTopicTags     bool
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

// CheckAzAvailable returns nil if `az` with the azure-devops extension is on
// PATH, else a friendly error.
func CheckAzAvailable() error {
	if _, err := exec.LookPath("az"); err != nil {
		return fmt.Errorf("`az` CLI with `azure-devops` extension is required for ADO sources but was not found on PATH.\nInstall it from https://docs.microsoft.com/en-us/cli/azure/install-azure-cli\nThen run: az extension add --name azure-devops\nThen run: az devops login --org https://dev.azure.com/<org>")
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

	org, project := splitName(opts.Name)

	var repos []Repo
	var err error

	if project != "" {
		repos, err = fetchRepos(ctx, org, project, run)
	} else {
		repos, err = fetchOrgRepos(ctx, org, run)
	}
	if err != nil {
		return nil, false, err
	}

	repos = filter(repos, opts)
	return truncate(repos, opts.Limit, opts.Excludes), true, nil
}

func splitName(name string) (org, project string) {
	org, project, _ = strings.Cut(name, "/")
	return org, project
}

func fetchOrgRepos(ctx context.Context, org string, run Runner) ([]Repo, error) {
	args := []string{
		"devops", "invoke",
		"--area", "git",
		"--resource", "repositories",
		"--org", "https://dev.azure.com/" + org,
		"--api-version", "7.1",
		"--only-show-errors", "-o", "json", "--detect", "false",
	}
	return fetchReposFromCLI(ctx, args, run)
}

func fetchRepos(ctx context.Context, org, project string, run Runner) ([]Repo, error) {
	args := []string{
		"devops", "invoke",
		"--area", "git",
		"--resource", "repositories",
		"--org", "https://dev.azure.com/" + org,
		"--route-parameters", "project=" + project,
		"--api-version", "7.1",
		"--only-show-errors", "-o", "json", "--detect", "false",
	}
	return fetchReposFromCLI(ctx, args, run)
}

// fetchReposFromCLI runs `az devops invoke` and unmarshals the response,
// which wraps repos in {"count": N, "value": [...]}.
func fetchReposFromCLI(ctx context.Context, args []string, run Runner) ([]Repo, error) {
	out, err := run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Count int    `json:"count"`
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
// says of an org or a project that doesn't exist.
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
