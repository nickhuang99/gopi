package tools

// command_guard_policy.go — the bash tool's half of the operator's allow/deny
// COMMAND POLICY (the settings block internal/config/command_guard_policy.go
// decodes).
//
// WHAT IT REPLACES. Until this file, the guard chain in bashInDirCtx decided by
// SPELLING and by PATH SHAPE, and the only escape was GOPI_ALLOW_DANGEROUS=1 —
// all or nothing. Measured on this tree through this very entry point
// (tools.BashInDir, 2026-11-30): `git worktree add /var/tmp/x` is refused
// ("target … is outside every declared root") and `git push origin
// HEAD:refs/heads/other` is refused by the publish-target guard, while `git stash
// push` and `git update-ref refs/heads/zz-probe` are admitted — so the chain is
// a table of spellings, and a caller who needed exactly one refused spelling had
// to open all of it.
//
// THE SHAPE. An `allow` entry is a CLAUSE PREFIX — words the command starts
// with, e.g. `git config --get` — and it admits that command WITHOUT opening
// anything else: `git config --unset x` shares a two-word prefix and is still
// judged, because a prefix that stops at `--get` does not reach `--unset`.
//
// THE RULES, in the order they are applied:
//
//  1. DENY WINS. If ANY clause of the command matches a `deny` entry, no
//     bypass happens at all — the guard chain judges the command exactly as it
//     would have. A deny entry is therefore never decorative and needs no
//     "precedence" explanation to an operator.
//  2. EVERY CLAUSE MUST MATCH — EXCEPT A DIRECTORY SELECTION. The bypass is
//     for the WHOLE COMMAND only when every clause matches an allow entry
//     (`git config --get a` admits one clause; `git config --get a && git
//     config --unset b` is a command whose second clause matches nothing, so
//     nothing is bypassed). A chain cannot smuggle an unlisted clause past the
//     guards by starting with a listed one. A clause that ONLY selects the
//     directory (`cd <literal path> && git …`) is neutral instead of fatal:
//     it decides where the next clause runs and has no effect of its own, and
//     requiring the entry to spell an absolute directory by name would make the
//     same allow list non-portable between hosts for nothing
//     (commandGuardClauseSelectsDirectory).
//  3. ZERO CLAUSES IS NOT A MATCH. A command the clause scanner could not read
//     (no clauses) is judged by the guards, never passed by a vacuous "all
//     clauses matched". Fail-closed, the only direction available to a guard.
//  4. THE HIT IS ANNOUNCED. A bypass prints one stderr line naming the entry
//     and the channel it came from (Rule 15): the tool never silently runs
//     something the guards did not judge.
//
// DEFAULT IS IDENTICAL. With no policy configured the resolution is empty, this
// file answers "no bypass", and every guard sees exactly the command it saw
// before.

import (
	"fmt"
	"os"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/gitargv"
)

const (
	// commandGuardNoticePrefix marks the ONE stderr line a bypass prints. It is
	// a constant because the acceptance test greps for it (Rule 1/13: an
	// operator-visible spelling has one definition).
	commandGuardNoticePrefix = "[command-guard] allow "
	// commandGuardNoticeFmt is that line's one spelling: the entry, the channel
	// it came from, and what it means for this command.
	commandGuardNoticeFmt = commandGuardNoticePrefix + "%q (from %s) admits this command past the guard chain — " +
		"the guards did NOT judge it; `deny` entries and GOPI_ALLOW_DANGEROUS are unaffected\n"
)

// commandGuardBypass is the ONE decision this file makes: may `command` skip the
// guard chain because the operator's allow list covers EVERY clause of it?
//
// It answers (bypass, reason): reason is the allow entry that decided, and is
// "" whenever bypass is false. The caller announces it; this function prints
// nothing, so a test can drive it without capturing stderr.
func commandGuardBypass(command, workdir string, policy config.CommandGuardPolicy) (string, bool) {
	if policy.Empty() {
		return "", false
	}
	clauses := refGuardClauses(stripQuotes(command), workdir)
	if len(clauses) == 0 {
		// Rule 3 above: an unreadable command is judged by the guards. A
		// vacuous "every clause matched" here would admit arbitrary text.
		return "", false
	}
	for _, clause := range clauses {
		if commandGuardClauseDenied(clause, policy.Deny) {
			return "", false
		}
	}
	matched := ""
	judged := 0
	for _, clause := range clauses {
		if commandGuardClauseSelectsDirectory(clause) {
			continue
		}
		judged++
		entry, ok := commandGuardClauseAllowed(clause, policy.Allow)
		if !ok {
			return "", false
		}
		if matched == "" {
			matched = entry
		}
	}
	// Rule 3, one line down: a command whose every clause is a directory
	// selection judged NOTHING, and "nothing was judged" is never a bypass.
	if judged == 0 {
		return "", false
	}
	return matched, matched != ""
}

// commandGuardClauseAllowed reports whether ONE clause starts with any allow
// entry, and returns the entry that matched (the announcement quotes it, so an
// operator can find the line to change).
func commandGuardClauseAllowed(clause refGuardClause, entries []string) (string, bool) {
	for _, entry := range entries {
		if commandGuardClauseHasPrefix(clause, entry) {
			return entry, true
		}
	}
	return "", false
}

