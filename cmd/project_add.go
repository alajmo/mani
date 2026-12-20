package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
)

func projectAddCmd(config *dao.Config, configErr *error) *cobra.Command {
	var name, path, url, desc, tags, provider string
	var noFetch, doSync bool

	cmd := cobra.Command{
		Use:   "add <name|url|owner/repo>",
		Short: "Add a project to mani.yaml",
		Long: `Add a project to mani.yaml.

The argument is one of:

  - A git URL (https://…, ssh://…, git@host:org/repo.git, host.tld:org/repo.git)
    is recorded as the project's url and the project name is derived from the
    repo (the final path segment, minus ".git"). Override the derived name with
    --name. An ssh host alias without a dot (work:org/repo) is taken for a
    name: write it as git@work:org/repo, or pass it with --url.
  - <owner>/<repo> (alajmo/mani) is a repository of a provider, which gives
    the url (described below).
  - A plain name, which needs --url to supply the repository.

A project name can't have a quote or a bracket (' " [ ] { }), nor be a name
that YAML reads as another value (1.0 is the number 1, True the boolean true, ~
null), and a tag can't have a '.

The description and tags of the repository are fetched from its provider, with
the CLI of the provider (gh, glab, gt, az) that is logged in to it. --desc and
--tags are used instead of what is fetched, and --no-fetch skips it. The tags
are the kinds that the 'tags_from' of the repository's source lists, else the
top-level 'tags_from' of mani.yaml, else all of them (archived, fork,
visibility and topics). The description is left out with 'fetch_desc: false', in
the source or at the top level. A repository that can't be fetched (no CLI, no
access, a host that isn't known, a setting in the config that isn't valid) is
added without them, and a warning says why. A tag that can't be written to the
config is left out, with a warning.

A URL of a host that isn't one of a provider's (a self-hosted GitHub, GitLab or
Gitea) is added with a warning that says so, and nothing is fetched: say its
provider with --provider (gitlab, gitea, forgejo, codeberg, github or ado), or
list it in 'sources:' with a 'host:' (with its port and base path, as in
git.example.com:8443 or git.example.com/gitlab, when it has them). A URL of
Bitbucket, sourcehut or Gitee is added without a warning, as there is no
provider for them.

A GitLab source of no host is of the host that glab is set to (GITLAB_HOST, else
its config, else gitlab.com), as 'mani refresh' lists it, and no other. A source
of GitHub or Gitea of no host is of the host that gh or gt is set to, which mani
can't read: it is of a repository of its owner on any host. A Gitea or Forgejo
instance served over http is fetched over http, the others over https. Only
the 'sources:' of the config that is edited are read, not those of an imported
config.

The name and directory of the project don't depend on the fetch: they are the
name of the repository, under the 'path' of its source, as 'mani refresh' gives
them (backend/api for a repository of a GitLab subgroup of the source).
A URL keeps the name that it has, whatever spelling the provider has. Nothing is
fetched for a name with --url: that is the project as it is given.

<owner>/<name> adds a repository by name: of the source in 'sources:' that is
of the owner, else of GitHub. --provider says another provider (gitlab, gitea,
forgejo, codeberg or ado), and for a self-hosted host. Its url is the provider's,
with the protocol of the source, else the one that the CLI is set to.

The project is appended to the 'projects:' mapping, and cloned as 'mani sync'
clones it. With --sync=false only mani.yaml is edited, and the project is cloned
on the next 'mani sync'. A clone that fails is an error, but the project stays in
mani.yaml: 'mani sync <name>' clones it again. Comments and formatting elsewhere
in mani.yaml are preserved.`,

		Example: `  # Add from a URL — name is derived (-> "mani"), description and tags are fetched
  mani project add https://github.com/alajmo/mani.git

  # Add a repository by its owner and name
  mani project add alajmo/mani

  # The same, with the shortcut
  mani add alajmo/mani

  # Add from a self-hosted GitLab or Gitea, and without fetching anything
  mani project add https://git.example.com/team/api.git --provider gitlab
  mani project add https://github.com/alajmo/mani.git --no-fetch

  # Add from a URL but choose the name
  mani project add https://github.com/alajmo/mani.git --name kaka

  # Add by name with an explicit url and tags
  mani project add my-repo --url git@github.com:org/my-repo.git --tags backend

  # Add a remote, cloned to a custom path with a description
  mani project add my-lib --url git@github.com:org/my-lib.git --path ./libs/my-lib --desc "shared lib"`,

		Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			core.CheckIfError(*configErr)

			arg := args[0]
			var p dao.Project

			isURL := dao.IsRemoteURL(arg)
			// owner/repo, when there is no url to say what the argument is of
			shorthand := !isURL && url == "" && isRepoShorthand(arg)

			if isURL && url != "" {
				core.CheckIfError(fmt.Errorf("url given both as the argument and --url; pass just one"))
			}
			if provider != "" && !dao.ValidProvider(provider) {
				core.CheckIfError(fmt.Errorf("unknown provider %q: it takes %s", provider, strings.Join(dao.Providers, ", ")))
			}
			if provider != "" && !isURL && !shorthand {
				core.CheckIfError(fmt.Errorf("--provider is for a URL, or an <owner>/<repo>: a name with --url is not fetched"))
			}
			if shorthand && noFetch {
				core.CheckIfError(fmt.Errorf("%q is a repository of a provider, which --no-fetch doesn't ask: pass its URL", arg))
			}

			descGiven, tagsGiven := cmd.Flags().Changed("desc"), cmd.Flags().Changed("tags")
			p.Desc = desc
			if tags != "" {
				p.Tags = splitTags(tags)
			}

			// A URL has nothing to fetch when both of what it gives are
			wantFetch := !noFetch && (shorthand || !descGiven || !tagsGiven)

			// The repository of the project, as the config and the argument say
			// what it is: no request is made, so the name and the directory of
			// the project don't depend on the provider answering
			var ref *dao.RepoRef
			var settings dao.AddSettings
			if isURL || shorthand {
				r, s, err := resolveRepo(config.Path, arg, provider)
				switch {
				case err == nil:
					ref, settings = &r, s
				case shorthand:
					core.CheckIfError(shorthandError(err))
				case wantFetch && (!dao.IsUnknownProvider(err) || !dao.IsPlainGitHost(err)):
					// A host of no provider that mani knows is said, with
					// what to do: it may be a self-hosted GitHub or GitLab. A
					// git server that has no provider is no reason to warn
					warnNotFetched(arg, err)
				}
			}
			// Nothing to ask for when what the project gets is given, or left out
			if ref != nil && !shorthand && !settings.Wants(*ref, descGiven, tagsGiven) {
				wantFetch = false
			}

			switch {
			case isURL:
				p.URL = arg
				p.Name = name
				if p.Name == "" && ref != nil {
					p.Name = ref.ProjectName()
				} else if p.Name == "" {
					p.Name = dao.ProjectNameFromURL(arg)
				}
				if p.Name == "" {
					core.CheckIfError(errors.New("could not derive a project name from the URL; pass --name"))
				}
			case shorthand:
				// The url is the provider's, below
				p.Name = name
				if p.Name == "" {
					p.Name = ref.ProjectName()
				}
			default:
				if name != "" && name != arg {
					core.CheckIfError(fmt.Errorf("project name given twice: %q (argument) and %q (--name)", arg, name))
				}
				p.Name = arg
				p.URL = url
			}

			if p.URL == "" && !shorthand {
				core.CheckIfError(fmt.Errorf("a project url is required — pass a repository URL as the argument, or a name with --url"))
			}

			p.Path = p.Name
			if ref != nil {
				p.Path = ref.ProjectPath(p.Name)
			}
			if path != "" {
				p.Path = path
			}

			// What the project can't be is known before the provider is asked
			checkFree := func() {
				if _, err := config.GetProject(p.Name); err == nil {
					core.CheckIfError(&core.ProjectAlreadyExists{Name: p.Name})
				}
				core.CheckIfError(dao.CheckProjectPath(config.Path, p, config.ProjectList))
			}
			checkFree()

			if ref != nil && wantFetch {
				keepURL := ""
				if isURL {
					keepURL = arg
				}
				fetched, dropped, err := fetchMetadata(*ref, settings, keepURL)
				switch {
				case err == nil:
					if shorthand {
						p.URL = fetched.URL
					}
					if !descGiven {
						p.Desc = fetched.Desc
					}
					if !tagsGiven {
						p.Tags = fetched.Tags
					}
					// The spelling of an <owner>/<name> that was typed in another
					// case is the repository's. A URL keeps its name, so that it is
					// the same project with the provider asked, or not
					if shorthand && name == "" && fetched.Name != p.Name && strings.EqualFold(fetched.Name, p.Name) {
						p.Name = fetched.Name
						if path == "" {
							p.Path = ref.ProjectPath(p.Name)
						}
						checkFree()
					}
					// Only of the tags that are used
					if len(dropped) > 0 && !tagsGiven {
						fmt.Fprintln(os.Stderr, dao.RedactURLs(fmt.Sprintf("warning: left out the tags %s of %s: they can't be written to the config. Add them by hand, in quotes", strings.Join(dropped, ", "), arg)))
					}
				case shorthand:
					core.CheckIfError(shorthandError(err))
				default:
					warnNotFetched(arg, err)
				}
			}

			core.CheckIfError(dao.AddProject(config.Path, p, config.ProjectList))

			fmt.Printf("Added project `%s` to %s\n", p.Name, config.Path)

			if doSync {
				// The config that was edited, as `mani sync` reads it
				edited, err := dao.ReadConfig(configFilepath, userConfigPath, color)
				core.CheckIfError(err)
				if err := syncProjects(&edited, []string{p.Name}, core.ProjectFlags{}, core.SyncFlags{Forks: 4}, core.SetSyncFlags{}); err != nil {
					// The project is in the config: adding it again is an error
					core.CheckIfError(fmt.Errorf("%w\nthe project is added to %s, and is cloned by `mani sync %s`", err, config.Path, p.Name))
				}
			}
		},
		DisableAutoGenTag: true,
	}

	cmd.Flags().StringVar(&name, "name", "", "project name (defaults to the repo name derived from a URL argument)")
	cmd.Flags().StringVar(&path, "path", "", "local directory path, relative to project_dir (defaults to the project name, under the path of its source)")
	cmd.Flags().StringVar(&url, "url", "", "git repository URL (cloned after the project is added, unless --sync=false)")
	cmd.Flags().StringVar(&desc, "desc", "", "project description (instead of the one fetched)")
	cmd.Flags().StringVar(&tags, "tags", "", "comma-separated tags (instead of the ones fetched)")
	cmd.Flags().StringVar(&provider, "provider", "", "provider of a URL or an <owner>/<repo>, for a self-hosted host or a repository of none of the sources: github, gitlab, gitea, forgejo, codeberg or ado")
	cmd.Flags().BoolVar(&noFetch, "no-fetch", false, "don't fetch the description and tags from the provider")
	cmd.Flags().BoolVar(&doSync, "sync", true, "clone the project after adding it, as 'mani sync' does (--sync=false only edits mani.yaml)")

	return &cmd
}

