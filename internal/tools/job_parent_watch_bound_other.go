//go:build !linux

package tools

// job_parent_watch_bound_other.go — the NAMED REFUSAL for every target that is
// not linux (row 01a24850).
//
// The job channel's parent-death binding reads TWO kernel facts: a process's
// stat (state + start ticks) and its exec-time environment, both under /proc, and
// both read by the shell the job runs. On this target there is no /proc to read,
// so the binding cannot be armed — and the honest answer is to say so, on the
// job's own stderr and in the tool's result, rather than to compose a wrapper that
// silently measures nothing (Rule 15).
//
// WHAT A PORT WOULD NEED, so a future one starts from facts and not a guess:
// darwin has no procfs at all (the nearest equivalents are libproc/sysctl); the
// Windows relative is a JOB OBJECT with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE. This
// tree binds neither, and no host here can pin one (Rule 41: inference is not a
// criterion), so none is substituted.
//
// THE DEGRADATION, named: a job started on this target outlives the gopi process
// that started it, exactly as it did before this row. That is a leak, not a
// corruption — the job's own JobKill still reaches it while its launcher lives.
func jobParentWatchBound() (bool, string) {
	return false, "this target has no /proc: the job channel's parent-death binding reads a process's stat and its " +
		"exec-time environment from procfs, so it cannot be armed here (darwin: libproc/sysctl; windows: a job " +
		"object with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE — neither is bound in this tree)"
}
