package tools

// foreign_ground_write_guard.go — a run's WRITE authority is its OWN ground, and
// another run's ground is refused BY NAME.
//
// ── THE MEASURED DEFECT (row 01a21040, 2026-11-25) ───────────────────────────
//
// Run 01a21001-a3df owned the clone ground
// `/home/user/workspace/01a21001-a3df-…` and its own tree never received the
// files it wrote. It put them — and a commit, c9b315c7e — into run
// 01a21001-6149's ground `/home/user/workspace/01a21001-6149-…` instead, with a
// plain `cd` in its bash tool:
//
//	cd /home/user/workspace/01a21001-6149-… && <write the files> && git commit …
//
// Every guard on the write path looked at that command and said nothing, and the
// reason is a SCOPE fact, not a missing spelling:
//
//	· cloneGroundFileWriteRefusal / cloneGroundSharedCheckoutRefusal refuse a
//	  write into a DECLARED SHARED CHECKOUT — the settings `repos` entries the
//	  merger sweeps (`cloneGroundSharedCheckoutFor` → config.ResolveMergerRepos).
//	  Another run's clone ground is NOT a merger repo, so the predicate answers
//	  "not judged" and the write passes (measured below).
//	· rejectOutsideDeclaredRoots refuses a tree-level create/destroy OUTSIDE the
//	  declared roots — the workspace root is a DECLARED root, so a path INSIDE it
//	  passes.
//	· the branch-create and publish-target guards judge REF WRITES, and both
//	  speak only about declared checkouts / a run-chosen push destination.
//
// So the authority a run holds over a ground directory was stated in the
// BRIEFING only ("[Your tree — the ONLY one you write]"), i.e. discipline rather
// than a constraint. This file is the constraint: the directory a run may write
// is bound to the ground the RUNNER announced to it (`GOPI_RUN_GROUND`, published
// per Rule 2 by the spawn seam and read by TaskGroundAnnounced), and a path that
// belongs to another task id's ground under the same workspace root is refused
// with that task id in the sentence.
//
// ── WHY THE WORKSPACE ROOT IS THE RIGHT SCOPE ────────────────────────────────
//
// A ground is `<workspace_root>/<task-id>` (`config.WorkspaceRootConfigured`,
// the clone channel's own parent), and its NAME is the ledger address — the
// runner's `[Your ground]` block, `task show --branch`, and the row's
// `deliverable.worktree` all name the same thing. So "is this another run's
// ground?" needs no ledger read and no heuristic: the first path element under
// the root is a canonical task id (sessionid.IsCanonical), and it is not mine.
// A directory under the root that is NOT task-id-named (a scratch tree the
// operator made, the sandbox root, `_tmp`) is not judged here — this guard
// speaks only about grounds, and a claim it cannot prove is not made.
//
// ── READING ANOTHER GROUND STAYS LEGAL ───────────────────────────────────────
//
// The guard judges WRITES. A peer ground may be read, listed, diffed and greped —
// that is how a review or a diagnosis works (PROJECT.md Rule 29 allows read-only
// inspection and this guard does not narrow it). The bash face therefore refuses
// a segment only when it would WRITE: the directory it runs in is another run's
// ground and the command is not a pure reader, or it names an operand that
// resolves inside another run's ground and that operand is a WRITE target for
// that command (`cp`/`mv` sources are reads and stay allowed).
//
// The escape hatch is the family's existing one (`GOPI_ALLOW_DANGEROUS=1`, read
// through RejectDangerous/escapeDangerous in the same two places the other faces
// read it): an operator who deliberately wants one run to reach into another's
// ground is making an OPERATOR decision, never the run's.

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/sessionid"
	"github.com/nickhuang99/gopi/internal/toolnames"
)

const (
	// foreignGroundOpWrite / …Edit name the operation in the refusal, taken from
	// internal/toolnames so the sentence and the tool cannot disagree (Rule 1).
	foreignGroundOpWrite = toolnames.ToolWrite
	foreignGroundOpEdit  = toolnames.ToolEdit

	// foreignGroundPathSep is the separator a path operand is split on when the
	// owner is read out of it.
	foreignGroundPathSep = string(filepath.Separator)

	// foreignGroundTaskIDWord is what the refusal calls the owner: the task id IS
	// the address (`<workspace_root>/<task-id>`), and saying so is what makes the
	// sentence actionable.
	foreignGroundTaskIDWord = "task id"
)

// foreignGroundRefusalFmt is the ONE spelling of the write face's sentence. It
// names the path, the owning task id, the root that made the ownership provable,
// and the run's own ground — then says what to do instead. It is rendered ONLY
// when the owner was MEASURED (a canonical task id under the declared root), so
// a reader never sees this claim about a directory nobody can attribute.
const foreignGroundRefusalFmt = "%s: %s is %s's ground (the clone the runner created for that %s under %s). " +
	"%s. Only the run that owns a ground writes it: a file written into another run's clone is invisible to that " +
	"run's delivery loop (nothing merges it) and to its own, and a commit made there moves a ref another run owns. " +
	"Nothing was written. If this really is meant to be a change to %s's ground, " +
	cloneGroundHatchSentence

