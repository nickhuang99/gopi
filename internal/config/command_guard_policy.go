package config

// command_guard_policy.go — the operator's own allow/deny COMMAND POLICY: the
// settings.json block that admits ONE named command family (e.g. `git worktree
// add`) without opening the all-or-nothing GOPI_ALLOW_DANGEROUS hatch.
//
// WHY IT EXISTS (measured on this tree, through the real bash-tool entry point
// `tools.BashInDir`, 2026-11-30). The bash tool's guard chain refuses by SPELLING
// and by PATH SHAPE, hard-coded in Go, and no settings.json knob an operator can
// turn reaches it. The measured refusals of that probe — each a separate guard,
// each correct in general and each an all-or-nothing decision for a caller who
// wanted exactly one of them:
//
//	sudo -n true                              pattern "sudo " (not whitelistable by cwd)
//	rm -rf /var/tmp/nonexistent-dir           target outside the working directory
//	chmod -R 755 /var/tmp/nonexistent-dir     target outside the working directory
//	git worktree add /var/tmp/zz-probe-wt     target outside every declared root
//	git push origin HEAD:refs/heads/other     the clone-channel publish-target guard
//
// The ONLY operator override is GOPI_ALLOW_DANGEROUS=1, which opens all five at
// once — so a run that needed one `git worktree add` had to also admit `rm -rf /`.
// That is the gap this block fills, and the policy is deliberately NARROWER than
// that hatch rather than a second copy of it: it can only ADMIT what is listed,
// every clause of a command must be listed, and any `deny` entry still wins.
//
// WHAT IT IS NOT. It does not replace the guards, weaken them, or run instead of
// them: with no `command_guard` block (the default, and every profile today) the
// policy is EMPTY and the guard chain behaves exactly as it did before this file
// existed. A clause matches an `allow` entry and the guards stop speaking about
// that command — announced on stderr every time (Rule 15), never silently.
//
// SHAPE. Both lists are lists of CLAUSE PREFIXES, each entry a whitespace-
// separated word list compared against the words of ONE shell clause
// (internal/tools/command_guard_policy.go does the matching):
//
//	{"command_guard": {"allow": ["git config --get"], "deny": ["git config --unset"]}}
//
// Strictness is the point of the decoder below: a misspelled sub-key (`alow`)
// must be an ERROR naming the key and the keys that exist, because the failure
// it would otherwise cause is the one this block exists to end — an operator who
// writes `alow` and gets a run that silently reads nothing has been told "your
// policy is in force" by a file that configures nothing (Rule 15).

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
)

const (
	// CommandGuardSettingsKey is the settings.json block this file decodes.
	CommandGuardSettingsKey = "command_guard"
	// CommandGuardAllowSubkey / CommandGuardDenySubkey are its ONLY two keys.
	// They are constants because the decoder's refusal, the tests and CONFIG.md
	// all quote the same spelling (Rule 13/14).
	CommandGuardAllowSubkey = "allow"
	CommandGuardDenySubkey  = "deny"

	// CommandGuardAllowEnv / CommandGuardDenyEnv are the block's environment
	// channels: a comma-separated list of the SAME clause prefixes. They exist
	// because the catalog row that makes the knob visible in `gopi --help-env`
	// is keyed on an environment NAME — a knob with no env name has no help
	// face — and because a one-run override must not mean editing a file. The
	// env value REPLACES the corresponding settings list wholesale; it never
	// merges, so "which policy is in force" is answerable from one channel.
	CommandGuardAllowEnv = "GOPI_COMMAND_GUARD_ALLOW"
	CommandGuardDenyEnv  = "GOPI_COMMAND_GUARD_DENY"

	// commandGuardClauseSep separates the entries of the env channel's list. A
	// COMMA is unambiguous because a clause prefix is a word list (`git config
	// --get`), and no shell word in this vocabulary carries one.
	commandGuardClauseSep = ","
)

// CommandGuardPolicy is the resolved policy: both clause lists plus WHERE each
// came from, because the announcement a bypass prints must name the channel that
// authorised it (an operator reading stderr has to be able to find the line to
// change).
type CommandGuardPolicy struct {
	Allow       []string
	Deny        []string
	AllowSource string
	DenySource  string
}

// Empty reports whether the policy configures nothing — the default state, in
// which the guard chain is untouched.
func (p CommandGuardPolicy) Empty() bool {
	return len(p.Allow) == 0 && len(p.Deny) == 0
}

// CommandGuardKnownSubkeys is the block's key list in report order. The
// decoder's refusal names it, so a typo is answered with the spellings that DO
// exist rather than with "unknown key" alone.
func CommandGuardKnownSubkeys() []string {
	return []string{CommandGuardAllowSubkey, CommandGuardDenySubkey}
}

