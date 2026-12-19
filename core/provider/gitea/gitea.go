// Package gitea fetches repository metadata from a Gitea instance by
// shelling out to `gt`, the Gitea CLI (https://gitea.com/gitea/cli). Mirrors
// core/provider/github in shape; no HTTP client or auth handling on our side —
// `gt` already knows the instances the user is logged in to. A source of a
// known host (codeberg.org) is listed from that instance, the others from the
// default instance of `gt`.
//
// Works against any Gitea-compatible instance: Gitea, Forgejo, Codeberg, etc.
package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Repo mirrors the subset of Gitea's API repo object we care about.
// Gitea's REST is GitHub-shaped; field names match deliberately.
type Repo struct {
	Name          string   `json:"name"`
	FullName      string   `json:"full_name"`
	SSHURL        string   `json:"ssh_url"`
	CloneURL      string   `json:"clone_url"`
	Description   string   `json:"description"`
	DefaultBranch string   `json:"default_branch"`
	Private       bool     `json:"private"`
	Internal      bool     `json:"internal"` // Gitea has explicit `internal` visibility
	Archived      bool     `json:"archived"`
	Fork          bool     `json:"fork"`
	Topics        []string `json:"topics"`
}

// Visibility returns "private", "public", or "internal" derived from
// Gitea's flags. Gitea has no single `visibility` field like GitHub
// (added in newer versions, but not universally); we derive it.
func (r Repo) Visibility() string {
	switch {
	case r.Internal:
		return "internal"
	case r.Private:
		return "private"
	default:
		return "public"
	}
}

// URL returns the URL of the repo for a protocol: the clone URL for "https",
// and the ssh URL otherwise.
func (r Repo) URL(protocol string) string {
	if protocol == "https" {
		return r.CloneURL
	}
	return r.SSHURL
}

// GitProtocol returns the protocol that gt clones with from the instance of
// host, or from its default instance when host is empty: the git_protocol of
// the instance, else the one of gt, else its default.
func GitProtocol(ctx context.Context, host string, run Runner) (string, error) {
	if run == nil {
		run = DefaultRunner
	}
	args := []string{"config", "get", "git_protocol"}
	if host != "" {
		args = append(args, "--host", hostURL(host))
	}
	out, err := run(ctx, args...)
	if err != nil {
		return "", err
	}
	protocol := strings.TrimSpace(string(out))
	if protocol != "ssh" && protocol != "https" {
		return "", fmt.Errorf("gt %s: %q is not ssh or https", strings.Join(args, " "), protocol)
	}
	return protocol, nil
}

type Hint string

const (
	HintAuto Hint = ""
	HintOrg  Hint = "org"
	HintUser Hint = "user"
)

type ListOptions struct {
	Name string
	Hint Hint

	// Host, when set, is the host of the instance that is listed:
	// codeberg.org for a codeberg source. When empty, the default instance
	// of gt is, which can be any server.
	Host string

	Limit    int
	Archived *bool
	Fork     *bool

	// Excludes reports whether the source leaves a repo out: those don't
	// count towards Limit
	Excludes func(name string, topics []string) bool
}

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

type Runner func(ctx context.Context, args ...string) ([]byte, error)

