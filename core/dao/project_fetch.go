package dao

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/alajmo/mani/core/provider/ado"
	"github.com/alajmo/mani/core/provider/gitea"
	"github.com/alajmo/mani/core/provider/github"
	"github.com/alajmo/mani/core/provider/gitlab"
	"github.com/alajmo/mani/core/sources"
)

// AddSettings are what `mani project add` reads from the config that it adds
// the project to, to fetch the metadata of the repository.
type AddSettings struct {
	// Defaults are the top-level `tags_from` and `fetch_desc` of the config,
	// for the repositories of no source, and for the sources that don't set
	// them. The settings of a source win.
	Defaults SourceDefaults

	// Sources are the `sources:` of the config. A repository that one of them
	// lists gets its `tags_from`, `fetch_desc`, `protocol` and `path`, and a
	// host of its own is how the provider of a self-hosted URL is told.
	Sources []sources.Source
}

// SourceDefaults are the top-level `tags_from` and `fetch_desc` of a config. Nil
// is what a source has by default: all the tags, and the description.
type SourceDefaults struct {
	TagsFrom  *[]string
	FetchDesc *bool
}

// Apply returns the source with the defaults for what it doesn't set.
func (d SourceDefaults) Apply(s sources.Source) sources.Source {
	if s.TagsFrom == nil {
		s.TagsFrom = d.TagsFrom
	}
	if s.FetchDesc == nil {
		s.FetchDesc = d.FetchDesc
	}
	return s
}

// readSourceDefaults reads the top-level `tags_from` and `fetch_desc` from the
// parsed config document. Anything else than a list of kinds of tags, or true
// or false, is an error: a typo would give the projects other tags than the
// ones that were asked for.
func readSourceDefaults(doc *yaml.Node) (SourceDefaults, error) {
	var d SourceDefaults

	if n := findChild(doc, "tags_from"); n != nil {
		if n.Kind != yaml.SequenceNode {
			return d, fmt.Errorf("line %d: tags_from is not a list: it takes %s, or [] for no tags", n.Line, strings.Join(sources.AllTagKinds, ", "))
		}
		kinds := []string{}
		if err := n.Decode(&kinds); err != nil {
			return d, fmt.Errorf("line %d: tags_from is not a list of strings", n.Line)
		}
		for _, kind := range kinds {
			if !slices.Contains(sources.AllTagKinds, kind) {
				return d, fmt.Errorf("line %d: tags_from has %q, which is not a kind of tag: it takes %s", n.Line, kind, strings.Join(sources.AllTagKinds, ", "))
			}
		}
		d.TagsFrom = &kinds
	}

	if n := findChild(doc, "fetch_desc"); n != nil {
		var on bool
		if n.ShortTag() == "!!null" || n.Decode(&on) != nil {
			return d, fmt.Errorf("line %d: fetch_desc takes true or false", n.Line)
		}
		d.FetchDesc = &on
	}
	return d, nil
}

// Wants reports whether the settings give the project of the repository
// anything from its provider: a description that isn't given, or tags that
// aren't given and that its source writes. It is false for a project of which
// everything is given, or that the settings leave empty.
func (s AddSettings) Wants(ref RepoRef, descGiven, tagsGiven bool) bool {
	var src sources.Source
	if ref.Source != nil {
		src = *ref.Source
	}
	src = s.Defaults.Apply(src)
	return !descGiven && src.FetchesDesc() || !tagsGiven && len(src.TagKinds()) > 0
}

// ReadAddSettings reads the settings that fetch the metadata of a repository
// from the config at configPath (the one that the standard search finds when
// it is empty).
func ReadAddSettings(configPath string) (AddSettings, error) {
	configPath, raw, err := readConfigFile(configPath)
	if err != nil {
		return AddSettings{}, err
	}

	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return AddSettings{}, fmt.Errorf("parsing %s: %w", configPath, err)
	}
	doc := documentNode(&root)

	var s AddSettings
	if s.Defaults, err = readSourceDefaults(doc); err != nil {
		return AddSettings{}, fmt.Errorf("%s: %w", configPath, err)
	}
	if n := findChild(doc, "sources"); n != nil {
		if err := n.Decode(&s.Sources); err != nil {
			return AddSettings{}, fmt.Errorf("%s: decoding sources: %w", configPath, err)
		}
		for _, src := range s.Sources {
			if err := src.Validate(); err != nil {
				return AddSettings{}, fmt.Errorf("%s: %w", configPath, err)
			}
		}
	}
	return s, nil
}

