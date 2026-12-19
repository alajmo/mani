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
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/alajmo/mani/core/provider/ado"
	"github.com/alajmo/mani/core/provider/gitea"
	"github.com/alajmo/mani/core/provider/github"
	"github.com/alajmo/mani/core/provider/gitlab"
	"gopkg.in/yaml.v3"
)

// Source is one entry in the YAML `sources:` list. The `Source` field
// holds the verbatim flag value (`github/my-org`, `codeberg/joe`, etc.)
// so the YAML round-trips back to what the user originally typed.
type Source struct {
	Source string `yaml:"source"`

	// HostName is the host that a GitLab source is listed from
	// (gitlab.example.com). `mani init` writes the one that glab was set to,
	// so that every machine that refreshes the config lists the same
	// instance. Empty is the host that glab is set to. Use Host.
	HostName string `yaml:"host,omitempty"`

	// Path, when set, is prepended to every project's path so all of a
	// source's repos land under a common directory (e.g. path "acme" maps
	// repo "alpha" to path "acme/alpha"). Empty means flat (path = name).
	Path string `yaml:"path,omitempty"`

	Limit int `yaml:"limit,omitempty"`

	// Protocol is the URL that the projects of the source get: "ssh" or
	// "https". Empty is the git_protocol of the provider's CLI (gh, gt).
	Protocol string `yaml:"protocol,omitempty"`

	// TagsFrom lists the kinds of tags that the projects of the source get,
	// from AllTagKinds. Nil (not written) is all of them, and an empty list is
	// none: use WritesTags.
	TagsFrom *[]string `yaml:"tags_from,omitempty"`

	// FetchDesc says whether the projects of the source get the description of
	// their repository. It is on unless it is set to false: use FetchesDesc.
	FetchDesc *bool `yaml:"fetch_desc,omitempty"`

	// Exclude says which repositories of the source are never added as
	// projects, also not when a clone of one is on disk. A repository that is
	// a project already stays one.
	Exclude Exclude `yaml:"exclude,omitempty"`
}

// Exclude is the `exclude:` block of a source.
type Exclude struct {
	// Archived leaves out the archived repositories. It is on unless it is
	// set to false: use IncludesArchived.
	Archived *bool `yaml:"archived,omitempty"`

	// Forks leaves out the forks.
	Forks bool `yaml:"forks,omitempty"`

	// Repos are names of repositories, or glob patterns that match their
	// names (legacy-*).
	Repos []string `yaml:"repos,omitempty"`

	// Topics are topics of repositories, as GitHub and Gitea call them: a
	// repository with one of them is left out. They are matched also when the
	// source writes no tags.
	Topics []string `yaml:"topics,omitempty"`
}

// AllTagKinds are the kinds of tags that a source can give its projects, in the
// order that they are written: `archived`, `fork`, the visibility of the
// repository (public, private, internal), and its topics.
var AllTagKinds = []string{"archived", "fork", "visibility", "topics"}

// sourceKeys are the keys of a source, as they are listed in an error.
const sourceKeys = "it takes `source`, `host`, `path`, `limit`, `protocol`, `tags_from`, `fetch_desc` and `exclude`"

// Protocols are the values of the `protocol` of a source.
var Protocols = []string{"ssh", "https"}

// tagKindsList is AllTagKinds, as it is listed in an error.
const tagKindsList = "archived, fork, visibility and topics"

