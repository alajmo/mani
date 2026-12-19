// Package github fetches repository metadata from GitHub by shelling out
// to the `gh` CLI. We don't take a Go SDK dependency: `gh` already handles
// auth, pagination, and rate limiting.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

type Repo struct {
	Name          string   `json:"name"`
	SSHURL        string   `json:"ssh_url"`
	CloneURL      string   `json:"clone_url"`
	Description   string   `json:"description"`
	DefaultBranch string   `json:"default_branch"`
	Visibility    string   `json:"visibility"`
	Archived      bool     `json:"archived"`
	Fork          bool     `json:"fork"`
	Topics        []string `json:"topics"`
}

// URL returns the URL of the repo for a protocol: the clone URL for "https",
// and the ssh URL otherwise.
func (r Repo) URL(protocol string) string {
	if protocol == "https" {
		return r.CloneURL
	}
	return r.SSHURL
}

// GitProtocol returns the protocol that gh clones the repos of host with: the
// git_protocol of the host (which `gh auth login` sets), else its default.
func GitProtocol(ctx context.Context, host string, run Runner) (string, error) {
	if run == nil {
		run = DefaultRunner
	}
	out, err := run(ctx, "config", "get", "git_protocol", "-h", host)
	if err != nil {
		return "", err
	}
	protocol := strings.TrimSpace(string(out))
	if protocol != "ssh" && protocol != "https" {
		return "", fmt.Errorf("gh config get git_protocol -h %s: %q is not ssh or https", host, protocol)
	}
	return protocol, nil
}

// Hint tells List whether the name refers to an org, a user, or
// (default) something to auto-detect.
type Hint string

const (
	HintAuto Hint = ""
	HintOrg  Hint = "org"
	HintUser Hint = "user"
)

type ListOptions struct {
	Name     string // org or user
	Hint     Hint   // "" = auto-detect, "org" = skip user probe, "user" = skip org probe
	Limit    int    // 0 means no limit
	Archived *bool  // nil = no filter
	Fork     *bool  // nil = no filter

	// Excludes reports whether the source leaves a repo out: those don't
	// count towards Limit
	Excludes func(name string, topics []string) bool
}

// MapOptions controls how a Repo is rendered into a project entry.
// The mapping itself lives in the dao package (it produces dao.Project,
// which we can't import from here without a cycle).
type MapOptions struct {
	// Protocol is the URL that a project gets: "https" for the clone URL,
	// anything else for the ssh URL.
	Protocol string

	// Each leaves out a kind of tag. The zero value writes all of them.
	NoArchivedTag   bool
	NoForkTag       bool
	NoVisibilityTag bool
	NoTopicTags     bool

	// NoDesc leaves out the description of the repo.
	NoDesc bool
}

// Runner shells out to `gh`. Tests inject a fake.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// DefaultRunner invokes the real `gh` binary.
func DefaultRunner(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Env = ghEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return nil, &cliError{args: args, output: strings.TrimSpace(string(exitErr.Stderr))}
		}
		return nil, fmt.Errorf("gh %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// ghEnv returns the environment that `gh` is run in: the given one, without
// the variables that make `gh` write to a pipe as it does to a terminal. With
// those it colours the JSON that is read from it here, which then can't be
// decoded.
func ghEnv(environ []string) []string {
	env := make([]string, 0, len(environ))
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, "CLICOLOR_FORCE") || strings.EqualFold(name, "GH_FORCE_TTY") {
			continue
		}
		env = append(env, entry)
	}
	return env
}

// CheckGhAvailable returns nil if `gh` is on PATH, else a friendly error.
func CheckGhAvailable() error {
	if _, err := exec.LookPath("gh"); err != nil {
		return fmt.Errorf("`gh` CLI is required for GitHub sources but was not found on PATH.\nInstall it from https://cli.github.com and run `gh auth login`")
	}
	return nil
}

// ListAll fetches repos for opts.Name. With the default Hint (auto), it
// tries the org endpoint first and falls back to a user endpoint on 404.
// Explicit hints skip the probe:
//
//   - HintOrg: only /orgs/<name>/repos.
//   - HintUser: only the user endpoint. If opts.Name matches the
//     currently authenticated `gh` user, we use /user/repos?affiliation=owner
//     (returns private repos too); otherwise /users/<name>/repos (public
//     repos only, by GitHub API design).
//
// It also reports whether the listing is partial: whether it may leave out
// repos that exist. Only the repos that the authenticated account owns are
// listed in full. Of another user only the public ones are, and of an
// organization those that the account can see: none of the private ones for
// someone who isn't a member, or whose token isn't authorized for it. A repo
// that is missing from a partial listing can't be taken for gone.
func ListAll(ctx context.Context, opts ListOptions, run Runner) ([]Repo, bool, error) {
	if opts.Name == "" {
		return nil, false, errors.New("github: source name is required")
	}
	if run == nil {
		run = DefaultRunner
	}

	var repos []Repo
	var err error
	partial := true // of an organization, unless it turns out to be the account itself

	switch opts.Hint {
	case HintOrg:
		repos, err = fetch(ctx, fmt.Sprintf("/orgs/%s/repos?per_page=100", opts.Name), run)
	case HintUser:
		repos, partial, err = fetchUserRepos(ctx, opts.Name, run)
	default: // HintAuto
		repos, err = fetch(ctx, fmt.Sprintf("/orgs/%s/repos?per_page=100", opts.Name), run)
		if err != nil && isNotFound(err) {
			repos, partial, err = fetchUserRepos(ctx, opts.Name, run)
		}
	}
	if err != nil {
		return nil, false, err
	}

	repos = filter(repos, opts)
	return truncate(repos, opts.Limit, opts.Excludes), partial, nil
}

