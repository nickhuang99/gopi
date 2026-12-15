package tools

// chat_operator_presence.go — WHO is on the other end of a `prompt` decision.
//
// THE GATE THIS FILE SERVED IS RETIRED (operator ruling 2026-12-07, task
// 01a24f56: "chat 实际上就是 personal assistant … 不应该有任何的限制"), and the
// only thing kept is the FACT it published.
//
// WHAT IT USED TO DO. A `prompt` decision's text ended "ask the operator in the
// conversation and wait for their answer", which on a run that declared NO
// OPERATOR (`gopi chat --once`, agent.Agent.Unattended) was unsatisfiable: nobody
// would answer, so the model either waited for a turn that never came or spent
// its turns re-spelling a call that met the same rule (measured 2026-10-22). Two
// answers were built for it — an exemption for the run's own session directory,
// and an unattended variant of the asking sentence. NEITHER CAN BE REACHED NOW:
// there is no `prompt` verdict left to word, because no verdict stops a call
// (internal/tools/chat_write_guard.go), so both were deleted rather than parked.
//
// WHY THE FLAG SURVIVES ANYWAY. "Is a human reading this run?" is a property of
// the run, not of a gate: `cmd/agent/cli_chat.go` reads it from the run's own
// contract (`--once` declares it) and publishes it here, exactly as the agent
// publishes the carrier and the turn's own text. A fact that no gate consumes is
// still a fact worth publishing CORRECTLY, and deleting the setter would move the
// knowledge of the contract into nothing at all.
//
// WHY PRESENCE IS IN-PROCESS STATE AND NOT AN ENV VAR (Rule 35): the fact is
// already known in-process, so a second channel would be a persistent artifact
// invented to carry a value the process already holds — and an ambient one at
// that, which a child could inherit after the run it described had ended. The
// zero value is the ATTENDED reading: a process that never declares the absence
// has an operator, which is what every surface did before this file existed.

import (
	"sync"
)

// chatOperatorAbsent is the process-wide PRESENCE flag. It is a value under a
// mutex rather than a plain bool so a test that flips it and a tool call that
// reads it cannot race; the DEFAULT is false (a human is there), so the
// unattended answer can only be reached by a caller that declared it.
var chatOperatorAbsent struct {
	mu     sync.RWMutex
	absent bool
}

// SetChatOperatorAbsent declares whether THIS process's chat run has an operator
// on the other end. It is called by cmd/agent from the run's own contract (the
// `--once` face sets agent.Agent.Unattended; cli_chat.go publishes the same fact
// here) and by tests. Passing false restores the attended default, which is also
// the zero value — there is no third state and nothing to leave enabled.
func SetChatOperatorAbsent(absent bool) {
	chatOperatorAbsent.mu.Lock()
	defer chatOperatorAbsent.mu.Unlock()
	chatOperatorAbsent.absent = absent
}

// ChatOperatorAbsent reports whether a `prompt` decision on this run has NOBODY
// to answer it. False means an attended console: the approval channel is the
// operator's own next message, and the approval text says so.
func ChatOperatorAbsent() bool {
	chatOperatorAbsent.mu.RLock()
	defer chatOperatorAbsent.mu.RUnlock()
	return chatOperatorAbsent.absent
}

// chatWriteTargetIsOwnSessionArtifact reports whether path lies inside THIS
// process's own session directory — the one `[CURRENT SESSION]` names and Rule 37
// puts a chat's artifacts in. It is the exemption's ONLY predicate, and it is
// deliberately narrow:
//
//   - The directory comes from signalrec.SessionDir(), the SAME resolver that
//     records the run's own handoff and that the prompt's [CURRENT SESSION] block
//     is built from — so the guard and the sentence the model reads cannot
//     disagree about where its directory is (Rule 2: one reader).
//   - An empty resolver answer is NOT a wildcard: with no session directory of
//     its own this process exempts nothing (the defect a "path under X" test
//     usually ships — an unset root matching every path).
//   - Containment is measured with pathWithin (cleaned segments and stat
//     identity), never a string prefix: a sibling directory whose name merely
//     starts with the session directory's name is not inside it.
//
// The caller applies it ONLY on the prompt branch: a `forbidden` rule still
// forbids the directory, and the allow branch never needed the exemption.
