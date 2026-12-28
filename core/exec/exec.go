package exec

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/gookit/color"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
	"github.com/alajmo/mani/core/print"
)

type Exec struct {
	Clients  []Client
	Projects []dao.Project
	Tasks    []dao.Task
	Config   dao.Config
}

// failedProjects returns the names of the clients whose error is not nil, in
// the order of the clients. A project that doesn't exist, which is only run with
// ignore_non_existing, is not one that failed, unless the command of another
// project created its directory: its command then runs, and may fail.
func (exec *Exec) failedProjects(errs []error) []string {
	var failed []string
	for i, err := range errs {
		notRun := exec.Clients[i].missing && errors.Is(err, os.ErrNotExist)
		if err != nil && !notRun {
			failed = append(failed, exec.Clients[i].Name)
		}
	}

	return failed
}

type TableCmd struct {
	rIndex int
	cIndex int
	client Client
	dryRun bool

	desc     string
	name     string
	shell    string
	env      []string
	cmd      string
	cmdArr   []string
	numTasks int
}

func (exec *Exec) Run(
	userArgs []string,
	runFlags *core.RunFlags,
	setRunFlags *core.SetRunFlags,
) error {
	projects := exec.Projects
	tasks := exec.Tasks

	err := exec.ParseTask(userArgs, runFlags, setRunFlags)
	if err != nil {
		return err
	}

	clientCh := make(chan Client, len(projects))
	errCh := make(chan error, len(projects))
	err = exec.SetClients(clientCh, errCh)
	if err != nil {
		return err
	}

	output := tasks[0].SpecData.Output

	// The projects whose task failed
	var failed []string

	// Describe task, omitted for json/yaml to keep the output parsable
	if runFlags.Describe && !print.IsStructured(output) {
		out := print.PrintTaskBlock([]dao.Task{tasks[0]}, false, tasks[0].ThemeData.Block, print.GookitFormatter{})
		fmt.Print(out)
	}

	exec.CheckTaskNoColor()

	switch output {
	case "table", "html", "markdown":
		fmt.Println("")
		data, errs := exec.Table(runFlags)
		failed = exec.failedProjects(errs)
		options := print.PrintTableOptions{
			Theme:            tasks[0].ThemeData,
			Output:           output,
			Color:            *tasks[0].ThemeData.Color,
			AutoWrap:         true,
			OmitEmptyRows:    tasks[0].SpecData.OmitEmptyRows,
			OmitEmptyColumns: tasks[0].SpecData.OmitEmptyColumns,
		}
		print.PrintTable(data.Rows, options, data.Headers[0:1], data.Headers[1:], os.Stdout)
		fmt.Println("")
	case "json", "jsonl", "yaml":
		var err error
		failed, err = exec.Structured(runFlags.DryRun, output, os.Stdout)
		if err != nil {
			return err
		}
	default:
		failed = exec.failedProjects(exec.TextErrors(runFlags.DryRun, os.Stdout, os.Stderr))
	}

	if len(failed) > 0 {
		return &core.ProjectsFailed{Names: failed}
	}

	return nil
}

func (exec *Exec) RunTUI(
	userArgs []string,
	runFlags *core.RunFlags,
	setRunFlags *core.SetRunFlags,
	output string,
	outWriter io.Writer,
	errWriter io.Writer,
) error {
	projects := exec.Projects
	err := exec.ParseTask(userArgs, runFlags, setRunFlags)
	if err != nil {
		return err
	}

	tasks := exec.Tasks

	clientCh := make(chan Client, len(projects))
	errCh := make(chan error, len(projects))
	err = exec.SetClients(clientCh, errCh)
	if err != nil {
		return err
	}

	data := dao.TableOutput{}
	switch output {
	case "table":
		data, _ = exec.Table(runFlags)
		options := print.PrintTableOptions{
			Theme:            tasks[0].ThemeData,
			Output:           tasks[0].SpecData.Output,
			Color:            *tasks[0].ThemeData.Color,
			AutoWrap:         false,
			OmitEmptyRows:    tasks[0].SpecData.OmitEmptyRows,
			OmitEmptyColumns: tasks[0].SpecData.OmitEmptyColumns,
		}
		print.PrintTable(data.Rows, options, data.Headers[0:1], data.Headers[1:], outWriter)
		return nil
	default:
		exec.Text(runFlags.DryRun, outWriter, errWriter)
	}

	return err
}

func (exec *Exec) SetClients(
	clientCh chan Client,
	errCh chan error,
) error {
	config := exec.Config
	ignoreNonExisting := exec.Tasks[0].SpecData.IgnoreNonExisting
	projects := exec.Projects

	var clients []Client
	for i, project := range projects {
		func(i int, project dao.Project) {
			projectPath, err := core.GetAbsolutePath(config.Path, project.Path, project.Name)
			if err != nil {
				errCh <- &core.FailedToParsePath{Name: projectPath}
				return
			}
			_, statErr := os.Stat(projectPath)
			missing := os.IsNotExist(statErr)
			if missing && !ignoreNonExisting {
				errCh <- &core.PathDoesNotExist{Path: projectPath}
				return
			}

			client := Client{Path: projectPath, Name: project.Name, Env: project.EnvList, missing: missing}
			clientCh <- client

			clients = append(clients, client)
		}(i, project)
	}

	close(clientCh)
	close(errCh)

	// Return if there's any errors
	for err := range errCh {
		return err
	}

	exec.Clients = clients

	return nil
}

