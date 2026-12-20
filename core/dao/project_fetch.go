package dao

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/alajmo/mani/core"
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
// everything is given, or that the settings leave empty. An Azure DevOps
// repository has no description and no topics, so only its archived, fork and
// visibility tags are something to ask for.
func (s AddSettings) Wants(ref RepoRef, descGiven, tagsGiven bool) bool {
	var src sources.Source
	if ref.Source != nil {
		src = *ref.Source
	}
	src = s.Defaults.Apply(src)

	if !descGiven && src.FetchesDesc() && ref.Provider != "ado" {
		return true
	}
	if tagsGiven {
		return false
	}
	for _, kind := range src.TagKinds() {
		if kind != "topics" || ref.Provider != "ado" {
			return true
		}
	}
	return false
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

// ResolveHosts sets the host of the GitLab sources without one to the host that
// glab is set to (GITLAB_HOST, else its config, else gitlab.com), as `mani
// refresh` lists it from: with its port and base path, which a URL of the
// instance has. It is done for the argument that is added only when the
// argument may be of GitLab, as it starts glab: a URL of GitHub, Codeberg or
// Azure DevOps, or another provider that is given, is not. A host that isn't
// valid is left out, as refresh refuses it.
func (s *AddSettings) ResolveHosts(arg, provider string) {
	if provider != "" {
		if p, _, ok := providerOf(provider); !ok || p != "gitlab" {
			return
		}
	} else if IsRemoteURL(arg) {
		if u, err := splitRepoURL(arg); err == nil {
			switch u.host {
			case "github.com", "codeberg.org", "dev.azure.com", "ssh.dev.azure.com", "vs-ssh.visualstudio.com":
				return
			}
			if strings.HasSuffix(u.host, ".visualstudio.com") {
				return
			}
		}
	}

	var host string
	for i := range s.Sources {
		src := &s.Sources[i]
		if src.Provider() != "gitlab" || src.HostName != "" {
			continue
		}
		if host == "" {
			host = gitlab.Host(context.Background(), providerRunners.gitlab)
		}
		resolved := *src
		resolved.HostName = host
		if resolved.Validate() == nil {
			*src = resolved
		}
	}
}

// IsUnknownProvider reports whether err is an UnknownProviderError.
func IsUnknownProvider(err error) bool {
	var e *core.UnknownProviderError
	return errors.As(err, &e)
}

// IsPlainGitHost reports whether err is of a host that is a git server that
// mani has no provider for (bitbucket.org), where there is nothing to hint at.
func IsPlainGitHost(err error) bool {
	var e *core.UnknownProviderError
	if !errors.As(err, &e) {
		return false
	}
	switch strings.ToLower(e.Host) {
	case "bitbucket.org", "git.sr.ht", "gitee.com":
		return true
	}
	return false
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

// ValidProvider reports whether name is one of Providers.
func ValidProvider(name string) bool {
	_, _, ok := providerOf(name)
	return ok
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
	// GitHub, as no provider and no source says another one
	var defaulted bool

	var wantHost string
	if provider != "" {
		p, h, ok := providerOf(provider)
		if !ok {
			return ref, fmt.Errorf("unknown provider %q: it takes %s", provider, strings.Join(Providers, ", "))
		}
		ref.Provider, wantHost = p, h
	}

	if IsRemoteURL(arg) {
		u, err := splitRepoURL(arg)
		if err != nil {
			return ref, err
		}
		path := u.path

		var chosen *sources.Source
		if src, rest, owned, ok := sourceOfURL(u, srcs, ref.Provider); ok {
			// A source of a host is of its port and base path as well: the
			// path of the repository is what follows them
			ref.Provider, ref.Host, path = src.Provider(), src.Host(), rest
			if u.web {
				ref.Host = trimDefaultPort(ref.Host, u.scheme)
			}
			if owned {
				chosen = &src
			}
		} else {
			// A host that is known tells its provider, unless it is given
			known, ok := "", true
			switch u.host {
			case "github.com":
				known = "github"
			case "gitlab.com":
				known = "gitlab"
			case "codeberg.org":
				known = "gitea"
			case "dev.azure.com", "ssh.dev.azure.com", "vs-ssh.visualstudio.com":
				known = "ado"
			default:
				// acme.visualstudio.com is an older URL of Azure DevOps
				if strings.HasSuffix(u.host, ".visualstudio.com") {
					known = "ado"
				} else {
					ok = false
				}
			}
			if ref.Provider == "" && ok {
				ref.Provider = known
			}
			if ref.Provider == "" {
				return ref, &core.UnknownProviderError{Host: u.host, Providers: Providers}
			}

			switch ref.Provider {
			case "ado":
				if path, err = adoPath(u.host, path); err != nil {
					return ref, err
				}
			case "github":
				// The host is kept also when it is github.com: gh would
				// otherwise use the one of GH_HOST
				ref.Host = u.apiHost("github")
			default:
				ref.Host = u.apiHost(ref.Provider)
			}
		}
		ref.Path = path
		ref.Source = chosen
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
			ref.Provider, defaulted = "github", true
		}
		ref.Host, ref.Path = wantHost, path
	}

	// The source of the repository gives its tags, description, protocol and
	// path, and the host that it is on: one of the host of the repository goes
	// before one of no host
	if ref.Source == nil {
		for _, explicit := range []bool{true, false} {
			for i := range srcs {
				s := srcs[i]
				if (s.Host() != "") != explicit || s.Provider() != ref.Provider || !ownsRepo(s, ref.Path) || !sourceOnHost(s, ref) {
					continue
				}
				ref.Source = &s
				if ref.Host == "" {
					ref.Host = s.Host()
				}
				break
			}
			if ref.Source != nil {
				break
			}
		}
	}

	err := checkRepoPath(ref)
	if err != nil && defaulted {
		err = fmt.Errorf("%w: GitHub is taken as no source is of its owner: pass --provider (%s), or list the owner in `sources:`", err, strings.Join(Providers, ", "))
	}
	return ref, err
}

// sourceOnHost reports whether the source is of the host that the repository is
// on. A source that names a host is of it alone, and so is a GitLab source of no
// host that could not be resolved (it is of gitlab.com). A source of no host of
// another provider is of the host that its CLI is set to, as `mani refresh` asks
// it: that is not known here, as gh and gt keep it in their own config, so it
// is of the host of a repository of its namespace.
func sourceOnHost(s sources.Source, ref RepoRef) bool {
	switch {
	case ref.Host == "":
		return true
	case s.Host() != "":
		return strings.EqualFold(s.Host(), ref.Host)
	case s.Provider() == "gitlab":
		return strings.EqualFold(ref.Host, "gitlab.com")
	}
	return true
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

// repoURL is a git URL taken apart.
type repoURL struct {
	host     string // the host, without its port, in lower case
	hostport string // the host with its port, in lower case (git.example.com:8443)
	path     string // the path of the repository, with the base path of the instance, without .git
	web      bool   // an http(s) URL, which has the port and base path of the instance
	scheme   string // http or https, of a web URL
}

// splitRepoURL takes a git URL apart. The case of the path is kept.
func splitRepoURL(raw string) (repoURL, error) {
	raw = strings.TrimSpace(raw)
	// Malformed user information may contain a password. Do not echo it.
	bad := errors.New("the argument is not a repository URL")

	var u repoURL
	var path string
	if strings.Contains(raw, "://") {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Hostname() == "" {
			return u, bad
		}
		u.host, u.hostport, path = parsed.Hostname(), parsed.Host, parsed.Path
		u.web = parsed.Scheme == "http" || parsed.Scheme == "https"
		if u.web {
			u.scheme = parsed.Scheme
		}
	} else {
		// scp-like: [user@]host:path
		hostPart, p, found := strings.Cut(raw, ":")
		if !found {
			return u, bad
		}
		if i := strings.LastIndex(hostPart, "@"); i >= 0 {
			hostPart = hostPart[i+1:]
		}
		u.host, u.hostport, path = hostPart, hostPart, p
	}
	u.host, u.hostport = strings.ToLower(u.host), strings.ToLower(u.hostport)
	// The default port of the scheme names the same instance as no port
	if u.web && (u.scheme == "https" && strings.HasSuffix(u.hostport, ":443") || u.scheme == "http" && strings.HasSuffix(u.hostport, ":80")) {
		u.hostport = u.host
	}
	// A public host's ssh endpoint on port 443 (altssh.gitlab.com,
	// ssh.github.com) is of that host, as `mani refresh` takes it
	if h := instanceHost(u.host); h != u.host {
		u.host, u.hostport = h, h
	}
	u.path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if u.host == "" || u.path == "" {
		return u, bad
	}
	return u, nil
}

// apiHost returns the host that the API of an instance is asked on: of an http(s)
// URL its host with its port, and else its host alone, as the port of an ssh
// URL is the one of ssh. An instance of Gitea that is not served over TLS has
// the scheme with it, as gt takes it (http://gitea.lan:3000).
func (u repoURL) apiHost(provider string) string {
	if !u.web {
		return u.host
	}
	if provider == "gitea" && u.scheme == "http" {
		return "http://" + u.hostport
	}
	return u.hostport
}

// sourceOfURL returns the source that the URL is of, by its host, and the path
// of the repository in it. A source of a host is of the port and the base path
// that it has (git.example.com:8443, git.example.com/gitlab): an http(s) URL
// has to start with them, and the repository is what follows. An ssh URL has
// neither, and is matched by the name of the host alone. provider, when not
// empty, leaves out the sources of other providers.
//
// Of the sources of the host, one that has the namespace of the repository
// (its group) wins, and then the one with the longest host: the base path
// (git.example.com/gitlab) over the root of the host. The source is returned
// also when it doesn't have the namespace, as it says which provider the host
// is of: owned says whether it does.
func sourceOfURL(u repoURL, srcs []sources.Source, provider string) (src sources.Source, rest string, owned, ok bool) {
	// The host of the source that is chosen, as it is compared: of a web URL
	// without its default port
	var bestSpec string
	for _, s := range srcs {
		spec := s.Host()
		if spec == "" || provider != "" && s.Provider() != provider {
			continue
		}
		if u.web {
			spec = trimDefaultPort(spec, u.scheme)
		}

		var r string
		if u.web {
			full := u.hostport + "/" + u.path
			if len(full) <= len(spec)+1 || !strings.EqualFold(full[:len(spec)+1], spec+"/") {
				continue
			}
			r = full[len(spec)+1:]
		} else if strings.EqualFold(hostnameOf(spec), u.host) {
			r = u.path
		} else {
			continue
		}

		o := ownsRepo(s, r)
		if !ok || o && !owned || o == owned && len(spec) > len(bestSpec) {
			src, rest, owned, ok, bestSpec = s, r, o, true, spec
		}
	}
	return src, rest, owned, ok
}

// trimDefaultPort returns the host of a source (git.example.com:443/gitlab)
// without the default port of the scheme of a URL, as a URL of it has none.
func trimDefaultPort(spec, scheme string) string {
	hostport, base, hasBase := strings.Cut(spec, "/")
	host, port, err := net.SplitHostPort(hostport)
	if err != nil || (scheme != "https" || port != "443") && (scheme != "http" || port != "80") {
		return spec
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if hasBase {
		return host + "/" + base
	}
	return host
}

// hostnameOf returns the name of the host of a source's host, without its port
// and base path.
func hostnameOf(spec string) string {
	spec, _, _ = strings.Cut(spec, "/")
	if h, _, err := net.SplitHostPort(spec); err == nil {
		return h
	}
	return spec
}

// credentials matches the user and password of a URL (https://user:pass@host),
// up to the last @ of its authority: a user may be an email address, whose @ is
// not escaped. A user has no whitespace ("https://github.com is down, mail
// admin@corp.com" has no user). A malformed password may contain spaces or
// tabs, but not start with one, and a colon
// that is followed by one is punctuation of a message ("https://host: token of
// user@corp.com expired"), where the URL has ended.
var credentials = regexp.MustCompile(`(://)[^/\s:]*(?::(?:[^\s/:](?:[^/\r\n:]|:[^\s/])*)?:?)?@`)

// RedactURLs returns s without the user and password of the URLs in it, so that
// a message doesn't print a secret that was put in a URL.
func RedactURLs(s string) string {
	return credentials.ReplaceAllString(s, "${1}***@")
}

// adoPath turns the path of an Azure DevOps URL into <org>/<project>/<name>:
//
//	https://dev.azure.com/org/project/_git/repo        -> org/project/repo
//	https://dev.azure.com/org/_git/repo                -> org/repo/repo
//	https://org.visualstudio.com/project/_git/repo     -> org/project/repo
//	https://org.visualstudio.com/DefaultCollection/project/_git/repo
//	                                                   -> org/project/repo
//	git@ssh.dev.azure.com:v3/org/project/repo          -> org/project/repo
func adoPath(host, path string) (string, error) {
	if unescaped, err := url.PathUnescape(path); err == nil {
		path = unescaped
	}
	if host == "ssh.dev.azure.com" || host == "vs-ssh.visualstudio.com" {
		return strings.TrimPrefix(path, "v3/"), nil
	}

	// The organization of an older URL is its host
	if org, ok := strings.CutSuffix(host, ".visualstudio.com"); ok {
		if len(path) > len("DefaultCollection/") && strings.EqualFold(path[:len("DefaultCollection/")], "DefaultCollection/") {
			path = path[len("DefaultCollection/"):]
		}
		path = org + "/" + path
	}

	owner, name, found := strings.Cut(path, "/_git/")
	if !found {
		return "", fmt.Errorf("%q is not an Azure DevOps repository: it takes https://dev.azure.com/<org>/<project>/_git/<name>", path)
	}
	// The project of a repository of the name of its own is not in the URL
	if !strings.Contains(owner, "/") {
		owner += "/" + name
	}
	return owner + "/" + name, nil
}

// CheckRefCLI returns an error if the CLI of the provider is not installed.
func CheckRefCLI(ref RepoRef) error {
	var cli string
	var err error
	switch ref.Provider {
	case "github":
		cli, err = "gh", github.CheckGhAvailable()
	case "gitea":
		cli, err = "gt", gitea.CheckGtAvailable()
	case "gitlab":
		cli, err = "glab", gitlab.CheckGlabAvailable()
	case "ado":
		cli, err = "az", ado.CheckAzAvailable()
	default:
		return fmt.Errorf("%q is not a provider", ref.Provider)
	}
	if err != nil {
		// az that is found has no extension: its own error says what to do
		if _, notFound := exec.LookPath(cli); notFound == nil {
			return err
		}
		// Of the CLI that is not found, not of a source: there may be none
		return fmt.Errorf("`%s` is not on PATH, and the repository is fetched with it: install it and log in", cli)
	}
	return nil
}

// providerRunners run the CLIs of the providers. Nil is the CLI itself; tests
// replace them.
var providerRunners struct {
	github github.Runner
	gitea  gitea.Runner
	gitlab gitlab.Runner
	ado    ado.Runner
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
	var rejected []string
	switch ref.Provider {
	case "github":
		r, err := github.GetRepo(ctx, ref.Host, ref.Path, providerRunners.github)
		if err != nil {
			return Project{}, nil, err
		}
		opts := src.ToGitHubMapOptions()
		if opts.Protocol == "" && keepURL == "" {
			host, _, ok := parseGitURL(r.CloneURL)
			if !ok {
				host, _, _ = parseGitURL(r.SSHURL)
			}
			if opts.Protocol, err = github.GitProtocol(ctx, host, providerRunners.github); err != nil {
				return Project{}, nil, protocolError(err)
			}
		}
		p = ProjectFromGitHubRepo(r, opts)

	case "gitea":
		r, err := gitea.GetRepo(ctx, ref.Host, ref.Path, providerRunners.gitea)
		if err != nil {
			return Project{}, nil, err
		}
		opts := src.ToGiteaMapOptions()
		if opts.Protocol == "" && keepURL == "" {
			if opts.Protocol, err = gitea.GitProtocol(ctx, ref.Host, providerRunners.gitea); err != nil {
				return Project{}, nil, protocolError(err)
			}
		}
		p = ProjectFromGiteaRepo(r, opts)

	case "gitlab":
		host := ref.Host
		if host == "" {
			host = gitlab.Host(ctx, providerRunners.gitlab)
		}
		r, err := gitlab.GetRepo(ctx, host, ref.Path, providerRunners.gitlab)
		if err != nil {
			return Project{}, nil, err
		}
		opts := src.ToGitLabMapOptions()
		if opts.Protocol == "" && keepURL == "" {
			if opts.Protocol, err = gitlab.GitProtocol(ctx, host, providerRunners.gitlab); err != nil {
				return Project{}, nil, protocolError(err)
			}
		}
		p = ProjectFromGitLabRepo(r, opts)
		// The mapping leaves out the topics that can't be written as tags, and
		// doesn't say which
		if !opts.NoTopicTags {
			for _, t := range r.RepoTopics() {
				if validateTag(t) != nil {
					rejected = append(rejected, t)
				}
			}
		}

	case "ado":
		org, rest, _ := strings.Cut(ref.Path, "/")
		project, name, _ := strings.Cut(rest, "/")
		r, err := ado.GetRepo(ctx, org, project, name, providerRunners.ado)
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
	// The URL of the protocol is not always in the answer: a project without a
	// URL can't be cloned
	if p.URL == "" {
		return Project{}, nil, fmt.Errorf("%s has no clone URL in the answer of its provider: add it with its URL", ref.Path)
	}

	// A tag that can't be written to the config (a free-text topic) is left
	// out, and reported
	dropped := rejected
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
