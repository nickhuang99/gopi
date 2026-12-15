package scratch

// suite_package_lock_driver.go — the package lock's DRIVER identity, and the one
// question the holder's own ladder cannot answer.
//
// THE DEFECT THIS CLOSES (measured on this host, bug row family of 01a1d278).
// A foreground `make test-budget` was killed by the bash tool's 120s idle net.
// scripts/test-budget.sh spawns the suite through `setsid` (Rule 42's containment —
// deliberately kept), so `go test` SURVIVED its launcher by up to `-timeout 45m` and
// kept the per-package lock of whatever package it was running. Every later run of
// that package then exited with SuiteBusyExitCode (99), and Rule 42 forbids anybody
// from signalling that survivor: it is a process nobody left alive holds a handle to.
//
// WHY THE HOLDER LADDER ALONE CANNOT FIX THIS. OwnerVerdictFor answers "is the
// RECORDED HOLDER still that live process?" — and for the orphaned suite the answer
// is a truthful LIVE. The holder is alive; what is dead is the thing that started it
// and would have reaped it, and the record never said who that was.
//
// SO THE RECORD NAMES ITS DRIVER. A take writes the pid AND kernel start ticks of the
// process that DROVE it (scripts/test-budget.sh's own shell, handed down through the
// environment — internal/testutil is the ONE reader). The next take then asks the
// second question: is the driver still the process it claims to be?
//
//	driver gone                  → the lock is abandoned by its DRIVER → reclaim
//	driver pid recycled          → same judgement: the driver that took it is gone
//	driver live, same ticks      → the lock is genuinely in flight → refuse as before
//	no driver recorded           → nothing to judge → refuse as before (Rule 15a:
//	                                an unmeasured fact is never a death)
//	driver unmeasurable          → refuse: unknown is not gone either
//
// This is NOT a second liveness implementation (Rule 14): the judgement is
// procname.RunnerIdentity, the same ladder OwnerVerdictFor uses, over the same
// pid + kernel-start-ticks factor pair. It adds a SUBJECT, never a mechanism.
//
// AND IT NEVER SIGNALS ANYTHING. Reclaiming a lock is removing a directory whose
// driver is provably gone; the survivor process (if the driver died but the suite
// did not) is left strictly alone — Rule 42 governs that half, and scripts/
// test-budget.sh's own trap is the only door to it (it may signal the child it
// created and holds).

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nickhuang99/gopi/internal/procname"
)

const (
	// SuitePackageLockDriverKey is the lock record's DRIVER field: "<pid>:<start ticks>"
	// of the process that drove this take. It is deliberately ONE line — the record is
	// line-oriented, and two fields would let a half-written record state a pid with no
	// incarnation, which the ladder must read as unmeasured rather than as a death.
	SuitePackageLockDriverKey = "driver"

	// SuitePackageLockDriverSeparator splits the two halves of that field.
	SuitePackageLockDriverSeparator = ":"

	// SuitePackageLockDriverEnvName is the environment variable through which a LAUNCHER
	// tells the take who drove it: "<pid>:<start ticks>" of the launcher's own shell.
	// scripts/test-budget.sh is its ONE producer; internal/testutil is its ONE reader
	// (Rule 2), and the value is written into the lock record verbatim so the next take
	// can judge it. A take whose environment states none records none — an absent driver
	// is a fact, never an invented pid.
	SuitePackageLockDriverEnvName = "GOPI_SUITE_PACKAGE_LOCK_DRIVER"
)

// SuitePackageDriver is the identity a take is DRIVEN by: the pid and the kernel
// start ticks of the process that launched it. A zero Pid means "nothing declared a
// driver" — which is a fact this build must carry forward, never invent over.
type SuitePackageDriver struct {
	// Pid is the driver's process id (0 = none declared).
	Pid int
	// Start is the driver's kernel start ticks (0 = the declaration named no
	// incarnation, so the driver can never be judged gone).
	Start uint64
}

// Declared reports whether a driver identity was handed to the take at all.
func (d SuitePackageDriver) Declared() bool { return d.Pid > 0 && d.Start > 0 }

// String renders the record field's value, or "" when nothing was declared.
func (d SuitePackageDriver) String() string {
	if d.Pid <= 0 {
		return ""
	}
	return strconv.Itoa(d.Pid) + SuitePackageLockDriverSeparator + strconv.FormatUint(d.Start, 10)
}

// ParseSuitePackageDriver reads a record's driver field. A field naming a pid but no
// readable incarnation is returned with Start = 0 — the caller reports it as
// unmeasured rather than treating it as a death (Rule 15a).
func ParseSuitePackageDriver(value string) SuitePackageDriver {
	value = strings.TrimSpace(value)
	if value == "" {
		return SuitePackageDriver{}
	}
	pidPart, startPart, found := strings.Cut(value, SuitePackageLockDriverSeparator)
	pid, err := strconv.Atoi(strings.TrimSpace(pidPart))
	if err != nil || pid <= 0 {
		return SuitePackageDriver{}
	}
	var start uint64
	if found {
		if n, err := strconv.ParseUint(strings.TrimSpace(startPart), 10, 64); err == nil {
			start = n
		}
	}
	return SuitePackageDriver{Pid: pid, Start: start}
}

