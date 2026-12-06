package exec

import (
	"fmt"
	"io"

	"github.com/gookit/color"
)

// runTTY runs the command with a TTY (ExecTTY), and shows why it couldn't be
// run: the error is returned to a caller that doesn't show it, and the run
// goes on with the next project.
func runTTY(cmd string, envs []string, dir string, stderr io.Writer) error {
	err := ExecTTY(cmd, envs, dir)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", color.FgRed.Sprintf("error"), err)
	}
	return err
}
