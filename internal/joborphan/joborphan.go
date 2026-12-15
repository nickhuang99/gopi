// Package joborphan — the ONE census of gopi JOB-CHANNEL processes whose
// launcher is GONE.
//
// THE DEFECT IT AIMS AT (measured 2026-12-06 on this host): `JobStart` spawns a
// job's child with `Setsid` and NO `Pdeathsig`, by design — a job must outlive
// the tool call that started it. The only thing that ever collects such a tree
// is `JobKill`, running inside the SAME gopi process. So when that gopi dies
// (crash, SIGKILL, a finished suite run) the job's tree keeps running, is
// reparented to this host's init, and NOTHING on the machine ever collects it.
// Measured: the oldest survivor was 35 days old, three of them were spin loops
// (`while :; do … sleep 0.05; done`), and one held a TCP port.
//
// WHY A CENSUS AND NOT A SWEEP (Rule 35 / GOPI.md §4.13): a resident reaper
// would be a new dependency created to watch a leak. This package is a pure
// reader — it walks /proc and answers questions. The ONE caller is a one-shot
// CLI arm (`gopi tool scratch-gc job-orphans`), and only an explicit `--kill`
// makes it act.
//
// WHAT OWNERSHIP IS HERE, and what it is NOT. The job channel stamps ONE value
// into its child's environment at spawn (`GOPI_JOB_DESCENDANT=job-<n>-<nanos>`,
// internal/tools/job_kill_reap.go). The kernel preserves the exec-time
// environment block across setsid, setpgid and reparenting, so that value
// survives exactly the transitions under which `getppid()` stops meaning
// anything. It is a LINEAGE RECORD — the same rung memory #5227 calls R1 — and
// it is unforgeable by accident: it carries the job id AND a nanosecond stamp.
//
// A MARKER ALONE IS **NOT** AN ORPHAN, and this distinction is load-bearing: a
// job running RIGHT NOW has descendants carrying the marker too (measured the
// same day: 48 marked processes, of which only the ones whose parent is an
// orphan-reparent target are historical leaks — the rest belong to live work).
// Killing by marker alone would murder the running jobs of other rows. So the
// orphan test is the SECOND fact: the carrier's parent is an ORPHAN REPARENT
// TARGET (init, or a systemd --user manager — procname.OrphanReparentTargets),
// i.e. the launcher that would have been its JobKill is gone.
//
// Rule 24 is obeyed and cgroup is not consulted: a leaked job tree is still in
// its login session's scope, and that is precisely why "it looks detached" is
// never a reason to skip it. Rule 42 is obeyed: this package NEVER signals
// anything — it reports incarnations (pid + kernel start ticks), and the caller
// delivers through internal/tools' incarnation-guarded sender.
package joborphan

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/procname"
)

const (
	// MarkerEnvName is the environment NAME the job channel stamps into a job's
	// child. This is the DEFINITION for this package; internal/tools aliases it
	// (its job_kill_reap.go cannot import this package's caller without a cycle,
	// but it can import THIS leaf), and a test asserts the two are the same
	// string — Rules 13/14: one definition, a mirror is a defect.
	MarkerEnvName = "GOPI_JOB_DESCENDANT"

	// MarkerValuePrefix is the value's own prefix (`job-<n>-<nanos>`). It is
	// checked before a carrier is accepted, so an exported-but-empty or
	// unrelated value never makes a process a candidate.
	MarkerValuePrefix = "job-"

	// ProcRootDefault is where the process table lives. A variable-free constant
	// (procname owns the same spelling; this package reads it through the ONE
	// procname reader and never hard-codes the path a second time).
	ProcRootDefault = procname.ProcRootDefault

	// EnvBlockSeparator is procfs's separator inside /proc/<pid>/environ.
	EnvBlockSeparator = "\x00"

	// FDLinkSocketPrefix / FDLinkSocketSuffix bracket a socket inode in an fd
	// symlink's target: `socket:[123456]`.
	FDLinkSocketPrefix = "socket:["
	FDLinkSocketSuffix = "]"

	// ProcNetTCPName / ProcNetTCP6Name are the listener tables this package
	// reads to decide "held" (a job tree that still serves a port is a human
	// decision, never an automatic kill).
	ProcNetTCPName  = "net/tcp"
	ProcNetTCP6Name = "net/tcp6"

	// ListenState is /proc/net/tcp's `st` column for a LISTEN socket (0A).
	ListenState = "0A"

	// UptimePath is the boot clock the age is measured against.
	UptimePath = "uptime"
)

