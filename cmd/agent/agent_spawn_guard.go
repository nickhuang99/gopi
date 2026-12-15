package main

import (
	"fmt"
	"os"

	"github.com/nickhuang99/gopi/internal/agentspawnaudit"
	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/tokenizer"
	"github.com/nickhuang99/gopi/internal/tools"
)

// agent_spawn_guard.go — the two CMD-AGENT call sites of the agent-spawn guard
// (internal/config.GuardAgentSpawn owns the signal research and the decision).
//
// The verbs it protects are the operator's ruling of 2026-09-12: `gopi worker`
// and `gopi task run`. Both are effectively never-returning processes; an agent
// that starts one blocks on its own tool call, stops responding, and cannot be
// detached from it (setsid leaves the process tree/cgroup intact — the 04:12
// cohort kill proved it). The operator runs the worker himself; the agent's
// only verb on the queue is `task submit`.
//
// WHERE the hook sits matters as much as what it checks:
//
//   - `gopi worker`: in isWorkerSubcommand, AFTER the -h/--help scan. A usage
//     query has no side-effect (the P0-1 rule that function already enforces)
//     and must stay answerable from anywhere, so `gopi worker -h` is never
//     refused — only the loop start is.
//   - `gopi task run`: in runTasksSubcommand, BEFORE parsing/dispatch, so a
//     refusal costs nothing and claims nothing. Same rule: the -h/--help scan
//     above it returns first, and read-only verbs (`task list`, `task show`)
//     are untouched at any point.
//
//	⑤ another process on the host that writes the worker's state files
//	   directly — gopi's queue is filesystem state, and the guard works at the
//	   VERB level, so any tool that bypasses the verb bypasses the guard.
//	   Degradation is real and visible (`--count` shows workers the operator
//	   did not launch, and §5.4's log is where their exit reason lands).
//
// The guard is in the decision file plus one call site per verb, and it
// produced no false positive on the operator's own terminal: his launcher runs
// `setsid nohup gopi worker` from a shell whose environment carries no agent
// signature, and the anchor marks `task run`'s execution child as its own —
// both are asserted in §4.1's tests.
//
// A final honest note on WHY these signals and not others: every rejected
// candidate (tty, parent name, cgroup, the task-child ids) was rejected from a
// MEASUREMENT on this host, not from taste — see devdoc §2.3. A signal that
// looks rigorous on paper but refuses the operator is worse than a narrow one
// that provably does not.
//
// The guard reads the ENVIRONMENT + procfs only — it never inspects, signals or
// waits on another process, so a refusal is instantaneous and cannot itself
// stall the caller (the failure mode the ruling exists to prevent).

// guardVerbOrExit refuses to start `verb` when this process sits inside an
// agent session, and prints a one-line warning when an explicit override (or
// the wholesale guard-off env) let it through — an override must never be
// silent.
func guardVerbOrExit(verb string) config.AgentSpawnDecision {
	policy := loadAgentSpawnPolicyOrWarn()
	d := config.GuardAgentSpawnWithPolicy(verb, config.AgentSpawnSignatureNow(), policy)
	if !d.Allowed {
		config.RefuseAgentSpawn(verb, d)
		return d // RefuseAgentSpawn exits; kept for the reader's sake.
	}
	switch {
	case d.Authorized:
		// THE AUTHORITY IS NEVER SILENT (task 01a24854, Rule 15). One line, at the
		// one moment the policy is found to be in force, naming the document, the
		// ceiling and the cgroup requirement — the two facts that make the
		// authority safe to use. Printed here rather than at the spawn seam because
		// this is where the DECISION happened.
		fmt.Fprintf(os.Stderr, "[gopi] %s: %s\n", verb, config.PaSpawnAuthorityLine(d.Policy))
	case d.Override:
		fmt.Fprintf(os.Stderr,
			"[gopi] %s: agent-spawn guard bypassed (%s or %s is set) — the operator ruling of 2026-09-12 forbids this from an agent\n",
			verb, config.AgentSpawnGuardOverrideEnv, config.AgentSpawnGuardOffEnv)
	}
	// THE FORGEABLE CLAIM IS NEVER SILENT (bug row 01a24850). The decision
	// honours `GOPI_HUMAN_TERMINAL=1` even beside agent evidence — the
	// operator's own terminal inside hermes carries that evidence too — so the
	// ONE thing separating his launch from an agent that exported the variable
	// before exec is this line. A warning, not a refusal: the ruling's remedy is
	// the operator's terminal, and refusing it would refuse him.
	if d.Warning != "" {
		fmt.Fprintf(os.Stderr, "[gopi] %s\n", d.Warning)
	}
	return d
}

