package exec

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"

	"golang.org/x/term"

	"github.com/gookit/color"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
)

func (exec *Exec) Text(
	dryRun bool,
	stdout io.Writer,
	stderr io.Writer,
) {
	_ = exec.TextErrors(dryRun, stdout, stderr)
}

// TextErrors is Text, that also returns the error of each client that failed,
// by the index of the client, and nil for one that didn't.
func (exec *Exec) TextErrors(
	dryRun bool,
	stdout io.Writer,
	stderr io.Writer,
) []error {
	task := exec.Tasks[0]
	clients := exec.Clients

	prefixMaxLen := calcMaxPrefixLength(clients)

	errs := make([]error, len(clients))
	wg := core.NewSizedWaitGroup(task.SpecData.Forks)
	for i, c := range clients {
		task := exec.Tasks[i]
		wg.Add()

		if task.SpecData.Parallel {
			go func(i int, c Client, wg *core.SizedWaitGroup) {
				defer wg.Done()
				errs[i] = exec.TextWork(i, prefixMaxLen, dryRun, stdout, stderr)
			}(i, c, &wg)
		} else {
			func(i int, c Client, wg *core.SizedWaitGroup) {
				defer wg.Done()
				errs[i] = exec.TextWork(i, prefixMaxLen, dryRun, stdout, stderr)
			}(i, c, &wg)
		}
	}

	wg.Wait()

	fmt.Fprintf(stdout, "\n")

	return errs
}

func (exec *Exec) TextWork(
	rIndex int,
	prefixMaxLen int,
	dryRun bool,
	stdout io.Writer,
	stderr io.Writer,
) error {
	client := exec.Clients[rIndex]
	task := exec.Tasks[rIndex]
	prefix := getPrefixer(client, rIndex, prefixMaxLen, task.ThemeData.Stream, task.SpecData.Parallel)

	// The first command that failed, also when ignore_errors let the rest run
	var failed error

	var numTasks int
	if task.Cmd != "" {
		numTasks = len(task.Commands) + 1
	} else {
		numTasks = len(task.Commands)
	}

	var wg sync.WaitGroup
	for j, cmd := range task.Commands {
		args := TableCmd{
			rIndex:   rIndex,
			cIndex:   j,
			client:   client,
			dryRun:   dryRun,
			shell:    cmd.ShellProgram,
			env:      cmd.EnvList,
			cmd:      cmd.Cmd,
			cmdArr:   cmd.CmdArg,
			desc:     cmd.Desc,
			name:     cmd.Name,
			numTasks: numTasks,
		}

		// A dry run only shows the command
		if cmd.TTY && !dryRun {
			return runTTY(cmd.Cmd, dao.MergeEnvs(client.Env, cmd.EnvList), client.Path, stderr)
		}

		err := RunTextCmd(args, task.ThemeData.Stream, prefix, task.SpecData.Parallel, &wg, stdout, stderr)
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
			rIndex:   rIndex,
			cIndex:   len(task.Commands),
			client:   client,
			dryRun:   dryRun,
			shell:    task.ShellProgram,
			env:      task.EnvList,
			cmd:      task.Cmd,
			cmdArr:   task.CmdArg,
			desc:     task.Desc,
			name:     task.Name,
			numTasks: numTasks,
		}

		if task.TTY && !dryRun {
			return runTTY(task.Cmd, dao.MergeEnvs(client.Env, task.EnvList), client.Path, stderr)
		}

		err := RunTextCmd(args, task.ThemeData.Stream, prefix, task.SpecData.Parallel, &wg, stdout, stderr)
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

func RunTextCmd(
	t TableCmd,
	textStyle dao.Stream,
	prefix string,
	parallel bool,
	wg *sync.WaitGroup,
	stdout io.Writer,
	stderr io.Writer,
) error {
	combinedEnvs := dao.MergeEnvs(t.client.Env, t.env)

	if textStyle.Header && !parallel {
		printHeader(stdout, t.cIndex, t.numTasks, t.name, t.desc, textStyle)
	}

	if t.dryRun {
		printCmd(prefix, t.cmd)
		return nil
	}

	err := t.client.Run(t.shell, combinedEnvs, t.cmdArr)
	if err != nil {
		// The command didn't start: say why
		fmt.Fprintf(stderr, "%s%s\n", prefix, err)
		return err
	}

	// Copy over commands STDOUT.
	wg.Add(1)
	go func(client Client) {
		defer wg.Done()
		var err error
		if prefix != "" {
			_, err = io.Copy(stdout, core.NewPrefixer(client.Stdout(), prefix))
		} else {
			_, err = io.Copy(stdout, client.Stdout())
		}

		if err != nil && err != io.EOF {
			fmt.Fprintf(stderr, "%s", err)
		}
	}(t.client)

	// Copy over tasks's STDERR.
	wg.Add(1)
	go func(client Client) {
		defer wg.Done()
		var err error
		if prefix != "" {
			_, err = io.Copy(stderr, core.NewPrefixer(client.Stderr(), prefix))
		} else {
			_, err = io.Copy(stderr, client.Stderr())
		}

		if err != nil && err != io.EOF {
			fmt.Fprintf(stderr, "%s", err)
		}
	}(t.client)

	wg.Wait()

	if err := t.client.Wait(); err != nil {
		// See table.go: suppress Go's *exec.ExitError ("exit status N");
		// the command's own stderr was already streamed above. Real
		// mani-level errors still print.
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			if prefix != "" {
				fmt.Fprintf(stderr, "%s%s\n", prefix, err)
			} else {
				fmt.Fprintf(stderr, "%s\n", err)
			}
		}

		return err
	}

	return nil
}

