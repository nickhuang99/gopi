//go:build windows

package signalrec

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
)

// platform_windows.go — the WINDOWS HALF of the three platform facts this
// package needs, and every one of them is a NAMED DEGRADATION rather than an
// invented value (the shape internal/sigsource/install_other.go established).
//
// WHY THIS PACKAGE CAN DEGRADE WITHOUT LYING: its whole product is a provenance
// RECORD — who killed this process. On a target where the mechanism is absent,
// the honest record says what was measured and leaves the rest out; what must
// never happen is a plausible-looking value (a group id of 0 read as "group 0",
// an empty control set rendered as "controls exist and none fired").
//
// ① CONTROL SIGNALS — windows has no SIGUSR1/SIGUSR2 (its signal vocabulary is
// SIGINT/SIGTERM/SIGHUP/SIGQUIT plus the console events). gopi's force /
// interrupt spellings are therefore ABSENT, not renumbered: an empty list means
// nothing extra is registered, which is exactly the truth.
//
// ② getpgrp(2) — windows has no process GROUPS of the POSIX kind (a console
// process group is a different concept with different ids), so there is no
// number this package may put in the record's PGID field. It reports
// processGroupIDUnmeasured (-1) and the record carries that sentinel rather than
// the zero value, because 0 is a LEGAL group id and would read as a measurement
// (Rule 15a: a field's zero value must not be able to impersonate a reading).
//
// ③ kill(2) — no equivalent that re-raises a POSIX signal at self with default
// disposition. Windows' ExitProcess/TerminateProcess is a DIFFERENT mechanism
// (it does not exercise a signal disposition), so substituting it would make the
// re-raise test meaningless. The refusal is reported by the caller (reRaise
// prints it), never swallowed.
//
// THE COST, stated so it is not discovered later: on windows no re-raise fidelity
// is provable, gopi's own control signals do not exist (so a worker there cannot
// be force-interrupted by signal), and the record's PGID is the unmeasured
// sentinel. Linux and darwin behaviour is untouched: this file compiles only for
// GOOS=windows.

// processGroupIDUnmeasured is the sentinel a record carries when this platform
// has no process-group id to report. It is negative on purpose: 0 is a legal
// group id, so it cannot double as "not measured".
const processGroupIDUnmeasured = -1

// controlSignals is EMPTY here: gopi's control spellings do not exist.
func controlSignals() []os.Signal { return nil }

// classifyControlSignal never answers: no signal here is one of gopi's own.
func classifyControlSignal(s syscall.Signal) (string, bool) { return "", false }

// processGroupID reports the unmeasured sentinel (see the file comment).
func processGroupID() int { return processGroupIDUnmeasured }

// raiseSignal refuses, by name: windows has no kill(2) with POSIX
// default-disposition semantics, and substituting TerminateProcess would test a
// different mechanism.
func raiseSignal(sig syscall.Signal) error {
	return fmt.Errorf(
		"signalrec: no kill(2) re-raise for %s/%s — signal %d cannot be re-raised at this process with POSIX "+
			"default-disposition semantics here (TerminateProcess is a different mechanism)",
		runtime.GOOS, runtime.GOARCH, int(sig))
}