// UnknownProviderError is the error of a URL whose host is not one of a
// provider that mani knows, and that no source and no --provider tells.
type UnknownProviderError struct {
	Host string
}

func (e *UnknownProviderError) Error() string {
	return fmt.Sprintf("can't tell which provider %s is of: pass --provider (%s), or list it in `sources:` with a `host:`", e.Host, strings.Join(Providers, ", "))
}

// IsUnknownProvider reports whether err is an UnknownProviderError.
func IsUnknownProvider(err error) bool {
	var e *UnknownProviderError
	return errors.As(err, &e)
}

// RepoRef is a repository on a provider, as the argument of `mani project add`
// names it.
type RepoRef struct {
	// Provider is github, gitlab, gitea or ado.
	Provider string

	// Host is the host that the repository is on. Empty is the one that the
	// provider's CLI is set to.
	Host string

	// Path is the path of the repository: <owner>/<name> (with the subgroups
	// between, on GitLab), or <org>/<project>/<name> on Azure DevOps.
	Path string

	// Source is the source of the config that lists the repository, if any.
	Source *sources.Source
}

// ProjectName returns the name that the project of the repository gets, which
// doesn't depend on the provider answering: the name of the repository. The
// name of a repository of a GitLab source is its path in the namespace of the
// source (backend/api), as `mani refresh` names it.
func (r RepoRef) ProjectName() string {
	if r.Provider == "gitlab" && r.Source != nil {
		prefix := r.Source.Name() + "/"
		if len(r.Path) > len(prefix) && strings.EqualFold(r.Path[:len(prefix)], prefix) {
			return r.Path[len(prefix):]
		}
	}
	return r.Path[strings.LastIndex(r.Path, "/")+1:]
}

// ProjectPath returns the directory of the project of the repository: its
// name, under the `path` of its source, as `mani refresh` places it.
func (r RepoRef) ProjectPath(name string) string {
	if r.Source != nil {
		return applySourcePath(*r.Source, Project{Path: name}).Path
	}
	return name
}

// Providers are the values that a repository's provider is given with.
var Providers = []string{"github", "gitlab", "gitea", "forgejo", "codeberg", "ado"}

// providerOf returns the provider that a name stands for, and the host that
// it is of when it is one (codeberg).
func providerOf(name string) (provider, host string, ok bool) {
	switch strings.ToLower(name) {
	case "github":
		return "github", "", true
	case "gitlab":
		return "gitlab", "", true
	case "gitea", "forgejo":
		return "gitea", "", true
	case "codeberg":
		return "gitea", "codeberg.org", true
	case "ado":
		return "ado", "", true
	}
	return "", "", false
}

// ParseRepoRef reads the argument of `mani project add`: the URL of a
// repository, or <owner>/<name> (with the subgroups of GitLab between, and
// <org>/<project>/<name> on Azure DevOps) of a repository of a source of the
// config, or else of GitHub.
//
// provider says which provider a self-hosted host or a name is of, when the
// config doesn't. It is empty to find out. Whether arg is a URL is not decided
// here: a URL is told by its host, a name by the sources.
func ParseRepoRef(arg, provider string, srcs []sources.Source) (RepoRef, error) {
	var ref RepoRef

	var wantHost string
	if provider != "" {
		p, h, ok := providerOf(provider)
		if !ok {
			return ref, fmt.Errorf("unknown provider %q: it takes %s", provider, strings.Join(Providers, ", "))
		}
		ref.Provider, wantHost = p, h
	}

	if IsRemoteURL(arg) {
		host, path, err := splitRepoURL(arg)
		if err != nil {
			return ref, err
		}

		// A host that is known tells its provider, unless it is given
		known, ok := "", true
		switch host {
		case "github.com":
			known = "github"
		case "gitlab.com":
			known = "gitlab"
		case "codeberg.org":
			known = "gitea"
		case "dev.azure.com", "ssh.dev.azure.com", "vs-ssh.visualstudio.com":
			known = "ado"
		default:
			ok = false
		}
		if ref.Provider == "" && ok {
			ref.Provider = known
		}

		// A source that is of the host tells it as well
		if ref.Provider == "" {
			for _, s := range srcs {
				if s.Host() != "" && strings.EqualFold(s.Host(), host) {
					ref.Provider = s.Provider()
					break
				}
			}
		}
		if ref.Provider == "" {
			return ref, &UnknownProviderError{Host: host}
		}

		switch ref.Provider {
		case "ado":
			if path, err = adoPath(host, path); err != nil {
				return ref, err
			}
		case "github":
			// github.com is the host that gh is set to by default
			if host != "github.com" {
				ref.Host = host
			}
		default:
			ref.Host = host
		}
		ref.Path = path
	} else {
		path := strings.TrimSuffix(strings.Trim(arg, "/"), ".git")
		if ref.Provider == "" {
			// The source that is of the owner tells the provider and host
			for _, s := range srcs {
				if ownsRepo(s, path) {
					ref.Provider = s.Provider()
					break
				}
			}
		}
		if ref.Provider == "" {
			ref.Provider = "github"
		}
		ref.Host, ref.Path = wantHost, path
	}

	// The source of the repository gives its tags, description, protocol and
	// path, and the host that it is on
	for i := range srcs {
		s := srcs[i]
		if s.Provider() == ref.Provider && ownsRepo(s, ref.Path) && sourceOnHost(s, ref) {
			ref.Source = &s
			if ref.Host == "" {
				ref.Host = s.Host()
			}
			break
		}
	}

	return ref, checkRepoPath(ref)
}

