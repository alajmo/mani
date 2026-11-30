package dao

import (
	"context"
	"fmt"
	"path"

	"github.com/alajmo/mani/core/provider/gitea"
	"github.com/alajmo/mani/core/provider/github"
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
		return gitea.CheckTeaAvailable()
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

	// Excluded holds the keys of the listed repos that the `exclude:` block of
	// the source leaves out. They exist upstream, and are never added.
	Excluded map[string]bool
}

// exclude records p as left out by the source, when its name or one of tags
// (all the tags of the repo, also those that the source doesn't write) is
// excluded.
func (l *sourceRepos) exclude(s sources.Source, p Project, tags []string) {
	if !s.Excludes(p.Name, tags) {
		return
	}
	if l.Excluded == nil {
		l.Excluded = map[string]bool{}
	}
	l.Excluded[projectKey(p)] = true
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
		listed := sourceRepos{Projects: make([]Project, 0, len(repos)), Partial: partial}
		for _, r := range repos {
			p := applySourcePath(s, ProjectFromGitHubRepo(r, mapOpts))
			listed.Projects = append(listed.Projects, p)
			listed.exclude(s, p, synthesizeGitHubTags(r, false))
		}
		return listed, nil

	case "gitea":
		repos, partial, err := gitea.ListAll(ctx, s.ToGiteaListOptions(), nil)
		if err != nil {
			return sourceRepos{}, err
		}
		mapOpts := s.ToGiteaMapOptions()
		listed := sourceRepos{Projects: make([]Project, 0, len(repos)), Partial: partial}
		for _, r := range repos {
			p := applySourcePath(s, ProjectFromGiteaRepo(r, mapOpts))
			listed.Projects = append(listed.Projects, p)
			listed.exclude(s, p, synthesizeGiteaTags(r, false))
		}
		return listed, nil
	}
	return sourceRepos{}, fmt.Errorf("source %q has no recognized provider", s.Source)
}

// applySourcePath prepends the source's Path to the project's path, when set,
// so all of a source's repos share a common parent directory. The repo name
// stays the project key (and is the path's final segment), so refresh's
// URL-keyed diff and name-based dedup are unaffected — only the emitted path:
// changes. path.Join (not filepath.Join) keeps the config value forward-slashed
// and portable across platforms.
func applySourcePath(s sources.Source, p Project) Project {
	if s.Path != "" {
		p.Path = path.Join(s.Path, p.Path)
	}
	return p
}
