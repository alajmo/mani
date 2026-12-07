//go:build !windows
// +build !windows

package dao

import (
	"os"
	"syscall"
)

// fileOwner returns the owner, the group and the number of hard links of a
// file. ok is false when they can't be told.
func fileOwner(fi os.FileInfo) (uid, gid int, links uint64, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0, false
	}
	return int(st.Uid), int(st.Gid), uint64(st.Nlink), true //nolint:unconvert // the type of Nlink differs between systems
}
