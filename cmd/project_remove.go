package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
)

func projectRemoveCmd(config *dao.Config, configErr *error) *cobra.Command {
	var force bool

	cmd := cobra.Command{
		Aliases: []string{"rm"},
		Use:     "remove <name>",
		Short:   "Remove a project from mani.yaml",
		Long: `Remove a project from mani.yaml.

Only the project entry is removed. Comments above it are kept, as is all other
formatting. The project's files on disk are NOT deleted. You are prompted for confirmation unless --force is
given. Without a terminal to confirm on (in a script, or with input from a
pipe), it is an error unless --force is given.

A project that a target or a task names is not removed, as they would name a
project that doesn't exist: remove it from them first. One that another
config defines as well stays a project, and is removed.`,

		Example: `  # Remove a project (prompts for confirmation)
  mani project rm my-repo

  # Remove without prompting
  mani project rm my-repo --force`,

		Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			core.CheckIfError(*configErr)

			name := args[0]
			project, err := config.GetProject(name)
			if err != nil {
				core.CheckIfError(&core.ProjectNotFound{Name: []string{name}})
			}

			// Only the projects of the config itself can be removed from it,
			// not those of the configs it imports
			defined, err := dao.ProjectInConfig(config.Path, name)
			core.CheckIfError(err)
			if !defined {
				core.CheckIfError(&core.ProjectInImportedConfig{Name: name, Config: config.Path, DefinedIn: project.GetContext()})
			}
			// Targets and tasks that name it would name a project that
			// doesn't exist
			core.CheckIfError(config.CheckRemovable([]string{name}, config.Path))

			if !force {
				// The prompt is written to stdout, and answered on stdin. Without
				// a terminal there is no one to answer it: a script passes --force
				if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
					core.CheckIfError(fmt.Errorf("there is no terminal to confirm on: pass --force to remove project `%s` without confirmation", name))
				}
				if !confirm(fmt.Sprintf("Remove project `%s` from %s?", name, config.Path)) {
					fmt.Println("Aborted.")
					return
				}
			}

			core.CheckIfError(dao.RemoveProject(config.Path, name))

			fmt.Printf("Removed project `%s` from %s\n", name, config.Path)
			// Removing it from a config leaves the definitions in the others
			if others := project.DefinedElsewhere(config.Path); len(others) > 0 {
				fmt.Printf("`%s` is still a project: it is defined in %s as well\n", name, strings.Join(others, ", "))
			}
		},
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if *configErr != nil || len(args) == 1 {
				return []string{}, cobra.ShellCompDirectiveNoFileComp
			}
			return config.GetProjectNameAndDesc(), cobra.ShellCompDirectiveNoFileComp
		},
		DisableAutoGenTag: true,
	}

	cmd.Flags().BoolVarP(&force, "force", "f", false, "skip the confirmation prompt")

	return &cmd
}

// confirm asks a yes/no question on stdin, defaulting to no.
func confirm(prompt string) bool {
	fmt.Printf("%s [y/N]: ", prompt)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	default:
		return false
	}
}
