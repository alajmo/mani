// Package gitlab fetches repository metadata from GitLab by shelling out to
// `glab`, the GitLab CLI (https://gitlab.com/gitlab-org/cli). Mirrors
// core/provider/github in shape; no HTTP client or auth handling on our side —
// `glab` already knows the hosts the user is logged in to.
//
// Works against gitlab.com and self-managed instances: the host is the one
// that glab is set to (see Host).
package gitlab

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

// Repo mirrors the subset of GitLab's project object we care about. GitLab
// calls repositories projects, and their topics were once tag_list.
type Repo struct {
	Name              string          `json:"name"` // the display name, which may have spaces
	Path              string          `json:"path"` // the name in its URL
	PathWithNamespace string          `json:"path_with_namespace"`
	SSHURL            string          `json:"ssh_url_to_repo"`
	CloneURL          string          `json:"http_url_to_repo"`
	Description       string          `json:"description"`
	DefaultBranch     string          `json:"default_branch"`
	Visibility        string          `json:"visibility"` // public, internal or private
	Archived          bool            `json:"archived"`
	ForkedFrom        json.RawMessage `json:"forked_from_project"`
	Topics            []string        `json:"topics"`
	TagList           []string        `json:"tag_list"`
}

// Fork reports whether the repo is a fork. GitLab has no flag for it: a fork
// has the project that it is forked from. GitLab leaves that out when the
// account can't see that project (a private one of another group, or one that
// is deleted): such a fork is not known to be one. Only a request for each
// repo could tell, which a listing doesn't make.
func (r Repo) Fork() bool {
	return len(r.ForkedFrom) > 0 && string(r.ForkedFrom) != "null"
}

// RepoTopics returns the topics of the repo: its topics, or its tag_list on an
// instance older than GitLab 14, which has no topics.
func (r Repo) RepoTopics() []string {
	if len(r.Topics) > 0 {
		return r.Topics
	}
	return r.TagList
}

// URL returns the URL of the repo for a protocol: the clone URL for "https",
// and the ssh URL otherwise.
func (r Repo) URL(protocol string) string {
	if protocol == "https" {
		return r.CloneURL
	}
	return r.SSHURL
}

// PathIn returns the path of the repo within the namespace owner: the path of
// a repo of a subgroup has the subgroup in it (backend/api, for the repo api
// of the subgroup acme/backend of acme). It is the path of the repo when it
// isn't in owner.
func (r Repo) PathIn(owner string) string {
	full := r.PathWithNamespace
	prefix := owner + "/"
	if len(full) > len(prefix) && strings.EqualFold(full[:len(prefix)], prefix) {
		return full[len(prefix):]
	}
	if r.Path != "" {
		return r.Path
	}
	return r.Name
}

// Host returns the host that glab lists from: the one of GITLAB_HOST
// (GITLAB_URI, GL_HOST), which glab reads in that order, else the host of its
// config, else gitlab.com.
//
// glab itself takes the host of the git remote of the directory that it runs
// in, which is not the host of a source: the host is passed to every call.
func Host(ctx context.Context, run Runner) string {
	for _, name := range []string{"GITLAB_HOST", "GITLAB_URI", "GL_HOST"} {
		if host := hostOf(os.Getenv(name)); host != "" {
			return host
		}
	}
	if run == nil {
		run = DefaultRunner
	}
	if out, err := run(ctx, "config", "get", "host", "--global"); err == nil {
		if host := hostOf(string(out)); host != "" {
			return host
		}
	}
	return "gitlab.com"
}

// hostOf returns a host as glab is given it: the host, with its port and the
// path that an instance is served under, without a scheme, a user, a query and
// a trailing slash: gitlab.example.com for https://user@gitlab.example.com/.
// glab talks https to a host, unless its config has api_protocol: http for it.
// A value that isn't a URL is returned as it is, for the source to refuse.
func hostOf(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	raw := value
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.TrimRight(value, "/")
	}
	return strings.TrimRight(u.Host+u.Path, "/")
}

// GitProtocol returns the protocol that glab clones the repos of host with:
// the git_protocol of the host, else the one of glab. glab prints nothing for
// one that isn't set, and clones with ssh then. http is taken for https: the
// http URL that GitLab gives a repo has the scheme of the instance, http or
// https.
func GitProtocol(ctx context.Context, host string, run Runner) (string, error) {
	if run == nil {
		run = DefaultRunner
	}
	args := []string{"config", "get", "git_protocol", "--host", host}
	out, err := run(ctx, args...)
	if err != nil {
		return "", err
	}
	protocol := strings.TrimSpace(string(out))
	switch protocol {
	case "":
		return "ssh", nil
	case "http":
		return "https", nil
	}
	if protocol != "ssh" && protocol != "https" {
		return "", fmt.Errorf("glab %s: %q is not ssh, https or http", strings.Join(args, " "), protocol)
	}
	return protocol, nil
}

