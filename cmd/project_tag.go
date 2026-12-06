package cmd

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
)

func projectTagCmd(config *dao.Config, configErr *error) *cobra.Command {
	cmd := cobra.Command{
		Use:   "tag",
		Short: "Add or remove a tag of projects in mani.yaml",
		Long: `Add or remove a tag of projects in mani.yaml.

Only the tags of a project are edited, and of a list of tags only the line of
the tag: comments and formatting are kept. Tags that a project gets from
another config that defines it are edited there.`,

		Example: `  # Tag the project of the current directory
  mani project tag add active

  # Tag projects, and run a task on them
  mani project tag add active pinto dashgrid
  mani run build --tags active

  # Remove the tag from a project, or from all of them
  mani project tag rm active pinto
  mani project tag clear active`,

		DisableAutoGenTag: true,
	}

	cmd.AddCommand(
		projectTagAddCmd(config, configErr),
		projectTagRemoveCmd(config, configErr),
		projectTagClearCmd(config, configErr),
	)

	return &cmd
}

func projectTagAddCmd(config *dao.Config, configErr *error) *cobra.Command {
	cmd := cobra.Command{
		Use:   "add <tag> [project...]",
		Short: "Add a tag to projects",
		Long: `Add a tag to projects, or to the project of the current directory when none
is given.`,
		Example: `  mani project tag add active
  mani project tag add active pinto dashgrid`,
		Args: cobra.MinimumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			core.CheckIfError(*configErr)

			tag := args[0]
			names := tagProjectNames(config, args[1:])
			changed, err := dao.EditProjectTag(config.Path, tag, names, true)
			core.CheckIfError(err)

			if len(changed) > 0 {
				fmt.Printf("Added tag `%s` to %s in %s\n", tag, quoteNames(changed), config.Path)
			}
			for _, name := range names {
				if !slices.Contains(changed, name) {
					fmt.Printf("`%s` has tag `%s` already\n", name, tag)
				}
			}
		},
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if *configErr != nil {
				return []string{}, cobra.ShellCompDirectiveNoFileComp
			}
			if len(args) == 0 {
				return config.GetTags(), cobra.ShellCompDirectiveNoFileComp
			}
			return tagProjectCompletions(config, args, false), cobra.ShellCompDirectiveNoFileComp
		},
		DisableAutoGenTag: true,
	}

	return &cmd
}

func projectTagRemoveCmd(config *dao.Config, configErr *error) *cobra.Command {
	cmd := cobra.Command{
		Aliases: []string{"rm"},
		Use:     "remove <tag> [project...]",
		Short:   "Remove a tag from projects",
		Long: `Remove a tag from projects, or from the project of the current directory when
none is given. A list of tags that is left without tags is removed, with its
key.`,
		Example: `  mani project tag rm active
  mani project tag rm active pinto dashgrid`,
		Args: cobra.MinimumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			core.CheckIfError(*configErr)

			tag := args[0]
			names := tagProjectNames(config, args[1:])
			changed, err := dao.EditProjectTag(config.Path, tag, names, false)
			core.CheckIfError(err)

			if len(changed) > 0 {
				fmt.Printf("Removed tag `%s` from %s in %s\n", tag, quoteNames(changed), config.Path)
			}
			for _, name := range names {
				if !printTagElsewhere(config, name, tag) && !slices.Contains(changed, name) {
					fmt.Printf("`%s` doesn't have tag `%s`\n", name, tag)
				}
			}
			warnTagUnused(config, tag, changed)
		},
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if *configErr != nil {
				return []string{}, cobra.ShellCompDirectiveNoFileComp
			}
			if len(args) == 0 {
				return config.GetTags(), cobra.ShellCompDirectiveNoFileComp
			}
			return tagProjectCompletions(config, args, true), cobra.ShellCompDirectiveNoFileComp
		},
		DisableAutoGenTag: true,
	}

	return &cmd
}

