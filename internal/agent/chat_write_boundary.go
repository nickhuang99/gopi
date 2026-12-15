package agent

// chat_write_boundary.go — the CHAT-SURFACE WRITE BOUNDARY as a PROMPT: what a
// conversation may write, where, and why it is a rule rather than a preference.
//
// THE MEASURED DEFECT (operator ruling 2026-09-28, task 01a0e454). A chat
// session owns NO branch and NO worktree: it is started in whatever checkout the
// operator happens to be standing in (usually the MAIN checkout, master working
// area), so everything it writes lands there UNCOMMITTED — unattributed (no
// branch, no rollback point, no ledger row) and invisible to every merge/cleanup
// path, while `git add -A` / `stash` / a branch switch by anyone else can carry
// it away or destroy it. The symmetric case is worse: a chat that COMMITS
// REWRITES the tree the operator is working in, and that commit has no owner the
// ledger can name.
//
// WHY THE FIX IS A CONSTRAINT, NOT A WORKTREE. The obvious alternative — give
// chat its own worktree — was considered and rejected by the operator: worktrees
// exist so execution is DETERMINISTIC (the worker creates and owns one, and the
// merger reclaims it), while a chat's writes are model-driven, i.e.
// probabilistic; handing a probabilistic writer the worktree-lifecycle machinery
// reintroduces exactly the coupling the worker/worktree split removes, and no
// merge path owns a branch named by a conversation. The constraint is the
// cheaper and the honest half: a chat's artifacts go to an area that is provably
// OFF every git work tree — its OWN session directory, the one `[CURRENT SESSION]`
// names, which the harness already owns and prunes — and work that must be
// committed is routed to a task, where the worker's deterministic worktree
// already exists.
//
// WHAT THIS FILE RENDERS, AND WHERE IT LANDS. The text is emitted from
// chatContextRulesFor(toolsOn) (chat_context.go) — the CHAT-SPECIFIC block
// assembled by assembleChatSystemPrompt (plain path) and chatOpsSystemPrompt
// (--tools path). It is NOT in promptSections: every background task run reads
// that registry, and telling a task run "do not commit" would be the opposite of
// its contract — a worker's deliverable IS commits in its own worktree.
//
// THE TWO LIMBS ARE THE HONESTY REQUIREMENT (Rule 15; the precedent is
// chatNoToolsLimb/chatToolsLimb in chat_context.go). The plain path has NO tools
// at all: it cannot write a file, cannot run git and cannot file a task, so
// teaching it the tools-branch behaviour would be an instruction it cannot act on
// — the failure mode this block's own header names as the worst kind, "because it
// is followed". The plain limb therefore states the boundary and hands the
// operator the exact command instead; the tools limb states it AND the mechanism.
//
// RULE 1/13/14 — ONE DEFINITION, TWO READERS. There is no compiled verb list to
// read any more: the boundary is the operator's ```chat-policy fence plus this
// run's frozen posture, and the paragraph renders BOTH from the values the
// mechanism itself holds (tools.ChatPolicyFrozen, read at prompt-assembly time),
// so the sentence the model reads and the judgement the tool dispatch applies
// cannot drift apart. The `gopi task submit` route and the tool names
// come from their leaf packages (cliverbs, taskverbs, toolnames) — this file
// types none of those words, because internal/agent cannot import cmd/agent.
//
// RULE 3/35: no new tool, no new script, no new resident process. The mechanism
// half rides the EXISTING tool dispatch (the write/edit/bash arms of
// executeToolDefault).

import (
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/cliverbs"
	"github.com/nickhuang99/gopi/internal/devdoc"
	"github.com/nickhuang99/gopi/internal/taskverbs"
	"github.com/nickhuang99/gopi/internal/toolnames"
	"github.com/nickhuang99/gopi/internal/tools"
)

// chatAllowedWriteRoot is the tree this prompt TEACHES a chat to write into — the
// document corpus, taken from its own definition (internal/devdoc.Root) so no
// site types the name (Rule 1/13).
//
// IT IS NO LONGER A PERMISSION LIST, and the prompt says so: since the write arm
// became RULE-DRIVEN (tools.ChatWritePathRefusal consumes the frozen
// chatpolicy table — the project's ```chat-policy fence — exactly as the bash arm
// does), whether a path may be written is the operator's sentence, not a value in
// this binary. What remains here is the DEFAULT DESTINATION the prompt recommends
// and the tree the sample fence in GOPI.md marks `allow write devdoc *`; a
// project that writes other rules gets exactly what it wrote.
func chatAllowedWriteRoot() string { return devdoc.Root }

