package tools

// chat_policy_gate.go — the CHAT WRITE BOUNDARY's DECISION half: the frozen
// (policy, posture) pair this process judges bash commands by, and the three-way
// mapping from chatpolicy.Decision to what a tool call actually gets back.
//
// WHAT THIS REPLACES, AND WHY IT HAD TO GO. Until this file existed the guard
// decided by READING git's grammar: a hardcoded table of fourteen git
// subcommands, a partly-allowed pair judged by pathspec predicates, a read-only
// sub-table, and — the growth that made the shape untenable — a rule
// that refused every line whose references it could not resolve (`ssh -o …`,
// `$FILES`, `~`, a glob, a redirection): "unreadable, therefore refused". Every
// one of those was the OPERATOR's judgement compiled into the binary, so
// "may this chat push?" was a code change and a release, and a shape the reader
// had never been taught failed closed even when the operator would have said yes.
//
// The judgement now comes from the operator's own rule table
// (internal/chatpolicy: a ```chat-policy fence in the project's GOPI.md) and, for
// a line the table has no opinion about, from the STARTUP POSTURE (--policy /
// GOPI_CHAT_POLICY / settings.json "chat_policy", resolved once by
// internal/agent and frozen into this package at process start).
//
// THE SPLIT OF WORK, stated so nobody re-grows a rule here:
//
//	internal/chatpolicy  : fence text -> Policy; words -> Match (pure, no I/O)
//	this package         : the ONE tokenizer + clause splitter, and the mapping
//	                       below from a Decision to the text a tool call returns
//	internal/agent       : the CHANNELS, resolved once, frozen through
//	                       SetChatPolicy
//
// NOTHING IN THIS FILE NAMES A COMMAND. The absence is the point: the only
// vocabulary here is the three decisions. A verb word appearing in the prose
// below is an EXAMPLE of what a rule might say — never a comparison, never a
// special case (Rule 6 of this subtask's brief: no verb-shaped judgement may
// remain, and prose may only illustrate).

import (
	"sync"

	"github.com/nickhuang99/gopi/internal/chatpolicy"
)

// chatWriteApprovalPrefix opens the text a PROMPT decision returns.
//
// THE PROMPT SEMANTICS, FIXED HERE IN CODE SO THEY CANNOT DRIFT:
//
//	A PROMPT DECISION IS NOT AN ALLOW AND NOT A REFUSAL. The dispatch can only
//	return text in place of a tool call's result, so "prompt" must mean exactly
//	this: the command WAS NOT RUN, the operator is the only one who can authorize
//	it, and the MODEL's move is to ask its human in conversation and wait for a
//	yes before calling bash again. It is deliberately not a refusal: a refusal
//	tells the model the action is wrong (and here it may be perfectly right), so
//	collapsing prompt into forbidden would teach the model to stop asking. And
//	it is emphatically not an allow: the command did not run.
//
//	THE ANSWER USED TO HAVE A ROUTE — the operator's own next message, read by an
//	approval-phrase predicate in internal/tools/chat_approval_authorization.go. THAT
//	CHANNEL IS RETIRED AND ITS FILE DELETED (operator ruling 2026-12-07, task
//	01a24f56): a `prompt` decision now runs the call, so there is no question left to
//	answer and no predicate to read the answer with. What remains is the prefix below,
//	which the tests and one prompt paragraph still key on.
//
// The prefix is a named constant because it is the ONE string a caller (and the
// tests) can key on to tell an approval request from a refusal — the two must be
// distinguishable without parsing prose.
const chatWriteApprovalPrefix = "[NEEDS OPERATOR APPROVAL — command NOT run]"

// ChatWriteApprovalPrefix is that prefix, EXPORTED for readers OUTSIDE this
// package: a dispatch-level test (internal/agent) and any surface that must tell
// the three answers apart keys on the same string. It is an alias, not a second
// literal (Rule 13/14) — changing the wording moves both readers.
const ChatWriteApprovalPrefix = chatWriteApprovalPrefix

