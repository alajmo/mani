package cmd

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
	"github.com/alajmo/mani/core/exec"
	"github.com/alajmo/mani/core/sources"
)

func initCmd() *cobra.Command {
	var initFlags core.InitFlags

	cmd := cobra.Command{
		Use:   "init",
		Short: "Initialize a mani repository",
		Long: `Initialize a mani repository.

Creates a new mani repository by generating a mani.yaml configuration file
and a .gitignore file in the current directory.

With --source <provider>/<name>, mani fetches repositories from a remote
source and scaffolds mani.yaml from them. The query is persisted in a
'sources:' block so 'mani refresh' can pick up new repos later.

Supported providers:
  - github/<name>                 auto-detect org or user           (requires 'gh')
  - github-org/<name>             explicit organization             (requires 'gh')
  - github-user/<name>            explicit user                     (requires 'gh')
  - gitlab/<name>                 auto-detect group or user         (requires 'glab')
  - gitlab-group/<name>           explicit group, or a subgroup:
                                  gitlab-group/<group>/<subgroup>   (requires 'glab')
  - gitlab-user/<name>            explicit user                     (requires 'glab')
  - gitea/<name>, forgejo/<name>,
    codeberg/<name>               auto-detect (all Gitea-compatible) (requires 'gt')
  - gitea-org/<name>, forgejo-org/<name>, codeberg-org/<name>        (requires 'gt')
  - gitea-user/<name>, forgejo-user/<name>, codeberg-user/<name>    (requires 'gt')
  - ado/<name>                     auto-detect: all projects in org  (requires 'az')
  - ado-org/<name>                 explicit: all projects in org     (requires 'az')
  - ado/<org>/<project>,
    ado-project/<org>/<project>    single project                    (requires 'az')

'glab' is the GitLab CLI (https://gitlab.com/gitlab-org/cli). gitlab/ lists the
repositories of the host that glab is set to: GITLAB_HOST, else the host of its
config, else gitlab.com. It is written to the 'host:' of the source, so that
'mani refresh' lists the same instance on every machine. The repositories of a
group are those of its subgroups as well: a repository is named after its path
in the group (backend/api), and is cloned in that directory.

'gt' is the Gitea CLI (https://gitea.com/gitea/cli). codeberg/ lists the
repositories of codeberg.org, with gt's account there ('gt auth login --host
https://codeberg.org'). gitea/ and forgejo/ list those of gt's default
instance.

'az' is the Azure CLI with the 'azure-devops' extension
(https://docs.microsoft.com/en-us/cli/azure/install-azure-cli).
ado/ lists all repositories across all projects in the organization
('az devops login --org https://dev.azure.com/<org>', or
AZURE_DEVOPS_EXT_PAT). A single project is listed with ado/<org>/<project>.
Cross-project repositories with the same name are not added (use
ado/<org>/<project> or exclude.repos for those that collide).

With --source, the repositories that are cloned locally already are not added,
unless --auto-discovery is given. Without discovery (with --source, or with
--auto-discovery=false), 'auto_discovery: false' is written to mani.yaml, so
that 'mani refresh' doesn't add them either. Set it to true to add them, and
every repository that is cloned by hand.

A repository whose name or directory is in use is not added, and is listed with
what is in its way: nothing is renamed to make it fit. That is a repository of
the source whose directory holds something other than a clone of it (a clone
of another repository, or a directory of the workspace), or a local repository
with the name of another project: of two clones of one name, the first one
found keeps it. A project name can't have a quote or a bracket (' " [ ] { }),
nor be a name that YAML reads as another value (1.0 is the number 1, True the
boolean true, ~ null): a repository with such a name is listed as well. With
--auto-discovery, a repository of the source that is cloned in another
directory than its own (as with --source-path) is listed too, also when its own
directory or its name is in use, with the command that adds it in that
directory: added, it would be cloned a second time.

Archived repositories are left out unless --exclude-archived=false is given,
and forks are added unless --exclude-forks is given. --exclude-repos leaves
repositories out by name, and --exclude-topics by topic. They are all written
to the 'exclude:' block of the source, which 'mani refresh' follows, and a
clone of a repository that is left out is not added either. Nor is a clone of a
repository that is gone upstream, as the listing of the account that is logged
in shows: it is listed, with the command that adds it, as a repository that
the token of the provider's CLI can't see is missing from the listing as well.

The projects get the URL that the provider's CLI clones with: its git_protocol
('gh config get git_protocol -h github.com', 'glab config get git_protocol
--host gitlab.com', 'gt config get git_protocol'),
ssh or https, unless --protocol is given. 'az' has no git_protocol: ado/
sources get https URLs unless --protocol ssh is given. It is written to the
'protocol:' of the source, so that 'mani refresh' gives new projects the same
URLs on every machine.

The projects get tags from their repository: archived, fork, its visibility
(public, private, internal) and its topics. --tags-from says which of them, and
is written to 'tags_from:' of the source.

The provider's CLI must be installed and authenticated before use.
The auto-detect form (github/, gitea/, …) probes the org endpoint first
and falls back to the user endpoint; explicit -org/-user forms skip the
probe and go directly to the right endpoint.`,

		Example: `  # Initialize with default settings (local auto-discovery)
  mani init

  # Initialize from a GitHub organization
  mani init --source github/my-org

  # Initialize from a Codeberg user
  mani init --source codeberg/some-user

  # Initialize from a GitLab group, with its subgroups
  mani init --source gitlab/my-group

  # Initialize from a GitLab subgroup
  mani init --source gitlab/my-group/backend

  # Initialize from a GitHub org, placing all repos under a common path
  mani init --source github/my-org --source-path my-org

  # Initialize from a Gitea org, including archived repos
  mani init --source gitea/my-org --exclude-archived=false

  # Initialize from a GitHub org, without forks, sandbox repos, and repos with the topic deprecated
  mani init --source github/my-org --exclude-forks --exclude-repos 'sandbox-*' --exclude-topics deprecated

  # Initialize from a GitHub org with a smaller limit, tagging projects only with their topics
  mani init --source github/my-org --limit 50 --tags-from topics

  # Initialize from a GitHub org, without tags
  mani init --source github/my-org --tags-from=

  # Initialize from a Codeberg user, with https URLs
  mani init --source codeberg/some-user --protocol https

  # Initialize from an Azure DevOps organization
  mani init --source ado/my-org

  # Initialize from a single Azure DevOps project
  mani init --source ado/my-org/main

  # Initialize without auto-discovering projects
  mani init --auto-discovery=false

  # Initialize without updating .gitignore
  mani init --sync-gitignore=false`,

		Args: cobra.MaximumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			// The flags that say what is fetched from a source
			if initFlags.Source == "" {
				for _, flag := range []string{"source-path", "limit", "protocol", "tags-from", "exclude-archived", "exclude-forks", "exclude-repos", "exclude-topics"} {
					if cmd.Flags().Changed(flag) {
						core.CheckIfError(fmt.Errorf("--%s requires --source", flag))
					}
				}
			}

			// Empty would be the protocol of the provider's CLI
			if cmd.Flags().Changed("protocol") && initFlags.Protocol == "" {
				core.CheckIfError(fmt.Errorf("--protocol has no value: it takes ssh or https"))
			}

			initFlags.AutoDiscoverySet = cmd.Flags().Changed("auto-discovery")

			foundProjects, notAdded, err := dao.InitMani(args, initFlags)
			core.CheckIfError(err)

			// Only print the discovered-from-disk list when we did a
			// local discovery walk. In --source mode the projects came
			// from GitHub, not the filesystem.
			if initFlags.AutoDiscovery && initFlags.Source == "" {
				exec.PrintProjectInit(foundProjects)
			}

			// The clones of repositories that are gone upstream are listed
			// on their own
			var gone, others []dao.Conflict
			for _, c := range notAdded {
				if c.Gone {
					gone = append(gone, c)
				} else {
					others = append(others, c)
				}
			}
			// The commands that are printed add to the new config, which is
			// not found from here when it is made in another directory
			config := ""
			if len(args) > 0 && filepath.Clean(args[0]) != "." {
				config = filepath.Join(args[0], "mani.yaml")
			}
			printGoneClones(gone, "", config)
			printNotAdded(others, "", config)
		},
		DisableAutoGenTag: true,
	}

	cmd.Flags().BoolVar(&initFlags.AutoDiscovery, "auto-discovery", true, "discover local Git repositories and add them to mani.yaml (off with --source, unless given)")
	cmd.Flags().BoolVarP(&initFlags.SyncGitignore, "sync-gitignore", "g", true, "synchronize .gitignore file")

	cmd.Flags().StringVar(&initFlags.Source, "source", "", "remote source to scaffold projects from (e.g. github/my-org, gitlab/my-group, gitea/foo, codeberg/joe, ado/my-org)")
	cmd.Flags().StringVar(&initFlags.SourcePath, "source-path", "", "common path prefix under which the source's projects are placed")
	cmd.Flags().IntVar(&initFlags.Limit, "limit", 1000, "maximum number of repositories to add from the remote source (excluded ones don't count)")
	cmd.Flags().StringVar(&initFlags.Protocol, "protocol", "", "the URLs that the projects get: ssh or https (default: the git_protocol of the provider's CLI, https for ado sources)")
	cmd.Flags().StringSliceVar(&initFlags.TagsFrom, "tags-from", slices.Clone(sources.AllTagKinds), "the tags that the projects get: archived, fork, visibility and topics (comma-separated, empty for none)")
	cmd.Flags().BoolVar(&initFlags.ExcludeArchived, "exclude-archived", true, "leave out the archived repositories of the source (--exclude-archived=false to add them)")
	cmd.Flags().BoolVar(&initFlags.ExcludeForks, "exclude-forks", false, "leave out the forks of the source")
	cmd.Flags().StringSliceVar(&initFlags.ExcludeRepos, "exclude-repos", nil, "repositories of the source to leave out, by name or glob pattern (comma-separated)")
	cmd.Flags().StringSliceVar(&initFlags.ExcludeTopics, "exclude-topics", nil, "leave out the repositories of the source with one of these topics (comma-separated)")

	return &cmd
}
