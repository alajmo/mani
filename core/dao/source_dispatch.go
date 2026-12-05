package dao

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/alajmo/mani/core/provider/gitea"
	"github.com/alajmo/mani/core/provider/github"
	"github.com/alajmo/mani/core/provider/gitlab"
	"github.com/alajmo/mani/core/sources"
)

// CheckProviderCLI returns an error if the provider's required CLI is
// not installed. Called before any fetch so the user gets a clean
// message instead of an exec failure.
func CheckProviderCLI(s sources.Source) error {
	switch s.Provider() {
	case "github":
		return github.CheckGhAvailable()
	case "gitea":
		return gitea.CheckGtAvailable()
	case "gitlab":
		return gitlab.CheckGlabAvailable()
	}
	return fmt.Errorf("source %q has no recognized provider", s.Source)
}

// sourceRepos is what a source lists.
type sourceRepos struct {
	Projects []Project

	// Partial is set when the listing may leave out repos that exist: the
	// private repos of a user that isn't the one logged in to the provider's
	// CLI. A repo that is missing from it can't be taken for gone.
	Partial bool

	// Paths holds the path that an instance is served under, by host, when it
	// is not at the root of its host (https://host/gitea)
	Paths map[string]string

	// SSHHosts holds the host of an instance (of its https URLs), by the host
	// that it is reached on over ssh, when that is another one
	// (git@ssh.gitea.example.com)
	SSHHosts map[string]string

	// Host is the host that a GitLab, Gitea or Forgejo source is listed
	// from: its `host`, else the one that the CLI is set to. For Gitea it is
	// the host of the instance of the repos that are listed, with its port
	// and the path that it is served under, and empty when none are.
	Host string

	// Protocol is the one of the URLs of the projects, ssh or https: the
	// `protocol` of the source, else the one of the provider's CLI. It is
	// empty when nothing is listed and the source has no `protocol`.
	Protocol string

	// Excluded holds the listed repos that the `exclude:` block of the source
	// leaves out. They exist upstream, and are never added.
	//
	// The keys of these repos are made when they are looked up (leftOut): the
	// path that an instance is served under, which a key leaves out, may only
	// be known after the listing (Paths).
	Excluded []Project

	// Archived and Forks hold the listed repos that are archived, and that are
	// forks. Whether the source leaves them out depends on its `archived` and
	// `fork` switches, which a complete listing doesn't have.
	Archived []Project
	Forks    []Project
}

// add appends a repo to the listing, with what is known of it: whether it is
// archived or a fork, and its topics (also when the source doesn't write them
// as tags), which its `exclude:` block may leave it out by. The project is
// named after the path of the repo within the source, which its `exclude:`
// block leaves it out by as well.
func (l *sourceRepos) add(s sources.Source, p Project, archived, fork bool, topics []string) {
	l.Projects = append(l.Projects, p)

	if s.Excludes(p.Name, topics) {
		l.Excluded = append(l.Excluded, p)
	}
	if archived {
		l.Archived = append(l.Archived, p)
	}
	if fork {
		l.Forks = append(l.Forks, p)
	}
}

// addSSHHost records the host that an instance is reached on over ssh, from
// the URLs of one of its repos, when it isn't the host of the instance.
func (l *sourceRepos) addSSHHost(sshURL, cloneURL string) {
	sshHost, _, okSSH := parseGitURL(sshURL)
	webHost, _, okWeb := parseGitURL(cloneURL)
	if !okSSH || !okWeb || sshHost == webHost {
		return
	}
	if l.SSHHosts == nil {
		l.SSHHosts = map[string]string{}
	}
	l.SSHHosts[sshHost] = webHost
}

// leftOut returns the keys of the listed repos that the source s leaves out:
// those that it excludes, the archived repos unless it includes them, and the
// forks if it doesn't include them. They exist upstream, and are never added.
func (l sourceRepos) leftOut(s sources.Source) map[string]bool {
	out := map[string]bool{}
	for _, p := range l.Excluded {
		out[projectKey(p)] = true
	}
	if !s.IncludesArchived() {
		for _, p := range l.Archived {
			out[projectKey(p)] = true
		}
	}
	if !s.IncludesForks() {
		for _, p := range l.Forks {
			out[projectKey(p)] = true
		}
	}
	return out
}

