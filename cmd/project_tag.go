package cmd

import (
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
		Short: "Add or remove tags of projects in mani.yaml",
		Long: `Add or remove tags of projects in mani.yaml.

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
		Use:   "add <tags> [project...]",
		Short: "Add tags to projects",
		Long: `Add tags to projects, or to the project of the current directory when none
is given. Several tags are separated by commas.`,
		Example: `  mani project tag add active
  mani project tag add active pinto dashgrid
  mani project tag add active,wip pinto`,
		Args: cobra.MinimumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			core.CheckIfError(*configErr)

			tags := tagsArg(args[0])
			names := tagProjectNames(config, args[1:])
			changes, err := dao.EditProjectTags(config.Path, tags, names, true)
			core.CheckIfError(err)

			for _, tag := range tags {
				changed := changedBy(changes, tag)
				if len(changed) > 0 {
					fmt.Printf("Added tag `%s` to %s in %s\n", tag, quoteNames(changed), config.Path)
				}
				for _, name := range names {
					if !slices.Contains(changed, name) {
						fmt.Printf("`%s` has tag `%s` already\n", name, tag)
					}
				}
			}
		},
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if *configErr != nil {
				return []string{}, cobra.ShellCompDirectiveNoFileComp
			}
			if len(args) == 0 {
				return tagCompletions(config, toComplete), cobra.ShellCompDirectiveNoFileComp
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
		Use:     "remove <tags> [project...]",
		Short:   "Remove tags from projects",
		Long: `Remove tags from projects, or from the project of the current directory when
none is given. Several tags are separated by commas. A list of tags that is
left without tags is removed, with its key.`,
		Example: `  mani project tag rm active
  mani project tag rm active pinto dashgrid
  mani project tag rm active,wip pinto`,
		Args: cobra.MinimumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			core.CheckIfError(*configErr)

			tags := tagsArg(args[0])
			names := tagProjectNames(config, args[1:])
			changes, err := dao.EditProjectTags(config.Path, tags, names, false)
			core.CheckIfError(err)

			for _, tag := range tags {
				changed := changedBy(changes, tag)
				if len(changed) > 0 {
					fmt.Printf("Removed tag `%s` from %s in %s\n", tag, quoteNames(changed), config.Path)
				}
				for _, name := range names {
					if !printTagElsewhere(config, name, tag) && !slices.Contains(changed, name) {
						fmt.Printf("`%s` doesn't have tag `%s`\n", name, tag)
					}
				}
				warnTagUnused(config, tag, changed)
			}
		},
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if *configErr != nil {
				return []string{}, cobra.ShellCompDirectiveNoFileComp
			}
			if len(args) == 0 {
				return tagCompletions(config, toComplete), cobra.ShellCompDirectiveNoFileComp
			}
			return tagProjectCompletions(config, args, true), cobra.ShellCompDirectiveNoFileComp
		},
		DisableAutoGenTag: true,
	}

	return &cmd
}

func projectTagClearCmd(config *dao.Config, configErr *error) *cobra.Command {
	cmd := cobra.Command{
		Use:   "clear <tags>",
		Short: "Remove tags from all projects",
		Long: `Remove tags from all projects of mani.yaml. Several tags are separated by
commas.`,
		Example: `  mani project tag clear active
  mani project tag clear active,wip`,
		Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			core.CheckIfError(*configErr)

			tags := tagsArg(args[0])
			changes, err := dao.EditProjectTags(config.Path, tags, nil, false)
			core.CheckIfError(err)

			for _, tag := range tags {
				changed := changedBy(changes, tag)
				if len(changed) > 0 {
					fmt.Printf("Removed tag `%s` from %s in %s\n", tag, quoteNames(changed), config.Path)
				} else {
					fmt.Printf("No project has tag `%s` in %s\n", tag, config.Path)
				}
				for _, p := range config.ProjectList {
					printTagElsewhere(config, p.Name, tag)
				}
				warnTagUnused(config, tag, changed)
			}
		},
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if *configErr != nil || len(args) > 0 {
				return []string{}, cobra.ShellCompDirectiveNoFileComp
			}
			return tagCompletions(config, toComplete), cobra.ShellCompDirectiveNoFileComp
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
			core.CheckIfError(&core.NoCwdProject{})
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

// tagProjectCompletions returns the projects to complete after the tags
// (args[0]), and the projects given: of the projects that the config defines
// itself, those that miss one of the tags, or with has those that have one of
// them in the config.
func tagProjectCompletions(config *dao.Config, args []string, has bool) []string {
	tags := tagArg(args[0])
	inConfig, err := dao.ConfigProjectTags(config.Path)
	if len(tags) == 0 || err != nil {
		return []string{}
	}

	return config.GetProjectNameAndDescWhere(func(p dao.Project) bool {
		projectTags, ok := inConfig[p.Name]
		if !ok || slices.Contains(args[1:], p.Name) {
			return false
		}
		for _, tag := range tags {
			if slices.Contains(projectTags, tag) == has {
				return true
			}
		}
		return false
	})
}

// tagCompletions returns the tags to complete the comma-separated tags of
// toComplete with: after its last comma, the tags that it doesn't have yet.
func tagCompletions(config *dao.Config, toComplete string) []string {
	prefix := ""
	if i := strings.LastIndex(toComplete, ","); i >= 0 {
		prefix = toComplete[:i+1]
	}
	given := tagArg(prefix)

	var out []string
	for _, tag := range config.GetTags() {
		if !slices.Contains(given, tag) {
			out = append(out, prefix+tag)
		}
	}
	return out
}

// tagArg returns the comma-separated tags of an argument, each once.
func tagArg(arg string) []string {
	var tags []string
	for _, tag := range splitTags(arg) {
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	return tags
}

// tagsArg returns the tags of the argument, of which there must be one.
func tagsArg(arg string) []string {
	tags := tagArg(arg)
	if len(tags) == 0 {
		core.CheckIfError(&core.TagInvalid{Name: arg, Reason: "no tag is given"})
	}
	return tags
}

// changedBy returns the projects that the change of the tag changed.
func changedBy(changes []dao.TagChange, tag string) []string {
	for _, c := range changes {
		if c.Tag == tag {
			return c.Projects
		}
	}
	return nil
}

// quoteNames returns the names, each in backticks, separated by commas.
func quoteNames(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = "`" + name + "`"
	}
	return strings.Join(quoted, ", ")
}
