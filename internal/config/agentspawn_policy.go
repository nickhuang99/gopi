package config

// agentspawn_policy.go — the operator's POLICY channel for letting a chat/PA
// session start `gopi worker`, and the honest accounting of what it can and
// cannot guarantee.
//
// THE RULING THIS IMPLEMENTS (operator, 2026-12-06, verbatim):
//
//	「我的目的是让 chat agent 有几乎无限的权力，因为它的身份是 PA 要做几乎所有的
//	  工作，必须要能够运行 worker。」
//
// and the 2026-09-12 ruling it supersedes was justified by a TECHNICAL claim that
// has since been answered by this repository's own Rule 24:
//
//	setsid only leaves the SESSION, not the process tree/cgroup — proven by the
//	04:12 cohort kill
//
// Rule 24: "a resident process that must truly detach acquires its OWN cgroup
// (`systemd-run --scope`; `--user --scope` when a user bus answers)". The 04:12
// accident shape (kill hermes → SIGTERM six co-scoped workers → 8 rows stuck
// in_progress for 50 minutes) is therefore eliminable, not merely tolerable: a
// worker in its OWN user scope survives the death of the session that started it.
//
// SO THE AUTHORISATION IS A POLICY DECISION IN A FILE, NOT AN INHERITED
// ENVIRONMENT VARIABLE. That is the whole point: GOPI_HUMAN_TERMINAL and
// GOPI_ALLOW_AGENT_SPAWN are ordinary environment variables, and a measured
// probe (bug row 01a24850-2cab) showed an agent can set them itself —
// `GOPI_HUMAN_TERMINAL=1 gopi worker X` turned the guard's exit 3 into a running
// worker. Adding a THIRD inheritable switch would add a third lie. An operator
// writes this block once, in a file, on purpose:
//
//	{"agent_spawn": {"pa_may_spawn": true,
//	                 "pa_max_workers": 9,
//	                 "require_cgroup_detach": true}}
//
// DEFAULT OFF. Absent block, empty block, or `pa_may_spawn: false` all mean
// "no PA spawn authority", which is exactly today's behaviour.
//
// WHAT THIS FILE DOES *NOT* CLAIM (Rule 15, and this repository has withdrawn
// three over-assertions — 3e699e3d8 / 2d90810e6 / b84e84ad8): the PA marker is a
// CLAIM, not a secret. A process that sets the marker and edits a settings file
// it can write defeats this check exactly as it defeated the old one. The guard
// defends against ACCIDENT and MISUSE; a deliberate violation is found by the
// worker COUNT plus the AUDIT row each authorised spawn writes
// (arm=agent-spawn-authorized), never by pretending the marker is unforgeable.

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

const (
	// AgentSpawnSettingsKey is the settings.json block this file decodes.
	AgentSpawnSettingsKey = "agent_spawn"
	// The block's three sub-keys. Constants because the strict decoder's refusal,
	// the tests and CONFIG.md all quote the same spelling (Rule 13/14).
	AgentSpawnPaMaySpawnSubkey          = "pa_may_spawn"
	AgentSpawnPaMaxWorkersSubkey        = "pa_max_workers"
	AgentSpawnRequireCgroupDetachSubkey = "require_cgroup_detach"

	// PaSessionEnv is the PA ROLE MARKER: a chat/PA session exports it with its
	// own pid (the same anchoring shape as AgentSessionAncestorEnv), so a child
	// can tell "a PA session sits above me" from "I am that session".
	//
	// It is deliberately NOT an authorisation. It only says WHO is asking; the
	// settings block says whether asking is allowed, and the cgroup requirement
	// says the answer is only good for a genuinely detached worker.
	PaSessionEnv = "GOPI_PA_SESSION"

	// PaFlagName is the CLI spelling that marks a chat session as PA
	// (`gopi chat --pa`). One definition site: the usage text, the parser and the
	// notice all reference it.
	PaFlagName = "--pa"

	// AgentSpawnAuthorityNotice is the ONE line printed when the policy is in
	// force (Rule 15: a policy that changes what a session may do is never
	// activated silently).
	AgentSpawnAuthorityNotice = "PA spawn authority active"

	// DefaultPaMaxWorkers is the built-in ceiling on concurrent PA-launched
	// workers when the block does not name one. It is a BOUND, not a
	// convenience: the 04:12 accident was a BATCH (six workers died together), so
	// an unbounded batch is the failure this number exists to prevent.
	DefaultPaMaxWorkers = 9
)