// foreignGroundBashRefusalFmt is the bash face's sentence: same facts, and it
// says which directory the refused command would have acted in.
const foreignGroundBashRefusalFmt = "cannot run a command that writes %s: %s is %s's ground (the clone the " +
	"runner created for that %s under %s). %s. Only the run that owns a ground writes it — a write into another " +
	"run's clone is invisible to both delivery loops, and a commit there moves a ref another run owns. Nothing was " +
	"run. Reading another ground is allowed (cat/ls/grep/`git log`), writing it is not. If this really is meant to " +
	"be a change to %s's ground, " + cloneGroundHatchSentence

// foreignGroundOwnClause renders the ONE sentence that says what the WRITER may
// touch instead, and it exists because this guard no longer assumes the writer
// HAS a ground (row 01a251df).
//
// THE DEFECT THAT PRODUCED IT. Both faces used to return "" as soon as
// TaskGroundAnnounced() was empty, and the bash face's comment said why: "no
// announced ground: an operator shell, a chat, a repo-less row". A `gopi chat`
// session announces no ground (GOPI_RUN_GROUND is published by the SPAWN seam
// and read by an executor child — a chat has no owner row to publish), so the
// whole "run A must not write run B's ground" protection did not exist on that
// carrier: measured in a chat, `touch /home/user/workspace/<other-row-id>/zzprobe`
// printed rc=0, created the file, and the guard said nothing. The exemption read
// "no environment variable" as "no risk", when the question the guard asks is a
// property of the DIRECTORY (`<workspace_root>/<canonical task id>`) and needs no
// variable at all.
//
// So the refusal is now rendered in TWO truthful shapes and the difference is
// stated rather than assumed. An announced ground is NAMED. A process without
// one is told so, and is pointed at the tree it was started in — a chat's own
// write range (devdoc/, its session directory, the checkout it stands in) is
// untouched by this guard, which speaks only about grounds.
func foreignGroundOwnClause(own string) string {
	own = strings.TrimSpace(own)
	if own == "" {
		return "This process announced no ground of its own (a chat session, or an operator's shell), so it has no " +
			"ground to write here — write in the tree you were started in, or in your own session directory"
	}
	return fmt.Sprintf("This run's own ground is %s (the tree your row's deliverable names) — write the same file "+
		"INSIDE it", own)
}

// foreignGroundBashUnjudgedFmt is the bash face's sentence when the scan could
// NOT measure what the command does with the path it names — a command word this
// guard has no write/read table for, so "it might write" is the most it can say.
//
// It exists because the measured sentence was wrong in exactly that case (row
// 01a251d9): `for d in <foreign ground>; do true; done` was refused as "a command
// that writes <ground>" while its body wrote nothing. A refusal that asserts a
// consequence nobody measured is a false claim about the run's own command
// (Rule 15: the refusal names its real cause), so the two cases get two sentences
// and the guard says which one it is.
//
// It renders the writer's own ground through foreignGroundOwnClause for the same
// reason the other two templates do (row 01a251df): this face now judges a
// command run by a process that announced NO ground (a chat), and a bare "%s"
// there would print an empty path — the phantom-ground claim the family's arms
// refuse. The clause states the absence instead of guessing a directory.
const foreignGroundBashUnjudgedFmt = "cannot judge whether this command writes %s, so it is not run: %s is %s's " +
	"ground (the clone the runner created for that %s under %s). %s. The command word " +
	"%q is not one this guard has a read/write table for, and it NAMES that ground — running it could write another " +
	"run's clone, so the conservative answer is to refuse rather than guess. Nothing was run. Name the path only when " +
	"the command really acts on it (reading another ground is allowed: cat/ls/grep/`git log`). If this really is " +
	"meant to act on %s's ground, " + cloneGroundHatchSentence

// foreignGroundSpan is one MEASURED ownership answer: the ground directory that
// belongs to another row, the row id it belongs to, and the workspace root that
// made the reading possible.
type foreignGroundSpan struct {
	Ground string
	Owner  string
	Root   string
}