// THE REFUSAL RENDERERS ARE GONE (operator ruling 2026-12-07, task 01a24f56).
//
// This file used to hold the whole rendering half of the boundary: two markers
// ("Refused by the CHAT COMMAND BOUNDARY" / "… WRITE BOUNDARY"), the
// forbidden-decision texts for the bash and write arms, the per-clause accounting
// of a chain, the missing-rule hint, the read-tools route and the approval board
// a `prompt` decision handed back. Every one of them produced an ANSWER, and the
// ruling removed the answering: a call runs, so there is no refusal to word and
// nothing for a reader to weigh.
//
// WHAT SURVIVES IN THIS FILE IS THE DECISION, NOT ITS WORDING: the frozen
// policy+posture pair, the setters the startup resolver calls, and
// `chatBashPolicyMatch` — the ONE matcher both arms read. Keeping the match and
// dropping the text is the honest shape: `ChatPolicyMatch` still reports WHICH
// rule a line meets, which is knowledge a report can carry, while no verdict
// stops anything (internal/tools/chat_write_guard.go states the mapping).
//
// Rule 43 applied: each deleted symbol was checked for readers outside this file
// and had none — the guard's two `chatBashWriteRefusalMatch` /
// `chatWritePathRefusalMatch` funcs answer "" unconditionally now, so the
// renderers they used to call had no remaining caller and keeping them would
// have been a gate parked behind a flag that can be flipped back.

// THE APPROVAL CHANNEL IS GONE TOO, FILE AND ALL (same ruling, and the same
// commit as the paragraph above). `internal/tools/chat_approval_authorization.go`
// and its test are DELETED: the affirmative-phrase predicate, its phrase table and
// the negation veto machinery it carried existed for exactly one job — to answer a
// `prompt` decision out of the operator's own turn. The ruling removed the question,
// so a reader with no question is a reader with no job; keeping it would have been
// a consent oracle nothing consults.
//
// WHAT WAS CARRIED OUT RATHER THAN DELETED, by Rule 43's census: nothing. Every
// symbol in that file was referenced only by itself or its own test —
// `chatCleanupNegations`, the one name the file merely READ, is DEFINED in
// chat_cleanup_authorization.go:67 and still read at :85, so nothing moved.
//
// WHAT ITS DELETION TOOK WITH IT, and what replaced it: the positive control for
// ref moves (`chat_ref_move_class_test.go`'s arm) read that predicate only to
// prove its FIXTURE SENTENCE was recognised before asking the real question. The
// fixture arm is gone; the live assertion it guarded — a ref move is CLASSIFIED as
// one and ADMITTED by the operator's own turn — is kept, because deleting it would
// let a future fix "pass" by refusing ref moves forever, which is a different bug.
// The turn-shape sweep that arm carried (approval / refusal / empty all leaving the
// call ungated) moved to
// `chat_cleanup_authorization_test.go`'s
// `TestChatBashWriteRefusalRunsTheCleanupFacesDestructiveHalf`, which walks the two
// live arms that still take a turn.

// --- the frozen holder ------------------------------------------------------

// chatPolicyFrozen is the PROCESS-WIDE frozen pair. A pointer under a mutex rather
// than two globals because the two values are ONE state: a policy read beside a
// posture from a different write is a decision nobody declared.
//
// FREEZE, NOT CONFIGURATION: SetChatPolicy is called ONCE by the face that
// resolved the channels (cmd/agent, at startup, and by the chat entry points that
// own the run). Nothing inside a session is expected to revise it; a running
// process that could widen its own boundary is a boundary the operator cannot
// reason about.
var chatPolicyFrozen = struct {
	mu   sync.RWMutex
	pol  *chatpolicy.Policy
	post chatpolicy.Posture
}{pol: defaultChatPolicy(), post: chatpolicy.NewPosture(chatpolicy.DecisionPrompt, chatPolicyDefaultSource)}

// chatPolicyDefaultSource names the channel when nothing declared a posture: the
// shipped default (on-request), the same word internal/agent's resolver prints.
const chatPolicyDefaultSource = "default"

// defaultChatPolicy parses the built-in table. A parse failure of a constant
// embedded in the binary is a programming error; the guard must not then judge by
// a half-read table, so it falls back to NO rules — which makes every command the
// POSTURE's question, the safe reading.
func defaultChatPolicy() *chatpolicy.Policy {
	pol, err := chatpolicy.Defaults()
	if err != nil {
		return &chatpolicy.Policy{Source: "built-in chat-policy defaults (unparseable)"}
	}
	return pol
}

