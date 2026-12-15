package main

// agent_spawn_authorized.go — the SEAM between the operator's POLICY (a
// `pa_may_spawn` authorisation in their settings document) and the worker
// daemon's actual start.
//
// WHY A SEAM AT ALL, and not just "let the guard return allowed". The guard's
// verdict is a statement about PERMISSION; the ruling that produced it
// (operator, 2026-12-06: 「让 chat agent 有几乎无限的权力…必须要能够运行 worker」)
// was made possible by a TECHNICAL fact, and the permission is only honest if that
// fact is CHECKED rather than assumed:
//
//	the 04:12 accident shape = kill the agent session → SIGTERM every worker in
//	its scope → 8 rows stuck in_progress for 50 minutes.
//
// The old ruling ("干脆就不允许你运行 worker") was correct while that shape was
// unavoidable. Rule 24 answered it: a resident process that acquires its OWN
// cgroup (`systemd-run --user --scope`) survives the death of the session that
// started it. So an authorised PA spawn is granted ONLY together with the escape,
// and the escape is MEASURED — `/proc/<pid>/cgroup`, after the start, never
// predicted (Rule 24's one criterion).
//
// THE THREE DUTIES OF THIS FILE, and none of them is optional:
//
//	① the CEILING — `pa_max_workers` refuses a BATCH (the 04:12 shape was six
//	   workers dying together, so an unbounded batch is the failure the number
//	   exists to prevent);
//	② the ESCAPE — `require_cgroup_detach` turns "it probably detached" into a
//	   measurement, and an unprovable escape REFUSES instead of degrading
//	   quietly (Rule 15). No `sudo`, no root system scope (Rule 25): the honest
//	   degradation is announced, and here it is additionally refused when the
//	   operator asked for the guarantee;
//	③ the AUDIT — one record per authorised start, because the guard's own
//	   honest limit says a deliberate violation is found by "the worker count +
//	   the log", and without a trail that sentence is a hope.

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/nickhuang99/gopi/internal/agentspawnaudit"
	"github.com/nickhuang99/gopi/internal/cgroupscope"
	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/tools"
)

// paAuthorizedWorkerDaemonSpawn starts the worker daemon through the policy
// seam. `d` is the verdict the guard already reached for THIS process (see
// guardVerbOrExit) — passing it in rather than re-deciding keeps the authority
// and the start from being answers to two different questions.
func paAuthorizedWorkerDaemonSpawn(args []string, d config.AgentSpawnDecision) {
	if !d.Authorized {
		// The ordinary path (an operator, an override, a wholesale guard-off):
		// unchanged behaviour, and NOTHING is written to the PA audit — a trail
		// that recorded non-authorised starts would make the count meaningless.
		workerDaemonSpawn(args)
		return
	}
	policy := d.Policy
	// ① THE CEILING, checked BEFORE anything is detached: a refusal that has
	// already started a process is not a refusal.
	if err := paSpawnCeilingRefusal(policy); err != nil {
		paSpawnRefuse(policy, err)
	}
	// ② THE ESCAPE. When the operator requires it, the start must PROVE its
	// cgroup; the proof has two halves and this is the first: the argv the
	// spawn seam sees must carry the seam's own requirement flag, so the parent
	// refuses (rather than degrades) when no mechanism answers. The second half
	// is the MEASUREMENT after the start, below.
	spawnArgs := args
	if policy.RequireCgroupDetach {
		spawnArgs = paSpawnArgsRequiringScope(args)
	}
	// The start itself. workerDaemonSpawnOrExit-style: a failure exits with the
	// seam's own code, and the AUDIT record for that refusal is written first.
	pid, err := paSpawnDaemon(spawnArgs)
	if err != nil {
		paSpawnRefuse(policy, err)
	}
	// ③ THE MEASUREMENT + THE TRAIL, once, on the started pid.
	rel, relErr := cgroupscope.RelOfPID(pid)
	detached := relErr == nil && !cgroupscope.InSessionScope(rel)
	rec := agentspawnaudit.Record{
		Outcome:  agentspawnaudit.OutcomeStarted,
		PID:      pid,
		Cgroup:   cgroupValue(rel, relErr),
		Detached: detached,
	}
	if _, werr := agentspawnaudit.EmitPolicy(rec, policy, paSpawnSessionClaim()); werr != nil {
		// An authorisation whose trail could not be written is a fact the
		// operator has to hear — silence would leave them believing the trail
		// exists (Rule 15). The worker STAYS started: killing a healthy worker
		// because a log line failed would be a worse outcome than the missing
		// line, and the refusal path is the one that must not leave anything
		// running.
		fmt.Fprintf(os.Stderr, "%s: the authorised spawn was NOT recorded in the audit trail: %v\n",
			workerProgTopLevel, werr)
	}
	if policy.RequireCgroupDetach && !detached {
		// THE GUARANTEE WAS BOUGHT AND NOT DELIVERED. The operator asked for a
		// worker that survives its session's death; this one does not, so it is
		// stopped and the refusal says which measurement failed. Stopping it is
		// the point of the requirement — leaving it running would mean the
		// setting changes the MESSAGE and not the WORLD.
		paSpawnStopAndRefuse(pid, rel, relErr, policy)
	}
	if !detached && relErr != nil {
		fmt.Fprintf(os.Stderr, "%s: the started worker's cgroup could not be measured (%v) — it may share this session's scope\n",
			workerProgTopLevel, relErr)
	}
}

