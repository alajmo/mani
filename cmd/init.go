package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
	"github.com/alajmo/mani/core/exec"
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
  - gitea/<name>, forgejo/<name>,
    codeberg/<name>               auto-detect (all Gitea-compatible) (requires 'tea')
  - gitea-org/<name>, forgejo-org/<name>, codeberg-org/<name>        (requires 'tea')
  - gitea-user/<name>, forgejo-user/<name>, codeberg-user/<name>    (requires 'tea')

With --source, the repositories that are cloned locally already are not added,
unless --auto-discovery is given. 'mani refresh' adds them later, as it does
for every repository that is cloned by hand: set 'auto_discovery: false' in
mani.yaml to keep them out.

A repository whose name or directory is in use is not added, and is listed with
what is in its way: nothing is renamed to make it fit. With --auto-discovery
that is a repository of the source whose directory holds a clone of another
repository, or a local repository with the name of another project.

Archived repositories are left out unless --exclude-archived=false is given,
and forks are added unless --exclude-forks is given. --exclude-repos leaves
repositories out by name, and --exclude-topics by topic. They are all written
to the 'exclude:' block of the source, which 'mani refresh' follows, and a
clone of a repository that is left out is not added either.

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

  # Initialize from a GitHub org, placing all repos under a common path
  mani init --source github/my-org --source-path my-org

  # Initialize from a Gitea org, including archived repos
  mani init --source gitea/my-org --exclude-archived=false

  # Initialize from a GitHub org, without forks, sandbox repos, and repos with the topic deprecated
  mani init --source github/my-org --exclude-forks --exclude-repos 'sandbox-*' --exclude-topics deprecated

  # Initialize from a GitHub org with a smaller limit and no tags of topics
  mani init --source github/my-org --limit 50 --include-topic-tags=false

  # Initialize without auto-discovering projects
  mani init --auto-discovery=false

  # Initialize without updating .gitignore
  mani init --sync-gitignore=false`,

		Args: cobra.MaximumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			// The flags that say what is fetched from a source
			if initFlags.Source == "" {
				for _, flag := range []string{"source-path", "limit", "include-tags", "include-topic-tags", "exclude-archived", "exclude-forks", "exclude-repos", "exclude-topics"} {
					if cmd.Flags().Changed(flag) {
						core.CheckIfError(fmt.Errorf("--%s requires --source", flag))
					}
				}
			}

			// The tags of topics are among the tags
			if !initFlags.IncludeTags && initFlags.IncludeTopicTags && cmd.Flags().Changed("include-topic-tags") {
				core.CheckIfError(fmt.Errorf("--include-topic-tags is given with --include-tags=false: no tags are written, also not those of topics"))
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

			printNotAdded(notAdded, "")
		},
		DisableAutoGenTag: true,
	}

	cmd.Flags().BoolVar(&initFlags.AutoDiscovery, "auto-discovery", true, "discover local Git repositories and add them to mani.yaml (off with --source, unless given)")
	cmd.Flags().BoolVarP(&initFlags.SyncGitignore, "sync-gitignore", "g", true, "synchronize .gitignore file")

	cmd.Flags().StringVar(&initFlags.Source, "source", "", "remote source to scaffold projects from (e.g. github/my-org, gitea/foo, codeberg/joe)")
	cmd.Flags().StringVar(&initFlags.SourcePath, "source-path", "", "common path prefix under which the source's projects are placed")
	cmd.Flags().IntVar(&initFlags.Limit, "limit", 1000, "maximum number of repositories to fetch from the remote source")
	cmd.Flags().BoolVar(&initFlags.IncludeTags, "include-tags", true, "write tags on the projects: archived, fork, the visibility and the topics of a repository")
	cmd.Flags().BoolVar(&initFlags.IncludeTopicTags, "include-topic-tags", true, "write the topics of a repository among the tags of its project")
	cmd.Flags().BoolVar(&initFlags.ExcludeArchived, "exclude-archived", true, "leave out the archived repositories of the source (--exclude-archived=false to add them)")
	cmd.Flags().BoolVar(&initFlags.ExcludeForks, "exclude-forks", false, "leave out the forks of the source")
	cmd.Flags().StringSliceVar(&initFlags.ExcludeRepos, "exclude-repos", nil, "repositories of the source to leave out, by name or glob pattern (comma-separated)")
	cmd.Flags().StringSliceVar(&initFlags.ExcludeTopics, "exclude-topics", nil, "leave out the repositories of the source with one of these topics (comma-separated)")

	return &cmd
}