// DecodeCommandGuardPolicy reads the `command_guard` block out of a settings
// document's raw top level.
//
// Strict in the one direction that matters: an UNKNOWN sub-key is an ERROR, not
// a tolerated extra (which is what encoding/json's default tolerance would give
// it). An absent block, and a block with an empty list, are both "nothing is
// configured" and are not errors.
func DecodeCommandGuardPolicy(raw map[string]json.RawMessage) (CommandGuardPolicy, error) {
	var p CommandGuardPolicy
	if raw == nil {
		return p, nil
	}
	blob, ok := raw[CommandGuardSettingsKey]
	if !ok {
		return p, nil
	}
	var block map[string]json.RawMessage
	if err := json.Unmarshal(blob, &block); err != nil {
		return p, fmt.Errorf("settings %q must be an object with the key(s) %s: %w",
			CommandGuardSettingsKey, strings.Join(CommandGuardKnownSubkeys(), ", "), err)
	}
	known := make([]string, 0, len(block))
	for name := range block {
		known = append(known, name)
	}
	sort.Strings(known) // stable report order, so a message and a test agree
	for _, name := range known {
		sub := name
		switch sub {
		case CommandGuardAllowSubkey, CommandGuardDenySubkey:
		default:
			return p, fmt.Errorf("settings %q: unknown key %q (the keys this block has are %s). "+
				"A misspelled key would configure nothing at all and read as a policy in force, so it is refused by name",
				CommandGuardSettingsKey, sub, strings.Join(CommandGuardKnownSubkeys(), ", "))
		}
		list, err := decodeCommandGuardClauses(block[sub], CommandGuardSettingsKey+"."+sub)
		if err != nil {
			return p, err
		}
		if sub == CommandGuardAllowSubkey {
			p.Allow = list
			continue
		}
		p.Deny = list
	}
	return p, nil
}

// decodeCommandGuardClauses reads ONE list of clause prefixes. Every entry must
// be a non-empty string naming at least one word, and it may not carry a shell
// separator: a clause prefix matches ONE clause, and an entry containing `&&`
// could never match one — it would be a policy line that silently does nothing.
func decodeCommandGuardClauses(blob json.RawMessage, path string) ([]string, error) {
	if len(blob) == 0 || string(blob) == "null" {
		return nil, nil
	}
	var entries []string
	if err := json.Unmarshal(blob, &entries); err != nil {
		return nil, fmt.Errorf("settings %s must be a list of clause prefixes (e.g. [\"git config --get\"]): %w",
			path, err)
	}
	out := make([]string, 0, len(entries))
	for i, entry := range entries {
		clause, err := validateCommandGuardClause(entry)
		if err != nil {
			return nil, fmt.Errorf("settings %s[%d]=%q: %w", path, i, entry, err)
		}
		out = append(out, clause)
	}
	return out, nil
}

// validateCommandGuardClause normalises one entry (surrounding whitespace and
// runs of spaces collapse to single separators, so the matcher and the operator
// cannot disagree about what a word is) and refuses the two shapes that could
// never do what the operator meant.
func validateCommandGuardClause(entry string) (string, error) {
	words := strings.Fields(entry)
	if len(words) == 0 {
		return "", fmt.Errorf("an empty clause prefix matches nothing; name the words the command starts with "+
			"(e.g. %q)", commandGuardExampleClause)
	}
	for _, w := range words {
		if strings.ContainsAny(w, commandGuardForbiddenRunes) {
			return "", fmt.Errorf("a clause prefix matches ONE shell clause, so it cannot carry the shell "+
				"separator(s) %q; write an entry per clause", commandGuardForbiddenRunes)
		}
	}
	return strings.Join(words, " "), nil
}

const (
	// commandGuardExampleClause is the shape every refusal quotes, so an operator
	// who wrote something unusable is answered with something usable.
	commandGuardExampleClause = "git config --get"
	// commandGuardForbiddenRunes are the shell's clause separators. A prefix
	// carrying one could never match a single clause — the matcher is handed one
	// clause at a time (internal/tools/command_guard_policy.go).
	commandGuardForbiddenRunes = "&;|"
)

// parseCommandGuardEnvList splits an env channel's comma-separated list. An
// empty entry is an ERROR rather than a dropped word: `A,,B` is a typo, and a
// policy that silently lost its middle entry is the silent failure this whole
// file is written against.
func parseCommandGuardEnvList(envName, raw string) ([]string, error) {
	parts := strings.Split(raw, commandGuardClauseSep)
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		clause, err := validateCommandGuardClause(part)
		if err != nil {
			return nil, fmt.Errorf("%s=%q: %w", envName, raw, err)
		}
		out = append(out, clause)
	}
	return out, nil
}

// commandGuardPolicy is the Config-side accessor for the block FromSettingsFile
// already decoded, so a caller holding a Config pays no second file read.
func (c *Config) commandGuardPolicy() CommandGuardPolicy {
	if c == nil {
		return CommandGuardPolicy{}
	}
	// The decoded policy rides beside the Config: FromSettingsFile records it on
	// the document's raw top level, so this accessor answers from the SAME bytes
	// the strict decoder judged — and its error is HANDLED, never discarded (below).
	p, err := DecodeCommandGuardPolicy(c.rawTopLevel)
	if err != nil {
		commandGuardReport(fmt.Sprintf("config: %s: %v — the command guard policy stays at its built-in "+
			"behaviour (no %s/%s entries in force)\n", CommandGuardSettingsKey, err,
			CommandGuardAllowSubkey, CommandGuardDenySubkey))
		return CommandGuardPolicy{}
	}
	return p
}

