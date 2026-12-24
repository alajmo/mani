package core

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/gookit/color"
)

type ConfigEnvFailed struct {
	Name string
	Err  string
}

func (c *ConfigEnvFailed) Error() string {
	return fmt.Sprintf("failed to evaluate env `%s` \n  %s", c.Name, c.Err)
}

// UnknownProviderError is the error of a URL whose host is not one of a
// provider that mani knows, and that no source and no --provider tells.
type UnknownProviderError struct {
	Host      string
	Providers []string
}

func (e *UnknownProviderError) Error() string {
	return fmt.Sprintf("can't tell which provider %s is of: pass --provider (%s), or list it in `sources:` with a `host:`", e.Host, strings.Join(e.Providers, ", "))
}

type AlreadyManiDirectory struct {
	Dir  string
	File string // the config that is there
}

func (c *AlreadyManiDirectory) Error() string {
	if c.File != "" {
		return fmt.Sprintf("`%s` is already a mani directory: it has %s\n", c.Dir, c.File)
	}
	return fmt.Sprintf("`%s` is already a mani directory\n", c.Dir)
}

type ZeroNotAllowed struct {
	Name string
}

func (c *ZeroNotAllowed) Error() string {
	return fmt.Sprintf("invalid value for %s, cannot be 0", c.Name)
}

type FailedToOpenFile struct {
	Name string
}

func (f *FailedToOpenFile) Error() string {
	return fmt.Sprintf("failed to open `%s`", f.Name)
}

type FailedToParsePath struct {
	Name string
}

func (f *FailedToParsePath) Error() string {
	return fmt.Sprintf("failed to parse path `%s`", f.Name)
}

type PathDoesNotExist struct {
	Path string
}

func (p *PathDoesNotExist) Error() string {
	return fmt.Sprintf("path `%s` does not exist", p.Path)
}

type TagNotFound struct {
	Tags []string
}

func (c *TagNotFound) Error() string {
	tags := "`" + strings.Join(c.Tags, "`, `") + "`"
	return fmt.Sprintf("cannot find tags %s", tags)
}

type DirNotFound struct {
	Dirs []string
}

func (c *DirNotFound) Error() string {
	dirs := "`" + strings.Join(c.Dirs, "`, `") + "`"
	return fmt.Sprintf("cannot find paths %s", dirs)
}

type NoTargets struct{}

func (c *NoTargets) Error() string {
	return "no matching projects found"
}

// ProjectsNotCloned are projects with a url whose directory exists, and is not
// a git repository: they are not cloned into it, and what is there is not
// taken for a clone.
type ProjectsNotCloned struct {
	Paths map[string]string // the directory of a project, by its name
}