// loadAgentSpawnPolicyOrWarn resolves the operator's `agent_spawn` policy ONCE
// per verb start, and REPORTS a document it could not read.
//
// WHY THE REPORT AND NOT A SILENT EMPTY POLICY: "the policy could not be read"
// and "the policy says no" produce the same guard verdict and are different
// facts — the first is the operator's typo or a permissions problem, and an
// operator who wrote `pa_may_spawn: true` and then read a refusal deserves to
// know which of the two happened (Rule 15).
func loadAgentSpawnPolicyOrWarn() config.AgentSpawnPolicy {
	policy, err := config.LoadAgentSpawnPolicy()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[gopi] %v — no PA spawn authority is in force\n", err)
		return policy
	}
	return policy
}

// paSpawnCeilingRefusal decides whether a PA-authorised start may proceed under
// the policy's CEILING on concurrent PA-launched workers, and returns the refusal
// when it may not.
//
// WHAT IT COUNTS, and why that is the honest predicate: the live PA-LAUNCHED
// workers this profile has, read from the audit trail (every authorised start is
// recorded there, and a record's pid is checked for liveness before it counts).
// A count of "all workers" would be the wrong number — the ceiling exists for the
// 04:12 BATCH shape (six workers started together and dying together), and the
// operator's own manual worker must not consume a PA's allowance.
//
// AN UNREADABLE TRAIL IS NOT A ZERO. When the audit sink cannot be read the
// ceiling is UNENFORCEABLE, and the refusal says exactly that: silently assuming
// "0 workers so far" would let the batch through precisely when the accounting is
// broken (Rule 15).
func paSpawnCeilingRefusal(policy config.AgentSpawnPolicy) error {
	if policy.Empty() || policy.PaMaxWorkers <= 0 {
		return nil
	}
	path, err := agentspawnaudit.SinkPath()
	if err != nil {
		return fmt.Errorf("cannot resolve the spawn-audit trail, so the %d-worker ceiling (%s) is unenforceable: %w",
			policy.PaMaxWorkers, config.AgentSpawnPaMaxWorkersSubkey, err)
	}
	recs, err := agentspawnaudit.Records(path)
	if err != nil {
		return fmt.Errorf("cannot read the spawn-audit trail %s, so the %d-worker ceiling (%s) is unenforceable: %w",
			path, policy.PaMaxWorkers, config.AgentSpawnPaMaxWorkersSubkey, err)
	}
	live := 0
	for _, r := range recs {
		if r.Outcome != agentspawnaudit.OutcomeStarted || r.PID <= 0 {
			continue
		}
		if tools.PidAlive(r.PID) {
			live++
		}
	}
	if live >= policy.PaMaxWorkers {
		return fmt.Errorf("%d PA-launched worker(s) are live and %s=%d is the ceiling — refusing to start another (raise it in %s, or stop one: gopi worker --stop)",
			live, config.AgentSpawnPaMaxWorkersSubkey, policy.PaMaxWorkers, policy.Source)
	}
	return nil
}