// foreignGroundOwnedAt reads WHOSE ground dir (or which ancestor of it, up to
// the declared workspace root) is, and answers ("", false) whenever the question
// cannot be answered with a measured owner — a directory outside every declared
// workspace root, a root that cannot be resolved, a first path element that is
// not a canonical task id, or the run's OWN ground. A claim this guard cannot
// prove is not made (Rule 15's positive half: silence here means "not provable",
// never "probably fine" — the other guards on the write path still judge the
// declared shared checkouts).
//
// ── WHY `GOPI_RUN_GROUND` IS NOT CONSULTED HERE (row 01a251df) ───────────────
//
// This function used to open with `if own == "" { return …, false }`, and that
// single line switched the whole guard off on every carrier that announces no
// ground — a `gopi chat` above all. `TaskGroundAnnounced` reads a variable the
// SPAWN seam publishes, and a chat has no owner row to publish it, so
// "no announcement" was silently read as "no risk": measured in a chat,
// `touch <another row's ground>/zzprobe` ran with rc=0 and created the file.
//
// The predicate below never needed the variable: ownership is a PROPERTY OF THE
// PATH — `<declared workspace root>/<canonical task id>` — and that property is
// what makes the claim provable. The announcement is used for ONE thing only, in
// `foreignGroundOwnedAt`'s last block: the run's own ground is never foreign. An
// empty announcement therefore now means "this writer owns no ground" (true of a
// chat and of an operator shell), NOT "nothing may be judged".
//
// The operator-shell half of the contract is unchanged and is why this is not a
// blanket refusal: a path that is not some row's ground is still never judged,
// so a plain terminal keeps its full write range (its checkout, its scratch
// trees, `~` — none of them name a canonical task id under the workspace root).
func foreignGroundOwnedAt(dir string) (foreignGroundSpan, bool) {
	own, _ := TaskGroundAnnounced()
	own = strings.TrimSpace(own)
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return foreignGroundSpan{}, false
	}
	root, _, err := config.WorkspaceRootConfigured()
	if err != nil || strings.TrimSpace(root) == "" {
		// An unresolvable root means the workspace's shape is unknown, and a
		// guessed root would attach a foreign owner to an unrelated path.
		return foreignGroundSpan{}, false
	}
	root = filepath.Clean(strings.TrimSpace(root))
	abs := dir
	if !filepath.IsAbs(abs) {
		resolved, resolvable := absolutize(dir, "", nil)
		if !resolvable || !filepath.IsAbs(resolved) {
			return foreignGroundSpan{}, false
		}
		abs = resolved
	}
	abs = filepath.Clean(abs)
	if !SameDir(abs, root) && !pathWithin(abs, root) {
		return foreignGroundSpan{}, false // outside every declared workspace root
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return foreignGroundSpan{}, false
	}
	head := strings.Split(rel, foreignGroundPathSep)[0]
	if !sessionid.IsCanonical(head) {
		return foreignGroundSpan{}, false // not a ground directory at all
	}
	ground := filepath.Join(root, head)
	// The run's OWN ground (however it is spelled — a symlinked workspace root,
	// a trailing separator) is never foreign. Skipped outright when no ground was
	// announced: SameDir's empty checks would answer false anyway, but relying on
	// a predicate's empty edge is how this family produced dead code twice, so the
	// absence is stated here (row 01a251df).
	if own != "" && (SameDir(ground, own) || SameDir(abs, own) || pathWithin(abs, own)) {
		return foreignGroundSpan{}, false
	}
	return foreignGroundSpan{Ground: ground, Owner: head, Root: root}, true
}

// foreignGroundWriteRefusal is the WRITE/EDIT face: a file write whose
// destination resolves inside another run's ground is refused with that run's
// task id.
//
// It runs BEFORE the caller's stat/mkdir legs (see write.go/edit.go), so a
// refused write creates no parent directory either.
func foreignGroundWriteRefusal(path, op string) string {
	if !RejectDangerous || dangerousEscapeOpen() {
		return ""
	}
	span, ok := foreignGroundOwnedAt(filepath.Dir(path))
	if !ok {
		return ""
	}
	own, _ := TaskGroundAnnounced()
	return fmt.Sprintf(foreignGroundRefusalFmt, op, path, span.Owner, foreignGroundTaskIDWord,
		span.Root, foreignGroundOwnClause(own), span.Owner)
}

// foreignGroundBashRefusal is the BASH face: every simple command the shell will
// execute (including the bodies of `$( … )`, backticks, `eval` and `bash -c`, via
// the family's one parse layer) is judged for the directory it runs in and for
// the operands it writes.
//
// The reported directory is the ground the command would write (the run dir, or
// the written operand when the command runs elsewhere and names a foreign path),
// so the sentence points at the tree, not at the caller's cwd.
func foreignGroundBashRefusal(command, workdir string) string {
	if !RejectDangerous || dangerousEscapeOpen() {
		return ""
	}
	// NO `own == ""` EARLY RETURN HERE (row 01a251df). The face used to answer
	// "an operator shell, a chat, a repo-less row" to an empty announcement and
	// judge nothing; a chat announces none, so a chat could write any row's
	// ground with zero resistance. The judgement now comes from the DIRECTORY
	// (foreignGroundOwnedAt: a canonical task id under the declared workspace
	// root), and the empty announcement only changes what the sentence says the
	// writer may do instead (foreignGroundOwnClause). A path that is not a ground
	// is still never judged, so an operator shell keeps its full write range.
	own, _ := TaskGroundAnnounced()
	own = strings.TrimSpace(own)
	// loops is the shell's `for` state, innermost last: the loop variable and the
	// LIST it iterates. It is carried ACROSS clauses because the shell cuts a loop
	// into three clauses (`for d in …`, `do …`, `done`) and only the binding makes
	// the body's `$d` a path this guard can name.
	var loops []foreignGroundLoop
	for _, clause := range refGuardClauses(command, workdir) {
		for _, seg := range refGuardClauseSegments(clause) {
			if name, items, ok := foreignGroundForHeader(seg.words); ok {
				// A `for` header is a VARIABLE NAME and a LIST OF VALUES the shell
				// iterates. Neither is an operand of any command, and reading the
				// list as one is the measured false reject (row 01a251d9:
				// `for d in <foreign ground>; do true; done` was refused as a
				// command that "writes <that ground>" while its body wrote
				// nothing). The list is JUDGED where the shell uses it — through
				// the loop variable in the body — never where it is written.
				loops = append(loops, foreignGroundLoop{name: name, items: items})
				if len(loops) > foreignGroundMaxLoopDepth {
					loops = loops[len(loops)-foreignGroundMaxLoopDepth:]
				}
				continue
			}
			head := foreignGroundFirstWord(seg.words)
			body := foreignGroundStripReservedPrefix(seg.words)
			for _, judgement := range foreignGroundSegmentJudgements(seg, body, loops) {
				if reason := foreignGroundJudgementSentence(judgement, own); reason != "" {
					return reason
				}
			}
			if head == shellKeywordDone && len(loops) > 0 {
				// The loop this body belonged to is over; a later clause must not
				// inherit a variable the shell no longer binds.
				loops = loops[:len(loops)-1]
			}
		}
	}
	return ""
}