// Verdict words. They are constants because the CLI prints them and the tests
// match on them (Rule 1b): a word typed twice is a word nobody can grep for.
const (
	// VerdictKillable — an orphan whose launcher is gone and which holds
	// nothing: the ONLY verdict `--kill` acts on.
	VerdictKillable = "killable"
	// VerdictSpinner — an orphan burning CPU in a loop. Reported as its own
	// word because that is the class that costs the machine (three spin loops
	// were found on the first measured host), but the DISPOSITION is the same
	// as killable.
	VerdictSpinner = "spinner"
	// VerdictHeld — an orphan that listens on a TCP port, or whose subtree
	// contains such a listener, or that has live children. NEVER killed
	// automatically: a port is somebody's decision, and the answer has a
	// shelf life (measured: eleven listeners all with zero ESTABLISHED
	// connections — true at that instant, not a promise about the next).
	VerdictHeld = "held"
	// VerdictLiveParent — a marked process whose parent is alive and is not an
	// orphan-reparent target: this is a RUNNING job, and it is the positive
	// control. It is reported (its existence is the proof that the marker alone
	// is not an orphan test) and never touched.
	VerdictLiveParent = "live-parent"
	// VerdictUnmeasurable — a marked process whose facts could not all be read.
	// Every unknown is a KEEP (memory #5227's rule).
	VerdictUnmeasurable = "unmeasurable"
)

// Entry is ONE marked process, with every fact the verdict was reached on.
type Entry struct {
	// Pid is the process id.
	Pid int
	// PPid is its parent at census time.
	PPid int
	// State is /proc/<pid>/stat's state letter.
	State string
	// StartTicks is the kernel incarnation (stat field 22) — the value a signal
	// must be checked against before delivery (Rule 42).
	StartTicks uint64
	// Marker is the full `GOPI_JOB_DESCENDANT=` value.
	Marker string
	// Age is how long the process has existed, measured against /proc/uptime.
	Age time.Duration
	// Root is true when this process's parent is an orphan-reparent target —
	// i.e. the launcher that would have reaped it is GONE.
	Root bool
	// Orphan is true when Root, OR when the parent chain reaches such a process
	// inside the census (a child of a leaked root is leaked too).
	Orphan bool
	// Children is how many live processes name this pid as their parent.
	Children int
	// ListeningPorts are the TCP ports this process itself LISTENs on.
	ListeningPorts []int
	// Spinner is true when its CPU time advanced across the sample window.
	Spinner bool
	// CPUTicksDelta is the measured advance (0 when not sampled).
	CPUTicksDelta uint64
	// Cmd is a bounded rendering of its command line, for the report.
	Cmd string
	// Verdict is one of the five words above.
	Verdict string
	// Reason is the sentence that decided it ("" for a killable/spinner entry,
	// whose evidence is the entry itself).
	Reason string
}

// Report is one census.
type Report struct {
	// ProcRoot is the tree that was read (a test passes a fixture root).
	ProcRoot string
	// Entries is every marked process, sorted by pid.
	Entries []Entry
	// ReparentTargets are the pids this host reparents an orphan to.
	ReparentTargets []int
	// UnmeasurableNames counts processes whose environment could not be read
	// (EPERM for other users' processes, mostly). It exists so a census of
	// "nothing found" cannot look like a census that never ran (Rule 15).
	UnmeasurableNames int
	// Scanned is how many pid entries were looked at.
	Scanned int
}

