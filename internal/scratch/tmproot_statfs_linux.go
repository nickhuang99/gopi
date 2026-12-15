//go:build linux

package scratch

import (
	"fmt"
	"syscall"
)

// statfsAt is the LINUX half of the platform split described in tmproot.go's
// statfsFacts. Field names are taken from `go doc syscall.Statfs_t` for
// GOOS=linux, not from memory:
//
//	Fsid struct { X__val [2]int32 }   ← the field is X__val on linux
//	Type  int64 on linux/amd64,arm64  ← signed
//	Type  int32 on linux/386,arm      ← the SAME field, a NARROWER integer
//	Bsize int64 on linux/amd64,arm64  ← signed
//	Bsize int32 on linux/386,arm      ← same split as Type
//
// THE WIDTH IS A PROPERTY OF THE PLATFORM, SO IT IS NORMALIZED HERE (measured
// 2026-11-25, this tree): `GOOS=linux GOARCH=386 go build ./internal/scratch/`
// and `GOARCH=arm` were both RED with
//
//	tmproot_statfs_linux.go:25:13: cannot use st.Type (variable of type int32) as int64 value in struct literal
//	tmproot_statfs_linux.go:26:13: cannot use st.Bsize (variable of type int32) as int64 value in struct literal
//
// while amd64/arm64 were green — the call sites below assigned the kernel field
// directly and thereby ASSUMED the width the host happened to report. The
// explicit int64() conversions make the assignment independent of it: they are
// no-ops on 64-bit and widen on 32-bit, so this file states the width once and
// the four linux architectures compile from the same source (Rule 13: the value
// is converted at its one landing point, never re-assumed downstream).
//
// The comment blocks above each conversion in the values below are the CHECK
// the darwin half already spells out for its unsigned pair; a bare assignment
// here is the defect, so the conversion is never dropped as redundant.
func statfsAt(path string) (statfsFacts, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return statfsFacts{}, fmt.Errorf("statfs(%s): %w", path, err)
	}
	f := st.Fsid
	return statfsFacts{
		deviceID: uint64(uint32(f.X__val[0]))<<32 | uint64(uint32(f.X__val[1])),
		fsType:   int64(st.Type),  // int32 on 386/arm, int64 on amd64/arm64
		bsize:    int64(st.Bsize), // same platform width split as fsType
		blocks:   st.Blocks,
		bavail:   st.Bavail,
	}, nil
}
