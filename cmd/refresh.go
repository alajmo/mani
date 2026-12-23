package cmd

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
)

func refreshCmd(config *dao.Config, configErr *error) *cobra.Command {
	var dryRun, prune, force, autoDiscovery bool

	cmd := cobra.Command{
		Use:   "refresh",
		Short: "Update mani.yaml with new projects from remote sources and local clones",
		Long: `Update the 'projects:' mapping in mani.yaml from two places:

  1. Remote sources — re-query each entry in the 'sources:' block and append
     any new upstream repositories.
  2. Local clones — when auto-discovery is on (the config's 'auto_discovery',
     true when it is not set, or --auto-discovery), walk the config directory
     for git repositories that aren't listed yet and append them (the same
     discovery 'mani init' performs). This is how a repo you 'git clone' into
     the workspace by hand gets picked up. A 'project_dir' outside the config
     directory is walked as well, unless it holds the config directory (..,
     ~): that would take in repositories of other workspaces.

Repositories that are projects in an imported config are listed already, and
are not added. New projects are added to the config that is refreshed, with a
path relative to its 'project_dir'.

By default, refresh only adds projects. Existing entries are left untouched —
any local edits (renames, custom tags, env, etc.) are preserved.

A project whose repository is gone upstream is reported as stale; use --prune
to also remove it. The projects that would be removed are listed first, and you
are asked to confirm, unless --force is given. Without a terminal to ask on
(in a script), the refresh stops with an error, and nothing is written: pass
--force. When the removal is declined, the refresh goes on as it does without
--prune. A project that a target or a task names is not removed: the refresh
stops with an error, also with --dry-run, and nothing is written.

A repository is only known to be gone when its source lists everything there
is: the repositories of the account that is logged in to the provider's CLI
(github/<you>). An organization, or another user, only lists what that account
can see, so a private repository may be missing from the listing and still
exist. Such a project is reported as possibly gone, and is never removed: use
'mani project rm' if it is gone.

Only projects of the host and owner of a source are considered, so projects
from a different remote (or discovered locally) are never removed. A repository
that the source leaves out (archived, a fork, or beyond its limit) still exists
and is not stale, and nothing is stale when a source returns no repositories.

Projects are matched on their repository, whichever form the URL has: a project
with an https URL is the same as the ssh URL that a source reports. The host of
an ssh URL is the one that ssh connects to ('ssh -G'): a clone through a host
alias of the ssh config (git@work:acme/api.git) is of the repository on the
host of the alias. A repository of a source that belongs in the directory of a
project is that project, also when the URLs differ. A repository on disk is a
project by its directory: a second clone of a remote, in another directory, is
added as a project of its own. The clone of a repository that is gone upstream
is not added again: it is listed, with the command that adds it, until the
clone is deleted or its name is excluded. A repository that the token of the
provider's CLI can't see (a fine-grained token, or GH_TOKEN in CI) is missing
from the listing, and is taken for gone as well.

A project has a name and a directory of its own. A new repository whose name
or directory is in use is not added, and nothing is renamed to make it fit: it
is listed as not added, with what is in its way. That is the case when two
sources have a repository of the same name (the first source in the config
keeps the name), when a project has the name already, or when the directory
holds something other than a clone of it: a clone of another repository, or
files that are not a git repository. A project name can't have a quote or a
bracket (' " [ ] { }), nor be a name that YAML reads as another value (1.0 is
the number 1, True the boolean true, ~ null), so a repository with such a name
is not added either. Add such a repository by hand under another name with
'mani project add', or leave it out with the 'exclude:' block of its source. It
is listed on every refresh until then. A config with a project of a name that
YAML reads as another value, quoted or not, is not refreshed: rename the
project.

A new repository of a source that is cloned in another directory than its own
(as when the source has a 'path:') is not added either: it would be cloned a
second time. It is listed with the 'mani project add' command that adds it in
the directory that it is cloned in, also when its own directory or its name is
in use.

A source leaves repositories out with its 'exclude:' block: its archived
repositories (unless 'archived: false'), its forks ('forks: true'), and
repositories by name (or glob pattern) and by topic. What a source leaves out
is never added, also not when a clone of it is on disk. A project that is there
already is kept.

  sources:
    - source: github/my-org
      exclude:
        archived: true
        forks: true
        repos: [sandbox, legacy-*]
        topics: [deprecated]

New projects of a source get the URL of its 'protocol:', ssh or https, and
without one the URL that the provider's CLI clones with (its git_protocol).

The 'sources:' block is optional: a config from a plain 'mani init' has none,
and refresh still picks up local clones. Sources do require the provider CLI
to be installed and authenticated:
  - github sources need 'gh'
  - gitlab sources need 'glab' (https://gitlab.com/gitlab-org/cli)
  - gitea/forgejo/codeberg sources need 'gt' (https://gitea.com/gitea/cli)
  - ado sources need 'az' with the 'azure-devops' extension
    (az devops login --org https://dev.azure.com/<org>, or AZURE_DEVOPS_EXT_PAT)`,

		Example: `  # Append new upstream repos and locally-cloned repos to projects:
  mani refresh

  # Show what would change without writing
  mani refresh --dry-run

  # Only re-query remote sources, skip local discovery
  mani refresh --auto-discovery=false

  # Also remove projects whose upstream repo is gone (prompts for confirmation)
  mani refresh --prune

  # Remove them without prompting
  mani refresh --prune --force`,

		Run: func(cmd *cobra.Command, args []string) {
			core.CheckIfError(*configErr)

			if force && !prune {
				core.CheckIfError(fmt.Errorf("--force requires --prune"))
			}

			// Only override the config's auto_discovery field when the user
			// actually passed --auto-discovery.
			var autoDiscoveryOverride *bool
			if cmd.Flags().Changed("auto-discovery") {
				autoDiscoveryOverride = &autoDiscovery
			}

			pruned := pruneNotRequested
			if prune {
				pruned = pruneConfirmed
			}

			// Asked with the projects that are gone upstream, before anything
			// is removed
			var confirmPrune func(gone []dao.Project) (bool, error)
			if prune && !force {
				confirmPrune = func(gone []dao.Project) (bool, error) {
					// The prompt is written to stdout, and answered on stdin.
					// Without a terminal there is no one to answer it: a
					// script passes --force
					if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
						names := make([]string, len(gone))
						for i, p := range gone {
							names[i] = "`" + p.Name + "`"
						}
						return false, fmt.Errorf("there is no terminal to confirm on: pass --force to remove the projects that are gone upstream (%s) without confirmation, or run without --prune. Nothing is written", strings.Join(names, ", "))
					}

					fmt.Printf("Gone upstream (%d):\n", len(gone))
					for _, p := range gone {
						fmt.Printf("  - %s\n", p.Name)
					}

					which := "these projects"
					if len(gone) == 1 {
						which = "this project"
					}
					ok := confirm(fmt.Sprintf("\nRemove %s from %s?", which, config.Path))
					fmt.Println()
					if !ok {
						pruned = pruneDeclined
					}
					return ok, nil
				}
			}

			// The projects of the loaded config, to know which repositories
			// are projects already, including those of imported configs
			res, err := dao.RefreshMani(config.Path, prune, dryRun, autoDiscoveryOverride, config, confirmPrune)
			core.CheckIfError(err)

			printRefreshSummary(res, pruned)
		},
		DisableAutoGenTag: true,
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would change but do not modify mani.yaml")
	cmd.Flags().BoolVar(&prune, "prune", false, "remove projects whose upstream repository no longer exists, after confirmation")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "skip the confirmation prompt of --prune")
	// Its default is the auto_discovery of the config: the value of the flag
	// is only used when it is given
	cmd.Flags().BoolVar(&autoDiscovery, "auto-discovery", false, "discover locally-cloned git repositories and add them to mani.yaml (default: the config's auto_discovery, which is true when it is not set)")

	return &cmd
}