// foreignGroundJudgementSentence renders the refusal for one judged simple
// command, in the sentence that matches what was actually measured (Rule 15: the
// refusal names its real cause).
func foreignGroundJudgementSentence(seg refGuardClauseSegment, own string) string {
	span, measured := foreignGroundSegmentWrite(seg)
	if span.Owner == "" {
		return ""
	}
	if measured {
		return fmt.Sprintf(foreignGroundBashRefusalFmt, span.Ground, span.Ground, span.Owner,
			foreignGroundTaskIDWord, span.Root, foreignGroundOwnClause(own), span.Owner)
	}
	return fmt.Sprintf(foreignGroundBashUnjudgedFmt, span.Ground, span.Ground, span.Owner,
		foreignGroundTaskIDWord, span.Root, foreignGroundOwnClause(own), foreignGroundCommandHead(seg.words),
		span.Owner)
}

// foreignGroundLoop is one `for` loop the scan is inside: the variable it binds
// and the values it takes.
type foreignGroundLoop struct {
	name  string
	items []string
}

// foreignGroundSegmentJudgements expands one simple command into the judgements
// its enclosing loops imply: once per iteration of the innermost loop, with the
// loop variable bound to that iteration's value.
//
// With no enclosing loop — the ordinary case — it answers exactly one judgement,
// the command as written. A loop variable bound to a value the scan cannot read
// (`$LIST`, `$(…)`, a glob) is left UNBOUND, so a body's `$d` stays unresolvable:
// the conservative direction, and never a guess about a directory.
func foreignGroundSegmentJudgements(seg refGuardClauseSegment, body []string, loops []foreignGroundLoop) []refGuardClauseSegment {
	if len(body) == 0 {
		return nil
	}
	if len(loops) == 0 {
		return []refGuardClauseSegment{foreignGroundWithWords(seg, body, nil)}
	}
	out := make([]refGuardClauseSegment, 0, foreignGroundMaxLoopItems)
	var walk func(depth int, vars refGuardVarTable)
	walk = func(depth int, vars refGuardVarTable) {
		if len(out) >= foreignGroundMaxLoopItems {
			return
		}
		if depth == len(loops) {
			out = append(out, foreignGroundWithWords(seg, body, vars))
			return
		}
		loop := loops[depth]
		if len(loop.items) == 0 {
			walk(depth+1, vars)
			return
		}
		for _, item := range loop.items {
			next := refGuardCloneVarTable(vars)
			if next == nil {
				next = refGuardVarTable{}
			}
			if literal, readable := refGuardExpandVars(nil, item); readable && !strings.ContainsAny(literal, foreignGroundGlobChars) {
				next[loop.name] = literal
			}
			walk(depth+1, next)
		}
	}
	walk(0, nil)
	return out
}

// foreignGroundWithWords is the segment a judgement runs on: the class's own run
// directory and unreadable flag, the BODY words (shell syntax removed), and the
// variable table the line bound plus whatever a loop iteration adds.
func foreignGroundWithWords(seg refGuardClauseSegment, body []string, extra refGuardVarTable) refGuardClauseSegment {
	vars := refGuardCloneVarTable(seg.vars)
	if vars == nil {
		vars = refGuardVarTable{}
	}
	for name, value := range extra {
		vars[name] = value
	}
	return refGuardClauseSegment{
		runDir:           seg.runDir,
		words:            body,
		runDirUnreadable: seg.runDirUnreadable,
		vars:             vars,
		subshell:         seg.subshell,
	}
}

// foreignGroundFirstWord is the clause's first word that is not a VAR=VAL prefix
// and not `{` — the word that decides what kind of construct this clause is.
func foreignGroundFirstWord(words []string) string {
	for _, w := range words {
		if envAssignPattern.MatchString(w) || w == shellKeywordBrace {
			continue
		}
		return w
	}
	return ""
}