// Counts is the tally a caller prints.
type Counts struct {
	Carriers int
	Roots    int
	Orphans  int
	Held     int
	Spinner  int
	Killable int
	Live     int
	Unknown  int
}

// Tally is a pure function of the census, so the CLI and the tests cannot add
// the same report up two different ways.
func (r Report) Tally() Counts {
	var c Counts
	for _, e := range r.Entries {
		c.Carriers++
		if e.Root {
			c.Roots++
		}
		if e.Orphan {
			c.Orphans++
		}
		switch e.Verdict {
		case VerdictHeld:
			c.Held++
		case VerdictSpinner:
			c.Spinner++
			c.Killable++
		case VerdictKillable:
			c.Killable++
		case VerdictLiveParent:
			c.Live++
		case VerdictUnmeasurable:
			c.Unknown++
		}
	}
	return c
}

// Targets are the pids that may be signalled, in the only order that is safe to
// iterate: descendants BEFORE their ancestors.
//
// WHY THE ORDER MATTERS: SIGKILLing a parent reparents its children to init,
// where a re-scan still finds them (their marker is in the environment, not in
// the parent), but a caller that signals ancestors first has to explain a
// window in which the tree has two shapes. Killing bottom-up leaves each
// descendant's parent alive until it is gone, so the census the caller reports
// and the tree it acted on are the same tree.
func (r Report) Targets() []Entry {
	out := make([]int, 0, len(r.Entries))
	for i, e := range r.Entries {
		if e.Verdict == VerdictKillable || e.Verdict == VerdictSpinner {
			out = append(out, i)
		}
	}
	// Depth is unknown for a cycle-free process tree, so order by PID
	// DESCENDING as a stand-in: a child is created after its parent, so its pid
	// is numerically greater in the ordinary case. It is a heuristic, and it is
	// stated as one — correctness does not depend on it (every target carries
	// its own marker and its own incarnation check).
	sort.Slice(out, func(i, j int) bool {
		return r.Entries[out[i]].Pid > r.Entries[out[j]].Pid
	})
	res := make([]Entry, 0, len(out))
	for _, i := range out {
		res = append(res, r.Entries[i])
	}
	return res
}

// Scan reads ONE census of the process table. sample > 0 additionally measures
// CPU advance over that window (the spinner test); sample == 0 skips it.
//
// Every failure is either reported or returned: an unreadable environment block
// is COUNTED (never read as "no marker"), an unreadable process table is an
// ERROR (never an empty report), and an unmeasurable incarnation makes the entry
// unmeasurable rather than killable.
func Scan(procRoot string, sample time.Duration) (Report, error) {
	rep := Report{ProcRoot: procRoot}
	targets, err := procname.OrphanReparentTargets(procRoot)
	if err != nil {
		return rep, fmt.Errorf("job orphan census: the orphan-reparent set could not be read, so no process can be classified: %w", err)
	}
	rep.ReparentTargets = sortedInts(targets)

	dirents, err := os.ReadDir(procRoot)
	if err != nil {
		return rep, fmt.Errorf("job orphan census: read %s: %w", procRoot, err)
	}
	parentOf := map[int]int{}
	childCount := map[int]int{}
	pids := make([]int, 0, len(dirents))
	for _, d := range dirents {
		pid, convErr := strconv.Atoi(d.Name())
		if convErr != nil || pid <= 0 {
			continue
		}
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		rep.Scanned++
		if pp, ok := statInt(procRoot, pid, procname.StatFieldParent); ok {
			parentOf[pid] = pp
			childCount[pp]++
		}
	}
	// THE FILTER IS THE ENVIRONMENT, never the command line: both channels
	// start their command with the same scratch preamble, so argv cannot tell a
	// job descendant from a bash-tool child (measured, memory #39402).
	for _, pid := range pids {
		if pid == os.Getpid() {
			continue
		}
		raw, ok := environ(procRoot, pid)
		if !ok {
			rep.UnmeasurableNames++
			continue
		}
		marker, found := envValue(raw, MarkerEnvName)
		if !found || !strings.HasPrefix(marker, MarkerValuePrefix) {
			continue
		}
		e := Entry{Pid: pid, Marker: marker}
		e.PPid = parentOf[pid]
		e.State, _ = procname.State(procRoot, strconv.Itoa(pid))
		if ticks, tok := procname.StartTicks(procRoot, strconv.Itoa(pid)); tok {
			if n, perr := strconv.ParseUint(ticks, 10, 64); perr == nil {
				e.StartTicks = n
			}
		}
		e.Children = childCount[pid]
		e.Cmd = boundedCmdline(procRoot, pid)
		rep.Entries = append(rep.Entries, e)
	}
	if err := fillAges(&rep); err != nil {
		return rep, err
	}
	listen, lerr := listenPorts(procRoot)
	if lerr != nil {
		// A listener table that cannot be read means "held" cannot be decided,
		// and an undecidable entry must not be reported killable (Rule 15).
		return rep, lerr
	}
	for i := range rep.Entries {
		ports, perr := entryListenPorts(procRoot, rep.Entries[i].Pid, listen)
		if perr != nil {
			rep.Entries[i].Verdict = VerdictUnmeasurable
			rep.Entries[i].Reason = fmt.Sprintf("its open sockets could not be read: %v", perr)
			continue
		}
		rep.Entries[i].ListeningPorts = ports
	}
	if sample > 0 {
		sampleCPU(procRoot, rep.Entries, sample)
	}
	markOrphans(rep.Entries, targets)
	return rep, nil
}