// TASK [pwd] -------------
func printHeader(stdout io.Writer, i int, numTasks int, name string, desc string, ts dao.Stream) {
	var header string

	prefixName := ""
	if name == "" {
		prefixName = color.Bold.Sprint("Command")
	} else {
		prefixName = color.Bold.Sprint(name)
	}

	var prefixPart1 string
	if numTasks > 1 {
		prefixPart1 = fmt.Sprintf("%s (%d/%d)", color.Bold.Sprint(ts.HeaderPrefix), i+1, numTasks)
	} else {
		prefixPart1 = color.Bold.Sprint(ts.HeaderPrefix)
	}

	var prefixPart2 string
	if desc != "" {
		prefixPart2 = fmt.Sprintf("[%s: %s]", prefixName, desc)
	} else {
		prefixPart2 = fmt.Sprintf("[%s]", prefixName)
	}

	width, _, _ := term.GetSize(0)

	if prefixPart1 != "" {
		header = fmt.Sprintf("%s %s", prefixPart1, prefixPart2)
	} else {
		header = prefixPart2
	}
	headerLength := len(core.Strip(header))

	if width > 0 && ts.HeaderChar != "" {
		repeatCount := max(0, width-headerLength-1)
		header = fmt.Sprintf("\n%s %s\n\n", header, strings.Repeat(ts.HeaderChar, repeatCount))
	} else {
		header = fmt.Sprintf("\n%s\n\n", header)
	}
	fmt.Fprint(stdout, header)
}

// mani | /projects/mani
func getPrefixer(client Client, i, prefixMaxLen int, textStyle dao.Stream, parallel bool) string {
	if !textStyle.Prefix {
		return ""
	}

	// Project name color
	var prefixColor color.RGBColor
	if len(textStyle.PrefixColors) < 1 {
		prefixColor = dao.StyleFg("")
	} else {
		fg := textStyle.PrefixColors[i%len(textStyle.PrefixColors)]
		prefixColor = dao.StyleFg(fg)
	}

	prefix := client.Prefix()
	prefixLen := len(prefix)
	// If we don't have a task header or the execution is parallel, then left pad the prefix.
	if (!textStyle.Header || parallel) && len(prefix) < prefixMaxLen { // Left padding.
		prefixString := prefix + strings.Repeat(" ", prefixMaxLen-prefixLen) + " | "
		prefix = prefixColor.Sprint(prefixString)
	} else {
		prefixString := prefix + " | "
		prefix = prefixColor.Sprint(prefixString)
	}

	return prefix
}

func calcMaxPrefixLength(clients []Client) int {
	var prefixMaxLen = 0
	for _, c := range clients {
		prefix := c.Prefix()
		if len(prefix) > prefixMaxLen {
			prefixMaxLen = len(prefix)
		}
	}

	return prefixMaxLen
}

func printCmd(prefix string, cmd string) {
	scanner := bufio.NewScanner(strings.NewReader(cmd))
	for scanner.Scan() {
		fmt.Printf("%s%s\n", prefix, scanner.Text())
	}
}
