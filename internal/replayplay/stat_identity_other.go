//go:build !unix

package replayplay

import "os"

// statIdentity has no inode to read on this platform; a rotation is detected
// by the file's size alone (the builder's other signal).
func statIdentity(os.FileInfo) (dev, ino uint64, ok bool) { return 0, 0, false }