// truncate keeps the repos up to the limit. The repos that excludes leaves out
// don't count towards it: they are kept, before the last repo that counts, so
// that what they are is known.
func truncate(repos []Repo, limit int, excludes func(name string, topics []string) bool) []Repo {
	if limit <= 0 {
		return repos
	}
	counted := 0
	for i, r := range repos {
		if excludes != nil && excludes(r.Name, r.Topics) {
			continue
		}
		counted++
		if counted == limit {
			return repos[:i+1]
		}
	}
	return repos
}

// fetchUserRepos picks the right user endpoint based on whether the name
// matches the auth'd user. Caller uses this whenever we've decided it's
// a user-shaped query (either by hint or by org-fallback).
func fetchUserRepos(ctx context.Context, name string, run Runner) ([]Repo, bool, error) {
	me, _ := authenticatedUser(ctx, run)
	if me != "" && strings.EqualFold(me, name) {
		repos, err := fetch(ctx, "/user/repos?per_page=100&affiliation=owner", run)
		return repos, false, err
	}
	// Only the public repos of another user are listed
	repos, err := fetch(ctx, fmt.Sprintf("/users/%s/repos?per_page=100", name), run)
	return repos, true, err
}

// authenticatedUser returns the login of the user `gh` is currently
// authenticated as. Errors are swallowed (an unauthenticated or
// misconfigured `gh` is handled later by the actual list call).
func authenticatedUser(ctx context.Context, run Runner) (string, error) {
	out, err := run(ctx, "api", "user", "-q", ".login")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func fetch(ctx context.Context, path string, run Runner) ([]Repo, error) {
	out, err := run(ctx, "api", "--paginate", path)
	if err != nil {
		return nil, err
	}
	return decodePages(out)
}

// decodePages decodes the output of `gh api --paginate`: the arrays of repos of
// its pages. gh merges them into one array, but not when it writes in colour,
// nor before it learned to: then the arrays follow each other ([...][...]).
func decodePages(out []byte) ([]Repo, error) {
	var repos []Repo
	dec := json.NewDecoder(bytes.NewReader(out))
	for pages := 0; ; pages++ {
		var page []Repo
		err := dec.Decode(&page)
		// gh writes [] when there are no repos
		if errors.Is(err, io.EOF) && pages > 0 {
			return repos, nil
		}
		if err != nil {
			return nil, fmt.Errorf("github: decode response: %w", err)
		}
		repos = append(repos, page...)
	}
}

func filter(repos []Repo, opts ListOptions) []Repo {
	if opts.Archived == nil && opts.Fork == nil {
		return repos
	}
	out := repos[:0]
	for _, r := range repos {
		if opts.Archived != nil && r.Archived != *opts.Archived {
			continue
		}
		if opts.Fork != nil && r.Fork != *opts.Fork {
			continue
		}
		out = append(out, r)
	}
	return out
}

// isNotFound checks if a `gh api` error came from a 404. `gh` writes the
// HTTP status into stderr, which DefaultRunner has already folded into the
// error message.
func isNotFound(err error) bool {
	if err == nil {
		return false
	}

	// Only what the CLI printed says what went wrong. The call itself holds
	// the name of the source, and a name such as `team404` is not a status.
	msg := err.Error()
	var cliErr *cliError
	if errors.As(err, &cliErr) {
		msg = cliErr.output
	}
	msg = strings.ToLower(msg)

	return strings.Contains(msg, "http 404") || strings.Contains(msg, "404 not found") || strings.Contains(msg, "not found")
}

// cliError is a failed call of the `gh` CLI: what was called, and what it
// printed on stderr.
type cliError struct {
	args   []string
	output string
}

func (e *cliError) Error() string {
	return fmt.Sprintf("gh %s: %s", strings.Join(e.args, " "), e.output)
}

// GetRepo fetches a single repo, by its full name (owner/name), from the host
// that gh is set to, or from host when it is not empty or github.com (a GitHub
// Enterprise server).
func GetRepo(ctx context.Context, host, fullName string, run Runner) (Repo, error) {
	if !validRepoPath(fullName) {
		return Repo{}, fmt.Errorf("github: %q is not a repository: it takes <owner>/<name>", fullName)
	}
	if run == nil {
		run = DefaultRunner
	}

	args := []string{"api"}
	if host != "" && !strings.EqualFold(host, "github.com") {
		args = append(args, "--hostname", host)
	}
	out, err := run(ctx, append(args, "/repos/"+fullName)...)
	if err != nil {
		return Repo{}, err
	}
	var repo Repo
	if err := json.Unmarshal(out, &repo); err != nil {
		return Repo{}, fmt.Errorf("github: decode response: %w", err)
	}
	return repo, nil
}

// validRepoPath reports whether s is <owner>/<name>, made of the characters
// that GitHub allows, as it is put in the path of an API request.
func validRepoPath(s string) bool {
	owner, name, ok := strings.Cut(s, "/")
	return ok && validSegment(owner) && validSegment(name)
}

func validSegment(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	for _, r := range s {
		alnum := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !alnum && !strings.ContainsRune("-_.", r) {
			return false
		}
	}
	return true
}

// IsNotFound reports whether a call failed with a 404: the repo doesn't exist,
// or the account can't see it.
func IsNotFound(err error) bool { return isNotFound(err) }