// sourceOnHost reports whether the source is of the host that the repository is
// on. A source of no host is of the default host of its provider's CLI, which
// is github.com on GitHub: a repository of another GitHub host is not of it.
// A GitLab or Gitea source of no host is of the instance that its CLI is set
// to, which isn't known here, so it is taken for the one of the repository.
func sourceOnHost(s sources.Source, ref RepoRef) bool {
	switch {
	case ref.Host == "":
		return true
	case s.Host() == "":
		return ref.Provider != "github"
	}
	return strings.EqualFold(s.Host(), ref.Host)
}

// ownsRepo reports whether the repository at path is in the namespace of the
// source: its organization, group or user.
func ownsRepo(s sources.Source, path string) bool {
	return strings.HasPrefix(strings.ToLower(path)+"/", strings.ToLower(s.Name())+"/")
}

// checkRepoPath reports whether the path of the repository has the number of
// segments that its provider's repositories have.
func checkRepoPath(ref RepoRef) error {
	n := len(strings.Split(ref.Path, "/"))
	switch ref.Provider {
	case "github", "gitea":
		if n != 2 {
			return fmt.Errorf("%q is not a repository of %s: it takes <owner>/<name>", ref.Path, ref.Provider)
		}
	case "gitlab":
		if n < 2 {
			return fmt.Errorf("%q is not a repository of gitlab: it takes <group>/<name>, with the subgroups between", ref.Path)
		}
	case "ado":
		if n != 3 {
			return fmt.Errorf("%q is not a repository of ado: it takes <org>/<project>/<name>", ref.Path)
		}
	}
	return nil
}

// splitRepoURL returns the host of a git URL, and the path of its repository,
// without its .git. The case of the path is kept.
func splitRepoURL(raw string) (host, path string, err error) {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "://") {
		u, perr := url.Parse(raw)
		if perr != nil || u.Hostname() == "" {
			return "", "", fmt.Errorf("%q is not a repository URL", raw)
		}
		host, path = u.Hostname(), u.Path
	} else {
		// scp-like: [user@]host:path
		hostPart, p, found := strings.Cut(raw, ":")
		if !found {
			return "", "", fmt.Errorf("%q is not a repository URL", raw)
		}
		if i := strings.LastIndex(hostPart, "@"); i >= 0 {
			hostPart = hostPart[i+1:]
		}
		host, path = hostPart, p
	}
	host = strings.ToLower(host)
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || path == "" {
		return "", "", fmt.Errorf("%q is not a repository URL", raw)
	}
	return host, path, nil
}

// adoPath turns the path of an Azure DevOps URL into <org>/<project>/<name>:
//
//	https://dev.azure.com/org/project/_git/repo     -> org/project/repo
//	https://dev.azure.com/org/_git/repo             -> org/repo/repo
//	git@ssh.dev.azure.com:v3/org/project/repo       -> org/project/repo
func adoPath(host, path string) (string, error) {
	if unescaped, err := url.PathUnescape(path); err == nil {
		path = unescaped
	}
	if host == "dev.azure.com" {
		owner, name, found := strings.Cut(path, "/_git/")
		if !found {
			return "", fmt.Errorf("%q is not an Azure DevOps repository: it takes https://dev.azure.com/<org>/<project>/_git/<name>", path)
		}
		if !strings.Contains(owner, "/") {
			owner += "/" + name
		}
		return owner + "/" + name, nil
	}
	return strings.TrimPrefix(path, "v3/"), nil
}