// pruneOutcome is what became of the projects that are gone upstream.
type pruneOutcome int

const (
	pruneNotRequested pruneOutcome = iota // no --prune: they are reported as stale
	pruneConfirmed                        // removed (confirmed, --force, or reported by a dry run)
	pruneDeclined                         // listed, and the answer to the prompt was no
)

func printRefreshSummary(res *dao.RefreshResult, pruned pruneOutcome) {
	if res == nil {
		return
	}

	prefix := ""
	if res.DryRun {
		prefix = "[dry-run] "
	}

	// The config is only written when projects are added or removed
	name := filepath.Base(res.ConfigPath)
	switch {
	case len(res.Added) > 0 || len(res.Removed) > 0:
		fmt.Printf("%sRefreshed %s\n", prefix, res.ConfigPath)
	case len(res.Stale) == 0 && len(res.Unconfirmed) == 0 && len(res.Unresolved) == 0 && len(res.NotAdded) == 0 && len(res.GoneClones) == 0:
		fmt.Printf("%s%s is up to date.\n", prefix, name)
	default:
		// Nothing could be added, and what is gone upstream is kept
		fmt.Printf("%s%s is unchanged.\n", prefix, name)
	}

	if len(res.Added) > 0 {
		fmt.Printf("\n%sAdded (%d):\n", prefix, len(res.Added))
		for _, p := range res.Added {
			fmt.Printf("  + %s\n", p.Name)
		}
	}
	if len(res.Removed) > 0 {
		fmt.Printf("\n%sRemoved (%d):\n", prefix, len(res.Removed))
		for _, p := range res.Removed {
			fmt.Printf("  - %s\n", p.Name)
		}
		// Removing it from a config leaves the definitions in the others
		for _, p := range res.Removed {
			if others := res.DefinedElsewhere[p.Name]; len(others) > 0 {
				fmt.Printf("`%s` is still a project: it is defined in %s as well\n", p.Name, strings.Join(others, ", "))
			}
		}
	}
	// After a prompt that was declined they are listed already, above it
	if len(res.Stale) > 0 && pruned != pruneDeclined {
		fmt.Printf("\nStale (%d) — upstream gone but not pruned (pass --prune to remove):\n", len(res.Stale))
		for _, p := range res.Stale {
			fmt.Printf("  ? %s\n", p.Name)
		}
	}
	if len(res.Unconfirmed) > 0 {
		fmt.Printf("\nPossibly gone (%d) — not listed by their source, which only lists what the account that is logged in can see.\nThey are kept. If they are gone, remove them with `mani project rm`:\n", len(res.Unconfirmed))
		for _, p := range res.Unconfirmed {
			fmt.Printf("  ? %s\n", p.Name)
		}
	}
	if len(res.Unresolved) > 0 {
		fmt.Printf("\nPossibly gone (%d) — not listed by their source, and ssh can't tell whether their host is an alias of the host of the source ('ssh -G' fails), or of another server.\nThey are kept. If they are gone, remove them with `mani project rm`:\n", len(res.Unresolved))
		for _, p := range res.Unresolved {
			fmt.Printf("  ? %s  %s\n", p.Name, p.URL)
		}
	}
	printGoneClones(res.GoneClones, prefix, "")
	printNotAdded(res.NotAdded, prefix, "")
}