// ParseTask processes and updates task configurations based on runtime flags and user arguments.
// It handles theme, specification, environment variables, and execution settings for each task.
//
// The function performs these operations for each task:
// 1. Evaluates configuration environment variables
// 2. Updates theme if specified
// 3. Updates spec settings if provided
// 4. Applies runtime execution flags
// 5. Processes environment variables for the task and its commands
//
// Environment variable precedence, highest first:
// 1. User provided arguments
// 2. Command level variables
// 3. Task level variables
// 4. Configuration level variables
//
// A command that references another task (`task:`) takes the env of that
// task as defaults: the env written on the reference, then the env of the
// task that references it, override it.
//
// The env of the project is put above all of these when the command is run
// (MergeEnvs(client.Env, cmd.EnvList)), user provided arguments included, as
// it is for a command with tty: true (ExecTTY).
func (exec *Exec) ParseTask(userArgs []string, runFlags *core.RunFlags, setRunFlags *core.SetRunFlags) error {
	configEnv, err := dao.EvaluateEnv(exec.Config.EnvList)
	if err != nil {
		return err
	}

	for i := range exec.Tasks {
		// Update theme property if user flag is provided
		if runFlags.Theme != "" {
			theme, err := exec.Config.GetTheme(runFlags.Theme)
			if err != nil {
				return err
			}

			exec.Tasks[i].ThemeData = *theme
		}

		if runFlags.Spec != "" {
			spec, err := exec.Config.GetSpec(runFlags.Spec)
			if err != nil {
				return err
			}
			exec.Tasks[i].SpecData = *spec
		}

		// Update output property if user flag is provided
		if runFlags.Output != "" {
			exec.Tasks[i].SpecData.Output = runFlags.Output
		}

		// TTY
		if setRunFlags.TTY {
			exec.Tasks[i].TTY = runFlags.TTY
		}

		// Omit rows which provide empty output
		if setRunFlags.OmitEmptyRows {
			exec.Tasks[i].SpecData.OmitEmptyRows = runFlags.OmitEmptyRows
		}

		// Omit columns which provide empty output
		if setRunFlags.OmitEmptyColumns {
			exec.Tasks[i].SpecData.OmitEmptyColumns = runFlags.OmitEmptyColumns
		}

		if setRunFlags.IgnoreErrors {
			exec.Tasks[i].SpecData.IgnoreErrors = runFlags.IgnoreErrors
		}

		if setRunFlags.IgnoreNonExisting {
			exec.Tasks[i].SpecData.IgnoreNonExisting = runFlags.IgnoreNonExisting
		}

		// If parallel flag is set to true, then update task specs
		if setRunFlags.Parallel {
			exec.Tasks[i].SpecData.Parallel = runFlags.Parallel
		}

		if setRunFlags.Forks {
			exec.Tasks[i].SpecData.Forks = runFlags.Forks
		}

		// Parse env here instead of config since we're only interested in tasks run, and not all tasks.
		// Also, userArgs is not present in the config.
		taskEnv, err := dao.EvaluateEnv(dao.ParseNodeEnv(exec.Tasks[i].Env))
		if err != nil {
			return err
		}
		exec.Tasks[i].EnvList = dao.MergeEnvs(userArgs, taskEnv, configEnv)

		// The env of each task whose commands are run together with those of
		// other tasks, evaluated once, as the env of a task run on its own
		ownEnvs := map[string][]string{}

		// Set environment variables for sub-commands
		for j, cmd := range exec.Tasks[i].Commands {
			cmdEnv, err := dao.EvaluateEnv(dao.ParseNodeEnv(cmd.Env))
			if err != nil {
				return err
			}
			// The env of the task that the command is one of, when tasks are
			// run together
			ownTaskEnv := taskEnv
			if cmd.TaskEnvOf != "" {
				env, ok := ownEnvs[cmd.TaskEnvOf]
				if !ok {
					if env, err = dao.EvaluateEnv(dao.ParseNodeEnv(cmd.TaskEnv)); err != nil {
						return err
					}
					ownEnvs[cmd.TaskEnvOf] = env
				}
				ownTaskEnv = dao.MergeEnvs(env, taskEnv)
			}
			if cmd.TaskRef != "" {
				// The env of a referenced task holds its defaults, which the
				// reference and the task that references it set
				refEnv, err := dao.EvaluateEnv(dao.ParseNodeEnv(cmd.RefEnv))
				if err != nil {
					return err
				}
				exec.Tasks[i].Commands[j].EnvList = dao.MergeEnvs(userArgs, refEnv, ownTaskEnv, cmdEnv, configEnv)
			} else {
				exec.Tasks[i].Commands[j].EnvList = dao.MergeEnvs(userArgs, cmdEnv, ownTaskEnv, configEnv)
			}
		}
	}

	return nil
}

func (exec *Exec) CheckTaskNoColor() {
	task := exec.Tasks[0]

	for _, env := range task.EnvList {
		name := strings.Split(env, "=")[0]
		if name == "NO_COLOR" {
			color.Disable()
			break
		}
	}
}
