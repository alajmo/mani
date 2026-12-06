//go:build !windows

package exec

import (
	"reflect"
	"testing"
)

// The env of a TTY command is mani's, with the env of the command over it,
// each name once, as for a command that isn't run with a TTY.
func TestTTYEnv(t *testing.T) {
	got := ttyEnv(
		[]string{"HOME=/home/me", "foo=shell", "PATH=/bin"},
		[]string{"foo=bar", "branch=dev", "branch=main"},
	)
	want := []string{"HOME=/home/me", "PATH=/bin", "foo=bar", "branch=main"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ttyEnv() = %v, want %v", got, want)
	}
}
