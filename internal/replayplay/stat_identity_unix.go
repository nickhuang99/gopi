//go:build unix

package replayplay

import (
	"os"
	"syscall"
)

// statIdentity reads the (dev, inode) pair a rotation is detected by: the
// writer renames the current segment aside and re-creates the same path, so
// the inode is the file's identity across the rotation (the path is not).
func statIdentity(fi os.FileInfo) (dev, ino uint64, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Ino), true
}