// UnmarshalYAML reads a source, and says what is wrong with a key that it
// doesn't have: a typo, or a key that is set elsewhere, would be ignored.
func (s *Source) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			switch key.Value {
			case "source", "path", "limit", "exclude":
			case "fetch_desc":
				// An empty value would be false, and reads as the default
				var on bool
				if value.ShortTag() == "!!null" || value.Decode(&on) != nil {
					return fmt.Errorf("line %d: fetch_desc takes true or false", value.Line)
				}
			case "protocol":
				// An empty value would be the protocol of the CLI
				if value.ShortTag() == "!!null" || value.Kind == yaml.ScalarNode && value.Value == "" {
					return fmt.Errorf("line %d: protocol has no value: it takes ssh or https", value.Line)
				}
			case "host":
				// An empty value would be the host that glab is set to
				if value.ShortTag() == "!!null" || value.Kind == yaml.ScalarNode && value.Value == "" {
					return fmt.Errorf("line %d: host has no value: it takes the host of a GitLab instance, as gitlab.com", value.Line)
				}
			case "tags_from":
				// An empty value would be all tags, and reads as none
				if value.Kind != yaml.SequenceNode {
					return fmt.Errorf("line %d: tags_from is not a list: it takes %s, or [] for no tags", value.Line, tagKindsList)
				}
			case "no_tags", "no_topic_tags", "include_tags", "include_topic_tags":
				return fmt.Errorf("line %d: a source has no `%s`: the tags that its projects get are listed in `tags_from`", key.Line, key.Value)
			case "archived":
				return fmt.Errorf("line %d: a source has no `archived`: archived repos are left out with `exclude: archived:`, which is true unless it is set to false", key.Line)
			case "fork", "forks":
				return fmt.Errorf("line %d: a source has no `%s`: forks are left out with `exclude: forks: true`", key.Line, key.Value)
			default:
				return fmt.Errorf("line %d: a source has no `%s`: %s", key.Line, key.Value, sourceKeys)
			}
		}
	}

	// The same fields, without this method
	type source Source
	return n.Decode((*source)(s))
}

// IncludesArchived reports whether the archived repos of the source are added.
// They are not, unless the source has `exclude: archived: false`.
func (s Source) IncludesArchived() bool {
	return s.Exclude.Archived != nil && !*s.Exclude.Archived
}

// IncludesForks reports whether the forks of the source are added. They are,
// unless the source has `exclude: forks: true`.
func (s Source) IncludesForks() bool {
	return !s.Exclude.Forks
}

// WritesTags reports whether the projects of the source get the tags of a
// kind, of AllTagKinds. They get all of them, unless `tags_from` lists others.
func (s Source) WritesTags(kind string) bool {
	return s.TagsFrom == nil || slices.Contains(*s.TagsFrom, kind)
}

// FetchesDesc reports whether the projects of the source get the description of
// their repository. They do, unless the source has `fetch_desc: false`.
func (s Source) FetchesDesc() bool {
	return s.FetchDesc == nil || *s.FetchDesc
}

