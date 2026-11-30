// Package sources owns the `sources:` block written to mani.yaml by
// `mani init --source ...` and consumed by `mani refresh`.
//
// This package deliberately does not import core/dao: dao needs to write
// a `sources:` block on init, so depending on dao here would create a
// cycle. Refresh-time diff logic against []dao.Project lives in the dao
// package (core/dao/refresh.go).
package sources

import (
	"fmt"
	"path"
	"strings"

	"github.com/alajmo/mani/core/provider/gitea"
	"github.com/alajmo/mani/core/provider/github"
	"gopkg.in/yaml.v3"
)

// Source is one entry in the YAML `sources:` list. The `Source` field
// holds the verbatim flag value (`github/my-org`, `codeberg/joe`, etc.)
// so the YAML round-trips back to what the user originally typed.
type Source struct {
	Source string `yaml:"source"`

	// Path, when set, is prepended to every project's path so all of a
	// source's repos land under a common directory (e.g. path "acme" maps
	// repo "alpha" to path "acme/alpha"). Empty means flat (path = name).
	Path string `yaml:"path,omitempty"`

	// Archived and Fork say whether the archived repos and the forks of the
	// source are added. Archived repos are left out unless `archived: true`,
	// forks are added unless `fork: false`: use IncludesForks. A clone of a
	// repo that is left out is not added either.
	Archived bool  `yaml:"archived,omitempty"`
	Fork     *bool `yaml:"fork,omitempty"`

	Limit       int  `yaml:"limit,omitempty"`
	NoTags      bool `yaml:"no_tags,omitempty"`
	NoTopicTags bool `yaml:"no_topic_tags,omitempty"`

	// Exclude says which repositories of the source are never added as
	// projects. A repository that is a project already stays one.
	Exclude Exclude `yaml:"exclude,omitempty"`
}

// Exclude is the `exclude:` block of a source.
type Exclude struct {
	// Repos are names of repositories, or glob patterns that match their
	// names (legacy-*).
	Repos []string `yaml:"repos,omitempty"`

	// Topics are topics of repositories, as GitHub and Gitea call them: a
	// repository with one of them is left out. They are matched also when the
	// source is set to not write tags (no_tags, no_topic_tags). Archived repos
	// and forks are left out with the `archived` and `fork` switches of the
	// source.
	Topics []string `yaml:"topics,omitempty"`
}

// IncludesForks reports whether the forks of the source are added. They are,
// unless the source has `fork: false`.
func (s Source) IncludesForks() bool {
	return s.Fork == nil || *s.Fork
}

// Complete returns the source with nothing filtered out of its listing: its
// archived repos, its forks, and the repos beyond its limit.
func (s Source) Complete() Source {
	s.Archived, s.Fork, s.Limit = true, nil, 0
	return s
}

// Filtered reports whether the listing of the source leaves out repos that
// exist: archived repos or forks, or the repos beyond its limit.
func (s Source) Filtered() bool {
	return !s.Archived || !s.IncludesForks() || s.Limit > 0
}

// UnmarshalYAML reads an `exclude:` block, and says what it takes when it is
// written as something else: a typo there would add the repositories that were
// to be left out.
func (e *Exclude) UnmarshalYAML(n *yaml.Node) error {
	const takes = "it takes `repos` and `topics`, each a list"

	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: exclude is not a mapping: %s", n.Line, takes)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]

		var list *[]string
		switch key.Value {
		case "repos":
			list = &e.Repos
		case "topics":
			list = &e.Topics
		default:
			return fmt.Errorf("line %d: exclude has no `%s`: %s", key.Line, key.Value, takes)
		}
		if err := value.Decode(list); err != nil {
			return fmt.Errorf("line %d: exclude.%s is not a list of strings", value.Line, key.Value)
		}
	}
	return nil
}

// Empty reports whether nothing is excluded.
func (e Exclude) Empty() bool {
	return len(e.Repos) == 0 && len(e.Topics) == 0
}

// ExcludesRepo reports whether the repository with the given name is left out
// by name. Names are compared without regard to case, as the providers do.
func (s Source) ExcludesRepo(repo string) bool {
	repo = strings.ToLower(repo)
	for _, pattern := range s.Exclude.Repos {
		if ok, err := path.Match(strings.ToLower(pattern), repo); err == nil && ok {
			return true
		}
	}
	return false
}

// Excludes reports whether a repository is left out by the `exclude:` block of
// the source: by its name, or by one of its topics. Topics are compared without
// regard to case.
func (s Source) Excludes(repo string, topics []string) bool {
	if s.ExcludesRepo(repo) {
		return true
	}
	for _, excluded := range s.Exclude.Topics {
		for _, topic := range topics {
			if strings.EqualFold(topic, excluded) {
				return true
			}
		}
	}
	return false
}

