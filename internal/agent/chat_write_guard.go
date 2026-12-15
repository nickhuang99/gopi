package agent

// chat_write_guard.go — the CHAT TURN'S PUBLISH HELPERS, and the record of the
// boundary that used to live here.
//
// THE BOUNDARY IS RETIRED (operator ruling 2026-12-07, task 01a24f56: "chat
// 实际上就是 personal assistant … 不应该有任何的限制"). This file used to hold
// `chatToolWriteGuard` — the mechanism half of the chat write boundary, called
// from Agent.executeToolDefault, which judged every chat tool call against the
// operator's ```chat-policy fence and turned a `prompt` verdict into
// `[NEEDS OPERATOR APPROVAL — command NOT run]`. Its call site is gone
// (loop.go), and with the call site gone the guard, its tool registry, its
// fail-closed default and its rendering all had no reader, so they were deleted
// rather than parked behind a flag (Rule 43: a disabled gate can be re-enabled by
// a settings file; a deleted one cannot be reached at all).
//
// WHAT SURVIVES IS NOT A GUARD. `publishChatCarrier` / `publishChatTurn` are the
// turn's OWN facts — which face is answering, and what the operator said this
// turn — published for the duration of a turn and restored on exit. The boundary
// read them; the prompt writer and the panic-free restore discipline still need
// them, and a value nobody gates anything on is still a fact worth publishing
// correctly (an empty restore value is the console's own behaviour, which is the
// safe direction for a turn nobody declared).
//
// THE WORKER PATH WAS NEVER HERE. The hook fired only while a.ChatMode was set,
// which Agent.Chat and Agent.ChatOps set for the duration of a chat turn and no
// task run ever sets — so a dispatched row's `git add`/`commit`/`push` in its own
// worktree (its deliverable) is untouched by this retirement, by construction and
// not by a second predicate.

// publishChatCarrier publishes the FACE this turn is answered on and returns its
// restore — the same pair shape publishChatTurn uses, so a carrier can never be
// left set for a later turn (an empty restore value is the console's own
// behaviour, which is the safe direction for a turn nobody declared).
func (a *Agent) publishChatCarrier(carrier string) func() {
	previous := a.ChatCarrier
	a.ChatCarrier = carrier
	return func() { a.ChatCarrier = previous }
}

func (a *Agent) publishChatTurn(userInput string) func() {
	previous := a.chatTurnInput
	a.chatTurnInput = userInput
	return func() { a.chatTurnInput = previous }
}