// printGoneClones lists the clones of repositories that their source takes for
// gone upstream, which are not added, and says what to do about them.
//
// config is the config that the commands that are printed add to, when it is
// not the one that is found from the current directory.
func printGoneClones(clones []dao.Conflict, prefix, config string) {
	if len(clones) == 0 {
		return
	}
	fmt.Printf("\n%sCloned, but gone upstream (%d) — not added:\n", prefix, len(clones))
	for _, c := range clones {
		fmt.Printf("  ? %s  %s  (in %s)\n", c.Project.Name, c.Project.URL, c.ClonedIn)
		fmt.Printf("      %s\n", c.Reason)
	}
	// Not with the path of a clone that mani would read as another directory
	example := slices.IndexFunc(clones, func(c dao.Conflict) bool { return !c.Rename })
	if example >= 0 {
		fmt.Printf("\nA repository that the token of the provider's CLI can't see is missing from the listing as well. To add one that exists:\n  %s\n", addCommand(clones[example], config))
	} else {
		fmt.Println("\nA repository that the token of the provider's CLI can't see is missing from the listing as well.")
	}
	if example < 0 || slices.ContainsFunc(clones, func(c dao.Conflict) bool { return c.Rename }) {
		fmt.Println("To add one whose path mani would read as another directory, rename its directory first.")
	}
	fmt.Println("To leave one out, delete the clone, or list its name under `exclude: repos:` of its source.")
}