// WHY THE ERROR AT THE CALL ABOVE IS CHECKED WHEN IT CANNOT FIRE (Rule 15, and
// the reason this is a paragraph rather than a discarded value).
//
// THE CHAIN, re-derivable in one grep: DecodeCommandGuardPolicy is called from
// exactly three places — its own definition, settings.go's FromSettingsFile
// (`if _, gerr := DecodeCommandGuardPolicy(raw); gerr != nil { return nil, … }`,
// which REFUSES the whole document), and this accessor. cfg.rawTopLevel is
// assigned in exactly one place, settings.go, AFTER both json.Unmarshal calls
// have succeeded. So a Config that exists at all carries bytes the strict
// decoder already passed, and a Config with a nil rawTopLevel takes the
// decoder's own `raw == nil` arm, which returns (zero, nil). The two error
// returns inside the decoder — a block that is not an object, and an unknown
// sub-key — are therefore already thrown at LOAD time, before any run can hold
// this Config.
//
// THAT IS EXACTLY WHY DISCARDING IT WAS THE DEFECT. "Unreachable by a proof that
// lives in another file" is a claim, and the discarded form wrote down nothing
// about what happens when the proof stops holding — a refactor that assigns
// rawTopLevel elsewhere, or a caller that builds a Config by hand, re-opens the
// path with the policy silently arming whichever half the decoder had reached.
// The failure mode the block exists to end is precisely that one: an operator
// whose allow list configures nothing while the file says it is in force.
//
// SO THE ARM IS THE CONSERVATIVE ONE, the same choice ResolveCommandGuardPolicy
// makes for an unreadable document — no allow/deny entries in force, the
// built-in guard chain decides, and the reason printed once on stderr rather
// than on every command. Pinned by
// TestCommandGuardPolicyAccessorDowngradesWhenTheInvariantBreaks (the empty
// policy AND the diagnostic), TestCommandGuardPolicyAccessorAnswersTheDecodedBlock
// (so "always empty" cannot pass) and TestNilConfigYieldsTheEmptyPolicy.

// ResolveCommandGuardPolicy is the ONE resolution of the policy (Rule 2): the
// environment channel(s) over the settings block, with the channel that decided
// recorded on the result.
//
// AN UNREADABLE SETTINGS DOCUMENT DOES NOT ARM A POLICY (the conservative arm,
// and the same choice every other reader makes): the built-in guard chain stays
// exactly as it is, and the reason is printed ONCE per distinct message rather
// than on every command — a bash-heavy run must not fill stderr with the same
// sentence. A broken document is normally refused by FromSettingsFile at
// start-up anyway (the strict decode lives there), so this arm is for the
// long-lived process whose file broke underneath it.
func ResolveCommandGuardPolicy() CommandGuardPolicy {
	p := CommandGuardPolicy{}
	if cfg, err := FromSettingsFile(ResolveSettingsPath()); err != nil {
		commandGuardReport(fmt.Sprintf("config: %s unreadable (%v) — the command guard policy stays at its "+
			"built-in behaviour (no allow/deny entries in force)\n", ResolveSettingsPath(), err))
	} else {
		p = cfg.commandGuardPolicy()
		if len(p.Allow) > 0 {
			p.AllowSource = CommandGuardSettingsKey + "." + CommandGuardAllowSubkey
		}
		if len(p.Deny) > 0 {
			p.DenySource = CommandGuardSettingsKey + "." + CommandGuardDenySubkey
		}
	}
	if raw := strings.TrimSpace(os.Getenv(CommandGuardAllowEnv)); raw != "" {
		if list, err := parseCommandGuardEnvList(CommandGuardAllowEnv, raw); err != nil {
			commandGuardReport("config: " + err.Error() + " — the settings.json allow list decides instead\n")
		} else {
			p.Allow, p.AllowSource = list, CommandGuardAllowEnv
		}
	}
	if raw := strings.TrimSpace(os.Getenv(CommandGuardDenyEnv)); raw != "" {
		if list, err := parseCommandGuardEnvList(CommandGuardDenyEnv, raw); err != nil {
			commandGuardReport("config: " + err.Error() + " — the settings.json deny list decides instead\n")
		} else {
			p.Deny, p.DenySource = list, CommandGuardDenyEnv
		}
	}
	return p
}

// The print-once dedupe (memory: "diagnostics print once per distinct refusal,
// not once per read" — a reader is called for every bash command, and the same
// sentence five times over is noise an operator learns to skip).
var (
	commandGuardDiagMu   sync.Mutex
	commandGuardDiagLast string
)

// commandGuardReport prints a diagnostic once per distinct sentence. The
// suppression is of REPETITION, never of information: a new sentence is always
// printed.
func commandGuardReport(line string) {
	commandGuardDiagMu.Lock()
	defer commandGuardDiagMu.Unlock()
	if commandGuardDiagLast == line {
		return
	}
	commandGuardDiagLast = line
	fmt.Fprint(os.Stderr, line)
}