func (c *ProjectsNotCloned) Error() string {
	names := make([]string, 0, len(c.Paths))
	for name := range c.Paths {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 1 {
		return fmt.Sprintf("the directory of project `%s`, %s, exists and is not a git repository: it is not cloned into. Move or remove what is there, and sync again", names[0], c.Paths[names[0]])
	}
	msg := "the directories of projects exist, and are not git repositories: they are not cloned into. Move or remove what is there, and sync again:"
	for _, name := range names {
		msg += fmt.Sprintf("\n  %s: %s", name, c.Paths[name])
	}
	return msg
}

// ProjectsFailed are projects whose task failed in `mani run` or `mani exec`:
// a command ended with an error, that is in the output above it.
type ProjectsFailed struct {
	Names []string
}

func (c *ProjectsFailed) Error() string {
	if len(c.Names) == 1 {
		return fmt.Sprintf("task failed in project `%s`", c.Names[0])
	}
	return fmt.Sprintf("task failed in projects `%s`", strings.Join(c.Names, "`, `"))
}

// ProjectsCloneFailed are projects whose clone failed: git, or the clone
// command of the project, ended with an error, that is in the output above it.
type ProjectsCloneFailed struct {
	Names []string
}

func (c *ProjectsCloneFailed) Error() string {
	if len(c.Names) == 1 {
		return fmt.Sprintf("failed to clone project `%s`", c.Names[0])
	}
	return fmt.Sprintf("failed to clone projects `%s`", strings.Join(c.Names, "`, `"))
}

type ProjectNotFound struct {
	Name []string
}

func (c *ProjectNotFound) Error() string {
	projects := "`" + strings.Join(c.Name, "`, `") + "`"
	return fmt.Sprintf("cannot find projects %s", projects)
}

type ProjectInImportedConfig struct {
	Name      string
	Config    string
	DefinedIn string
}

func (c *ProjectInImportedConfig) Error() string {
	if c.DefinedIn == "" || c.DefinedIn == c.Config {
		return fmt.Sprintf("project `%s` is not defined in %s, but in a config that it imports", c.Name, c.Config)
	}
	return fmt.Sprintf("project `%s` is not defined in %s, but in %s", c.Name, c.Config, c.DefinedIn)
}

type TagInvalid struct {
	Name   string
	Reason string
}

func (c *TagInvalid) Error() string {
	return fmt.Sprintf("invalid tag `%s`: %s", c.Name, c.Reason)
}

// ProjectPathEmpty is returned for a project path that is set, and expands to
// nothing: of a variable that isn't set.
type ProjectPathEmpty struct {
	Name string
	Path string
}

func (c *ProjectPathEmpty) Error() string {
	return fmt.Sprintf("the `path` of project `%s` is `%s`, which is empty: set the variable, or remove the path", c.Name, c.Path)
}

// UserConfigNotFound is returned when the user config of --user-config
// doesn't exist.
type UserConfigNotFound struct {
	Path string
}

func (c *UserConfigNotFound) Error() string {
	return fmt.Sprintf("user config `%s` doesn't exist", c.Path)
}

// PathPatternInvalid is returned for a glob pattern of project paths that is
// malformed.
type PathPatternInvalid struct {
	Pattern string
}

func (c *PathPatternInvalid) Error() string {
	return fmt.Sprintf("invalid path pattern `%s`: a `[...]` or a `\\` in it is not complete", c.Pattern)
}

// NoCwdProject is returned when a command that takes projects is given none,
// and the current directory is not in one.
type NoCwdProject struct{}

func (c *NoCwdProject) Error() string {
	return "the current directory is not in a project: name the projects"
}

type ProjectNameInvalid struct {
	Name string
	Char rune // the character that a project name can't have

	// ReadAs is what YAML reads the name as, when that is another value than
	// the name: the number 1 for 1.0
	ReadAs string
}

func (c *ProjectNameInvalid) Error() string {
	if c.ReadAs != "" {
		return fmt.Sprintf("invalid project name `%s`: YAML reads it as %s, and a project name must be read as itself", c.Name, c.ReadAs)
	}
	return fmt.Sprintf("invalid project name `%s`: it has a `%c`, and a project name can't have a quote or a bracket (' \" [ ] { })", c.Name, c.Char)
}

// ProjectsReferenced are projects that would be removed, and that targets and
// tasks name: they would name projects that don't exist.
type ProjectsReferenced struct {
	By map[string][]string // the targets and tasks that name a project, by its name
}

func (c *ProjectsReferenced) Error() string {
	names := make([]string, 0, len(c.By))
	for name := range c.By {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 1 {
		return fmt.Sprintf("project `%s` is named by %s: remove it from there first. Nothing is removed", names[0], strings.Join(c.By[names[0]], ", "))
	}
	msg := "projects are named by targets or tasks: remove them from there first. Nothing is removed:"
	for _, name := range names {
		msg += fmt.Sprintf("\n  %s: %s", name, strings.Join(c.By[name], ", "))
	}
	return msg
}

type ProjectAlreadyExists struct {
	Name string
}

func (c *ProjectAlreadyExists) Error() string {
	return fmt.Sprintf("project `%s` already exists", c.Name)
}

type ProjectPathInUse struct {
	Path    string
	Project string
	Config  string // the config that the project is in, when it is another one
}

func (c *ProjectPathInUse) Error() string {
	project := fmt.Sprintf("project `%s`", c.Project)
	if c.Config != "" {
		project += fmt.Sprintf(" in %s", c.Config)
	}
	return fmt.Sprintf("the path `%s` is the directory of %s: pass another --path", c.Path, project)
}

type TaskNotFound struct {
	Name []string
}

func (c *TaskNotFound) Error() string {
	tasks := "`" + strings.Join(c.Name, "`, `") + "`"
	return fmt.Sprintf("cannot find tasks %s", tasks)
}

// TaskRefWithoutCmd is the error of a reference (`- task: <name>`) to a task
// that has no `cmd`, or that has `commands:`: a reference to a task runs its
// `cmd` alone.
type TaskRefWithoutCmd struct {
	Name     string
	Commands bool // the task has `commands:`
}

func (c *TaskRefWithoutCmd) Error() string {
	if c.Commands {
		return fmt.Sprintf("task `%s` has `commands:`, and a reference to a task (`- task: %s`) runs only its `cmd`: reference a task with a `cmd` and no `commands:`, or list its commands", c.Name, c.Name)
	}
	return fmt.Sprintf("task `%s` has no `cmd`, which a reference to a task (`- task: %s`) runs: reference a task with a `cmd`", c.Name, c.Name)
}

type ThemeNotFound struct {
	Name string
}

func (c *ThemeNotFound) Error() string {
	return fmt.Sprintf("cannot find theme `%s`", c.Name)
}

type SpecNotFound struct {
	Name string
}

func (c *SpecNotFound) Error() string {
	return fmt.Sprintf("cannot find spec `%s`", c.Name)
}

type SpecOutputError struct {
	Name   string
	Output string
}

func (c *SpecOutputError) Error() string {
	return fmt.Sprintf("invalid output for spec `%s`, found `%s`, expected one of: %s", c.Name, c.Output, strings.Join(RunOutputs, ", "))
}

type OutputError struct {
	Output string
	Valid  []string
}

func (c *OutputError) Error() string {
	return fmt.Sprintf("invalid output `%s`, expected one of: %s", c.Output, strings.Join(c.Valid, ", "))
}

type OutputTTYError struct {
	Output string
}

func (c *OutputTTYError) Error() string {
	return fmt.Sprintf("cannot use output `%s` with a tty command, it replaces the current process", c.Output)
}

type TargetNotFound struct {
	Name string
}

func (c *TargetNotFound) Error() string {
	return fmt.Sprintf("cannot find target `%s`", c.Name)
}

type TargetTagsExprError struct {
	Name string
	Err  error
}

func (c *TargetTagsExprError) Error() string {
	return fmt.Sprintf("invalid tags_expr for target `%s`, %s", c.Name, c.Err.Error())
}

type TagExprInvalid struct {
	Expression string
}

func (c *TagExprInvalid) Error() string {
	return fmt.Sprintf("invalid tags expression: %s", c.Expression)
}

type ConfigNotFound struct {
	Names []string
}

func (f *ConfigNotFound) Error() string {
	return fmt.Sprintf("cannot find any configuration file %v in current directory or any of the parent directories", f.Names)
}

type WorktreePathRequired struct{}

func (c *WorktreePathRequired) Error() string {
	return "worktree path is required"
}

type FailedToCreateWorktree struct {
	Path   string
	Output string
	Err    error
}

func (c *FailedToCreateWorktree) Error() string {
	return fmt.Sprintf("failed to create worktree `%s`: %s - %s", c.Path, c.Err, c.Output)
}

type FailedToRemoveWorktree struct {
	Path   string
	Output string
	Err    error
}

func (c *FailedToRemoveWorktree) Error() string {
	return fmt.Sprintf("failed to remove worktree `%s`: %s - %s", c.Path, c.Err, c.Output)
}

type ConfigErr struct {
	Msg string
}

func (f *ConfigErr) Error() string {
	return f.Msg
}

func CheckIfError(err error) {
	if err != nil {
		switch err.(type) {
		case *ConfigErr:
			// Errors are already mapped with `error:` prefix
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		default:
			fmt.Fprintf(os.Stderr, "%s: %v\n", color.FgRed.Sprintf("error"), err)
			os.Exit(1)
		}
	}
}

func Exit(err error) {
	switch err := err.(type) {
	case *ConfigErr:
		// Errors are already mapped with `error:` prefix
		fmt.Fprintf(os.Stderr, "%v", err)
		os.Exit(1)
	default:
		fmt.Fprintf(os.Stderr, "%s: %v\n", color.FgRed.Sprintf("error"), err)
		os.Exit(1)
	}
}
