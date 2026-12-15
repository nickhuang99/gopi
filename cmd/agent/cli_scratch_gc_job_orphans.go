// cli_scratch_gc_job_orphans.go — the `gopi tool scratch-gc job-orphans` arm:
// the ONE-SHOT census of job-channel processes whose launcher is GONE.
//
// THE DEFECT (measured 2026-12-06 on this host): `JobStart` spawns a job's
// child with Setsid and no Pdeathsig BY DESIGN (a job must outlive the tool call
// that started it), and the only thing that ever collects such a tree is
// `JobKill`, which runs inside the SAME gopi. So when that gopi dies — a crash, a
// SIGKILL, a finished suite run — the job's tree survives, is reparented to this
// host's init, and NOTHING on the machine ever collects it. Measured on this
// host: the oldest survivor was 35 days old, three were spin loops
// (`while :; do … sleep 0.05; done`), and eleven held a TCP port (eleven
// loopback mock servers, zero ESTABLISHED connections at the moment of
// measurement — a fact with a shelf life, which is why a port is HELD and never
// killed here).
//
// WHY THIS IS AN ARM OF AN EXISTING VERB AND NOT A NEW THING (Rule 35 / GOPI.md
// §4.13): a reaper that ticks would be exactly the dependency the operator's
// permanent ban forbids — a process created to watch a leak. `scratch-gc` is
// already the host's ONE one-shot upkeep face; this arm adds a PREDICATE (and a
// reporting face) and no schedule, no daemon, no state and no script.
//
// WHY IT DEFAULTS TO A DRY RUN AND WHY `--kill` IS THE ONLY DESTRUCTIVE
// SPELLING: the targets are processes belonging to OTHER RUNS' work, and the
// disposition of a leaked tree is the operator's boundary, not a console's. A
// dry run is also what makes the arm usable as evidence: it prints the pid, the
// marker, the age, the verdict and the reason, so a reader can check every line
// against `ps` before authorising anything.
//
// RULE 42 (a signal is addressed to a PROCESS, never to a NUMBER): every
// delivery goes through internal/tools' ONE incarnation-guarded sender, so a pid
// recycled between the census and the signal is REFUSED by name rather than
// signalled. `kill -PGID` is not used at all: the census is per-process and
// carries the marker, which is a stronger identity than a group number (a pgid
// is recyclable, and memory #5227's measured incident is a group signal reaching
// the operator's desktop).
//
// RULE 24 (cgroup is not a detector): a leaked job tree is still inside its
// login session's scope, which is exactly why "it looks detached" is not a
// reason to skip it — and why the orphan test here is `ppid ∈
// OrphanReparentTargets` (a MEASURED fact about who would have reaped it) rather
// than any cgroup reading.

package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/nickhuang99/gopi/internal/joborphan"
	"github.com/nickhuang99/gopi/internal/procname"
	"github.com/nickhuang99/gopi/internal/tools"
)

const (
	// scratchGCJobOrphansFlag is the arm selector:
	// `gopi tool scratch-gc job-orphans`.
	scratchGCJobOrphansFlag = "job-orphans"

	// scratchGCJobOrphansRole labels the arm's `role=` field, so an operator
	// tells it apart from every other scratch-gc line at a glance.
	scratchGCJobOrphansRole = "cli-job-orphans"

	// scratchGCJobOrphansKillFlag is the arm's ONE destructive spelling. Every
	// other spelling — including no flag at all — is a dry run.
	scratchGCJobOrphansKillFlag = "--kill"

	// scratchGCJobOrphansSampleFlag sets the CPU-sample window used to tell a
	// spinner from an idle tree. Default below; a knob because the two failure
	// directions are real (too short and a busy-but-sleeping loop looks idle;
	// too long and a oneshot pass is slow).
	scratchGCJobOrphansSampleFlag = "--sample-ms"

	// scratchGCJobOrphansDefaultSampleMS is the sample window's built-in
	// default: long enough for a `sleep 0.05` loop to show movement, short
	// enough that a one-shot pass stays fast.
	scratchGCJobOrphansDefaultSampleMS = 300
)