func projectTagClearCmd(config *dao.Config, configErr *error) *cobra.Command {
	cmd := cobra.Command{
		Use:     "clear <tag>",
		Short:   "Remove a tag from all projects",
		Long:    `Remove a tag from all projects of mani.yaml.`,
		Example: `  mani project tag clear active`,
		Args:    cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			core.CheckIfError(*configErr)

			tag := args[0]
			changed, err := dao.EditProjectTag(config.Path, tag, nil, false)
			core.CheckIfError(err)

			if len(changed) > 0 {
				fmt.Printf("Removed tag `%s` from %s in %s\n", tag, quoteNames(changed), config.Path)
			} else {
				fmt.Printf("No project has tag `%s` in %s\n", tag, config.Path)
			}
			for _, p := range config.ProjectList {
				printTagElsewhere(config, p.Name, tag)
			}
			warnTagUnused(config, tag, changed)
		},
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if *configErr != nil || len(args) > 0 {
				return []string{}, cobra.ShellCompDirectiveNoFileComp
			}
			return config.GetTags(), cobra.ShellCompDirectiveNoFileComp
		},
		DisableAutoGenTag: true,
	}

	return &cmd
}

// tagProjectNames returns the projects to tag: the given ones, each once, or
// the project of the current directory. Each must be a project that the config
// defines itself, and not only a config that it imports.
func tagProjectNames(config *dao.Config, args []string) []string {
	var names []string
	for _, name := range args {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		project, err := config.GetCwdProject()
		core.CheckIfError(err)
		if project.Name == "" {
			core.CheckIfError(errors.New("the current directory is not in a project: name the projects"))
		}
		names = []string{project.Name}
	}

	var missing []string
	for _, name := range names {
		if _, err := config.GetProject(name); err != nil {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		core.CheckIfError(&core.ProjectNotFound{Name: missing})
	}
	for _, name := range names {
		defined, err := dao.ProjectInConfig(config.Path, name)
		core.CheckIfError(err)
		if !defined {
			project, _ := config.GetProject(name)
			core.CheckIfError(&core.ProjectInImportedConfig{Name: name, Config: config.Path, DefinedIn: project.GetContext()})
		}
	}

	return names
}

// tagElsewhere returns the other configs that give the project the tag: it
// keeps it when the tag is removed from the config.
func tagElsewhere(config *dao.Config, name string, tag string) []string {
	project, err := config.GetProject(name)
	if err != nil || !slices.Contains(project.Tags, tag) {
		return nil
	}
	return dao.TagSetIn(project.DefinedElsewhere(config.Path), name, tag)
}

// printTagElsewhere prints that the project has the tag from other configs,
// when it has, and reports whether it did.
func printTagElsewhere(config *dao.Config, name string, tag string) bool {
	if others := tagElsewhere(config, name, tag); len(others) > 0 {
		fmt.Printf("`%s` still has tag `%s`, from %s\n", name, tag, strings.Join(others, ", "))
		return true
	}
	return false
}

// warnTagUnused warns about the targets and tasks that select the tag when no
// project has it any longer: a run of them fails until one does.
func warnTagUnused(config *dao.Config, tag string, changed []string) {
	if len(changed) == 0 {
		return
	}
	for _, p := range config.ProjectList {
		if !slices.Contains(p.Tags, tag) {
			continue
		}
		if !slices.Contains(changed, p.Name) || len(tagElsewhere(config, p.Name, tag)) > 0 {
			return
		}
	}

	var by []string
	for _, t := range config.TargetList {
		if slices.Contains(t.Tags, tag) {
			by = append(by, "target `"+t.Name+"`")
		}
	}
	for _, t := range config.TaskList {
		if len(t.Target.Content) > 0 && slices.Contains(t.TargetData.Tags, tag) {
			by = append(by, "task `"+t.Name+"`")
		}
	}
	if len(by) > 0 {
		fmt.Fprintf(os.Stderr, "warning: no project has tag `%s` now, and it is selected by %s\n", tag, strings.Join(by, ", "))
	}
}

// tagProjectCompletions returns the projects to complete after the tag
// (args[0]), and the projects given: those that don't have the tag, or with
// has those that have it.
func tagProjectCompletions(config *dao.Config, args []string, has bool) []string {
	return config.GetProjectNameAndDescWhere(func(p dao.Project) bool {
		return !slices.Contains(args[1:], p.Name) && slices.Contains(p.Tags, args[0]) == has
	})
}

// quoteNames returns the names, each in backticks, separated by commas.
func quoteNames(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = "`" + name + "`"
	}
	return strings.Join(quoted, ", ")
}