// CheckRefCLI returns an error if the CLI of the provider is not installed.
func CheckRefCLI(ref RepoRef) error {
	switch ref.Provider {
	case "github":
		return github.CheckGhAvailable()
	case "gitea":
		return gitea.CheckGtAvailable()
	case "gitlab":
		return gitlab.CheckGlabAvailable()
	case "ado":
		return ado.CheckAzAvailable()
	}
	return fmt.Errorf("%q is not a provider", ref.Provider)
}

// FetchProject asks the provider of the repository for it, and maps it into a
// project: with the description, the tags and the URL of the provider. The tags
// and description are the ones that the source of the repository has, else the
// defaults of the config, else all of them.
//
// A URL that the project is cloned from is the one of the provider's, with the
// protocol of the source, else the one that its CLI is set to. When
// keepURL is not empty it is the URL, as the one that the user wrote is kept.
// The tags that can't be written to the config are returned as the third value.
// The name and the directory of the project are those of ref.ProjectName and
// ref.ProjectPath.
func FetchProject(ctx context.Context, ref RepoRef, defaults SourceDefaults, keepURL string) (Project, []string, error) {
	var src sources.Source
	if ref.Source != nil {
		src = *ref.Source
	}
	src = defaults.Apply(src)

	var p Project
	switch ref.Provider {
	case "github":
		r, err := github.GetRepo(ctx, ref.Host, ref.Path, nil)
		if err != nil {
			return Project{}, nil, err
		}
		opts := src.ToGitHubMapOptions()
		if opts.Protocol == "" && keepURL == "" {
			host, _, ok := parseGitURL(r.CloneURL)
			if !ok {
				host, _, _ = parseGitURL(r.SSHURL)
			}
			if opts.Protocol, err = github.GitProtocol(ctx, host, nil); err != nil {
				return Project{}, nil, protocolError(err)
			}
		}
		p = ProjectFromGitHubRepo(r, opts)

	case "gitea":
		r, err := gitea.GetRepo(ctx, ref.Host, ref.Path, nil)
		if err != nil {
			return Project{}, nil, err
		}
		opts := src.ToGiteaMapOptions()
		if opts.Protocol == "" && keepURL == "" {
			if opts.Protocol, err = gitea.GitProtocol(ctx, ref.Host, nil); err != nil {
				return Project{}, nil, protocolError(err)
			}
		}
		p = ProjectFromGiteaRepo(r, opts)

	case "gitlab":
		host := ref.Host
		if host == "" {
			host = gitlab.Host(ctx, nil)
		}
		r, err := gitlab.GetRepo(ctx, host, ref.Path, nil)
		if err != nil {
			return Project{}, nil, err
		}
		opts := src.ToGitLabMapOptions()
		if opts.Protocol == "" && keepURL == "" {
			if opts.Protocol, err = gitlab.GitProtocol(ctx, host, nil); err != nil {
				return Project{}, nil, protocolError(err)
			}
		}
		p = ProjectFromGitLabRepo(r, opts)

	case "ado":
		org, rest, _ := strings.Cut(ref.Path, "/")
		project, name, _ := strings.Cut(rest, "/")
		r, err := ado.GetRepo(ctx, org, project, name, nil)
		if err != nil {
			return Project{}, nil, err
		}
		opts := src.ToADOMapOptions()
		if opts.Protocol == "" {
			opts.Protocol = ado.DefaultProtocol
		}
		p = ProjectFromADORepo(r, opts)

	default:
		return Project{}, nil, fmt.Errorf("%q is not a provider", ref.Provider)
	}

	if keepURL != "" {
		p.URL = keepURL
	}

	// A tag that can't be written to the config (a free-text topic) is left
	// out, and reported
	var dropped []string
	tags := p.Tags[:0]
	for _, t := range p.Tags {
		if validateTag(t) == nil {
			tags = append(tags, t)
		} else {
			dropped = append(dropped, t)
		}
	}
	p.Tags = tags

	return p, dropped, nil
}

// IsRepoNotFound reports whether a provider said that the repository doesn't
// exist, or can't be seen by the account that its CLI is logged in as.
func IsRepoNotFound(ref RepoRef, err error) bool {
	switch ref.Provider {
	case "github":
		return github.IsNotFound(err)
	case "gitea":
		return gitea.IsNotFound(err)
	case "gitlab":
		return gitlab.IsNotFound(err)
	case "ado":
		return ado.IsNotFound(err)
	}
	return false
}
