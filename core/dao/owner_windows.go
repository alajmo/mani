//go:build windows
// +build windows

package dao

import "os"

// fileOwner returns the owner, the group and the number of hard links of a
// file. ok is false when they can't be told, as on Windows.
func fileOwner(os.FileInfo) (uid, gid int, links uint64, ok bool) {
	return 0, 0, 0, false
}