// DefaultRunner runs `gt`. Its errors are written as JSON, which holds the
// HTTP status of a failed request.
func DefaultRunner(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gt", args...)
	cmd.Env = append(os.Environ(), "GITEA_CLI_ERROR_FORMAT=json")
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return nil, newCLIError(args, exitErr.Stderr)
		}
		return nil, fmt.Errorf("gt %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

func CheckGtAvailable() error {
	if _, err := exec.LookPath("gt"); err != nil {
		return fmt.Errorf("`gt` CLI is required for Gitea, Forgejo and Codeberg sources but was not found on PATH.\nInstall it from https://gitea.com/gitea/cli and run `gt auth login --host <instance URL>`")
	}
	return nil
}

// pageSize is per-page when we paginate manually. Gitea's API caps this
// at 50 by default (configurable per instance, but 50 is the safe ceiling).
const pageSize = 50

// ListAll fetches repos for opts.Name. With Hint=auto (default), tries
// /orgs/<name>/repos first and falls back on 404. Explicit hints skip
// the probe.
//
// It also reports whether the listing is partial: whether it may leave out
// repos that exist. Only the repos that the authenticated account owns are
// listed in full. Of another user only the public ones are, and of an
// organization those that the account can see: none of the private ones for
// someone who isn't a member, or whose token isn't authorized for it. A repo
// that is missing from a partial listing can't be taken for gone.
func ListAll(ctx context.Context, opts ListOptions, run Runner) ([]Repo, bool, error) {
	if opts.Name == "" {
		return nil, false, errors.New("gitea: source name is required")
	}
	if run == nil {
		run = DefaultRunner
	}

	// A source of a host is listed from the instance of that host, and not
	// from the default instance, which may be another server
	if opts.Host != "" {
		run = withHost(run, opts.Host)
	}

	var repos []Repo
	var err error
	partial := true // of an organization, unless it turns out to be the account itself

	switch opts.Hint {
	case HintOrg:
		repos, err = fetchAllPages(ctx, fmt.Sprintf("/orgs/%s/repos", opts.Name), run)
	case HintUser:
		repos, partial, err = fetchUserRepos(ctx, opts.Name, run)
	default:
		repos, err = fetchAllPages(ctx, fmt.Sprintf("/orgs/%s/repos", opts.Name), run)
		if err != nil && isNotFound(err) {
			repos, partial, err = fetchUserRepos(ctx, opts.Name, run)
		}
	}
	if err != nil {
		return nil, false, err
	}

	repos = ownedBy(repos, opts.Name)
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

// hostURL returns the URL of the instance of a host: https, unless the host
// has a scheme of its own (http://gitea.lan:3000), as an instance that isn't
// served over TLS has.
func hostURL(host string) string {
	if strings.Contains(host, "://") {
		return host
	}
	return "https://" + host
}

// withHost returns run, with the `gt api` requests made to the instance of a
// host. gt uses the account that it has for that instance.
func withHost(run Runner, host string) Runner {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "api" {
			args = append([]string{"api", "--host", hostURL(host)}, args[1:]...)
		}
		return run(ctx, args...)
	}
}

// ownedBy keeps the repos that owner owns. The endpoint for the authenticated
// user (/user/repos) also returns the repos of others that the user has access
// to, as a collaborator or through an organization, and those are not repos of
// the source. A repo without a full name is kept, as its owner isn't known.
func ownedBy(repos []Repo, owner string) []Repo {
	out := repos[:0]
	for _, r := range repos {
		repoOwner, _, found := strings.Cut(r.FullName, "/")
		if found && !strings.EqualFold(repoOwner, owner) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func fetchUserRepos(ctx context.Context, name string, run Runner) ([]Repo, bool, error) {
	me, _ := authenticatedUser(ctx, run)
	if me != "" && strings.EqualFold(me, name) {
		repos, err := fetchAllPages(ctx, "/user/repos", run)
		return repos, false, err
	}
	// Only the public repos of another user are listed
	repos, err := fetchAllPages(ctx, fmt.Sprintf("/users/%s/repos", name), run)
	return repos, true, err
}

func authenticatedUser(ctx context.Context, run Runner) (string, error) {
	out, err := run(ctx, "api", "user")
	if err != nil {
		return "", err
	}
	var u struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal(out, &u); err != nil {
		return "", err
	}
	return u.Login, nil
}

// fetchAllPages manually paginates Gitea's `page`/`limit` query params,
// accumulating repos until a page contributes no new ones. `gt api --paginate`
// follows the links of the pages, and is not used: the pages are counted here,
// so that an instance that caps them, or ignores `page`, is handled.
//
// We deliberately do NOT stop at "fewer items than the requested limit": an
// instance whose MAX_RESPONSE_ITEMS is configured below pageSize caps every
// page below our ask, so a full page already looks short and the old check
// dropped every repo past the first page. Instead we stop when the server stops
// handing us new repos — which also guarantees termination against an instance
// that ignores the `page` parameter and keeps returning the same page (the old
// check happened to stop there only because that page was short). Repos are
// keyed by full name (falling back to SSH URL, then name); these are unique
// within a single listing, so de-duping never discards a distinct repo.
func fetchAllPages(ctx context.Context, basePath string, run Runner) ([]Repo, error) {
	var all []Repo
	seen := make(map[string]bool)
	for page := 1; ; page++ {
		path := fmt.Sprintf("%s?page=%d&limit=%d", basePath, page, pageSize)
		repos, err := fetchOnce(ctx, path, run)
		if err != nil {
			return nil, err
		}
		added := 0
		for _, r := range repos {
			key := repoKey(r)
			if seen[key] {
				continue
			}
			seen[key] = true
			all = append(all, r)
			added++
		}
		if added == 0 {
			break
		}
	}
	return all, nil
}

// repoKey is a stable identity for de-duplicating a repo across pages.
func repoKey(r Repo) string {
	switch {
	case r.FullName != "":
		return r.FullName
	case r.SSHURL != "":
		return r.SSHURL
	default:
		return r.Name
	}
}

func fetchOnce(ctx context.Context, path string, run Runner) ([]Repo, error) {
	out, err := run(ctx, "api", path)
	if err != nil {
		return nil, err
	}
	var repos []Repo
	if err := json.Unmarshal(out, &repos); err != nil {
		return nil, fmt.Errorf("gitea: decode response: %w", err)
	}
	return repos, nil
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

func isNotFound(err error) bool {
	if err == nil {
		return false
	}

	// gt says the HTTP status of a request that failed
	var cliErr *cliError
	if errors.As(err, &cliErr) && cliErr.status != 0 {
		return cliErr.status == 404
	}

	// Otherwise only what the CLI printed says what went wrong. The call
	// itself holds the name of the source, and a name such as `team404` is
	// not a status.
	msg := err.Error()
	if cliErr != nil {
		msg = cliErr.output
	}
	msg = strings.ToLower(msg)

	return strings.Contains(msg, "http 404") || strings.Contains(msg, "404 not found") || strings.Contains(msg, "not found")
}

// cliError is a failed call of the `gt` CLI: what was called, what it printed
// on stderr, and the HTTP status of the request, when it says.
type cliError struct {
	args   []string
	output string
	status int
}

func (e *cliError) Error() string {
	return fmt.Sprintf("gt %s: %s", strings.Join(e.args, " "), e.output)
}

// newCLIError reads the error that gt wrote on stderr. With
// GITEA_CLI_ERROR_FORMAT=json it is one line of JSON:
//
//	{"error":{"code":1,"kind":"failure","message":"...","status":404}}
//
// Anything else is taken as the message.
func newCLIError(args []string, stderr []byte) *cliError {
	output := strings.TrimSpace(string(stderr))
	var report struct {
		Error struct {
			Message string `json:"message"`
			Status  int    `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(output), &report) == nil && report.Error.Message != "" {
		return &cliError{args: args, output: report.Error.Message, status: report.Error.Status}
	}
	return &cliError{args: args, output: output}
}

// GetRepo fetches a single repo, by its full name (owner/name), from the
// instance of host, or from the default instance of gt when host is empty.
func GetRepo(ctx context.Context, host, fullName string, run Runner) (Repo, error) {
	if !validRepoPath(fullName) {
		return Repo{}, fmt.Errorf("gitea: %q is not a repository: it takes <owner>/<name>", fullName)
	}
	if run == nil {
		run = DefaultRunner
	}
	if host != "" {
		run = withHost(run, host)
	}

	out, err := run(ctx, "api", "/repos/"+fullName)
	if err != nil {
		return Repo{}, err
	}
	var repo Repo
	if err := json.Unmarshal(out, &repo); err != nil {
		return Repo{}, fmt.Errorf("gitea: decode response: %w", err)
	}
	return repo, nil
}

// validRepoPath reports whether s is <owner>/<name>, made of the characters
// that Gitea allows, as it is put in the path of an API request.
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
