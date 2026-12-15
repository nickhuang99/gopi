//go:build !unix

package scratch

import (
	"fmt"
	"os"
	"runtime"
)

// platform_notunix.go — the NON-UNIX half of the child-resource clamp and of the
// POSIX primitive readings. This file serves windows, plan9, js/wasm and
// wasip1/wasm, and it is the file that used to be named `platform_windows.go`.
//
// WHY THE RENAME IS PART OF THE FIX AND NOT A TIDY-UP. A `_windows` FILE-NAME
// SUFFIX is an implicit build constraint the Go tool ANDs onto the directive
// inside the file: `platform_windows.go` + `//go:build !unix` compiles as
// `!unix && windows` and hands plan9, js and wasip1 NOTHING — every symbol it
// declares is "undefined" at some caller's site, in another package, which is
// far harder to diagnose than a refusal that names itself. The tag now says what
// the code means (`!unix`) and the name says nothing about a GOOS, so the two
// cannot drift apart again.
//
// Each refusal below is a REAL fact about those four targets, measured on
// go1.24.0 with `GOOS=<t> go doc syscall.<sym>`:
//
//	windows  no Rlimit, no Getrlimit, no Setrlimit, no Stat_t, no ENOTCONN
//	plan9    no Rlimit, no Getrlimit, no Stat_t, no ENOTCONN (and its Open takes
//	         (path, int) rather than POSIX's (path, flags, perm))
//	js/wasm  no Rlimit/Getrlimit (fs calls are wired to node), no O_NOFOLLOW
//	wasip1   Rlimit EXISTS but Getrlimit always returns ENOSYS and Setrlimit is
//	         not declared — a struct with no implementation behind it

// The GOOS values a per-target sentence below distinguishes. They are the
// standard library's own spellings (Rule 1b: a compared string gets a name).
const (
	goosWindows = "windows"
	goosPlan9   = "plan9"
	goosJS      = "js"
	goosWASIP1  = "wasip1"
)

// rlimitAddressSpaceResource has no value here: the constant exists so limits.go
// compiles on every target, and it is never passed anywhere on this one because
// clampAddressSpace answers "do not touch this knob" without reading it.
const rlimitAddressSpaceResource = 0

// rlimitClampSupported reports that this target cannot read or lower a process
// resource limit.
func rlimitClampSupported() bool { return false }

// rlimitUnsupportedReason names the degradation for the operator-facing report.
func rlimitUnsupportedReason() string {
	return "this platform has no rlimit: " + runtime.GOOS + "/" + runtime.GOARCH + " " + notUnixRlimitNeed(runtime.GOOS)
}

// notUnixRlimitNeed is the per-target tail of that sentence: what a clamp WOULD
// need here. It is a function rather than a table so an unrecognised GOOS still
// yields a true sentence — a target added tomorrow gets the last arm, which is
// what `!unix` means by construction.
func notUnixRlimitNeed(goos string) string {
	switch goos {
	case goosWindows:
		return "would need a JOB OBJECT (ProcessMemoryLimit / ActiveProcessLimit) to clamp a child, " +
			"and no such binding is built here"
	case goosPlan9:
		return "has no rlimit in its syscall package (no Rlimit type, no Getrlimit), " +
			"and no per-process memory ceiling to lower at this layer"
	case goosJS:
		return "has no rlimit in its syscall package — the js/wasm runtime is the host JS engine's guest, " +
			"so a child's ceiling would have to be set by whoever launched it"
	case goosWASIP1:
		return "declares a Rlimit type whose Getrlimit always returns ENOSYS and no Setrlimit at all, " +
			"so the WASI host decides the child's limits and this program cannot lower them"
	}
	return "has no rlimit binding in its syscall package, so a child cannot be clamped at this layer"
}

// rlimitAddressSpaceUnsupportedReason is empty: rlimitUnsupportedReason already
// says the whole clamp is unenforced here, and a second sentence would repeat
// it on the same report line.
func rlimitAddressSpaceUnsupportedReason() string { return "" }