// foreignGroundForHeader reads a `for` header whose list is spelled out:
// `for NAME in <word>…`. It answers the loop variable and the LIST ITEMS, and
// ok=false for every other clause shape (`for ((…))`, an `if`, an ordinary
// command), so those keep the reading they had.
//
// A loop over the positional parameters (`for d; do …`) answers ok=true with NO
// items: its header is syntax and binds nothing this scan can name.
func foreignGroundForHeader(words []string) (name string, items []string, ok bool) {
	i := 0
	for i < len(words) && (envAssignPattern.MatchString(words[i]) || words[i] == shellKeywordBrace) {
		i++
	}
	if i >= len(words) || words[i] != shellKeywordFor {
		return "", nil, false
	}
	i++
	if i >= len(words) || !refGuardShellName(words[i]) {
		// `for ((…))`: no list this reading can name.
		return "", nil, false
	}
	name = words[i]
	i++
	if i >= len(words) || words[i] != shellKeywordIn {
		return name, nil, true // positional parameters
	}
	i++
	for ; i < len(words); i++ {
		if words[i] == shellKeywordDo || words[i] == shellKeywordDone {
			break
		}
		items = append(items, words[i])
	}
	return name, items, true
}

// foreignGroundStripReservedPrefix removes the shell's reserved words from the
// front of a clause, so the command behind them is what gets judged: the shell
// cuts a loop into `for d in …`, `do …`, `done`, and a closers-only clause has no
// command at all.
//
// Only a PREFIX is removed. A reserved word in the middle of a command's words is
// that command's operand (`grep -rn done .`), and stripping it there would make
// the operand reading disagree with the shell.
func foreignGroundStripReservedPrefix(words []string) []string {
	i := 0
	for i < len(words) {
		w := words[i]
		if envAssignPattern.MatchString(w) || w == shellKeywordBrace {
			i++
			continue
		}
		if !foreignGroundClauseKeyword[w] {
			break
		}
		i++
	}
	return words[i:]
}

// foreignGroundClauseKeyword are the reserved words that can sit at the front of
// a clause cut at `;`/`&`/`|` and are never a command: the compound-command
// headers and their closers.
//
// It is NOT refGuardShellCompoundKeywords, and the difference is load-bearing:
// that set is "which keyword PRECEDES a command" (its readers look for the command
// behind it and its comment says the closers are deliberately absent). This one is
// the whole reserved vocabulary a clause can begin with, and `for` is handled by
// foreignGroundForHeader BEFORE this table is consulted — a `for` header is not
// stripped, it is harvested, because its list is what the body's variable takes.
var foreignGroundClauseKeyword = map[string]bool{
	shellKeywordFor:   true,
	shellKeywordDo:    true,
	shellKeywordDone:  true,
	shellKeywordIf:    true,
	shellKeywordThen:  true,
	shellKeywordElse:  true,
	shellKeywordElif:  true,
	shellKeywordFi:    true,
	shellKeywordWhile: true,
	shellKeywordUntil: true,
	shellKeywordEsac:  true,
	shellKeywordIn:    true,
}

// foreignGroundMaxLoopDepth / foreignGroundMaxLoopItems bound the walk a nested
// loop can cause. A command line is not a program: past these the scan stops
// EXPANDING and judges the command with the variables it has (the conservative
// direction — a body whose path it cannot resolve names no foreign directory, and
// the checks that judge a run's own ground still apply).
const (
	foreignGroundMaxLoopDepth = 4
	foreignGroundMaxLoopItems = 32
)

// foreignGroundGlobChars are the characters that make a loop item a PATTERN rather
// than a path: a glob expands to whatever is on disk, which a static scan cannot
// name, so such an item binds no value.
const foreignGroundGlobChars = "*?["

