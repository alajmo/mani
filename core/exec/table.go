package exec

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/theckman/yacspin"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
)

// Table runs the task in every project and prints nothing. It also returns
// the error of each project that failed, by the index of the client, and nil
// for one that didn't.
func (exec *Exec) Table(runFlags *core.RunFlags) (dao.TableOutput, []error) {
	task := exec.Tasks[0]
	clients := exec.Clients
	projects := exec.Projects

	var spinner *yacspin.Spinner
	var spinnerErr error
	go func() {
		if !runFlags.Silent {
			time.Sleep(500 * time.Millisecond)
			spinner, spinnerErr = initSpinner()
		}
	}()

	// In-case user interrupts, make sure spinner is stopped
	var intr interrupt
	go func() {
		sigchan := make(chan os.Signal, 1)
		signal.Notify(sigchan, os.Interrupt)
		<-sigchan
		intr.got.Store(true)

		if !runFlags.Silent && spinner != nil && spinnerErr == nil {
			_ = spinner.Stop()
		}
		// 128 + SIGINT, as a shell reports a command that Ctrl-C ended, and as
		// the other outputs exit: the run didn't succeed
		os.Exit(130)
	}()

	var data dao.TableOutput
	var dataMutex = sync.RWMutex{}

	/**
	** Headers
	**/
	data.Headers = append(data.Headers, "project")

	// Append Command names if set
	for _, subTask := range task.Commands {
		if subTask.Name != "" {
			data.Headers = append(data.Headers, subTask.Name)
		} else {
			data.Headers = append(data.Headers, "output")
		}
	}

	// Append Command name if set
	if task.Cmd != "" {
		if task.Name != "" {
			data.Headers = append(data.Headers, task.Name)
		} else {
			data.Headers = append(data.Headers, "output")
		}
	}

	// Populate the rows (project name is first cell, then commands and cmd output is set to empty string)
	for i, p := range projects {
		data.Rows = append(data.Rows, dao.Row{Columns: []string{p.Name}})

		for range task.Commands {
			data.Rows[i].Columns = append(data.Rows[i].Columns, "")
		}

		if task.Cmd != "" {
			data.Rows[i].Columns = append(data.Rows[i].Columns, "")
		}
	}

	errs := make([]error, len(clients))
	wg := core.NewSizedWaitGroup(task.SpecData.Forks)
	/**
	** Values
	**/
	for i, c := range clients {
		wg.Add()
		if task.SpecData.Parallel {
			go func(i int, c Client, wg *core.SizedWaitGroup) {
				defer wg.Done()
				errs[i] = exec.TableWork(i, runFlags.DryRun, data, &dataMutex, &intr)
			}(i, c, &wg)
		} else {
			func(i int, c Client, wg *core.SizedWaitGroup) {
				defer wg.Done()
				errs[i] = exec.TableWork(i, runFlags.DryRun, data, &dataMutex, &intr)
			}(i, c, &wg)
		}
	}
	wg.Wait()

	if !runFlags.Silent && spinner != nil && spinnerErr == nil {
		_ = spinner.Stop()
	}

	return data, errs
}

// interrupt tells if mani got a Ctrl-C, after which it exits.
type interrupt struct {
	got atomic.Bool
}

// check doesn't return if mani was interrupted, so that no other command is
// started, and none is counted as failed, until mani has exited. It's called
// with the error of each command that has ended.
//
// Ctrl-C ends the command too, which may be before mani gets the signal: wait
// for it if a signal ended the command. A command that a signal ended on its
// own is one that failed, so the wait is short. It's shorter for a command that
// failed otherwise, which may have handled the Ctrl-C, but most often has not.
func (intr *interrupt) check(err error) {
	var exitErr *exec.ExitError
	if !intr.got.Load() && errors.As(err, &exitErr) {
		if endedBySignal(exitErr) {
			time.Sleep(100 * time.Millisecond)
		} else {
			time.Sleep(3 * time.Millisecond)
		}
	}
	if intr.got.Load() {
		select {}
	}
}

// endedBySignal is true for a command that a signal ended, or whose shell
// exited with 130, as it does when Ctrl-C ended what it ran.
func endedBySignal(err *exec.ExitError) bool {
	return err.ExitCode() == -1 || err.ExitCode() == 130
}