// clampAddressSpace is the named no-op: nothing can be tightened on a target
// with no rlimit to read.
func clampAddressSpace(want uint64) (uint64, bool) { return 0, false }

// clampToParent is the named no-op: returning apply=false is the honest answer
// ("do not touch this knob") rather than a value nothing measured.
func clampToParent(resource int, want uint64) (uint64, bool) { return 0, false }

// reopenIsProvablyGone answers the attachments-archive probe's closing question:
// after the probe file was removed, is the path provably ABSENT?
//
// THIS IS A REAL IMPLEMENTATION FOR ALL FOUR TARGETS, NOT A DEGRADATION:
// os.Lstat exists on windows, plan9, js and wasip1, and on every one of them it
// does NOT follow a symlink (windows opens with FILE_FLAG_OPEN_REPARSE_POINT,
// plan9's stat is lstat-shaped, js calls the runtime's "lstat" fs op, wasip1
// passes LOOKUP_SYMLINK_NOFOLLOW). That is the same property POSIX gets from
// O_NOFOLLOW, which these targets do not have. The criterion is kept identical
// to the unix half: only "not there" counts as gone.
func reopenIsProvablyGone(probe string) bool {
	_, err := os.Lstat(probe)
	return os.IsNotExist(err)
}

// statDeviceOf is the device-id split's NON-UNIX half, and it is a NAMED
// REFUSAL, not a fabricated reading.
//
// WHY THERE IS NO EQUIVALENT: the number the callers need is st_dev — the
// kernel's id for the filesystem holding a path, which is what makes "are these
// two paths on the same partition?" answerable by comparison (Rule 22's
// criterion, and internal/scratch's whole placement family). windows has no
// st_dev (a volume is identified by the VOLUME SERIAL NUMBER from
// GetVolumeInformationByHandleW on a handle opened with FILE_FLAG_BACKUP_SEMANTICS);
// plan9 has no Stat_t at all in its syscall package; js reports the host's
// simulated one; wasip1's Dev is the WASI host's number, not a mount id this
// tree can compare. Writing any of those here would be an unverified
// implementation wearing a measurement's clothes (Rule 41's third requirement:
// inference must not serve as a criterion) — and THIS HOST HAS NONE OF THESE
// TARGETS to pin it against.
//
// WHY THE REFUSAL IS ACCEPTABLE: every caller treats an error as the KEEP /
// unmeasurable direction, never as "measured zero" — attachmentsArchiveSameDevice
// answers "not the same device" (KEEP) when the stat fails, and
// MeasureToolchainCache refuses with the error rather than guessing a device. So
// the placement probes say "I cannot measure this host" instead of silently
// comparing two fabricated zeros (which would make every path look co-located
// with every other).
func statDeviceOf(path string) (uint64, error) {
	return 0, fmt.Errorf(
		"scratch: no stat(2) device-id binding for %s/%s — this platform identifies a volume by a "+
			"handle-derived serial number, not by st_dev, so the device id of %q cannot be measured here",
		runtime.GOOS, runtime.GOARCH, path)
}

// mountEndpointDisconnected reports whether err is the kernel's "transport
// endpoint is not connected" — the answer that authorises detaching a dead FUSE
// mount (mount_detach.go's probeMountPoint).
//
// FALSE HERE, AND THAT IS THE CONSERVATIVE ANSWER, not a stub: the arm this
// serves reads /proc/self/mounts, which does not exist on windows, plan9, js or
// wasip1 — so on these targets the read itself fails and the sweep already
// reports "could not measure" (KEEP). syscall.ENOTCONN is not even declared on
// windows or plan9 (measured), so a shared spelling would put this package right
// back where the `!windows` tag did: undefined at a call site in another file.
// Returning false — "not measurably disconnected" — keeps the detach guard
// closed, which is the direction that cannot destroy anything.
func mountEndpointDisconnected(err error) bool { return false }