// The arm's output shapes. logfmt key=value, ONE line per process, so a reader
// can diff two censuses and a parser can read one (the discipline every other
// scratch-gc arm follows).
const (
	// scratchGCJobOrphansLineFmt is one carrier's line. Field order is fixed
	// and every field is present on every line (an absent value prints as an
	// empty field rather than being dropped — a variable-arity logfmt line is
	// a line nobody can parse).
	scratchGCJobOrphansLineFmt = "job-orphans pid=%d verdict=%s age=%s ppid=%d state=%s startticks=%d children=%d ports=%s marker=%s cmd=%q reason=%q"
	// scratchGCJobOrphansSummaryFmt is the tally, kept as its own shape
	// because its fields are counts, not a process.
	scratchGCJobOrphansSummaryFmt = "scratch-gc role=%s carriers=%d roots=%d orphans=%d killable=%d spinner=%d held=%d live=%d unmeasurable=%d scanned=%d unreadable_env=%d reparent_targets=%s dry_run=%t"
	// scratchGCJobOrphansKillLineFmt is ONE delivery's outcome. `outcome=` is
	// the sender's own word (delivered / skipped-incarnation-changed /
	// already-gone), so a refusal reads as a refusal instead of a silent
	// non-deletion (Rule 15).
	scratchGCJobOrphansKillLineFmt = "job-orphans kill pid=%d startticks=%d outcome=%s err=%q"
	// scratchGCJobOrphansKillSummaryFmt is the kill face's tally.
	scratchGCJobOrphansKillSummaryFmt = "scratch-gc role=%s killed=%d refused=%d already_gone=%d undelivered=%d survivors=%d"
)

// scratchGCJobOrphansNoteNoPorts is the `ports=` field's empty value. It is a
// named constant rather than an inline "-" so the tests and a reader both match
// one spelling.
const scratchGCJobOrphansNoteNoPorts = "-"

// scratchGCJobOrphansNoReason is the `reason=` value for an entry whose evidence
// is the entry itself (a plain killable orphan). "" inside a quoted field is
// indistinguishable from a decoder's zero value, so the absence of a reason is
// SPOKEN (Rule 15).
const scratchGCJobOrphansNoReason = "no launcher remains and it holds nothing"

// runScratchGCJobOrphans is the arm's entry point. kill=false is a pure read.
func runScratchGCJobOrphans(kill bool, sample time.Duration) {
	rep, err := joborphan.Scan(joborphan.ProcRootDefault, sample)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gopi %s %s: %v\n", CliVerbScratchGC, scratchGCJobOrphansFlag, err)
		os.Exit(scratchGCExitError)
	}
	tally := rep.Tally()
	for _, e := range rep.Entries {
		reason := e.Reason
		if reason == "" {
			reason = scratchGCJobOrphansNoReason
		}
		fmt.Printf(scratchGCJobOrphansLineFmt+"\n",
			e.Pid, e.Verdict, e.Age.Round(time.Second), e.PPid, e.State, e.StartTicks,
			e.Children, portsField(e.ListeningPorts), e.Marker, e.Cmd, reason)
	}
	fmt.Printf(scratchGCJobOrphansSummaryFmt+"\n",
		scratchGCJobOrphansRole, tally.Carriers, tally.Roots, tally.Orphans, tally.Killable,
		tally.Spinner, tally.Held, tally.Live, tally.Unknown, rep.Scanned, rep.UnmeasurableNames,
		intsField(rep.ReparentTargets), !kill)
	if !kill {
		return
	}
	res := killJobOrphans(rep)
	if res.Survivors > 0 {
		fmt.Fprintf(os.Stderr, "gopi %s %s: %d orphan(s) SURVIVED SIGKILL after the settle window and still carry %s — pids %s\n",
			CliVerbScratchGC, scratchGCJobOrphansFlag, res.Survivors, joborphan.MarkerEnvName, res.SurvivorPids)
		os.Exit(scratchGCExitError)
	}
}

// jobOrphanKillResult is what ONE `--kill` pass did. It is a returned value
// rather than a set of locals because the arm's exit status and its stderr
// sentence are decided from it, and a test must be able to drive the REAL kill
// path without the process exiting underneath it.
type jobOrphanKillResult struct {
	Killed       int
	Refused      int
	AlreadyGone  int
	Survivors    int
	SurvivorPids string
}

// killJobOrphans delivers SIGKILL to every killable/spinner entry through the
// ONE incarnation-guarded sender and RE-MEASURES afterwards.
//
// THE READ-BACK IS THE POINT (the same discipline job_kill_reap.go follows):
// "the signal was delivered" is not "the process is gone" — kill(2) only QUEUES
// — so a survivor that outlives a bounded settle is REPORTED by pid and never
// papered over with "killed".
func killJobOrphans(rep joborphan.Report) jobOrphanKillResult {
	var res jobOrphanKillResult
	targets := rep.Targets()
	for _, e := range targets {
		outcome, sigErr := tools.SignalJobOrphanIfSameIncarnation(e.Pid, e.StartTicks, syscall.SIGKILL)
		switch outcome {
		case tools.SignalDelivered:
			res.Killed++
		case tools.SignalAlreadyGone:
			res.AlreadyGone++
		default:
			res.Refused++
		}
		fmt.Printf(scratchGCJobOrphansKillLineFmt+"\n", e.Pid, e.StartTicks, outcome, errField(sigErr))
	}
	survivors := settleJobOrphans(targets)
	res.Survivors = len(survivors)
	res.SurvivorPids = pidsField(survivors)
	fmt.Printf(scratchGCJobOrphansKillSummaryFmt+"\n",
		scratchGCJobOrphansRole, res.Killed, res.Refused, res.AlreadyGone, res.Survivors, res.Survivors)
	return res
}