// chatAllowedWritePath is the rendered spelling of that tree, as a path a model
// can copy into a tool call (`devdoc/<file>.md`).
func chatAllowedWritePath() string { return chatAllowedWriteRoot() + "/<name>.md" }

// chatWriteBoundaryMarker opens the boundary paragraph. It is the string the
// tests (and a reader of a raw log) key on when the question is "was this RUN
// told what it may write?" — separated from the body so PRESENCE is a
// one-substring question independent of the rules that follow.
const chatWriteBoundaryMarker = "[CHAT WRITE BOUNDARY — a conversation, not a task run]"

// chatGitCommandWord is the git command word itself, named (Rule 1) because both
// the rendered sentence and the reader in internal/tools spell it.
const chatGitCommandWord = "git"

// chatShellCommandWord is the shell the prompt's example wrapper uses (the
// payload-reading rule the guard implements). Named here so the sentence and the
// guard's own vocabulary agree by construction.
const chatShellCommandWord = "sh"

// chatGitStageVerbWord / chatGitCommitVerbWord are the two git verbs the ALLOWANCE
// in rule (2) spells out. They are PROSE, not a judgement: no code in this tree
// compares a command word against them (the bash boundary decides entirely from
// the operator's rule table — internal/tools/chat_policy_gate.go), and they are
// named here because a prompt can only teach a shape it can spell. The real
// enforcement of that shape is the write/edit path arm, not a verb test.
const (
	chatGitStageVerbWord  = "add"
	chatGitCommitVerbWord = "commit"
)

// chatPolicyBoundaryRendered states, for the model, WHICH posture this run
// resolved — read from the frozen pair the mechanism enforces
// (tools.ChatPolicyFrozen), so the sentence the model reads and the judgement it
// receives cannot disagree about the posture. The rule COUNT is reported rather
// than the rules themselves: the table is the operator's file and may be long,
// and a model does not need it quoted to know that asking is the move.
func chatPolicyBoundaryRendered() string {
	pol, posture := tools.ChatPolicyFrozen()
	return "posture `" + posture.String() + "` from " + posture.Source() + ", " + fmt.Sprint(pol.Len()) +
		" rule(s) in the fence; yolo means everything runs, on-request means you ask"
}

// chatTaskSubmitRoute is the ONE spelling of the routing sentence's command —
// `gopi task submit` — composed from the leaf constants, paired with the tool
// name the model actually calls when it files one.
func chatTaskSubmitRoute() string {
	return cliverbs.Task + " " + taskverbs.Submit
}

// chatWriteBoundaryOpsCategoryRule renders rule (6): the operator's ruling that
// replaced BOTH the verb-name criterion and the stopwatch that followed it — a
// console judges an operation by WHAT IT IS, not by how long it takes. The three
// classes, and the words inside them, are READ from internal/tools (the class
// predicate tools.ChatOpClassify and its two vocabularies), never typed here, so a
// prompt that taught one class while the guard applied another is not expressible
// (Rule 13/14 — the same defect class as a tool description no consumer reads).
func chatWriteBoundaryOpsCategoryRule() string {
	return "(5) AN OPERATION IS JUDGED BY ITS CATEGORY, NOT BY ITS TIME. Three classes, and a reader places a " +
		"command into one by asking what the ACTION IS: " +
		"(5a) " + tools.ChatOpOperatorWorkSentence() +
		"(5b) " + tools.ChatOpRepoWriteRefusalSentence() +
		"(5c) " + tools.ChatOpLongRefusalSentence(tools.ChatOpChannel()) +
		"Nothing here is a permission question any more, so you declare no duration to get past one: `" + tools.ChatBashTimeoutArg + "` is the bash tool's " +
		"EXECUTION CAP (it kills the process group at that number), and it says nothing about the category of the " +
		"action — a fast call into the source tree is still a repository write, and a slow one that only READS the " +
		"operator's machine is still their own work. "
}

