// job_parent_watch.go — the LAUNCHER half of the job channel's parent-death
// binding (row 01a24850): it stamps ONE fact — this process's (pid, kernel start
// ticks) — into the job's prelude so the wrapper (job_parent_watch.sh) can tell
// when the launcher is gone.
//
// THE SEMANTIC THIS FILE DEFINES. A job outlives the bash TOOL CALL that started
// it — that is what a job is for, and childSessionSysProcAttr's Setsid (with no
// Pdeathsig) buys it, and it stays that way. A job must NOT outlive the gopi
// PROCESS that started it, and that edge is what was missing: a job's tree was
// measured still forking 35 days after its launcher died, in a cwd the ground
// sweep had already deleted, and nothing in the system could ever collect it.
//
// WHY THE BINDING IS IN THE JOB'S OWN SHELL AND NOT IN syscall.SysProcAttr.
// Pdeathsig binds the DIRECT child and fires when the process that CARRIES it
// dies; here the thing that has to go is the TREE (a job whose own command runs
// `setsid …` puts its real work in another session — job_kill_reap.go's measured
// shape), and the field cannot be used at all, because childSessionSysProcAttr is
// shared with the resumed runner, which must survive the launcher that started it
// (task_holder_resume.go). A few lines of the same shell that already runs the
// command is not a new mechanism (Rule 35): it lives inside the job's own
// session, dies with the job's own tree, and leaves nothing to reclaim.
package tools

import (
	_ "embed"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/procname"
)

//go:embed job_parent_watch.sh
var jobParentWatchTemplate string

const (
	// jobParentWatchParentPIDEnv carries this launcher's pid into the job's
	// prelude. The watcher polls the kernel's own record for it; it never sends a
	// signal to a pid it merely read out of a file (Rule 42).
	jobParentWatchParentPIDEnv = "GOPI_JOB_PARENT_PID"
	// jobParentWatchParentStartEnv carries this launcher's kernel start ticks, so
	// a RECYCLED pid reads as DEAD instead of as a live parent of a stranger —
	// the same (pid, start ticks) identity taskproc_liveness.go uses.
	jobParentWatchParentStartEnv = "GOPI_JOB_PARENT_START"
	// jobParentWatchGraceEnv is the SIGTERM→SIGKILL grace period, in seconds. Its
	// name is DECLARED once, in internal/config (Rules 1b/13/14): the catalog row
	// an operator reads and the reader here must agree on one spelling.
	jobParentWatchGraceEnv = config.JobTermGraceEnv
	// jobParentWatchSweepEnv is the watcher's poll interval, in seconds, declared
	// in the same place for the same reason.
	jobParentWatchSweepEnv = config.JobSweepEnv

	// The template's substitution markers. A marker is spelled @NAME@ so it can
	// never collide with shell syntax, and substituting one is a plain string
	// replacement of a value this file computed.
	jobParentWatchTplParentPID   = "@JOB_PARENT_PID@"
	jobParentWatchTplParentStart = "@JOB_PARENT_START@"
	jobParentWatchTplGraceSec    = "@JOB_TERM_GRACE_SEC@"
	jobParentWatchTplSweepSec    = "@JOB_SWEEP_SEC@"
	jobParentWatchTplMarker      = "@JOB_MARKER@"
	jobParentWatchTplMarkerEnv   = "@GOPI_JOB_MARKER_ENV@"
)

// jobParentWatchBody composes what a job's `bash -c` runs: the WATCHER FIRST (so
// it is armed before the command can fork work), then the command itself,
// unchanged.
//
// The returned note names a degradation ("" when the binding is fully armed), so
// the caller can say it instead of reporting a protected job it did not protect:
// an unreadable /proc identity is the one case today, and it leaves the template
// telling the job's own stderr that the binding is not armed (Rule 15).
func jobParentWatchBody(command, marker string) (body, note string) {
	if bound, why := jobParentWatchBound(); !bound {
		return command, "job parent-death binding NOT armed on this target — " + why +
			"; this job will outlive the gopi process that started it"
	}
	pid, start, err := ownIdentity()
	pidValue, startValue := "", ""
	if err == nil && pid > 0 {
		pidValue, startValue = strconv.Itoa(pid), start
	}
	if pidValue == "" || startValue == "" {
		note = fmt.Sprintf("job parent-death binding NOT armed: this process's own /proc identity could not be read (%v), "+
			"so the job will outlive the gopi process that started it", err)
	}
	rendered := jobParentWatchTemplate
	for _, sub := range []struct{ marker, value string }{
		{jobParentWatchTplParentPID, pidValue},
		{jobParentWatchTplParentStart, startValue},
		{jobParentWatchTplGraceSec, strconv.Itoa(config.JobTermGraceSec())},
		{jobParentWatchTplSweepSec, strconv.Itoa(config.JobSweepSec())},
		{jobParentWatchTplMarker, marker},
		{jobParentWatchTplMarkerEnv, jobDescendantMarkerEnv},
	} {
		rendered = strings.ReplaceAll(rendered, sub.marker, sub.value)
	}
	return rendered + "\n" + command, note
}

// ownIdentity reports this process's pid and kernel start ticks — the pair that
// names ONE incarnation, which is exactly what the watcher compares.
func ownIdentity() (int, string, error) {
	pid := os.Getpid()
	start, ok := procname.StartTicks(procname.ProcRootDefault, strconv.Itoa(pid))
	if !ok || start == "" {
		return pid, "", fmt.Errorf("cannot read start ticks from /proc/%d/stat", pid)
	}
	return pid, start, nil
}

// JobParentWatchGrace is the grace period a job tree gets after its launcher is
// gone, as a duration. The wrapper receives the same number as seconds, and both
// read config.JobTermGraceSec (Rule 2).
func JobParentWatchGrace() time.Duration {
	return time.Duration(config.JobTermGraceSec()) * time.Second
}