// commandGuardClauseDenied reports whether ONE clause starts with any deny
// entry.
func commandGuardClauseDenied(clause refGuardClause, entries []string) bool {
	for _, entry := range entries {
		if commandGuardClauseHasPrefix(clause, entry) {
			return true
		}
	}
	return false
}

// commandGuardClauseHasPrefix is the ONE prefix predicate (Rule 14): the entry's
// words must be the clause's FIRST words, in order, with nothing else in
// between. Word-wise, never substring-wise — `git config --get-all` is not
// covered by `git config --get` (that is what the operator wrote, and silently
// widening an allow entry is the failure this policy exists to stop, one layer
// down from the guard it relieves).
//
// THE COMPARISON IS MADE AGAINST THE CLAUSE'S GIT COMMAND PATH, not its raw word
// list. Measured defect (2026-12-09, this file's own test): an operator whose
// shared checkout needed one `git rm` had to write the entry `git rm`, and that
// entry admitted `git rm <path>` but NOT the two spellings people actually type
// — `git -C /home/user/work/gopi rm <path>` and, through the leading-`cd`
// relaxation below, `cd /home/user/work/gopi && git rm <path>` — because both
// clauses begin with words the entry does not carry. The entry names a COMMAND,
// and git's own option cluster (`-C`, `--git-dir`, `--work-tree`, `-c`) is not
// part of the command: `gitargv.SubcommandPath` is the package's ONE reading of
// "where does the subcommand start" (`internal/gitargv`), so a clause that
// invokes git is compared the way `git` itself reads it, and a clause that
// invokes no git at all falls back to its raw words and matches nothing.
func commandGuardClauseHasPrefix(clause refGuardClause, entry string) bool {
	want := strings.Fields(entry)
	if len(want) == 0 {
		return false
	}
	have := commandGuardClauseWords(clause)
	if len(have) < len(want) {
		return false
	}
	for i, w := range want {
		if have[i] != w {
			return false
		}
	}
	return true
}

// commandGuardClauseWords is the word list the prefix predicate compares: the
// clause's git command path (`git <subcommand> …`, git's global options and
// their operands removed) when the clause invokes git, and the raw words
// otherwise. nil is never returned, so the caller needs no second reading.
func commandGuardClauseWords(clause refGuardClause) []string {
	if path := gitargv.SubcommandPath(clause.words); path != nil {
		return path
	}
	return clause.words
}

// commandGuardClauseSelectsDirectory reports whether a clause does nothing but
// SELECT the directory the rest of the line runs in — `cd <literal path>`,
// `pushd <literal path>`, a bare `popd`.
//
// WHY SUCH A CLAUSE IS NEUTRAL TO THE BYPASS (rule 2, measured exception): the
// rule "EVERY clause must match" exists so a chain cannot smuggle an unlisted
// command past the guards by starting with a listed one. A directory selection
// is not a command with effects of its own — it decides WHERE the next clause
// runs — and it is what a caller writes when the tool's own workdir is not the
// directory the command has to run in. Without this exception the operator's
// entry has to spell the absolute directory BY NAME, which makes the allow list
// non-portable across machines and hosts for no gain: the clause that CAN write
// is still judged on its own, and it must still match.
//
// THE LITERAL REQUIREMENT IS DELIBERATE. A selection whose operand the scan
// could not resolve (`cd $(cat /tmp/d)`, `cd $S` whose S is bound off-line) is
// NOT neutral: it is a command whose effect this function cannot state, so it
// keeps the original rule and the command is judged by the guards.
func commandGuardClauseSelectsDirectory(clause refGuardClause) bool {
	words := clause.words
	if len(words) == 0 {
		return false
	}
	switch words[0] {
	case commandGuardPopdWord:
		return len(words) == 1
	case commandGuardCdWord, commandGuardPushdWord:
		if len(words) != 2 {
			return false
		}
		return !commandGuardWordCarriesExpansion(words[1])
	}
	return false
}

// commandGuardWordCarriesExpansion reports whether a word still asks the shell
// for something: a variable, a command substitution, a glob, a tilde.
func commandGuardWordCarriesExpansion(w string) bool {
	return strings.ContainsAny(w, "$`*?[~\n")
}

const (
	// commandGuardCdWord / …PushdWord / …PopdWord are the shell's directory
	// selectors — the only clauses treated as neutral by the bypass.
	commandGuardCdWord    = "cd"
	commandGuardPushdWord = "pushd"
	commandGuardPopdWord  = "popd"
)

// commandGuardReport announces an admitted command. It goes to stderr (the same
// channel the guard refusals and the commit-trailer notice use), and it names
// the entry and its source channel so "why did that run" is answerable from the
// log alone.
func commandGuardReport(entry string, policy config.CommandGuardPolicy) {
	source := policy.AllowSource
	if source == "" {
		source = config.CommandGuardSettingsKey + "." + config.CommandGuardAllowSubkey
	}
	fmt.Fprintf(os.Stderr, commandGuardNoticeFmt, entry, source)
}