// settleJobOrphans waits a bounded window for the signalled pids to disappear
// and returns whoever is still alive with the SAME incarnation they were
// signalled under.
//
// A pid that is gone, or whose number now names a DIFFERENT incarnation, is not
// a survivor: the first is the outcome the caller wanted and the second means
// this pass's target is dead (Rule 42 — a recycled number is not our process).
func settleJobOrphans(targets []joborphan.Entry) []joborphan.Entry {
	deadline := time.Now().Add(scratchGCJobOrphansSettleWindow)
	for {
		var alive []joborphan.Entry
		for _, e := range targets {
			ticks, ok := procname.StartTicks(joborphan.ProcRootDefault, jobOrphanPIDText(e.Pid))
			if !ok {
				continue // gone: exactly the outcome wanted
			}
			if ticks != jobOrphanTicksText(e.StartTicks) {
				continue // the number names somebody else now (Rule 42)
			}
			alive = append(alive, e)
		}
		if len(alive) == 0 || !time.Now().Before(deadline) {
			return alive
		}
		time.Sleep(scratchGCJobOrphansSettleStep)
	}
}

const (
	// scratchGCJobOrphansSettleStep / …SettleWindow bound the read-back. SIGKILL
	// is uncatchable, so the only thing being waited for is the kernel's
	// bookkeeping; a survivor that outlives the window is REPORTED rather than
	// waited for (the same reasoning jobKillSettleStep/Polls record).
	scratchGCJobOrphansSettleStep   = 25 * time.Millisecond
	scratchGCJobOrphansSettleWindow = 500 * time.Millisecond
)

// scratchGCJobOrphansSampleFromArgs parses --sample-ms N. A bad value is
// REFUSED rather than defaulted: a mistyped window would silently make every
// spinner look idle, and a threshold nobody can see is a threshold nobody can
// check (Rule 15).
func scratchGCJobOrphansSampleFromArgs(args []string) (sample time.Duration, kill bool) {
	sample = scratchGCJobOrphansDefaultSampleMS * time.Millisecond
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == scratchGCJobOrphansKillFlag:
			kill = true
		case a == scratchGCJobOrphansSampleFlag:
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "gopi %s %s: %s needs a value in milliseconds\n",
					CliVerbScratchGC, scratchGCJobOrphansFlag, scratchGCJobOrphansSampleFlag)
				os.Exit(scratchGCExitError)
			}
			sample = msOrExit(args[i+1])
			i++
		case strings.HasPrefix(a, scratchGCJobOrphansSampleFlag+"="):
			sample = msOrExit(strings.TrimPrefix(a, scratchGCJobOrphansSampleFlag+"="))
		default:
			fmt.Fprintf(os.Stderr, "gopi %s %s: unknown argument %q (this arm takes %s and %s N)\n",
				CliVerbScratchGC, scratchGCJobOrphansFlag, a,
				scratchGCJobOrphansKillFlag, scratchGCJobOrphansSampleFlag)
			os.Exit(scratchGCExitError)
		}
	}
	return sample, kill
}

func msOrExit(raw string) time.Duration {
	var n int
	if _, err := fmt.Sscanf(strings.TrimSpace(raw), "%d", &n); err != nil || n <= 0 {
		fmt.Fprintf(os.Stderr, "gopi %s %s: %s requires a positive integer number of milliseconds, got %q\n",
			CliVerbScratchGC, scratchGCJobOrphansFlag, scratchGCJobOrphansSampleFlag, raw)
		os.Exit(scratchGCExitError)
	}
	return time.Duration(n) * time.Millisecond
}

func portsField(ports []int) string {
	if len(ports) == 0 {
		return scratchGCJobOrphansNoteNoPorts
	}
	return intsField(ports)
}

func intsField(xs []int) string {
	if len(xs) == 0 {
		return scratchGCJobOrphansNoteNoPorts
	}
	parts := make([]string, 0, len(xs))
	for _, x := range xs {
		parts = append(parts, jobOrphanPIDText(x))
	}
	return strings.Join(parts, ",")
}

func pidsField(entries []joborphan.Entry) string {
	parts := make([]string, 0, len(entries))
	for _, e := range entries {
		parts = append(parts, jobOrphanPIDText(e.Pid))
	}
	return strings.Join(parts, ",")
}

func errField(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func jobOrphanPIDText(v int) string {
	return fmt.Sprintf("%d", v)
}

func jobOrphanTicksText(v uint64) string {
	return fmt.Sprintf("%d", v)
}