// Hint tells ListAll whether the name refers to a group, a user, or (default)
// something to auto-detect.
type Hint string

const (
	HintAuto  Hint = ""
	HintGroup Hint = "org"
	HintUser  Hint = "user"
)

type ListOptions struct {
	// Name is a user, a group, or a subgroup (acme/backend)
	Name string
	Hint Hint

	// Host is the host that is listed from (see Host)
	Host string

	Limit    int
	Archived *bool
	Fork     *bool

	// Excludes reports whether the source leaves a repo out, by its path
	// within Name (PathIn) and its topics: those don't count towards Limit
	Excludes func(name string, topics []string) bool
}

type MapOptions struct {
	// Owner is the user or group that is listed: a project is named after
	// its path within it (PathIn)
	Owner string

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

// Runner shells out to `glab`. Tests inject a fake.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// DefaultRunner invokes the real `glab` binary.
func DefaultRunner(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "glab", args...)
	cmd.Env = glabEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return nil, &cliError{args: args, output: strings.TrimSpace(string(exitErr.Stderr))}
		}
		return nil, fmt.Errorf("glab %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// glabEnv returns the environment that `glab` is run in: the given one,
// without the variables that make it colour its output, and with NO_COLOR. In
// colour it pretty-prints the JSON that is read from it here.
func glabEnv(environ []string) []string {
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

// CheckGlabAvailable returns nil if `glab` is on PATH, else a friendly error.
func CheckGlabAvailable() error {
	if _, err := exec.LookPath("glab"); err != nil {
		return fmt.Errorf("`glab` CLI is required for GitLab sources but was not found on PATH.\nInstall it from https://gitlab.com/gitlab-org/cli and run `glab auth login`")
	}
	return nil
}

// perPage is the most repos that GitLab returns on a page.
const perPage = 100

// ListAll fetches the repos of opts.Name. With the default Hint (auto), it
// tries the group first and falls back to the user on 404. Explicit hints skip
// the probe. A name with a / is a subgroup, and never a user.
//
// The repos of a group are those of its subgroups as well, and not those that
// other groups share with it.
//
// It also reports whether the listing is partial: whether it may leave out
// repos that exist. Only the repos of the authenticated user are listed in
// full. Of another user only those that the account can see are, and of a
// group those that it can see: none of the private ones for someone who
// isn't a member. A repo that is missing from a partial listing can't be taken
// for gone.
func ListAll(ctx context.Context, opts ListOptions, run Runner) ([]Repo, bool, error) {
	if opts.Name == "" {
		return nil, false, errors.New("gitlab: source name is required")
	}
	if run == nil {
		run = DefaultRunner
	}
	if opts.Host != "" {
		run = withHost(run, opts.Host)
	}

	var repos []Repo
	var err error
	partial := true // of a group, unless it turns out to be the account itself

	switch opts.Hint {
	case HintGroup:
		repos, err = fetchGroupRepos(ctx, opts.Name, run)
		if err != nil && isNotFound(err) {
			err = groupNotFound(opts, err)
		}
	case HintUser:
		repos, partial, err = fetchUserRepos(ctx, opts.Name, run)
		if err != nil && isNotFound(err) {
			err = fmt.Errorf("%s is not a user that the account that glab is logged in as can see on %s (%w)", opts.Name, hostOrDefault(opts.Host), err)
		}
	default:
		repos, err = fetchGroupRepos(ctx, opts.Name, run)
		// A subgroup is never a user
		if err != nil && isNotFound(err) && strings.Contains(opts.Name, "/") {
			err = groupNotFound(opts, err)
		}
		if err != nil && isNotFound(err) && !strings.Contains(opts.Name, "/") {
			groupErr := err
			repos, partial, err = fetchUserRepos(ctx, opts.Name, run)
			// Neither: GitLab says the same of a group that the account
			// can't see
			if err != nil && isNotFound(err) {
				err = fmt.Errorf("%s is neither a group nor a user that the account that glab is logged in as can see on %s (%w; %w)", opts.Name, hostOrDefault(opts.Host), groupErr, err)
			}
		}
	}
	if err != nil {
		return nil, false, err
	}

	listed := repos
	repos = ownedBy(repos, opts.Name)
	// GitLab answers on the old path of a group that is renamed or moved,
	// with the repos at their new one: none would be of the source
	if len(listed) > 0 && len(repos) == 0 {
		return nil, false, fmt.Errorf("none of the repositories that GitLab lists for %s are in %s, as %s is: the group may be renamed or moved. Use its current path in the source", opts.Name, opts.Name, listed[0].PathWithNamespace)
	}
	repos = filter(repos, opts)
	return truncate(repos, opts.Name, opts.Limit, opts.Excludes), partial, nil
}

// withHost returns run, with the `glab api` requests made to host.
func withHost(run Runner, host string) Runner {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "api" {
			args = append([]string{"api", "--hostname", host}, args[1:]...)
		}
		return run(ctx, args...)
	}
}

func fetchGroupRepos(ctx context.Context, name string, run Runner) ([]Repo, error) {
	ref, err := groupRef(ctx, name, run)
	if err != nil {
		return nil, err
	}
	return fetchAllPages(ctx, fmt.Sprintf("groups/%s/projects?include_subgroups=true&with_shared=false", ref), run)
}

func fetchUserRepos(ctx context.Context, name string, run Runner) ([]Repo, bool, error) {
	ref, err := userRef(ctx, name, run)
	if err != nil {
		return nil, false, err
	}
	me, _ := authenticatedUser(ctx, run)
	repos, err := fetchAllPages(ctx, fmt.Sprintf("users/%s/projects?", ref), run)
	return repos, me == "" || !strings.EqualFold(me, name), err
}

// groupRef returns how a group is named in the path of an API request: its
// path, escaped. GitLab takes a path of digits alone (2048) there for the ID of
// a group: the ID of the group of that path is looked up, by its exact path.
func groupRef(ctx context.Context, name string, run Runner) (string, error) {
	if !allDigits(name) {
		return url.PathEscape(name), nil
	}
	out, err := run(ctx, "api", "graphql", "-f", fmt.Sprintf(`query=query { group(fullPath: %q) { id } }`, name))
	if err != nil {
		return "", err
	}
	var resp struct {
		Data struct {
			Group *struct {
				ID string `json:"id"`
			} `json:"group"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return "", fmt.Errorf("gitlab: decode response: %w", err)
	}
	// A query that fails has no group either, and is not a group that isn't
	// there
	if len(resp.Errors) > 0 {
		var messages []string
		for _, e := range resp.Errors {
			messages = append(messages, e.Message)
		}
		return "", fmt.Errorf("gitlab: looking up the group %s failed: %s", name, strings.Join(messages, "; "))
	}
	if resp.Data.Group == nil {
		return "", &notFoundError{kind: "group", name: name}
	}
	// gid://gitlab/Group/28397
	id := resp.Data.Group.ID[strings.LastIndex(resp.Data.Group.ID, "/")+1:]
	if !allDigits(id) {
		return "", fmt.Errorf("gitlab: the group %s has the ID %q, which is not a number", name, resp.Data.Group.ID)
	}
	return id, nil
}

// userRef returns how a user is named in the path of an API request, as
// groupRef does for a group: the ID of a user whose name is digits alone.
func userRef(ctx context.Context, name string, run Runner) (string, error) {
	if !allDigits(name) {
		return url.PathEscape(name), nil
	}
	out, err := run(ctx, "api", "users?username="+name)
	if err != nil {
		return "", err
	}
	var users []struct {
		ID       int    `json:"id"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(out, &users); err != nil {
		return "", fmt.Errorf("gitlab: decode response: %w", err)
	}
	for _, u := range users {
		if strings.EqualFold(u.Username, name) {
			return fmt.Sprint(u.ID), nil
		}
	}
	return "", &notFoundError{kind: "user", name: name}
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// notFoundError is a group or a user that a lookup doesn't find.
type notFoundError struct {
	kind, name string
}

func (e *notFoundError) Error() string {
	return fmt.Sprintf("there is no %s %s", e.kind, e.name)
}

// authenticatedUser returns the username that `glab` is logged in as. An
// unauthenticated or misconfigured `glab` is handled by the listing itself.
func authenticatedUser(ctx context.Context, run Runner) (string, error) {
	out, err := run(ctx, "api", "user")
	if err != nil {
		return "", err
	}
	var u struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(out, &u); err != nil {
		return "", err
	}
	return u.Username, nil
}

// fetchAllPages fetches the pages of a listing, in the order that the repos
// were created in, until a page adds no repo. The pages are fetched one by one,
// and not with `glab api --paginate`, which writes them one after the other.
func fetchAllPages(ctx context.Context, basePath string, run Runner) ([]Repo, error) {
	sep := "&"
	if strings.HasSuffix(basePath, "?") {
		sep = ""
	}
	var all []Repo
	seen := make(map[string]bool)
	for page := 1; ; page++ {
		path := fmt.Sprintf("%s%sorder_by=id&sort=asc&per_page=%d&page=%d", basePath, sep, perPage, page)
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
		if added == 0 || len(repos) < perPage {
			break
		}
	}
	return all, nil
}

// repoKey is a stable identity for de-duplicating a repo across pages.
func repoKey(r Repo) string {
	switch {
	case r.PathWithNamespace != "":
		return r.PathWithNamespace
	case r.SSHURL != "":
		return r.SSHURL
	default:
		return r.Path
	}
}

func fetchOnce(ctx context.Context, path string, run Runner) ([]Repo, error) {
	out, err := run(ctx, "api", path)
	if err != nil {
		return nil, err
	}
	var repos []Repo
	if err := json.Unmarshal(out, &repos); err != nil {
		return nil, fmt.Errorf("gitlab: decode response: %w", err)
	}
	return repos, nil
}

// ownedBy keeps the repos in the namespace owner, or in one of its subgroups.
// A repo without a path with its namespace is kept, as where it is isn't known.
func ownedBy(repos []Repo, owner string) []Repo {
	prefix := strings.ToLower(owner) + "/"
	out := repos[:0]
	for _, r := range repos {
		if r.PathWithNamespace != "" && !strings.HasPrefix(strings.ToLower(r.PathWithNamespace), prefix) {
			continue
		}
		out = append(out, r)
	}
	return out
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
		if opts.Fork != nil && r.Fork() != *opts.Fork {
			continue
		}
		out = append(out, r)
	}
	return out
}

// truncate keeps the repos up to the limit. The repos that excludes leaves out
// don't count towards it: they are kept, before the last repo that counts, so
// that what they are is known.
func truncate(repos []Repo, owner string, limit int, excludes func(name string, topics []string) bool) []Repo {
	if limit <= 0 {
		return repos
	}
	counted := 0
	for i, r := range repos {
		if excludes != nil && excludes(r.PathIn(owner), r.RepoTopics()) {
			continue
		}
		counted++
		if counted == limit {
			return repos[:i+1]
		}
	}
	return repos
}

// groupNotFound is the error of a group that GitLab doesn't find: GitLab says
// the same of one that the account can't see.
func groupNotFound(opts ListOptions, err error) error {
	return fmt.Errorf("%s is not a group that the account that glab is logged in as can see on %s (%w)", opts.Name, hostOrDefault(opts.Host), err)
}

// hostOrDefault returns host, or what glab lists from without one.
func hostOrDefault(host string) string {
	if host == "" {
		return "the host that glab is set to"
	}
	return host
}

// isNotFound reports whether a `glab api` call failed with a 404. glab writes
// the message of GitLab on stderr: `glab: 404 Group Not Found (HTTP 404)`, or
// `glab: HTTP 404` when it has none.
func isNotFound(err error) bool {
	if err == nil {
		return false
	}

	var nf *notFoundError
	if errors.As(err, &nf) {
		return true
	}

	// Only what the CLI printed says what went wrong. The call itself holds
	// the name of the source, and a name such as `team404` is not a status.
	msg := err.Error()
	var cliErr *cliError
	if errors.As(err, &cliErr) {
		msg = cliErr.output
	}
	return strings.Contains(strings.ToLower(msg), "(http 404)") || strings.HasSuffix(strings.ToLower(msg), "http 404")
}

// cliError is a failed call of the `glab` CLI: what was called, and what it
// printed on stderr.
type cliError struct {
	args   []string
	output string
}

func (e *cliError) Error() string {
	return fmt.Sprintf("glab %s: %s", strings.Join(e.args, " "), e.output)
}

// GetRepo fetches a single repo, by its path with its namespace
// (group/subgroup/name), from host, or from the host that glab is set to when
// it is empty.
func GetRepo(ctx context.Context, host, fullPath string, run Runner) (Repo, error) {
	segments := strings.Split(fullPath, "/")
	if len(segments) < 2 {
		return Repo{}, fmt.Errorf("gitlab: %q is not a repository: it takes <group>/<name>, with the subgroups between", fullPath)
	}
	for _, s := range segments {
		if !validPathSegment(s) {
			return Repo{}, fmt.Errorf("gitlab: %q is not a repository: %q is not a name of a group or a repository", fullPath, s)
		}
	}
	if run == nil {
		run = DefaultRunner
	}
	if host == "" {
		host = Host(ctx, run)
	}
	run = withHost(run, host)

	out, err := run(ctx, "api", "projects/"+url.PathEscape(fullPath))
	if err != nil {
		return Repo{}, err
	}
	var repo Repo
	if err := json.Unmarshal(out, &repo); err != nil {
		return Repo{}, fmt.Errorf("gitlab: decode response: %w", err)
	}
	return repo, nil
}

func validPathSegment(s string) bool {
	if s == "" || s == "." || s == ".." || strings.HasPrefix(s, "-") {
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