// The words a driver judgement is reported under. Constants for the usual reason
// (Rule 1b/13): the refusal text, the reclaim notice and the tests quote them.
const (
	// SuitePackageDriverLive: the recorded driver is still that live process, so the
	// holder must be a genuine sibling run.
	SuitePackageDriverLive = "live"
	// SuitePackageDriverGone: no process exists at the recorded driver pid.
	SuitePackageDriverGone = "gone"
	// SuitePackageDriverRecycled: something is alive at that pid, but it is not the
	// process that took the lock.
	SuitePackageDriverRecycled = "recycled"
	// SuitePackageDriverUndeclared: the record states no driver at all (an older
	// build's record, or a take that was handed none).
	SuitePackageDriverUndeclared = "undeclared"
	// SuitePackageDriverUnmeasured: the record names a driver the kernel would not
	// answer for. Never a death (Rule 15a).
	SuitePackageDriverUnmeasured = "unmeasured"
)

// SuitePackageDriverVerdict is the judged disposition of the recorded driver, with
// the sentence that decided it (carried verbatim into whatever the caller prints).
type SuitePackageDriverVerdict struct {
	// Outcome is one of the five words above.
	Outcome string
	// Driver is the identity that was judged (as recorded).
	Driver SuitePackageDriver
	// Reason is the evidence: which factors were compared and what the kernel said.
	Reason string
	// Stale reports whether the lock may be reclaimed BECAUSE of this judgement.
	// It is true only for a PROVEN-gone driver.
	Stale bool
}

// suitePackageDriverVerdict judges the driver a lock record names.
//
// holderPid is the recorded HOLDER's pid: a take whose driver IS its holder (a test
// that drives itself) says nothing about abandonment, so it is reported undeclared —
// the ladder's own answer for the holder is then the only one there is.
func suitePackageDriverVerdict(dir string, holderPid int) SuitePackageDriverVerdict {
	driver := readDriverFromRecord(dir)
	if driver.Pid <= 0 {
		return SuitePackageDriverVerdict{
			Outcome: SuitePackageDriverUndeclared,
			Reason:  "the record names no driver, so only the holder's own judgement can decide this lock",
		}
	}
	if holderPid > 0 && driver.Pid == holderPid {
		return SuitePackageDriverVerdict{
			Outcome: SuitePackageDriverUndeclared,
			Driver:  driver,
			Reason: fmt.Sprintf("the recorded driver pid %d IS the holder — the take drove itself, so the driver "+
				"identity adds nothing to the holder's own judgement", driver.Pid),
		}
	}
	if driver.Start == 0 {
		return SuitePackageDriverVerdict{
			Outcome: SuitePackageDriverUnmeasured,
			Driver:  driver,
			Reason: fmt.Sprintf("the record names driver pid %d with NO readable incarnation (start ticks), so whether "+
				"it is the process that took the lock cannot be decided — unknown is never a reclaim", driver.Pid),
		}
	}
	outcome, why := procname.RunnerIdentity(ProcRootDir, procname.Liveness{
		Pid:        strconv.Itoa(driver.Pid),
		StartTicks: int64(driver.Start),
	})
	v := SuitePackageDriverVerdict{Driver: driver}
	switch outcome {
	case procname.OutcomeGone:
		v.Outcome = SuitePackageDriverGone
		v.Stale = true
		v.Reason = fmt.Sprintf("driver pid %d start ticks %d: no such process — the process that took this lock is gone, "+
			"so nothing will ever release it", driver.Pid, driver.Start)
	case procname.OutcomeRecycled:
		v.Outcome = SuitePackageDriverRecycled
		v.Stale = true
		v.Reason = fmt.Sprintf("driver pid %d start ticks %d: the pid now belongs to a DIFFERENT process — the driver that "+
			"took this lock is gone, so nothing will ever release it", driver.Pid, driver.Start)
	case procname.OutcomeLive:
		v.Outcome = SuitePackageDriverLive
		v.Reason = fmt.Sprintf("driver pid %d start ticks %d is still that live process — the holder belongs to a run that "+
			"is really in flight", driver.Pid, driver.Start)
	default:
		v.Outcome = SuitePackageDriverUnmeasured
		v.Reason = fmt.Sprintf("driver pid %d start ticks %d: the kernel would not answer (%s) — unknown is never a reclaim",
			driver.Pid, driver.Start, string(why))
	}
	return v
}

// driverFieldLine renders the record line a take writes for its driver, or "" when
// nothing was declared (a record must not state a driver it never learned).
func driverFieldLine(d SuitePackageDriver) string {
	value := d.String()
	if value == "" {
		return ""
	}
	return fmt.Sprintf("%s=%s\n", SuitePackageLockDriverKey, value)
}

// Evidence renders the driver judgement as ONE record-shaped line, so a refusal's
// evidence block carries both judgements (holder and driver) in the same shape.
func (v SuitePackageDriverVerdict) Evidence() string {
	return fmt.Sprintf(", driver %s", v.Outcome)
}

// readDriverFromRecord is the reader a DIAGNOSTIC (a refusal's evidence line, a
// fixture, a test) uses: the driver the record states, already parsed. A record that
// is absent or states no driver yields the zero value (Pid 0), never a guess.
func readDriverFromRecord(dir string) SuitePackageDriver {
	return ParseSuitePackageDriver(SuitePackageLockRecordFields(dir)[SuitePackageLockDriverKey])
}