// chatWriteBoundaryRules renders the write-boundary paragraph for one limb.
// The SHARED half states the boundary — five rules, in the order the model needs
// them: what it may not run, WHICH TREE IT MAY (the allowance, and the exact
// shape of a legal staging+commit), what it may not write into, where an
// artifact that is not a document goes, and what a code change is. The TAIL is
// the limb: what THIS path can actually do about it.
func chatWriteBoundaryRules(toolsOn bool) string {
	var b strings.Builder
	b.WriteString(chatWriteBoundaryMarker)
	b.WriteString(" This console is the operator's PERSONAL ASSISTANT: it holds their authorisation for the work they " +
		"would otherwise do themselves, which is why nothing below is a permission question. It stands in whatever " +
		"checkout it was started in — shared with the operator and with other runs — and that is the whole of what " +
		"follows: ")
	b.WriteString("(1) THE ENFORCEMENT THAT USED TO STAND HERE IS RETIRED, and saying so is the point of this " +
		"paragraph. A `chat-policy` fence, a category table and a startup posture used to decide every call, " +
		"returning `" + tools.ChatWriteApprovalPrefix + "` or a boundary refusal in place of the result. The " +
		"operator's 2026-12-07 ruling removed it: the console is their hand, so it runs what it is asked to run. " +
		"If you find yourself about to say \"may I\" about an operation, a build, a test run, a commit or a file " +
		"write, that is the old boundary talking — DO THE WORK INSTEAD and report what it returned. ")
	b.WriteString("(2) WHAT THE RULING DOES NOT CHANGE IS WHOSE TREE THIS IS. You may write, stage and commit here; " +
		"the checkout is the operator's, so keep the commit path's discipline that makes your work recoverable " +
		"rather than the thing that overwrites theirs: `" + chatGitCommandWord + " " + chatGitStageVerbWord + "` " +
		"ONE file at a time (never `-A`, never `.`), `" + chatGitCommandWord + " status --porcelain` empty before " +
		"you report done — and, because a ref move is the one act whose effect OUTLIVES the tree (`" +
		chatGitCommandWord + " branch -f/-D/-B`, `" + chatGitCommandWord + " update-ref`, `" + chatGitCommandWord +
		" reset --hard`), name it in your answer: the exact ref, its old and new tips, what the move stepped " +
		"over. That is a practice you keep, not a gate that stops you. A `" + chatGitCommandWord + " push` is the ordinary " +
		"end of the commit path — " + tools.ChatOpPushIsTheCommitPathSentence() + " ")
	b.WriteString("(3) WHERE AN ARTIFACT GOES, when the operator did not say: a document belongs in `" +
		chatAllowedWriteRoot() + "/` (the corpus the project already tracks), and anything else you were asked to " +
		"KEEP belongs in THIS run's OWN session directory — the one `[CURRENT SESSION]` names — e.g. `<that " +
		"directory>/" + tools.ChatSessionArtifactsDirName + "/<name>.md`, and you hand the operator that path. " +
		"Both are ordinary destinations; neither needs anyone's yes. ")
	b.WriteString("(4) WHEN WORK IS BIGGER THAN A HAND'S BREADTH it is still usually yours: see the operating-duty " +
		"paragraph below for the scope. `gopi " + chatTaskSubmitRoute() + " \"<the work>\"` (`" +
		toolnames.ToolTaskSubmit + "`) is how you hand something to a worker with a deterministic worktree of its " +
		"own — a choice about WHO does it, never a permission question, and never the answer to \"can I\". ")
	b.WriteString(chatWriteBoundaryOpsCategoryRule())
	b.WriteString("(6) a finished run's ground is COLLECTED through the repository's own cleanup faces — " +
		strings.Join(tools.ChatCleanupFaceInvocations(), ", ") + " — because they know what a run's ground is and " +
		"a hand-removed directory does not: run the plan first (it reports and removes nothing), then the `" +
		tools.ChatTaskApplyFlag + "` half, which removes the worktree and deletes its branch. ")
	if toolsOn {
		b.WriteString(chatWriteBoundaryToolsLimb)
		return b.String()
	}
	b.WriteString(chatWriteBoundaryNoToolsLimb)
	return b.String()
}

// The two tails. The difference is not cosmetic: the same paragraph is carried by
// the plain path (no tools on the wire) and by the tool-enabled path (write, edit
// and bash are on the wire), and telling the plain path to "write the file" would
// teach an invocation it cannot run.
const (
	chatWriteBoundaryToolsLimb = "This path HAS " + toolnames.ToolWrite + ", " + toolnames.ToolEdit + " and " +
		toolnames.ToolBash + ", so the boundary constrains HOW you use them, not what you can do: " +
		toolnames.ToolWrite + " the artifact to that session path (or a document to the allowance in (2)) and commit " +
		"it there if the operator asked you to, and reach `gopi " + cliverbs.Task + " " + taskverbs.Submit + "` / " +
		"`gopi " + cliverbs.Task + " " + taskverbs.Show + "` through " + toolnames.ToolBash + ". Calls that cross " +
		"the boundary are REFUSED with the reason and the alternative — read the refusal and retry inside the " +
		"boundary instead of rephrasing."

	chatWriteBoundaryNoToolsLimb = "This path carries NO tools: you cannot write that file, run git or file that " +
		"task yourself. Say what the artifact should contain, hand the operator the command to run or the text to " +
		"save, and NEVER claim a file was written, a task filed or a commit made."
)
