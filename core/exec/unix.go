//go:build !windows
// +build !windows

package exec

import (
	"os"
	"os/exec"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// ttyMu is held by the TTY command that replaces mani. The directory is the
// process's, so with projects run in parallel, one command would otherwise
// run in the directory that another changed to. The others wait: mani is
// replaced, or the lock is released when it can't be.
var ttyMu sync.Mutex

// ExecTTY replaces mani with the command, run by $SHELL in the directory of the
// project, with the environment of mani and envs, which take precedence, as a
// command that isn't run with a TTY is.
func ExecTTY(cmd string, envs []string, dir string) error {
	shell := "bash"
	foundShell, found := os.LookupEnv("SHELL")
	if found {
		shell = foundShell
	}

	execBin, err := exec.LookPath(shell)
	if err != nil {
		return err
	}

	ttyMu.Lock()

	wd, err := os.Getwd()
	if err != nil {
		ttyMu.Unlock()
		return err
	}
	if err := os.Chdir(dir); err != nil {
		ttyMu.Unlock()
		return err
	}

	err = unix.Exec(execBin, []string{shell, "-c", cmd}, ttyEnv(os.Environ(), envs))

	// mani is still running: back to its own directory
	_ = os.Chdir(wd)
	ttyMu.Unlock()
	return err
}

// ttyEnv is the environment of the command: environ, with envs, which take
// precedence. A name is given once, at its last value, as exec.Cmd does for a
// command that isn't run with a TTY: the process that a TTY command replaces
// mani with gets the environment as it is.
func ttyEnv(environ []string, envs []string) []string {
	all := append(append([]string{}, environ...), envs...)
	last := map[string]int{}
	for i, env := range all {
		name, _, _ := strings.Cut(env, "=")
		last[name] = i
	}

	var merged []string
	for i, env := range all {
		name, _, _ := strings.Cut(env, "=")
		if last[name] == i {
			merged = append(merged, env)
		}
	}
	return merged
}
