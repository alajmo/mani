//go:build windows
// +build windows

package exec

func ExecTTY(cmd string, envs []string, dir string) error {
	return nil
}