// foreignGroundSegmentWrite answers "would this simple command write another
// run's ground, and whose is it?".
//
// TWO readings, and both are needed:
//
//	① the RUN DIR — `cd <other ground> && git commit …` (the measured incident)
//	  acts there even though no word names the directory again. A segment whose
//	  run dir is foreign is refused unless the command is a pure READER.
//	② the WRITE OPERANDS — a command that runs in the caller's own ground but
//	  names the foreign path (`> <foreign>/f`, `cp x <foreign>/f`,
//	  `git -C <foreign> commit`). Reads are not written: `cp <foreign>/x .` and
//	  `git -C <foreign> log` stay allowed (Rule 29's read-only inspection).
func foreignGroundSegmentWrite(seg refGuardClauseSegment) (foreignGroundSpan, bool) {
	if refGuardSegmentUnread(seg.words) {
		// An unreadable nesting is not evidence of harm, and this guard's own
		// claim would be a guess about a directory — the ref-guard family's
		// fail-closed arm already refuses that shape in a declared checkout, and
		// inventing a second, weaker judgement here would be a second opinion.
		return foreignGroundSpan{}, false
	}
	words := refGuardUnwrapShellHead(seg.words)
	// ①'s directory is the one this simple command RUNS in, read through the
	// family's ONE resolver: when the `cd` that selected it named a value the scan
	// cannot read (`cd $S` unbound, `cd "$(…)"`), the carried directory is a guess
	// about where the command STARTED, and judging it would refuse a run for a
	// tree its command may never touch. The operand reading in ② still applies —
	// silence here is not silence about the paths the command NAMES.
	runDir, runDirResolved := refGuardClauseDir(refGuardClause{runDir: seg.runDir, runDirUnreadable: seg.runDirUnreadable}, "")
	reader := foreignGroundReadOnlyCommand(words)
	if span, ok := foreignGroundOwnedAt(runDir); ok && !reader && runDirResolved {
		// Running there is a finding, and whether it is a MEASURED write is a
		// second question: a `git commit` in that tree writes it, while
		// `cd <ground> && echo hello` writes nothing there. The refusal says which
		// one it found (Rule 15) instead of calling every non-reader a write.
		return span, foreignGroundRunDirWriteIsMeasured(words)
	}
	// ② the operands this command writes. A READER writes nothing through an
	// operand — its only write form is a redirection, which the target reading
	// keeps for every command.
	head := foreignGroundCommandHead(words)
	targets := foreignGroundWriteTargets(words, head, reader)
	if !reader {
		// git's `-C <dir>`: the repo the invocation ACTS ON, which appears
		// BEFORE the subcommand — the same reading the ref-guard family uses
		// (cloneGroundGitRepoDir), so the two cannot disagree about which tree a
		// `git -C …` touches.
		if _, rest, ok := refGuardGitSubcommand(words); ok {
			// The clause carries the segment's own flags, so a `git -C "$D"` whose
			// operand the scan cannot read contributes no directory here either
			// (a guess is not an answer — refGuardResolveDirOperand).
			if repoDir := cloneGroundGitRepoDir(refGuardClause{runDir: runDir, runDirUnreadable: seg.runDirUnreadable, words: words, vars: seg.vars}, rest, ""); repoDir != "" {
				targets = append(targets, foreignGroundTarget{path: repoDir, measured: true})
			}
		}
	}
	for _, target := range targets {
		// The path is read through the LINE'S OWN VARIABLE TABLE (Rule 14: the
		// family's one expansion), so `D=<foreign>; echo hi > $D/f` resolves to the
		// ground its words name. An unreadable word (`$(…)`, a name the line binds
		// nowhere) contributes nothing: a guess is not an answer, and refusing on
		// one would be the false reject this row was filed for.
		expanded, readable := refGuardExpandVars(seg.vars, target.path)
		if !readable {
			continue
		}
		resolved, ok := absolutize(expanded, runDir, nil)
		if !ok {
			continue
		}
		if span, ok := foreignGroundOwnedAt(resolved); ok {
			return span, target.measured
		}
	}
	return foreignGroundSpan{}, false
}

// foreignGroundRunDirWriteIsMeasured answers whether "this command runs in that
// ground" is a MEASURED write or only a possibility.
//
// It is measured for the two shapes whose write surface is known: a git verb that
// is not on the family's closed read-only list (a `git commit`/`add`/`reset` in
// that tree writes it), and a command word on foreignGroundWriterWords. Every
// other non-reader (`echo`, `frobnicate`, a script this file has never met) is a
// possibility, and its refusal says so.
func foreignGroundRunDirWriteIsMeasured(words []string) bool {
	if verb, _, ok := refGuardGitSubcommand(words); ok {
		return !cloneGroundReadOnlyVerbs[verb]
	}
	return foreignGroundWriterWords[foreignGroundCommandHead(words)]
}

// foreignGroundTarget is one operand the reading believes the command may write,
// plus whether the guard MEASURED that belief or inferred it from "this command
// word is one I have no table for, so every operand might be a destination".
//
// The flag exists because the two deserve different sentences (row 01a251d9): a
// redirection target, a copy destination and a `git -C` directory are writes the
// guard READ OUT of the command, while an unknown word's operands are a
// conservative suspicion. Telling the run it "writes <dir>" when only the second
// applies was the measured false claim.
type foreignGroundTarget struct {
	path     string
	measured bool
}

// foreignGroundCommandHead returns the command word a clause runs: the first word
// that is neither a VAR=VAL prefix nor a shell compound-command keyword (the same
// two removals refGuardClauses performs, kept in ONE place here because the
// operand reading below needs the head).
func foreignGroundCommandHead(words []string) string {
	if head, ok := gitCommandHeadIdx(words, gitCommandPreambleWords); ok {
		// A wrapper word in front of the command (sudo, time, env, xargs) is not
		// the command this guard judges - the family's ONE preamble list says
		// which words those are.
		return foreignGroundWordBase(words[head])
	}
	for _, w := range words {
		if envAssignPattern.MatchString(w) || refGuardShellCompoundKeywords[w] {
			continue
		}
		return foreignGroundWordBase(w)
	}
	return ""
}

// foreignGroundWordBase reduces a command word to its bare name: /usr/bin/ls and
// a quoted ls are the same command as ls.
//
// It is NOT refGuardShellWordBase - that one answers only for the shell
// INTERPRETERS (it returns "" for anything else by design, which made ls an
// unrecognised head and every read look like a write).
func foreignGroundWordBase(word string) string {
	word = strings.Trim(word, "\"'")
	if slash := strings.LastIndex(word, foreignGroundShellPathSep); slash >= 0 {
		word = word[slash+1:]
	}
	return word
}

// foreignGroundShellPathSep splits a command word from its directory.
const foreignGroundShellPathSep = "/"