// AgentSpawnPolicy is the resolved policy: the settings block plus WHERE it came
// from, because the announcement an authorised spawn prints must be able to name
// the channel that authorised it.
type AgentSpawnPolicy struct {
	// PaMaySpawn is the operator's authorisation itself. Default false.
	PaMaySpawn bool
	// PaMaxWorkers is the ceiling on concurrent PA-launched workers.
	PaMaxWorkers int
	// RequireCgroupDetach makes a PA-launched worker's cgroup escape MANDATORY:
	// a spawn that cannot be proven to have left the login session scope is
	// refused instead of degrading quietly.
	RequireCgroupDetach bool
	// Source names the settings document the block came from ("" when none was
	// read — the empty policy).
	Source string
}

// Empty reports whether the policy authorises nothing — the default state, in
// which the guard behaves exactly as it did before this file existed.
func (p AgentSpawnPolicy) Empty() bool {
	return !p.PaMaySpawn
}

// AgentSpawnKnownSubkeys is the block's key list in report order, so a typo is
// answered with the spellings that DO exist (the same strictness
// DecodeCommandGuardPolicy applies, for the same measured reason: a misspelled
// policy key configures nothing while reading like a policy in force).
func AgentSpawnKnownSubkeys() []string {
	return []string{
		AgentSpawnPaMaxWorkersSubkey,
		AgentSpawnPaMaySpawnSubkey,
		AgentSpawnRequireCgroupDetachSubkey,
	}
}

// DecodeAgentSpawnPolicy reads the `agent_spawn` block out of a settings
// document's raw top level. An absent block is the empty policy (not an error);
// an unknown sub-key, a non-boolean switch or a non-positive worker ceiling is an
// ERROR naming the key and the keys that exist.
func DecodeAgentSpawnPolicy(raw map[string]json.RawMessage, source string) (AgentSpawnPolicy, error) {
	p := AgentSpawnPolicy{PaMaxWorkers: DefaultPaMaxWorkers, Source: source}
	if raw == nil {
		return p, nil
	}
	blob, ok := raw[AgentSpawnSettingsKey]
	if !ok {
		return p, nil
	}
	var block map[string]json.RawMessage
	if err := json.Unmarshal(blob, &block); err != nil {
		return p, fmt.Errorf("settings %q must be an object with the key(s) %s: %w",
			AgentSpawnSettingsKey, strings.Join(AgentSpawnKnownSubkeys(), ", "), err)
	}
	names := make([]string, 0, len(block))
	for name := range block {
		names = append(names, name)
	}
	sort.Strings(names) // stable report order, so a message and a test agree
	for _, name := range names {
		value := block[name]
		switch name {
		case AgentSpawnPaMaySpawnSubkey:
			b, err := decodeAgentSpawnBool(name, value)
			if err != nil {
				return p, err
			}
			p.PaMaySpawn = b
		case AgentSpawnRequireCgroupDetachSubkey:
			b, err := decodeAgentSpawnBool(name, value)
			if err != nil {
				return p, err
			}
			p.RequireCgroupDetach = b
		case AgentSpawnPaMaxWorkersSubkey:
			var n int
			if err := json.Unmarshal(value, &n); err != nil || n <= 0 {
				return p, fmt.Errorf("settings %q.%q must be a positive integer (the ceiling on concurrent PA-launched workers), got %s",
					AgentSpawnSettingsKey, name, strings.TrimSpace(string(value)))
			}
			p.PaMaxWorkers = n
		default:
			return p, fmt.Errorf("settings %q has no key %q (known: %s) — a misspelled policy key would configure NOTHING while reading like a policy in force",
				AgentSpawnSettingsKey, name, strings.Join(AgentSpawnKnownSubkeys(), ", "))
		}
	}
	return p, nil
}

// decodeAgentSpawnBool reads ONE switch of the block, refusing anything that is
// not a JSON boolean: "true"/1 in a string is the shape a shell heredoc produces,
// and treating it as the same thing would make the file and the behaviour
// disagree in the operator's favour — the direction a security-shaped knob must
// never fail in.
func decodeAgentSpawnBool(name string, value json.RawMessage) (bool, error) {
	var b bool
	if err := json.Unmarshal(value, &b); err != nil {
		return false, fmt.Errorf("settings %q.%q must be true or false, got %s",
			AgentSpawnSettingsKey, name, strings.TrimSpace(string(value)))
	}
	return b, nil
}