// printNotAdded lists the repositories that are left out of a config because
// their name or directory is in use, their name can't be a project name, or
// they are cloned in another directory than their own, and says what to do
// about them.
//
// config is the config that the commands that are printed add to, when it is
// not the one that is found from the current directory.
func printNotAdded(conflicts []dao.Conflict, prefix, config string) {
	if len(conflicts) == 0 {
		return
	}

	fmt.Printf("\n%sNot added (%d) — the name or the directory can't be used:\n", prefix, len(conflicts))
	fromSource := false
	for _, c := range conflicts {
		from := "on disk"
		if c.Source != "" {
			from = c.Source
			fromSource = true
		}

		line := "  ! " + c.Project.Name
		if c.Project.URL != "" {
			line += "  " + c.Project.URL
		}
		fmt.Printf("%s  (%s)\n", line, from)
		fmt.Printf("      %s\n", c.Reason)
	}

	// A repository without a remote can't be added with `mani project add`.
	// One that is cloned in another directory is added in that directory.
	example, cloned, others, rename := -1, -1, 0, false
	for i, c := range conflicts {
		if c.Rename {
			rename = true
			continue
		}
		if c.ClonedIn != "" {
			if cloned < 0 {
				cloned = i
			}
			continue
		}
		others++
		if example < 0 && c.Project.URL != "" {
			example = i
		}
	}
	fmt.Println()
	if example >= 0 {
		fmt.Printf("To add one, give it a name that is free:\n  %s\n", addCommand(conflicts[example], config))
	} else if others > 0 {
		fmt.Println("To add one, add it to the config by hand, under a name that is free.")
	}
	if cloned >= 0 {
		fmt.Printf("To add one in the directory that it is cloned in:\n  %s\n", addCommand(conflicts[cloned], config))
	}
	if rename {
		fmt.Println("To add one whose path mani would read as another directory, rename its directory first.")
	}
	if fromSource {
		fmt.Println("To leave one out, list its name under `exclude: repos:` of its source.")
	}
}

// addCommand is the `mani project add` command that adds a repository that is
// in conflict under another name. The URL is given with --url: as the
// argument, one that is not taken for a URL (work:acme/api.git, through an ssh
// host alias) would be taken for a name.
func addCommand(c dao.Conflict, config string) string {
	p := c.Project
	withConfig := ""
	if config != "" {
		withConfig = " -c " + shellQuote(config)
	}

	// A repository that is cloned in another directory is added there, under
	// its own name if that is free
	if c.ClonedIn != "" {
		name := "<name>"
		if c.NameFree {
			name = shellQuote(p.Name)
		}
		return "mani project add " + name + " --url " + shellQuote(p.URL) + " --path " + shellQuote(c.ClonedIn) + withConfig
	}

	// The path defaults to the name. A repository whose directory is free
	// stays in it, any other goes to a directory of the new name, next to
	// where it would have been.
	// The placeholder <name> is added after the path is quoted: in a path, a
	// < or > is quoted, so that it is not a redirection
	dir := ""
	projectPath := p.Path
	if projectPath == "" {
		projectPath = p.Name
	}
	if c.KeepPath {
		dir = shellQuote(projectPath)
	} else if parent := path.Dir(filepath.ToSlash(projectPath)); parent != "." {
		// PowerShell doesn't join a quoted and a plain part into one
		// argument: the placeholder is quoted with the path
		if windows {
			dir = shellQuote(parent + "/<name>")
		} else {
			dir = shellQuote(parent) + "/<name>"
		}
	}

	cmd := "mani project add <name> --url " + shellQuote(p.URL)
	if dir != "" {
		cmd += " --path " + dir
	}
	return cmd + withConfig
}

// windows is set when the commands that are suggested are run in PowerShell,
// the shell of Windows, and not in a POSIX shell.
var windows = runtime.GOOS == "windows"

// shellQuote quotes s for the shell, when it has to be: PowerShell on Windows,
// a POSIX shell (bash) elsewhere.
func shellQuote(s string) string {
	if windows {
		return powershellQuote(s)
	}
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@%+=:,./-_", r)
	}
	for _, r := range s {
		if !plain(r) {
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	if s == "" {
		return "''"
	}
	return s
}

// powershellQuote quotes s for PowerShell, when it has to be. In single quotes,
// a ' is written twice.
func powershellQuote(s string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(`./-_:\`, r)
	}
	for _, r := range s {
		if !plain(r) {
			return "'" + strings.ReplaceAll(s, "'", "''") + "'"
		}
	}
	if s == "" {
		return "''"
	}
	return s
}
