package tools

// job_orphan_signal.go — the ONE exported door through which a caller OUTSIDE
// this package may deliver a signal to a job-channel orphan (the CLI verb
// `gopi tool scratch-gc job-orphans --kill`, cmd/agent/cli_scratch_gc_job_orphans.go).
//
// WHY AN EXPORTED WRAPPER AND NOT AN EXPORTED `killPID`: the whole point of
// procsignal.go is that a signal is addressed to a PROCESS and never to a
// NUMBER (Rule 42). Exporting the bare sender would hand every future caller the
// one function this package spent a file making unsafe, and the next caller
// would use it. Exporting the GUARDED path instead means the only signal a
// foreign package can send through here is one whose incarnation was read before
// and after delivery — and the three outcomes come back as words, because
// "delivered", "refused because the number moved" and "already gone" are three
// different facts (Rule 15).
//
// The incarnation is passed as the (pid, ticks) pair the census measured, which
// is the same pair TaskKill uses through the same primitive: one sender, one
// guard, no second spelling of "signal if it is still the same process".

import "syscall"

// SignalJobOrphanIfSameIncarnation delivers sig to pid ONLY IF pid still names
// the process whose kernel start ticks were passed in.
//
// A pid whose incarnation differs, a pid <= 1, and the caller's own pid are all
// REFUSED with SignalSkippedIncarnationChanged — a refusal is a result, never a
// crash. Callers pass syscall.SIGKILL (a leaked job tree is already abandoned,
// and a descendant that ignores SIGTERM is exactly what a one-shot cannot wait
// out) but nothing here requires it.
func SignalJobOrphanIfSameIncarnation(pid int, startTicks uint64, sig syscall.Signal) (string, error) {
	return SignalIfSameIncarnation(pid, normalizeTicks(utoa(startTicks)), sig, nil, killPID)
}

// utoa renders start ticks with the package's own canonicaliser in the loop, so
// the string this wrapper compares is spelled exactly as ProcessIncarnationOf
// spells a live reading. A local strconv.Itoa would be a second spelling of the
// same comparison key (Rules 13/14).
func utoa(v uint64) string {
	if v == 0 {
		return ""
	}
	buf := make([]byte, 0, 20)
	for {
		buf = append([]byte{byte('0' + v%10)}, buf...)
		v /= 10
		if v == 0 {
			break
		}
	}
	return string(buf)
}