// guardBarePromptOrExit is this file's THIRD guarded surface: the bare-prompt
// fallback (internal/config.GuardBarePrompt owns the decision). It is a
// different defect from the two never-returning verbs above — an agent that
// launches THIS one does not stall, it MULTIPLIES (agent → gopi <word> → a real
// paid run → agent → …), registering an `[auto] <word>` row and a clone ground
// per layer. Measured on this host (row 01a1ac14, 2026-11-05): two cascaded
// ghosts cost 440,153 + 855,807 prompt tokens.
//
// WHERE IT SITS: cmd/agent/main.go's run path, immediately after the two
// positional refusals (§1 and §1b, which answer words this binary RECOGNISES)
// and BEFORE readInput — so a refusal costs nothing: no session directory, no
// ledger row, no ground, no model call.
//
// THE OVERRIDE WARNING IS NOT PRINTED HERE, and that asymmetry is deliberate:
// the two verbs above print it because their override is a rule violation worth
// shouting about. Here the same env vars ALSO cover the ordinary human
// `gopi "summarize this"` invocation, so a warning on this face would fire on
// every interactive run under `GOPI_ALLOW_AGENT_SPAWN=1` and become noise
// nobody reads (Rule 15's "no silent failure" is about a DROPPED fact, not
// about repeating a knob the operator just typed).
func guardBarePromptOrExit(word string) {
	d := config.GuardBarePrompt(word, config.AgentSpawnSignatureNow())
	if !d.Allowed {
		config.RefuseBarePrompt(d)
		return // RefuseBarePrompt exits; kept for the reader's sake.
	}
}

// exportAgentSessionAnchor marks THIS process as a gopi agent session for the
// guard: the value is our own pid, so a child that inherits it knows it is a
// descendant and a re-exec'd agent knows the marker is its own (Rule 2: this is
// the single writer; internal/config.AgentSpawnSignatureNow is the reader).
//
// It is called from the ONE place a gopi process becomes an agent session
// (printLogPaths, next to the TaskExecutorSessionEnv export), so no other path
// can half-establish the marker.
func exportAgentSessionAnchor() {
	value, err := config.AgentSessionAnchor()
	if err != nil {
		// A failed measurement is REPORTED, never replaced by a bare pid: the
		// reader treats a bare pid as "inherited", so an invented fallback would
		// make this agent refuse its own prompt. Nothing is set, and the
		// operator sees why.
		fmt.Fprintf(os.Stderr, "[gopi] agent session anchor export: %v — %s is not set\n", err, config.AgentSessionAncestorEnv)
		return
	}
	if err := os.Setenv(config.AgentSessionAncestorEnv, value); err != nil {
		fmt.Fprintf(os.Stderr, "[gopi] agent session anchor export: %v\n", err)
	}
}

// barePromptTokenCounter is the measurement the length floor consumes: the
// model's OWN vocabulary, through the same encoder `gopi tool tokens --file`
// reports and the context readouts use (internal/tokenizer.CountDefault).
//
// WHY IT IS INJECTED RATHER THAN IMPORTED BY internal/config: that package is
// on the path of every command on this host (`gopi -h`, a worker tick, a
// merger sweep), and internal/tokenizer embeds a 6.3 MB vocabulary image. A
// policy package must not drag the payload of its MEASUREMENT into every
// process that merely needs the policy. The wiring belongs here, in the one
// binary that both decides and pays.
func barePromptTokenCounter(text string) (int, error) {
	return tokenizer.CountDefault(text)
}

// guardShortBarePromptOrExit is the FOURTH guarded surface: a bare prompt too
// short to be a prompt.
//
// THE DEFECT (operator's ruling, 2026-11-17). §1c refuses a bare word only
// when an agent signature is present; on the operator's own terminal it is
// deliberately a no-op, so `gopi submit` — a leaf verb written without its
// family word — was spent as a prompt: a session directory, an `[auto] submit`
// ledger row and a clone ground. The command line cannot tell a mistyped
// command from a prompt (quotes never reach argv), so the second axis is
// LENGTH: one token cannot carry a request, and every complete question
// measured costs two or more (`你好吗` = 2, `who are you?` = 4).
//
// WHERE IT SITS: after readInput — it must judge the RESOLVED text, not argv,
// because the prompt it counts is the one the model would be charged for — and
// BEFORE newAgent, so a refusal has created nothing and spent nothing.
//
// AN UNMEASURABLE LENGTH IS NOT A REFUSAL: a broken counter reports its reason
// and the run proceeds. A guard that turned "I could not count" into "everyone
// is blocked" would make a bad vocabulary file look like strictness.
func guardShortBarePromptOrExit(prompt string) {
	d, err := config.GuardShortBarePrompt(prompt, barePromptTokenCounter)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[gopi] %v — the run proceeds\n", err)
		return
	}
	if !d.Allowed {
		config.RefuseShortBarePrompt(d)
	}
}