func (exec *Exec) TableWork(rIndex int, dryRun bool, data dao.TableOutput, dataMutex *sync.RWMutex, intr *interrupt) error {
	client := exec.Clients[rIndex]
	task := exec.Tasks[rIndex]
	var wg sync.WaitGroup

	// The first command that failed, also when ignore_errors let the rest run
	var failed error

	for j, cmd := range task.Commands {
		args := TableCmd{
			rIndex: rIndex,
			cIndex: j + 1,
			client: client,
			dryRun: dryRun,
			shell:  cmd.ShellProgram,
			env:    cmd.EnvList,
			cmd:    cmd.Cmd,
			cmdArr: cmd.CmdArg,
		}

		// A dry run only shows the command
		if cmd.TTY && !dryRun {
			return runTTY(cmd.Cmd, dao.MergeEnvs(client.Env, cmd.EnvList), client.Path, os.Stderr)
		}

		err := RunTableCmd(args, data, dataMutex, &wg)
		intr.check(err)
		if err != nil {
			if failed == nil {
				failed = err
			}
			if !task.SpecData.IgnoreErrors {
				return err
			}
		}
	}

	if task.Cmd != "" {
		args := TableCmd{
			rIndex: rIndex,
			cIndex: len(task.Commands) + 1,
			client: client,
			dryRun: dryRun,
			shell:  task.ShellProgram,
			env:    task.EnvList,
			cmd:    task.Cmd,
			cmdArr: task.CmdArg,
		}

		if task.TTY && !dryRun {
			return runTTY(task.Cmd, dao.MergeEnvs(client.Env, task.EnvList), client.Path, os.Stderr)
		}

		err := RunTableCmd(args, data, dataMutex, &wg)
		intr.check(err)
		if err != nil {
			if failed == nil {
				failed = err
			}
			if !task.SpecData.IgnoreErrors {
				return err
			}
		}
	}

	wg.Wait()

	return failed
}

func RunTableCmd(t TableCmd, data dao.TableOutput, dataMutex *sync.RWMutex, wg *sync.WaitGroup) error {
	combinedEnvs := dao.MergeEnvs(t.client.Env, t.env)

	if t.dryRun {
		data.Rows[t.rIndex].Columns[t.cIndex] = t.cmd
		return nil
	}

	err := t.client.Run(t.shell, combinedEnvs, t.cmdArr)
	if err != nil {
		// The command didn't start: say why, in place of its output
		dataMutex.Lock()
		data.Rows[t.rIndex].Columns[t.cIndex] = err.Error()
		dataMutex.Unlock()
		return err
	}

	// Read both pipes without the lock of the table: a reader that holds it
	// while reading waits for the command to close its pipe, and a command that
	// fills the pipe of the other reader (64 KB) waits for that reader, which
	// waits for the lock, so none of them ends.
	var stdout, stderr []byte

	// Copy over commands STDOUT.
	var stdoutHandler = func(client Client) {
		defer wg.Done()
		var err error
		stdout, err = io.ReadAll(client.Stdout())
		if err != nil && err != io.EOF {
			fmt.Fprintf(os.Stderr, "%v", err)
		}
	}
	wg.Add(1)
	go stdoutHandler(t.client)

	// Copy over tasks's STDERR.
	var stderrHandler = func(client Client) {
		defer wg.Done()
		var err error
		stderr, err = io.ReadAll(client.Stderr())
		if err != nil && err != io.EOF {
			fmt.Fprintf(os.Stderr, "%v", err)
		}
	}
	wg.Add(1)
	go stderrHandler(t.client)

	wg.Wait()

	// The output is the STDOUT followed by the STDERR of the command, on lines of their own
	var output []string
	for _, out := range [][]byte{stdout, stderr} {
		if o := strings.TrimSuffix(string(out), "\n"); o != "" {
			output = append(output, o)
		}
	}

	dataMutex.Lock()
	data.Rows[t.rIndex].Columns[t.cIndex] = fmt.Sprintf("%s%s", data.Rows[t.rIndex].Columns[t.cIndex], strings.Join(output, "\n"))
	dataMutex.Unlock()

	if err := t.client.Wait(); err != nil {
		// Suppress Go's *exec.ExitError ("exit status N") — it's a stdlib
		// stringification of the process exit code that adds no information
		// the command's own stderr (already captured above) doesn't convey,
		// and it breaks --omit-empty-rows for commands that intentionally
		// exit non-zero (e.g. `grep -v` with no matches). Real mani-level
		// errors (I/O, plumbing) still surface in the cell.
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			data.Rows[t.rIndex].Columns[t.cIndex] = fmt.Sprintf("%s\n%s", data.Rows[t.rIndex].Columns[t.cIndex], err.Error())
		}
		return err
	}

	return nil
}

func initSpinner() (*yacspin.Spinner, error) {
	spinner, err := dao.TaskSpinner()
	if err != nil {
		return &spinner, err
	}

	err = spinner.Start()
	if err != nil {
		return &spinner, err
	}

	spinner.Message(" Running")

	return &spinner, nil
}