// paSpawnArgsRequiringScope returns args with the daemon seam's REQUIRE-SCOPE
// flag present exactly once.
//
// The flag's own spelling comes from the daemon seam (rule 13: one definition
// site), and adding it to a command line that already carries it is not an error
// — a caller who wrote it and a policy that requires it are asking for the same
// thing.
func paSpawnArgsRequiringScope(args []string) []string {
	for _, a := range args {
		if a == daemonScopeRequireFlag {
			return args
		}
	}
	out := make([]string, 0, len(args)+1)
	out = append(out, args...)
	return append(out, daemonScopeRequireFlag)
}

// cgroupValue renders the MEASURED cgroup for the audit record: the path when it
// could be read, the error's own words when it could not (a record that invented
// a path would be a claim nobody measured — Rule 15a).
func cgroupValue(rel string, relErr error) string {
	if relErr != nil {
		return "unmeasured: " + relErr.Error()
	}
	return rel
}

// paSpawnRefuse writes the audit record for a start that did NOT happen, then
// prints the refusal and exits with the guard's own refusal code — the same code
// the un-authorised refusal uses, because from the caller's seat "the policy let
// me ask and the start still did not happen" and "the policy said no" are both
// "started nothing".
func paSpawnRefuse(policy config.AgentSpawnPolicy, cause error) {
	if _, err := agentspawnaudit.EmitPolicy(agentspawnaudit.Record{
		Outcome:  agentspawnaudit.OutcomeRefused,
		Evidence: cause.Error(),
	}, policy, paSpawnSessionClaim()); err != nil {
		fmt.Fprintf(os.Stderr, "%s: the refused spawn was NOT recorded in the audit trail: %v\n",
			workerProgTopLevel, err)
	}
	fmt.Fprintf(os.Stderr, "%s: %s refused the authorised start: %v\n", workerProgTopLevel, config.AgentSpawnSettingsKey, cause)
	os.Exit(config.AgentGuardRefusalExitCode)
}

// paSpawnStopAndRefuse stops a worker the policy authorised but whose escape the
// measurement refuted, and exits. The pid is signalled EXPLICITLY (never a group,
// never a pattern — Rule 42): it is the pid the start just reported, and it is the
// only process this run can claim to own.
func paSpawnStopAndRefuse(pid int, rel string, relErr error, policy config.AgentSpawnPolicy) {
	signalChildOnly(pid, syscall.SIGTERM)
	measured := rel
	if relErr != nil {
		measured = "unmeasured: " + relErr.Error()
	}
	cause := fmt.Errorf("settings %q.%q requires a cgroup-detached worker, but pid %d was measured in %s — it would die with this session (the 04:12 accident shape). No privilege is involved and none would help (Rule 25): the host's user manager must answer %s",
		config.AgentSpawnSettingsKey, config.AgentSpawnRequireCgroupDetachSubkey, pid, measured, daemonScopeRequireFlag)
	paSpawnRefuse(policy, cause)
}

// paSpawnSessionClaim is what the audit trail names as the asking session: the PA
// marker's value when set, and an explicit "unclaimed" otherwise. It exists so the
// record never carries an empty string that reads like a session id.
func paSpawnSessionClaim() string {
	if v := strings.TrimSpace(os.Getenv(config.PaSessionEnv)); v != "" {
		return v
	}
	return "unclaimed"
}

// paSpawnAuditSummary is the one line `gopi worker --status` prints about the
// authorisation trail, so the operator can see whether the policy is being USED
// and whether it is producing detached workers or refusals.
func paSpawnAuditSummary() string {
	path, err := agentspawnaudit.SinkPath()
	if err != nil {
		return fmt.Sprintf("spawn audit: unavailable (%v)", err)
	}
	recs, err := agentspawnaudit.Records(path)
	if err != nil {
		return fmt.Sprintf("spawn audit %s: %v", path, err)
	}
	return fmt.Sprintf("spawn audit %s: %s", path, agentspawnaudit.Summary(recs))
}

// paSpawnDaemon starts the worker daemon and returns the pid it ACTUALLY became.
//
// WHY THE PID IS READ BACK RATHER THAN RETURNED BY THE SPAWN SEAM: the seam
// (daemonSpawn) reports through its own notes and exits on failure, and the one
// fact this file needs is the live state file the started daemon writes — which
// is the SAME record `gopi worker --status` reads. Reading it back means the pid
// in the audit trail and the pid in the status listing come from one source, so
// the trail cannot name a process the operator cannot see (Rule 2).
//
// "The start succeeded but no state file appeared" is REPORTED, never guessed at:
// the daemon's own handshake says it is up, and a missing record is a fact about
// the profile directory, not a licence to record pid 0 as if it were a worker.
func paSpawnDaemon(args []string) (int, error) {
	spec := workerDaemonSpec()
	reused, err := daemonSpawn(spec, args)
	if err != nil {
		// The seam's own failure reporting is daemonFail's; the AUDIT record is
		// written first so a refusal caused by the policy (no cgroup mechanism,
		// a held lock) is in the trail beside the starts it refused to join.
		return 0, err
	}
	if reused {
		return 0, fmt.Errorf("this profile already had a live worker daemon holding its scope unit, so no authorised start happened (the requested end state already holds)")
	}
	dir, err := tools.ControlDir(workerStateDirName)
	if err != nil {
		return 0, fmt.Errorf("the worker started but its state directory is unresolvable, so the spawned pid is unknown: %w", err)
	}
	live, ok, err := workerFreshestLiveState(dir)
	if err != nil {
		return 0, fmt.Errorf("the worker started but its live state is ambiguous: %w", err)
	}
	if !ok {
		return 0, fmt.Errorf("the worker started but wrote no live state file under %s, so the spawned pid is unknown (check `gopi worker --status`)", dir)
	}
	return live.PID, nil
}