// Validate returns an error when the `exclude:` block of the source can't be
// used: an entry is empty, or is not a valid pattern.
func (s Source) Validate() error {
	for _, pattern := range s.Exclude.Repos {
		if strings.TrimSpace(pattern) == "" {
			return fmt.Errorf("source %s: an entry of exclude.repos is empty", s.Source)
		}
		if _, err := path.Match(pattern, ""); err != nil {
			return fmt.Errorf("source %s: exclude.repos has %q, which is not a valid pattern", s.Source, pattern)
		}
	}
	for _, topic := range s.Exclude.Topics {
		if strings.TrimSpace(topic) == "" {
			return fmt.Errorf("source %s: an entry of exclude.topics is empty", s.Source)
		}
	}
	return nil
}

// includeFilter maps a source-level "include this kind?" toggle onto the
// provider's tri-state filter (*bool): include (true) means no filter (nil);
// exclude (false) means keep only repos where the attribute is false.
func includeFilter(include bool) *bool {
	if include {
		return nil
	}
	exclude := false
	return &exclude
}

// Parse turns a `--source` flag value into a Source. The flag value is
// stored verbatim — `codeberg/joe` stays `codeberg/joe` in the YAML so
// the user's mental model survives a round-trip.
//
// Accepted providers:
//   - github/<name>
//   - gitea/<name>, forgejo/<name>, codeberg/<name>  (all route to Gitea)
func Parse(flag string) (Source, error) {
	if _, err := parseProviderName(flag); err != nil {
		return Source{}, err
	}
	return Source{Source: flag}, nil
}

// Provider returns the normalized provider name (always "github" or
// "gitea", with forgejo/codeberg collapsed to "gitea"). Empty if the
// source string is malformed.
func (s Source) Provider() string {
	pn, err := parseProviderName(s.Source)
	if err != nil {
		return ""
	}
	return pn.canonical
}

// Name returns just the org/user part of `provider/name`.
func (s Source) Name() string {
	pn, err := parseProviderName(s.Source)
	if err != nil {
		return ""
	}
	return pn.name
}

// Hint returns one of "" (auto), "org", or "user" based on whether the
// flag prefix explicitly disambiguated. `github/X` → "" (auto-detect);
// `github-org/X` → "org"; `github-user/X` → "user".
func (s Source) Hint() string {
	pn, err := parseProviderName(s.Source)
	if err != nil {
		return ""
	}
	return pn.hint
}

// Label returns the verbatim source string for display in errors and
// refresh summaries (e.g. "codeberg/joe", not "gitea/joe").
func (s Source) Label() string {
	return s.Source
}

func (s Source) ToGitHubListOptions() github.ListOptions {
	return github.ListOptions{
		Name:     s.Name(),
		Hint:     github.Hint(s.Hint()),
		Limit:    s.Limit,
		Archived: includeFilter(s.Archived),
		Fork:     includeFilter(s.IncludesForks()),
	}
}

func (s Source) ToGitHubMapOptions() github.MapOptions {
	return github.MapOptions{
		NoTags:      s.NoTags,
		NoTopicTags: s.NoTopicTags,
	}
}

func (s Source) ToGiteaListOptions() gitea.ListOptions {
	return gitea.ListOptions{
		Name:     s.Name(),
		Hint:     gitea.Hint(s.Hint()),
		Limit:    s.Limit,
		Archived: includeFilter(s.Archived),
		Fork:     includeFilter(s.IncludesForks()),
	}
}

func (s Source) ToGiteaMapOptions() gitea.MapOptions {
	return gitea.MapOptions{
		NoTags:      s.NoTags,
		NoTopicTags: s.NoTopicTags,
	}
}

type providerName struct {
	raw       string // "codeberg-org"
	canonical string // "github" | "gitea"
	hint      string // "" | "org" | "user"
	name      string // "joe"
}

// Recognized prefixes. The base name (`github`, `gitea`, …) means
// auto-detect; the `-org` / `-user` suffix forces a hint.
var providerPrefixes = map[string]struct{ canonical, hint string }{
	"github":        {"github", ""},
	"github-org":    {"github", "org"},
	"github-user":   {"github", "user"},
	"gitea":         {"gitea", ""},
	"gitea-org":     {"gitea", "org"},
	"gitea-user":    {"gitea", "user"},
	"forgejo":       {"gitea", ""},
	"forgejo-org":   {"gitea", "org"},
	"forgejo-user":  {"gitea", "user"},
	"codeberg":      {"gitea", ""},
	"codeberg-org":  {"gitea", "org"},
	"codeberg-user": {"gitea", "user"},
}

func parseProviderName(flag string) (providerName, error) {
	provider, name, ok := strings.Cut(flag, "/")
	if !ok || provider == "" || name == "" {
		return providerName{}, fmt.Errorf("invalid source %q: expected <provider>/<name>, e.g. github/my-org", flag)
	}
	p, ok := providerPrefixes[provider]
	if !ok {
		return providerName{}, fmt.Errorf("unsupported source provider %q (supported: github[-org|-user], gitea[-org|-user], forgejo[-org|-user], codeberg[-org|-user])", provider)
	}
	return providerName{raw: provider, canonical: p.canonical, hint: p.hint, name: name}, nil
}