// LoadAgentSpawnPolicy resolves the policy from the settings document this
// process would use (--settings / GOPI_SETTINGS / ~/.gopi/settings.json).
//
// It is the ONE reader (Rule 2). An unreadable or malformed document is
// REPORTED and yields the EMPTY policy — never a guessed authorisation, and never
// a silent one: the caller prints the reason, because "the policy could not be
// read" and "the policy says no" are different facts (Rule 15).
func LoadAgentSpawnPolicy() (AgentSpawnPolicy, error) {
	// The precedence is the repository's one settings-path resolution, not a
	// second opinion: the `--settings` flag first, then GOPI_SETTINGS, then the
	// default document (Rule 2 — this function only ORDERS two existing readers).
	path := flagSettingsPath()
	if strings.TrimSpace(path) == "" {
		path = ResolveSettingsPath()
	}
	return LoadAgentSpawnPolicyFrom(path)
}

// LoadAgentSpawnPolicyFrom is LoadAgentSpawnPolicy with the document as a
// PARAMETER: the pure half, so the decoder is testable against a fixture file
// without touching the operator's own profile (Rule 32).
func LoadAgentSpawnPolicyFrom(path string) (AgentSpawnPolicy, error) {
	if strings.TrimSpace(path) == "" {
		return AgentSpawnPolicy{PaMaxWorkers: DefaultPaMaxWorkers}, nil
	}
	//stylegate:ignore the settings document is the policy SOURCE by contract; an unreadable document is reported by the caller and yields the empty policy, never a guessed authorisation
	blob, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// No document at all is the ordinary "nothing declared" state.
			return AgentSpawnPolicy{PaMaxWorkers: DefaultPaMaxWorkers, Source: path}, nil
		}
		return AgentSpawnPolicy{PaMaxWorkers: DefaultPaMaxWorkers, Source: path},
			fmt.Errorf("read settings %s for the %q policy: %w", path, AgentSpawnSettingsKey, err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(blob, &raw); err != nil {
		return AgentSpawnPolicy{PaMaxWorkers: DefaultPaMaxWorkers, Source: path},
			fmt.Errorf("settings %s is not a JSON object: %w", path, err)
	}
	return DecodeAgentSpawnPolicy(raw, path)
}

// PaSpawnAuthorityLine is the notice an authorised session prints once, at the
// moment the policy is found to be in force. It names the ceiling and the cgroup
// requirement, because those are the two facts that make the authority safe to
// use (a bare "you may spawn" invites the 04:12 batch).
func PaSpawnAuthorityLine(p AgentSpawnPolicy) string {
	detach := "cgroup detach OPTIONAL"
	if p.RequireCgroupDetach {
		detach = "cgroup detach REQUIRED"
	}
	return fmt.Sprintf("%s (settings %s: %s=true, max %d concurrent, %s)",
		AgentSpawnAuthorityNotice, p.Source, AgentSpawnPaMaySpawnSubkey, p.PaMaxWorkers, detach)
}

// PaSpawnAuthorityRemedyLine is the refusal's one-line answer to "how would I
// ever authorise this?" — printed inside the refusal so an operator (or a PA that
// hit the wall) reads the exact document, the exact block and the exact key
// instead of guessing. It is a CONSTANT-shaped function because the same three
// spellings appear in `gopi worker -h`, in CONFIG.md and in the tests (Rules
// 1/13/14), and a drifted copy here would send the reader to a key nothing reads.
func PaSpawnAuthorityRemedyLine() string {
	return fmt.Sprintf(
		"PA sessions may be authorised instead (operator's settings document only):\n"+
			"                                       {\"%s\": {\"%s\": true, \"%s\": %d, \"%s\": true}}",
		AgentSpawnSettingsKey, AgentSpawnPaMaySpawnSubkey, AgentSpawnPaMaxWorkersSubkey,
		DefaultPaMaxWorkers, AgentSpawnRequireCgroupDetachSubkey)
}

// PaMarkerClaim is the value a PA session exports: its OWN pid, so a reader of a
// child environment can print WHO claimed the role. It is a claim, never a
// credential (see this file's header).
func PaMarkerClaim() string {
	return fmt.Sprint(os.Getpid())
}