// TagKinds returns the kinds of tags that the projects of the source get, in
// the order of AllTagKinds.
func (s Source) TagKinds() []string {
	kinds := []string{}
	for _, kind := range AllTagKinds {
		if s.WritesTags(kind) {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

// Complete returns the source with nothing filtered out of its listing: its
// archived repos, its forks, and the repos beyond its limit.
func (s Source) Complete() Source {
	include := false
	s.Exclude.Archived, s.Exclude.Forks, s.Limit = &include, false, 0
	return s
}

// Filtered reports whether the listing of the source leaves out repos that
// exist: archived repos or forks, or the repos beyond its limit.
func (s Source) Filtered() bool {
	return !s.IncludesArchived() || !s.IncludesForks() || s.Limit > 0
}

// UnmarshalYAML reads an `exclude:` block, and says what it takes when it is
// written as something else: a typo there would add the repositories that were
// to be left out.
func (e *Exclude) UnmarshalYAML(n *yaml.Node) error {
	const takes = "it takes `archived` and `forks`, each true or false, and `repos` and `topics`, each a list"

	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: exclude is not a mapping: %s", n.Line, takes)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]

		var list *[]string
		switch key.Value {
		case "archived", "forks":
			// An empty value would be false, and reads as the default
			if value.ShortTag() == "!!null" {
				return fmt.Errorf("line %d: exclude.%s has no value: it takes true or false", value.Line, key.Value)
			}
			var on bool
			if err := value.Decode(&on); err != nil {
				return fmt.Errorf("line %d: exclude.%s is not true or false", value.Line, key.Value)
			}
			if key.Value == "archived" {
				e.Archived = &on
			} else {
				e.Forks = on
			}
			continue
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

// ExcludesRepo reports whether the repository with the given name is left out
// by name. Names are compared without regard to case, as the providers do.
//
// The name of a repository of a GitLab subgroup is its path in the group of
// the source (backend/team/api). A pattern without a / is matched against the
// name of the repository itself (api), in whichever subgroup it is. A pattern
// with a / is matched against the path, and against the subgroups that the
// repository is in: backend/* leaves out the repositories of the subgroups of
// backend (backend/team/api) as well, as a * doesn't match a /. A pattern that
// ends with a / is the same: backend/ leaves out what is in backend.
func (s Source) ExcludesRepo(repo string) bool {
	repo = strings.ToLower(repo)
	base := path.Base(repo)
	for _, pattern := range s.Exclude.Repos {
		pattern = strings.ToLower(pattern)
		if strings.HasSuffix(pattern, "/") {
			pattern += "*"
		}
		if !strings.Contains(pattern, "/") {
			if ok, err := path.Match(pattern, base); err == nil && ok {
				return true
			}
			continue
		}
		// The path, and each subgroup that it is in
		for prefix := repo; ; {
			if ok, err := path.Match(pattern, prefix); err == nil && ok {
				return true
			}
			i := strings.LastIndex(prefix, "/")
			if i < 0 {
				break
			}
			prefix = prefix[:i]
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

// Validate returns an error when the source can't be used: its provider or
// name is not one there is, or an entry of its `exclude:` block or of its
// `tags_from` is not valid.
func (s Source) Validate() error {
	if _, err := parseProviderName(s.Source); err != nil {
		return err
	}
	if s.HostName != "" {
		if s.Provider() != "gitlab" {
			return fmt.Errorf("source %s: host is only for gitlab sources", s.Source)
		}
		if !validHost(s.HostName) {
			return fmt.Errorf("source %s: host is %q: it takes the host of a GitLab instance, without https:// (gitlab.example.com, or gitlab.example.com/gitlab for one under a path)", s.Source, s.HostName)
		}
	}
	if s.Protocol != "" && !slices.Contains(Protocols, s.Protocol) {
		return fmt.Errorf("source %s: protocol is %q: it takes ssh or https", s.Source, s.Protocol)
	}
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

	if s.TagsFrom != nil {
		for _, kind := range *s.TagsFrom {
			if !slices.Contains(AllTagKinds, kind) {
				return fmt.Errorf("source %s: tags_from has %q, which is not a kind of tag: it takes %s", s.Source, kind, tagKindsList)
			}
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
//   - gitlab/<name>, also a subgroup: gitlab/<group>/<subgroup>
//   - gitea/<name>, forgejo/<name>, codeberg/<name>  (all route to Gitea)
func Parse(flag string) (Source, error) {
	if _, err := parseProviderName(flag); err != nil {
		return Source{}, err
	}
	return Source{Source: flag}, nil
}

// Provider returns the normalized provider name ("github", "gitlab" or
// "gitea", with forgejo/codeberg collapsed to "gitea"). Empty if the
// source string is malformed.
func (s Source) Provider() string {
	pn, err := parseProviderName(s.Source)
	if err != nil {
		return ""
	}
	return pn.canonical
}

// Name returns just the org/user part of `provider/name`: everything after
// the first /, which on GitLab may be a subgroup (acme/backend).
func (s Source) Name() string {
	pn, err := parseProviderName(s.Source)
	if err != nil {
		return ""
	}
	return pn.name
}

// Hint returns one of "" (auto), "org", or "user" based on whether the
// flag prefix explicitly disambiguated. `github/X` → "" (auto-detect);
// `github-org/X` → "org"; `github-user/X` → "user". A group of GitLab is
// "org" (`gitlab-group/X`).
func (s Source) Hint() string {
	pn, err := parseProviderName(s.Source)
	if err != nil {
		return ""
	}
	return pn.hint
}

// Host returns the host that the source is of, when it names one: its `host`
// (of a GitLab source), or the one of its provider: "codeberg.org" for
// codeberg/<name>. It is empty for the others, whose host is the one that the
// CLI is logged in to by default.
func (s Source) Host() string {
	if s.HostName != "" {
		return s.HostName
	}
	pn, err := parseProviderName(s.Source)
	if err != nil {
		return ""
	}
	return pn.host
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
		Excludes: s.Excludes,
		Archived: includeFilter(s.IncludesArchived()),
		Fork:     includeFilter(s.IncludesForks()),
	}
}

func (s Source) ToGitHubMapOptions() github.MapOptions {
	return github.MapOptions{
		Protocol:        s.Protocol,
		NoArchivedTag:   !s.WritesTags("archived"),
		NoForkTag:       !s.WritesTags("fork"),
		NoVisibilityTag: !s.WritesTags("visibility"),
		NoTopicTags:     !s.WritesTags("topics"),
		NoDesc:          !s.FetchesDesc(),
	}
}

func (s Source) ToGitLabListOptions() gitlab.ListOptions {
	return gitlab.ListOptions{
		Name:     s.Name(),
		Hint:     gitlab.Hint(s.Hint()),
		Host:     s.Host(),
		Limit:    s.Limit,
		Excludes: s.Excludes,
		Archived: includeFilter(s.IncludesArchived()),
		Fork:     includeFilter(s.IncludesForks()),
	}
}

func (s Source) ToGitLabMapOptions() gitlab.MapOptions {
	return gitlab.MapOptions{
		Owner:           s.Name(),
		Protocol:        s.Protocol,
		NoArchivedTag:   !s.WritesTags("archived"),
		NoForkTag:       !s.WritesTags("fork"),
		NoVisibilityTag: !s.WritesTags("visibility"),
		NoTopicTags:     !s.WritesTags("topics"),
		NoDesc:          !s.FetchesDesc(),
	}
}

func (s Source) ToGiteaListOptions() gitea.ListOptions {
	return gitea.ListOptions{
		Name:     s.Name(),
		Hint:     gitea.Hint(s.Hint()),
		Host:     s.Host(),
		Limit:    s.Limit,
		Excludes: s.Excludes,
		Archived: includeFilter(s.IncludesArchived()),
		Fork:     includeFilter(s.IncludesForks()),
	}
}

func (s Source) ToGiteaMapOptions() gitea.MapOptions {
	return gitea.MapOptions{
		Protocol:        s.Protocol,
		NoArchivedTag:   !s.WritesTags("archived"),
		NoForkTag:       !s.WritesTags("fork"),
		NoVisibilityTag: !s.WritesTags("visibility"),
		NoTopicTags:     !s.WritesTags("topics"),
		NoDesc:          !s.FetchesDesc(),
	}
}

func (s Source) ToADOListOptions() ado.ListOptions {
	return ado.ListOptions{
		Name:     s.Name(),
		Hint:     ado.Hint(s.Hint()),
		Limit:    s.Limit,
		Excludes: s.Excludes,
		Archived: includeFilter(s.IncludesArchived()),
		Fork:     includeFilter(s.IncludesForks()),
	}
}

func (s Source) ToADOMapOptions() ado.MapOptions {
	return ado.MapOptions{
		Protocol:        s.Protocol,
		NoArchivedTag:   !s.WritesTags("archived"),
		NoForkTag:       !s.WritesTags("fork"),
		NoVisibilityTag: !s.WritesTags("visibility"),
		NoDesc:          !s.FetchesDesc(),
	}
}

type providerName struct {
	raw       string // "codeberg-org"
	canonical string // "github" | "gitlab" | "gitea"
	hint      string // "" | "org" | "user"
	host      string // "codeberg.org", or "" for the default login of the CLI
	name      string // "joe"
}

// Recognized prefixes. The base name (`github`, `gitea`, …) means
// auto-detect; the `-org` (`-group` on GitLab) / `-user` suffix forces a
// hint. gitlab is listed from the host that glab is set to. codeberg is a host:
// its repos are listed from codeberg.org. gitea and forgejo are listed from
// the default instance of gt.
var providerPrefixes = map[string]struct{ canonical, hint, host string }{
	"github":        {"github", "", ""},
	"github-org":    {"github", "org", ""},
	"github-user":   {"github", "user", ""},
	"gitea":         {"gitea", "", ""},
	"gitea-org":     {"gitea", "org", ""},
	"gitea-user":    {"gitea", "user", ""},
	"forgejo":       {"gitea", "", ""},
	"forgejo-org":   {"gitea", "org", ""},
	"forgejo-user":  {"gitea", "user", ""},
	"codeberg":      {"gitea", "", "codeberg.org"},
	"codeberg-org":  {"gitea", "org", "codeberg.org"},
	"codeberg-user": {"gitea", "user", "codeberg.org"},
	"gitlab":        {"gitlab", "", ""},
	"gitlab-group":  {"gitlab", "org", ""},
	"gitlab-user":   {"gitlab", "user", ""},
	"ado":           {"ado", "", ""},
	"ado-org":       {"ado", "org", ""},
	"ado-project":   {"ado", "project", ""},
}

func parseProviderName(flag string) (providerName, error) {
	provider, name, ok := strings.Cut(flag, "/")
	if !ok || provider == "" || name == "" {
		return providerName{}, fmt.Errorf("invalid source %q: expected <provider>/<name>, e.g. github/my-org", flag)
	}
	p, ok := providerPrefixes[provider]
	if !ok {
		return providerName{}, fmt.Errorf("unsupported source provider %q (supported: github[-org|-user], gitlab[-group|-user], gitea[-org|-user], forgejo[-org|-user], codeberg[-org|-user], ado[-org|-project])", provider)
	}

	// The name is put in the path of an API request: it has to be a name that
	// the provider allows for a user or an organization
	if ok, allowed := validOwnerName(p.canonical, p.hint, name); !ok {
		return providerName{}, fmt.Errorf("invalid source %q: %q is not a user or organization name: it takes %s", flag, name, allowed)
	}
	return providerName{raw: provider, canonical: p.canonical, hint: p.hint, host: p.host, name: name}, nil
}

// validHost reports whether host is a host, with a port or a path that an
// instance is served under, as glab takes it: not a URL, nor something that
// it would read as a flag. The name of the host is made of labels split by
// dots, and a port is a number.
func validHost(host string) bool {
	if host == "" || strings.HasPrefix(host, "-") || strings.HasPrefix(host, "/") || strings.HasSuffix(host, "/") || strings.Contains(host, "://") {
		return false
	}
	for _, r := range host {
		alnum := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !alnum && !strings.ContainsRune(".-_:/", r) {
			return false
		}
	}
	// url.Parse refuses a port that is not a number
	u, err := url.Parse("https://" + host)
	if err != nil || strings.HasSuffix(u.Host, ":") {
		return false
	}
	name := u.Hostname()
	if strings.HasPrefix(name, "-") {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" {
			return false
		}
	}
	return true
}

// validOwnerName reports whether name is a name that the provider allows for a
// user or an organization, and what it allows. On GitHub that is a `_` as
// well: the users of an Enterprise with managed users are named
// <handle>_<shortcode>. On GitLab a group may be a subgroup, which follows its
// group after a / (acme/backend), and each of them may start with a _.
func validOwnerName(provider, hint, name string) (bool, string) {
	allowed, chars, first := "letters, digits, - and _, and starts with a letter or a digit", "-_", ""
	switch provider {
	case "gitea":
		allowed, chars = "letters, digits, -, _ and ., and starts with a letter or a digit", "-_."
	case "gitlab":
		allowed, chars, first = "letters, digits, -, _ and ., and starts with a letter, a digit or _", "-_.", "_"
		if hint != "user" {
			allowed += "; a subgroup follows its group after a / (acme/backend)"
			for segment := range strings.SplitSeq(name, "/") {
				if !validName(segment, chars, first) {
					return false, allowed
				}
			}
			return true, allowed
		}
	case "ado":
		// An organization, or one of its projects after a / (acme/main):
		// ado-org/ takes an organization alone, and ado-project/ a project
		// of one
		org, project, hasProject := strings.Cut(name, "/")
		switch {
		case hint == "org" && hasProject:
			return false, "an organization without a project (ado-project/<org>/<project> lists a project)"
		case hint == "project" && !hasProject:
			return false, "an organization and a project, <org>/<project> (ado-org/<org> lists an organization)"
		}
		if !hasProject {
			return validName(name, chars, first), allowed
		}
		allowed += "; a project follows the organization after a / (acme/main), and has no / \\ ? # % : * \" < > | ; $ { } , + = [ ] nor control characters, doesn't start with - . or _, doesn't end with ., and has at most 64 characters"
		return validName(org, chars, first) && validProjectName(project), allowed
	}
	return validName(name, chars, first), allowed
}

// validProjectName reports whether name is a name that Azure DevOps allows for
// a project, which is put in the path of an API request. It may have spaces.
func validProjectName(name string) bool {
	if name == "" || len(name) > 64 || strings.Contains(name, "..") {
		return false
	}
	if strings.ContainsAny(name[:1], "-._") || strings.HasSuffix(name, ".") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || strings.ContainsRune(`/\?#%:*"<>|;${},+=[]`, r) {
			return false
		}
	}
	return true
}

// validName reports whether name has only letters, digits and chars, and
// starts with a letter, a digit or one of first.
func validName(name, chars, first string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		alnum := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if alnum || i == 0 && strings.ContainsRune(first, r) {
			continue
		}
		if i == 0 || !strings.ContainsRune(chars, r) {
			return false
		}
	}
	return true
}