// fetchListing fetches all repos of a source and maps them into Projects. It is
// the single dispatch point, so that InitMani and RefreshMani don't switch on
// the provider themselves.
func fetchListing(ctx context.Context, s sources.Source) (sourceRepos, error) {
	switch s.Provider() {
	case "github":
		repos, partial, err := github.ListAll(ctx, s.ToGitHubListOptions(), nil)
		if err != nil {
			return sourceRepos{}, err
		}
		mapOpts := s.ToGitHubMapOptions()
		// The protocol that gh is set to for the host of the repos
		if mapOpts.Protocol == "" && len(repos) > 0 {
			host, _, ok := parseGitURL(repos[0].CloneURL)
			if !ok {
				host, _, _ = parseGitURL(repos[0].SSHURL)
			}
			if mapOpts.Protocol, err = github.GitProtocol(ctx, host, nil); err != nil {
				return sourceRepos{}, protocolError(err)
			}
		}
		listed := sourceRepos{Projects: make([]Project, 0, len(repos)), Partial: partial, Protocol: mapOpts.Protocol}
		for _, r := range repos {
			listed.addSSHHost(r.SSHURL, r.CloneURL)
			p := applySourcePath(s, ProjectFromGitHubRepo(r, mapOpts))
			listed.add(s, p, r.Archived, r.Fork, r.Topics)
		}
		return listed, nil

	case "gitea":
		repos, partial, err := gitea.ListAll(ctx, s.ToGiteaListOptions(), nil)
		if err != nil {
			return sourceRepos{}, err
		}
		mapOpts := s.ToGiteaMapOptions()
		// The protocol that gt is set to for the instance that is listed
		if mapOpts.Protocol == "" && len(repos) > 0 {
			if mapOpts.Protocol, err = gitea.GitProtocol(ctx, s.Host(), nil); err != nil {
				return sourceRepos{}, protocolError(err)
			}
		}
		listed := sourceRepos{Projects: make([]Project, 0, len(repos)), Partial: partial, Protocol: mapOpts.Protocol}
		for _, r := range repos {
			if host, path := instancePathOf(r.CloneURL, r.FullName); path != "" {
				if listed.Paths == nil {
					listed.Paths = map[string]string{}
				}
				listed.Paths[host] = path
			}
			listed.addSSHHost(r.SSHURL, r.CloneURL)
			p := applySourcePath(s, ProjectFromGiteaRepo(r, mapOpts))
			listed.add(s, p, r.Archived, r.Fork, r.Topics)
		}
		listed.Host = s.Host()
		if listed.Host == "" && len(repos) > 0 {
			listed.Host = instanceOf(repos[0].CloneURL, repos[0].FullName)
		}
		return listed, nil

	case "gitlab":
		listOpts := s.ToGitLabListOptions()
		if listOpts.Host == "" {
			listOpts.Host = gitlab.Host(ctx, nil)
		}
		repos, partial, err := gitlab.ListAll(ctx, listOpts, nil)
		if err != nil {
			return sourceRepos{}, err
		}
		mapOpts := s.ToGitLabMapOptions()
		// The protocol that glab is set to for the host that is listed
		if mapOpts.Protocol == "" && len(repos) > 0 {
			if mapOpts.Protocol, err = gitlab.GitProtocol(ctx, listOpts.Host, nil); err != nil {
				return sourceRepos{}, protocolError(err)
			}
		}
		listed := sourceRepos{Projects: make([]Project, 0, len(repos)), Partial: partial, Host: listOpts.Host, Protocol: mapOpts.Protocol}
		for _, r := range repos {
			// A self-managed instance may be served under a path
			// (https://host/gitlab)
			if host, path := instancePathOf(r.CloneURL, r.PathWithNamespace); path != "" {
				if listed.Paths == nil {
					listed.Paths = map[string]string{}
				}
				listed.Paths[host] = path
			}
			listed.addSSHHost(r.SSHURL, r.CloneURL)
			p := applySourcePath(s, ProjectFromGitLabRepo(r, mapOpts))
			listed.add(s, p, r.Archived, r.Fork(), r.RepoTopics())
		}
		return listed, nil
	}
	return sourceRepos{}, fmt.Errorf("source %q has no recognized provider", s.Source)
}

// instanceOf returns the instance of a repository, as gt is given it: the host
// of its clone URL, with its port, and the path that the instance is served
// under (git.example.com/gitea). It is empty for a URL that isn't one.
func instanceOf(cloneURL, fullName string) string {
	u, err := url.Parse(cloneURL)
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Host)
	if _, path := instancePathOf(cloneURL, fullName); path != "" {
		host += "/" + path
	}
	return host
}

// protocolError says how to do without the protocol of the provider's CLI,
// when it can't be read.
func protocolError(err error) error {
	return fmt.Errorf("reading the protocol that the CLI clones with: %w: set `protocol:` on the source (ssh or https), or pass --protocol to mani init", err)
}

// applySourcePath prepends the source's Path to the project's path, when set,
// so all of a source's repos share a common parent directory. The repo name
// stays the project key (and is the path's final segment), so refresh's
// URL-keyed diff and name-based dedup are unaffected — only the emitted path:
// changes. path.Join (not filepath.Join) keeps the config value forward-slashed
// and portable across platforms.
func applySourcePath(s sources.Source, p Project) Project {
	if s.Path != "" {
		// A path in a config has slashes, also one that is written on
		// Windows with backslashes (libs\acme)
		p.Path = path.Join(filepath.ToSlash(s.Path), p.Path)
	}
	return p
}