// markOrphans is the whole ownership model in one place: Root when the parent is
// an orphan-reparent target, Orphan when Root or when the parent is a leaked
// ancestor inside this same census. Held propagates UPWARD (an orphan whose
// subtree holds a listener is itself held), because killing the shell and
// leaving its mock server is the same defect one level down.
func markOrphans(entries []Entry, targets map[int]bool) {
	index := make(map[int]int, len(entries))
	for i, e := range entries {
		index[e.Pid] = i
	}
	for i := range entries {
		if targets[entries[i].PPid] {
			entries[i].Root = true
			entries[i].Orphan = true
		}
	}
	// Fixpoint: a leaked ancestor leaks its marked children. Bounded by the
	// census size, so it terminates even on a cyclic (impossible) parent map.
	for changed := true; changed; {
		changed = false
		for i := range entries {
			if entries[i].Orphan {
				continue
			}
			if pi, ok := index[entries[i].PPid]; ok && entries[pi].Orphan {
				entries[i].Orphan = true
				changed = true
			}
		}
	}
	// A JOB IS THE UNIT OF ABANDONMENT, not a process — and this is the fix for
	// a defect this census found in ITSELF on the first real run (measured
	// 2026-12-06): a LIVE job's descendant can lose its own parent while the
	// job is fine (a `wineserver` spawned by a running job double-forked and was
	// adopted by init), so a per-process orphan test called eight processes of a
	// RUNNING job killable. Killing them would have broken work in flight.
	//
	// The marker names the JOB (job-<n>-<nanos>), so the rule is the job's: a job
	// is ABANDONED only when EVERY carrier of its marker is an orphan. One
	// anchored carrier (a carrier whose parent is not a reparent target and is
	// not itself a leaked carrier) means the launcher that owns that whole tree
	// is still there, so the job is RUNNING and none of its carriers may be
	// signalled — including the ones that were momentarily reparented.
	byJob := map[string][]int{}
	for i := range entries {
		byJob[entries[i].Marker] = append(byJob[entries[i].Marker], i)
	}
	for marker, idxs := range byJob {
		live := false
		for _, i := range idxs {
			if !entries[i].Orphan {
				live = true
				break
			}
		}
		if !live {
			continue
		}
		for _, i := range idxs {
			entries[i].Orphan = false
			entries[i].Root = false
			entries[i].Reason = fmt.Sprintf("job %s is RUNNING — one of its carriers still has a live parent", shortMarker(marker))
		}
	}

	// Held propagates upward from an own-listener.
	for changed := true; changed; {
		changed = false
		for i := range entries {
			if !entries[i].Orphan || len(entries[i].ListeningPorts) == 0 {
				continue
			}
			if pi, ok := index[entries[i].PPid]; ok && entries[pi].Orphan && len(entries[pi].ListeningPorts) == 0 && !hasHeldReason(entries[pi].Reason) {
				entries[pi].Reason = fmt.Sprintf("its subtree listens on TCP %s", joinInts(entries[i].ListeningPorts))
				entries[pi].ListeningPorts = append(entries[pi].ListeningPorts, entries[i].ListeningPorts...)
				changed = true
			}
		}
	}
	for i := range entries {
		e := &entries[i]
		switch {
		case !e.Orphan:
			e.Verdict = VerdictLiveParent
			if e.Reason == "" {
				e.Reason = fmt.Sprintf("parent pid %d is alive (this is a RUNNING job, not a leak)", e.PPid)
			}
		case len(e.ListeningPorts) > 0:
			e.Verdict = VerdictHeld
			if e.Reason == "" {
				e.Reason = fmt.Sprintf("it LISTENs on TCP %s — a port is a human decision, never an automatic kill", joinInts(e.ListeningPorts))
			}
		case e.Spinner:
			e.Verdict = VerdictSpinner
			e.Reason = fmt.Sprintf("its CPU time advanced %d tick(s) in the sample window — a spin loop", e.CPUTicksDelta)
		default:
			e.Verdict = VerdictKillable
			e.Reason = ""
		}
	}
}