// addShortcutCmd is `mani add`, the shortcut for `mani project add`.
func addShortcutCmd(config *dao.Config, configErr *error) *cobra.Command {
	cmd := projectAddCmd(config, configErr)
	cmd.Short = "Add a project to mani.yaml (shortcut for 'mani project add')"
	return cmd
}

// splitTags parses a comma-separated --tags value into a trimmed,
// empty-skipping slice.
func splitTags(s string) []string {
	var out []string
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// isRepoShorthand reports whether arg is <owner>/<repo> of a provider, and not
// a path of the file system (./libs/x, ../x, /srv/x, ~/x).
func isRepoShorthand(arg string) bool {
	// A : is of a URL, or of an ssh host alias (work:owner/repo), which is a
	// name. An @ is not: a repository of Azure DevOps may have one
	// (acme/Malmö/service@v2)
	if !strings.Contains(arg, "/") || strings.ContainsAny(arg, `\:`) {
		return false
	}
	return !strings.HasPrefix(arg, ".") && !strings.HasPrefix(arg, "/") && !strings.HasPrefix(arg, "~")
}

// resolveRepo works out which repository of which provider target is, with the
// settings of the config at configPath. It makes no request.
func resolveRepo(configPath, target, provider string) (dao.RepoRef, dao.AddSettings, error) {
	settings, err := dao.ReadAddSettings(configPath)
	if err != nil {
		return dao.RepoRef{}, dao.AddSettings{}, err
	}
	settings.ResolveHosts(target, provider)
	ref, err := dao.ParseRepoRef(target, provider, settings.Sources)
	return ref, settings, err
}

// shorthandError says what an <owner>/<repo> that can't be added is: it may be a
// name, which takes --url, as it was before it was a repository of a provider.
func shorthandError(err error) error {
	return fmt.Errorf("%w\n(a name that is not a repository of a provider is added with --url: mani add <name> --url <url>)", redacted(err))
}

// redacted returns err without the credentials of the URLs in its message.
func redacted(err error) error {
	return errors.New(dao.RedactURLs(err.Error()))
}

// warnNotFetched says that the description and tags of target are not fetched:
// the project is added without them.
func warnNotFetched(target string, err error) {
	// A parse error can leave the boundary between credentials and host unclear.
	if strings.Contains(target, "://") {
		if u, parseErr := url.Parse(target); parseErr != nil || u.Hostname() == "" {
			target = "the repository"
		}
	}
	fmt.Fprintln(os.Stderr, dao.RedactURLs(fmt.Sprintf("warning: the description and tags of %s are not fetched: %v", target, err)))
}

// fetchMetadata asks the provider of the repository for it. It returns the
// tags that it left out, as they can't be written to the config.
func fetchMetadata(ref dao.RepoRef, settings dao.AddSettings, keepURL string) (dao.Project, []string, error) {
	if err := dao.CheckRefCLI(ref); err != nil {
		return dao.Project{}, nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	fetched, dropped, err := dao.FetchProject(ctx, ref, settings.Defaults, keepURL)
	if err != nil {
		if dao.IsRepoNotFound(ref, err) {
			err = fmt.Errorf("%s was not found, or the account that its CLI is logged in as can't see it: %w", ref.Path, err)
		}
		return dao.Project{}, nil, err
	}
	return fetched, dropped, nil
}