// SetChatPolicy freezes the resolved rule table and posture for this process. A
// nil policy is the project having no rules; it is replaced by the built-in
// default table so the judgement never runs against nil (which would silently turn
// every command into the posture's question with no trace of why).
func SetChatPolicy(pol *chatpolicy.Policy, posture chatpolicy.Posture) {
	if pol == nil {
		pol = defaultChatPolicy()
	}
	chatPolicyFrozen.mu.Lock()
	chatPolicyFrozen.pol = pol
	chatPolicyFrozen.post = posture
	chatPolicyFrozen.mu.Unlock()
}

// chatOpCategoryFrozen holds the frozen CATEGORY table — the ```chat-op-category
// fence of the same GOPI.md — beside the pair above and under its OWN lock, so a
// caller can read one without the other (the same-origin test does) and so the
// category freeze can never be silently skipped by a caller that only meant to set
// the policy.
//
// IT IS A SEPARATE HOLDER FROM chatPolicyFrozen ON PURPOSE: the two tables answer
// two different questions ("may this line run?" vs "what is this action?"), and a
// single holder would invite a reader to treat one as the other — the exact
// conflation internal/chatpolicy/category.go exists to prevent.
var chatOpCategoryFrozen = struct {
	mu  sync.RWMutex
	tab *chatpolicy.CategoryTable
}{}

// SetChatOpCategories freezes the resolved category table for this process. Nil
// restores the built-in defaults (see defaultChatOpCategories): the criterion never
// runs against "no categories", because "nothing is a repository write" is a
// WIDENING the operator did not declare.
func SetChatOpCategories(tab *chatpolicy.CategoryTable) {
	if tab == nil {
		tab = defaultChatOpCategories()
	}
	chatOpCategoryFrozen.mu.Lock()
	chatOpCategoryFrozen.tab = tab
	chatOpCategoryFrozen.mu.Unlock()
}

// ChatOpCategoryFrozen returns the frozen category table (read-only).
func ChatOpCategoryFrozen() *chatpolicy.CategoryTable {
	chatOpCategoryFrozen.mu.RLock()
	defer chatOpCategoryFrozen.mu.RUnlock()
	return chatOpCategoryFrozen.tab
}

// ResetChatOpCategoriesToDefaults restores the shipped category table. Like
// ResetChatPolicyToDefaults it exists for the tests that must prove the DEFAULT
// behaviour, not as a runtime knob.
func ResetChatOpCategoriesToDefaults() { SetChatOpCategories(nil) }

// ChatPolicyFrozen returns the frozen pair (read-only; the values are immutable
// once published).
func ChatPolicyFrozen() (*chatpolicy.Policy, chatpolicy.Posture) {
	chatPolicyFrozen.mu.RLock()
	defer chatPolicyFrozen.mu.RUnlock()
	return chatPolicyFrozen.pol, chatPolicyFrozen.post
}

// ResetChatPolicyToDefaults restores the shipped pair. It exists for the tests
// that must prove the DEFAULT behaviour (on-request) and for a process that never
// resolved any channel — not as a runtime knob.
func ResetChatPolicyToDefaults() {
	SetChatPolicy(defaultChatPolicy(), chatpolicy.NewPosture(chatpolicy.DecisionPrompt, chatPolicyDefaultSource))
}

// --- the decision -----------------------------------------------------------

// chatBashPolicyMatch decides a WHOLE command line: tokenize (the ONE tokenizer),
// split into clauses, resolve each, and take the MOST RESTRICTIVE answer.
//
// THE COMPOSITION RULE is chatpolicy's own (forbidden > prompt > allow), applied
// here over the clauses the tokenizer produced — `git status; rm -rf build` must
// not be judged by the clause written first. The first clause carrying the winning
// decision names it, so the text the model reads points at the sharpest evidence.
func chatBashPolicyMatch(command string) chatpolicy.Match {
	clauses := chatShellClauses(chatShellTokens(command))
	if len(clauses) == 0 {
		// A blank command line carries no judgement: the tool itself refuses an
		// empty command, and inventing an answer here would make the boundary
		// claim an opinion about nothing.
		return chatpolicy.Match{}
	}
	pol, posture := ChatPolicyFrozen()
	best := chatpolicy.Match{}
	seen := false
	for _, clause := range clauses {
		m := posture.Resolve(pol, clause)
		if !seen || m.Decision > best.Decision {
			best = m
			seen = true
		}
	}
	return best
}