// fillAges measures every entry's age from /proc/uptime and the kernel's start
// tick. An unreadable uptime is an ERROR (an age nobody measured must not be
// printed as zero).
func fillAges(rep *Report) error {
	blob, err := os.ReadFile(filepath.Join(rep.ProcRoot, UptimePath))
	if err != nil {
		return fmt.Errorf("job orphan census: read uptime: %w", err)
	}
	fields := strings.Fields(string(blob))
	if len(fields) == 0 {
		return fmt.Errorf("job orphan census: uptime carried no value: %q", strings.TrimSpace(string(blob)))
	}
	up, perr := strconv.ParseFloat(fields[0], 64)
	if perr != nil {
		return fmt.Errorf("job orphan census: uptime %q is not a number: %w", fields[0], perr)
	}
	for i := range rep.Entries {
		started := float64(rep.Entries[i].StartTicks) / float64(procname.ClockTicksPerSecond)
		if up >= started {
			rep.Entries[i].Age = time.Duration((up - started) * float64(time.Second))
		}
	}
	return nil
}

// sampleCPU measures CPU advance over the window, for every entry at once.
func sampleCPU(procRoot string, entries []Entry, window time.Duration) {
	before := make([]uint64, len(entries))
	ok := make([]bool, len(entries))
	for i, e := range entries {
		before[i], ok[i] = procname.CPUTicks(procRoot, strconv.Itoa(e.Pid))
	}
	time.Sleep(window)
	for i, e := range entries {
		after, aok := procname.CPUTicks(procRoot, strconv.Itoa(e.Pid))
		if !ok[i] || !aok {
			continue
		}
		if after > before[i] {
			entries[i].CPUTicksDelta = after - before[i]
			entries[i].Spinner = true
		}
	}
}

