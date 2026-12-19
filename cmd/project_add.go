package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
)

func projectAddCmd(config *dao.Config, configErr *error) *cobra.Command {
	var name, path, url, desc, tags, provider string
	var noFetch bool

	cmd := cobra.Command{
		Use:   "add <name|url|owner/repo>",
		Short: "Add a project to mani.yaml",
		Long: `Add a project to mani.yaml.

A repository URL is required — either as the argument or via --url:

  - A git URL (https://…, ssh://…, git@host:org/repo.git, host.tld:org/repo.git)
    is recorded as the project's url and the project name is derived from the
    repo (the final path segment, minus ".git"). Override the derived name with
    --name. An ssh host alias without a dot (work:org/repo) is taken for a
    name: write it as git@work:org/repo, or pass it with --url.
  - A plain name needs --url to supply the repository.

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
access, a host that isn't known) is added without them, and a warning says why.
Nothing is fetched for a name with --url: that is the project as it is given.

<owner>/<name> adds a repository by name: of the source in 'sources:' that is
of the owner, else of GitHub. --provider says another provider (gitlab, gitea,
forgejo, codeberg or ado), and for a self-hosted host. Its url is the provider's,
with the protocol of the source, else the one that the CLI is set to.

The project is appended to the 'projects:' mapping and cloned on the next
'mani sync'. Comments and formatting elsewhere in mani.yaml are preserved.`,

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

			// owner/repo, when there is no url to say what the argument is of
			shorthand := !dao.IsRemoteURL(arg) && url == "" && strings.Contains(arg, "/")

			if dao.IsRemoteURL(arg) {
				if url != "" {
					core.CheckIfError(fmt.Errorf("url given both as the argument and --url; pass just one"))
				}
				p.URL = arg
				if name != "" {
					p.Name = name
				} else {
					p.Name = dao.ProjectNameFromURL(arg)
				}
				if p.Name == "" {
					core.CheckIfError(fmt.Errorf("could not derive a project name from %q; pass --name", arg))
				}
			} else if shorthand {
				// Named and given its url by the provider, below
				p.Name = name
			} else {
				if name != "" && name != arg {
					core.CheckIfError(fmt.Errorf("project name given twice: %q (argument) and %q (--name)", arg, name))
				}
				p.Name = arg
				p.URL = url
			}

			if p.URL == "" && !shorthand {
				core.CheckIfError(fmt.Errorf("a project url is required — pass a repository URL as the argument, or a name with --url"))
			}

			descGiven, tagsGiven := cmd.Flags().Changed("desc"), cmd.Flags().Changed("tags")
			p.Desc = desc
			if tags != "" {
				p.Tags = splitTags(tags)
			}

			// The repository that the project is of, as the provider knows it
			target := p.URL
			if shorthand {
				target = arg
			}
			if shorthand && noFetch {
				core.CheckIfError(fmt.Errorf("%q is a repository of a provider, which --no-fetch doesn't ask: pass its URL", arg))
			}
			// With both given, a URL has nothing to fetch
			skip := noFetch || !shorthand && descGiven && tagsGiven
			if !skip && (shorthand || dao.IsRemoteURL(arg)) {
				keepURL := ""
				if !shorthand {
					keepURL = p.URL
				}
				if fetched, ok := fetchRepo(config.Path, target, keepURL, provider, shorthand); ok {
					if p.Name == "" {
						p.Name = fetched.Name
					}
					if shorthand {
						p.URL = fetched.URL
					}
					// What a source puts the path under
					p.Path = strings.TrimSuffix(fetched.Path, fetched.Name)
					if !descGiven {
						p.Desc = fetched.Desc
					}
					if !tagsGiven {
						p.Tags = fetched.Tags
					}
				}
			}

			if path != "" {
				p.Path = path
			} else {
				p.Path += p.Name
			}

			if _, err := config.GetProject(p.Name); err == nil {
				core.CheckIfError(&core.ProjectAlreadyExists{Name: p.Name})
			}

			core.CheckIfError(dao.AddProject(config.Path, p, config.ProjectList))

			fmt.Printf("Added project `%s` to %s\n", p.Name, config.Path)
		},
		DisableAutoGenTag: true,
	}

	cmd.Flags().StringVar(&name, "name", "", "project name (defaults to the repo name derived from a URL argument)")
	cmd.Flags().StringVar(&path, "path", "", "local directory path, relative to project_dir (defaults to the project name)")
	cmd.Flags().StringVar(&url, "url", "", "git repository URL (cloned on next sync)")
	cmd.Flags().StringVar(&desc, "desc", "", "project description (instead of the one fetched)")
	cmd.Flags().StringVar(&tags, "tags", "", "comma-separated tags (instead of the ones fetched)")
	cmd.Flags().StringVar(&provider, "provider", "", "provider of the repository, for a self-hosted host or an <owner>/<repo> of none of the sources: github, gitlab, gitea, forgejo, codeberg or ado")
	cmd.Flags().BoolVar(&noFetch, "no-fetch", false, "don't fetch the description and tags from the provider")

	return &cmd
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

// fetchRepo fetches the project of a repository from its provider, with the
// settings of the config at configPath. It reports false when it can't: for a
// URL a warning says why, as the project can be added without, and for an
// <owner>/<repo> that is an error, as nothing else says what it is.
func fetchRepo(configPath, target, keepURL, provider string, required bool) (dao.Project, bool) {
	fail := func(err error) (dao.Project, bool) {
		if required {
			core.CheckIfError(err)
		}
		fmt.Fprintf(os.Stderr, "warning: the description and tags of %s are not fetched: %v\n", target, err)
		return dao.Project{}, false
	}

	settings, err := dao.ReadAddSettings(configPath)
	core.CheckIfError(err)

	ref, err := dao.ParseRepoRef(target, provider, settings.Sources)
	if err != nil {
		return fail(err)
	}
	if err := dao.CheckRefCLI(ref); err != nil {
		return fail(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	fetched, err := dao.FetchProject(ctx, ref, settings.Defaults, keepURL)
	if err != nil {
		if dao.IsRepoNotFound(ref, err) {
			err = fmt.Errorf("%s was not found, or the account that its CLI is logged in as can't see it: %w", ref.Path, err)
		}
		return fail(err)
	}
	return fetched, true
}
