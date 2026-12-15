//go:build !windows

package signalrec

import (
	"os"
	"syscall"
)

// platform_posix.go — the POSIX half of the THREE platform-specific facts this
// package needs, isolated so a target without them gets a file of its own
// (platform_windows.go, a named degradation) instead of a tagged-out hole:
//
//	① gopi's own control spellings (SIGUSR1 / SIGUSR2) — they do not exist on
//	  windows at all, so the LISTS and the NAME MAPPING that carry them must be
//	  split, while the terminating set (SIGTERM/SIGINT/SIGHUP) stays shared.
//	② getpgrp(2), recorded into every provenance record as PGID.
//	③ kill(2) to self, which is how a re-raise reaches the default disposition.
//
// Nothing here changes behaviour on linux or darwin: these bodies are the code
// that used to sit inline in signalrec.go, moved without edits.

// controlSignals are the signals gopi uses as its OWN vocabulary (force /
// interrupt), beyond the terminating set. They are appended to the watched set.
func controlSignals() []os.Signal { return []os.Signal{syscall.SIGUSR1, syscall.SIGUSR2} }

// classifyControlSignal names gopi's own control spellings; ok=false means the
// signal is not one of them (the caller keeps looking).
func classifyControlSignal(s syscall.Signal) (string, bool) {
	switch s {
	case syscall.SIGUSR1:
		return "SIGUSR1", true
	case syscall.SIGUSR2:
		return "SIGUSR2", true
	}
	return "", false
}

// processGroupID is getpgrp(2): the group id the kernel assigned this process.
func processGroupID() int { return syscall.Getpgrp() }

// raiseSignal delivers sig to THIS process. It is the deliberate re-raise for
// default-disposition fidelity, not a probe: signal 0 is never passed here.
func raiseSignal(sig syscall.Signal) error { return syscall.Kill(os.Getpid(), sig) }