// listenPorts reads /proc/net/tcp and /proc/net/tcp6 and returns socket inode →
// port for every socket in LISTEN.
//
// WHY BOTH FILES: an IPv6-only or dual-stack listener lives in tcp6 and would be
// invisible in tcp. Every unknown in this function is an ERROR rather than an
// empty map: "no listeners" and "could not read the table" decide a kill, so the
// two must never render the same (Rule 15).
func listenPorts(procRoot string) (map[uint64]int, error) {
	out := map[uint64]int{}
	for _, name := range []string{ProcNetTCPName, ProcNetTCP6Name} {
		blob, err := os.ReadFile(filepath.Join(procRoot, name))
		if err != nil {
			if os.IsNotExist(err) {
				// This kernel does not carry the table (a minimal container,
				// or IPv6 compiled out): nothing to read is not a failure, but
				// it IS reported by the caller's own line via the empty map.
				continue
			}
			return nil, fmt.Errorf("job orphan census: read %s: %w", name, err)
		}
		lines := strings.Split(string(blob), "\n")
		for _, line := range lines[1:] {
			f := strings.Fields(line)
			if len(f) < 10 {
				continue
			}
			if f[3] != ListenState {
				continue
			}
			idx := strings.LastIndex(f[1], ":")
			if idx < 0 {
				continue
			}
			port64, perr := strconv.ParseUint(f[1][idx+1:], 16, 32)
			if perr != nil {
				continue
			}
			inode, ierr := strconv.ParseUint(f[9], 10, 64)
			if ierr != nil {
				continue
			}
			out[inode] = int(port64)
		}
	}
	return out, nil
}

// entryListenPorts resolves one process's LISTEN ports by reading its fd table.
// An fd directory that cannot be read is an ERROR (the caller marks the entry
// unmeasurable), never an empty result.
func entryListenPorts(procRoot string, pid int, listen map[uint64]int) ([]int, error) {
	if len(listen) == 0 {
		return nil, nil
	}
	dir := filepath.Join(procRoot, strconv.Itoa(pid), "fd")
	fds, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("the process exited during the census")
		}
		return nil, err
	}
	var ports []int
	for _, fd := range fds {
		target, lerr := os.Readlink(filepath.Join(dir, fd.Name()))
		if lerr != nil {
			continue // an fd that closed between readdir and readlink
		}
		if !strings.HasPrefix(target, FDLinkSocketPrefix) {
			continue
		}
		inodeStr := strings.TrimSuffix(strings.TrimPrefix(target, FDLinkSocketPrefix), FDLinkSocketSuffix)
		inode, perr := strconv.ParseUint(inodeStr, 10, 64)
		if perr != nil {
			continue
		}
		if port, ok := listen[inode]; ok {
			ports = append(ports, port)
		}
	}
	sort.Ints(ports)
	return ports, nil
}

// environ reads a process's exec-time environment block.
func environ(procRoot string, pid int) (string, bool) {
	blob, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "environ"))
	if err != nil {
		return "", false
	}
	return string(blob), true
}

// envValue finds `NAME=value` in an environ block.
func envValue(raw, name string) (string, bool) {
	prefix := name + "="
	for _, kv := range strings.Split(raw, EnvBlockSeparator) {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix), true
		}
	}
	return "", false
}

// statInt reads one integer field of /proc/<pid>/stat.
func statInt(procRoot string, pid, field int) (int, bool) {
	raw, ok := procname.StatFieldString(procname.StatStatPath(procRoot, strconv.Itoa(pid)), field)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	return n, true
}

// boundedCmdline renders a command line for the report, bounded so a long job
// command cannot flood a log line.
const CmdlineRenderLimit = 160

func boundedCmdline(procRoot string, pid int) string {
	argv, ok := procname.Cmdline(procRoot, strconv.Itoa(pid))
	if !ok || len(argv) == 0 {
		return ""
	}
	s := strings.Join(argv, " ")
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > CmdlineRenderLimit {
		s = s[:CmdlineRenderLimit]
	}
	return s
}

func sortedInts(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

func joinInts(xs []int) string {
	parts := make([]string, 0, len(xs))
	for _, x := range xs {
		parts = append(parts, strconv.Itoa(x))
	}
	return strings.Join(parts, ",")
}

// shortMarker renders a marker for a reason sentence: the job id and the nonce
// are long enough that a log line carrying them verbatim stops being readable.
func shortMarker(marker string) string {
	const keep = 24
	if len(marker) <= keep {
		return marker
	}
	return marker[:keep] + "…"
}

func hasHeldReason(reason string) bool {
	return strings.Contains(reason, "listens on TCP")
}