// foreignGroundReadOnlyCommand reports whether a simple command only READS: a
// git invocation whose verb is on the family's closed read-only list, or one of
// the pure reader utilities below.
//
// The utility list is deliberately small and states only commands with NO write
// form at all. `find` is absent (it has `-delete`), `echo`/`printf` are absent
// (they write through a redirection), and a command this file has never heard of
// is NOT a reader — "unrecognised" must not read as "safe" (Rule 15).
func foreignGroundReadOnlyCommand(words []string) bool {
	if verb, _, ok := refGuardGitSubcommand(words); ok {
		return cloneGroundReadOnlyVerbs[verb]
	}
	switch foreignGroundCommandHead(words) {
	case shellChangeDirBuiltin,
		foreignGroundPushdWord,
		foreignGroundPopdWord,
		foreignGroundReadLsWord,
		foreignGroundReadCatWord,
		foreignGroundReadHeadWord,
		foreignGroundReadTailWord,
		foreignGroundReadGrepWord,
		foreignGroundReadRipgrepWord,
		foreignGroundReadWcWord,
		foreignGroundReadStatWord,
		foreignGroundReadFileWord,
		foreignGroundReadPwdWord,
		foreignGroundReadDiffWord,
		foreignGroundReadTreeWord:
		return true
	}
	return false
}

// The reader utilities, named once (Rule 1: a word that decides a branch is a
// constant, never a literal at the comparison site).
const (
	foreignGroundReadLsWord        = "ls"
	foreignGroundReadCatWord       = "cat"
	foreignGroundReadHeadWord      = "head"
	foreignGroundReadTailWord      = "tail"
	foreignGroundReadGrepWord      = "grep"
	foreignGroundReadRipgrepWord   = "rg"
	foreignGroundReadWcWord        = "wc"
	foreignGroundReadStatWord      = "stat"
	foreignGroundReadFileWord      = "file"
	foreignGroundReadPwdWord       = "pwd"
	foreignGroundReadDiffWord      = "diff"
	foreignGroundReadTreeWord      = "tree"
	foreignGroundPushdWord         = "pushd"
	foreignGroundPopdWord          = "popd"
	foreignGroundCpWord            = "cp"
	foreignGroundCopyWord          = "copy"
	foreignGroundMvWord            = "mv"
	foreignGroundMoveWord          = "move"
	foreignGroundInstallWord       = "install"
	foreignGroundRsyncWord         = "rsync"
	foreignGroundLinkWord          = "ln"
	foreignGroundScpWord           = "scp"
	foreignGroundRedirectWrite     = ">"
	foreignGroundRedirectAppend    = ">>"
	foreignGroundRedirectErrWrite  = "&>"
	foreignGroundRedirectBothWrite = "&>>"
	foreignGroundRedirectOutErr    = ">|"
	foreignGroundRedirectErrToOut  = "2>"
	foreignGroundRedirectErrApp    = "2>>"
	foreignGroundRedirectAllErr    = "3>"
	foreignGroundRedirectRead      = "<"
	foreignGroundRedirectHereIn    = "<<<"
	foreignGroundRedirectReadErr   = "0<"
	// The writer vocabulary (foreignGroundWriterWords below). Each is a command
	// whose non-flag operands are DESTINATIONS by default, so a finding about one
	// is measured rather than suspected.
	foreignGroundTouchWord    = "touch"
	foreignGroundMkdirWord    = "mkdir"
	foreignGroundRmWord       = "rm"
	foreignGroundRmdirWord    = "rmdir"
	foreignGroundTeeWord      = "tee"
	foreignGroundTruncateWord = "truncate"
	foreignGroundChmodWord    = "chmod"
	foreignGroundChownWord    = "chown"
	foreignGroundDdWord       = "dd"
	foreignGroundUnlinkWord   = "unlink"
)

// foreignGroundCopyFamily is the family whose LAST non-flag operand is the
// DESTINATION and whose earlier operands are SOURCES: copying a file OUT of
// another run's ground reads it, which this guard leaves alone.
var foreignGroundCopyFamily = map[string]bool{
	foreignGroundCpWord:      true,
	foreignGroundCopyWord:    true,
	foreignGroundMvWord:      true,
	foreignGroundMoveWord:    true,
	foreignGroundInstallWord: true,
	foreignGroundRsyncWord:   true,
	foreignGroundLinkWord:    true,
	foreignGroundScpWord:     true,
}

// foreignGroundRedirectOps are the shell's write redirections: the word after one
// of them is a WRITE destination, whatever command precedes it.
var foreignGroundRedirectOps = map[string]bool{
	foreignGroundRedirectWrite:     true,
	foreignGroundRedirectAppend:    true,
	foreignGroundRedirectErrWrite:  true,
	foreignGroundRedirectBothWrite: true,
	foreignGroundRedirectOutErr:    true,
	foreignGroundRedirectErrToOut:  true,
	foreignGroundRedirectErrApp:    true,
	foreignGroundRedirectAllErr:    true,
}

// foreignGroundWriteTargets returns the operands a command would WRITE, per the
// three shapes this guard can state without pretending to a full parser:
//
//	· a redirection's destination (`… > <path>`), anywhere in the words — and for
//	  a pure READER that is the ONLY write it can perform;
//	· git's `-C <dir>` operand when the verb is NOT a pure reader — the repo the
//	  invocation acts on (`git -C <other ground> commit`, the measured sibling of
//	  a plain `cd`);
//	· the copy family's destination (last non-flag operand), and every non-flag
//	  operand of any command this file does not know.
//
// A bare path operand (`f.txt`) resolves against the run dir, and the run-dir
// reading above already judged that directory — so the answer never depends on
// guessing whether a bare word is a file or an option.
func foreignGroundWriteTargets(words []string, head string, isReader bool) []foreignGroundTarget {
	var out []foreignGroundTarget
	// ① redirections: the word after a WRITE redirection is a destination,
	// whatever command precedes it — and that is a MEASURED reading, not a
	// suspicion. A READ redirection (`<`, `<<<`) is its opposite: the word after
	// it is a SOURCE and is skipped below.
	skip := make(map[int]bool, len(words))
	for i, w := range words {
		if i+1 >= len(words) {
			continue
		}
		if foreignGroundReadRedirectOps[strings.TrimRight(w, foreignGroundRedirectSuffixTrim)] {
			skip[i+1] = true
			continue
		}
		if !foreignGroundRedirectOps[strings.TrimRight(w, foreignGroundRedirectSuffixTrim)] {
			continue
		}
		out = append(out, foreignGroundTarget{path: foreignGroundOperand(words[i+1]), measured: true})
	}
	if isReader {
		// A pure reader writes nothing else: `cp <other>/x .` and
		// `git -C <other> log` stay allowed, which is Rule 29's read-only
		// inspection of a peer's tree.
		return out
	}
	if _, _, ok := refGuardGitSubcommand(words); ok {
		// A git invocation's write surface is the repo it acts on, which the
		// caller reads through cloneGroundGitRepoDir (`-C` before the verb).
		return out
	}
	var operands []string
	for i, w := range words {
		if i == 0 || skip[i] || strings.HasPrefix(w, foreignGroundFlagPrefix) ||
			foreignGroundRedirectOps[strings.TrimRight(w, foreignGroundRedirectSuffixTrim)] ||
			foreignGroundReadRedirectOps[strings.TrimRight(w, foreignGroundRedirectSuffixTrim)] {
			continue
		}
		operands = append(operands, foreignGroundOperand(w))
	}
	// ② a COPY has ONE destination: its last operand. The earlier ones are
	// sources, and a source inside another run's ground is a READ.
	if foreignGroundCopyFamily[head] {
		if len(operands) > 0 {
			return append(out, foreignGroundTarget{path: operands[len(operands)-1], measured: true})
		}
		return out
	}
	// ③ every operand of a command whose write surface this file KNOWS is a
	// destination it writes — measured, because the table says so.
	if foreignGroundWriterWords[head] {
		for _, operand := range operands {
			out = append(out, foreignGroundTarget{path: operand, measured: true})
		}
		return out
	}
	// ④ an UNKNOWN command word: its operands might be destinations, and this file
	// cannot say. They are kept as a CONSERVATIVE suspicion (carried with
	// measured=false) so the refusal that follows states its real reason instead
	// of asserting a write nobody observed — the measured defect of row 01a251d9.
	for _, operand := range operands {
		out = append(out, foreignGroundTarget{path: operand})
	}
	return out
}

// foreignGroundWriterWords are the command words this file KNOWS write their path
// operands: their non-flag operands are destinations, so a finding about one is a
// MEASURED finding and may be stated as a write.
//
// The list is deliberately small and names only commands whose operands are
// destinations BY DEFAULT. `git` is absent (its write surface is the repo the
// invocation acts on, read separately), `find` is absent (its operands are search
// roots and only `-delete`/`-exec` write), and a word this file has never heard of
// is absent — see ④ above.
var foreignGroundWriterWords = map[string]bool{
	foreignGroundTouchWord:    true,
	foreignGroundMkdirWord:    true,
	foreignGroundRmWord:       true,
	foreignGroundRmdirWord:    true,
	foreignGroundTeeWord:      true,
	foreignGroundTruncateWord: true,
	foreignGroundChmodWord:    true,
	foreignGroundChownWord:    true,
	foreignGroundDdWord:       true,
	foreignGroundUnlinkWord:   true,
}

// foreignGroundReadRedirectOps are the shell's READ redirections: the word after
// one of them is a source. They are named here because treating a source as a
// destination is the same class of false claim as the loop list (row 01a251d9).
var foreignGroundReadRedirectOps = map[string]bool{
	foreignGroundRedirectRead:    true,
	foreignGroundRedirectHereIn:  true,
	foreignGroundRedirectReadErr: true,
}

// foreignGroundOperand strips what a shell word carries beside its path: trailing
// separators and the quoting a caller wrote.
func foreignGroundOperand(w string) string {
	w = strings.TrimSpace(w)
	w = strings.Trim(w, `"'`)
	w = strings.TrimRight(w, foreignGroundOperandTrim)
	return w
}

// The spelling constants the operand reading needs (Rule 1).
const (
	// foreignGroundFlagPrefix is the option marker; an option is never a path.
	foreignGroundFlagPrefix = "-"
	// foreignGroundRedirectSuffixTrim strips a redirection word's fd prefix
	// (`2>`, `3>` are the same write form with a descriptor).
	foreignGroundRedirectSuffixTrim = "0123456789"
	// foreignGroundOperandTrim strips the separators a trailing path element may
	// carry (`<dir>/`, `<dir>;`).
	foreignGroundOperandTrim = ";&|/"
)
