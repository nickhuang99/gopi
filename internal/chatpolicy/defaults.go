package chatpolicy

// The built-in default rule table: what the engine answers when the project's
// GOPI.md carries no ```chat-policy fence (or when the file is absent).
//
// IT NAMES NO COMMAND, ON PURPOSE. The rule DATA here is one line —
//
//	allow *
//
// — which says "every command line runs".
//
// THIS TABLE IS THE FALLBACK INITIAL VALUE, NOT THE STARTUP PATH (measured
// 2026-12-07). The real startup path is cmd/agent/chat_policy_flag.go →
// agent.LoadChatPolicyTable → tools.SetChatPolicy, which REPLACES this table with
// whatever the project's GOPI.md/PROJECT.md parses to — and Parse always returns
// a non-nil Policy, so a file with NO ```chat-policy fence yields a non-nil EMPTY
// table and this constant is never consulted at all. What is left of it: the
// frozen holder's initial value (before any freeze) and
// ResetChatPolicyToDefaults, which exists for the tests that must prove default
// behaviour. Do not mistake a change here for a behaviour change on a machine
// whose startup path runs.
//
// THE DEFAULT WAS `prompt *` AND IS NOW `allow *` (operator ruling, 2026-12-07):
// the chat surface is the operator's PERSONAL ASSISTANT — it does what the
// operator would do by hand — so nothing in this layer asks. The old default made
// "ask me first" the shipped answer for every bash and write call on a surface
// whose own prompt told the model to deliver.
//
// WHAT MUST STILL NEVER BE ADDED HERE: a verb, or a path. The whole point of
// this package is that "which commands are dangerous" is the OPERATOR's
// sentence, written in the file the operator already writes, not a list
// compiled into the binary (the defect this replaces: a hardcoded table of
// fourteen git verbs that needed a code change and a release to revise). A
// default that named `push` would reintroduce exactly that: code standing in
// for policy.
//
// The table is DATA — text in the same syntax the fence uses — so it is parsed
// by the SAME parser as an operator's file. A default table that were built as
// Go structs could drift from the syntax; one that is text cannot.
const defaultRulesText = fenceOpenPrefix + fenceInfoWord + "\n" +
	decisionAllowWord + " " + wildcardWord + "\n" +
	fenceOpenPrefix + "\n"

// defaultRulesLabel is the SOURCE name a rule from the built-in table reports
// in its Line/Source pair. It is a name, not a path, because there is no file:
// a decision traced to "built-in" tells the operator the rule is not in their
// own file, which is the first question they ask when the engine says no.
const defaultRulesLabel = "built-in chat-policy defaults"

// Defaults returns the built-in rule table, parsed by the same parser that
// reads an operator's fence.
//
// It returns an error only if the constant above is malformed — a programming
// error, not an operator one — and the error is handed back rather than
// panicked so a caller can print it and continue with no rules at all (an
// engine that refuses to start because its own default table is broken hides
// the operator's real work behind a bug they did not cause).
func Defaults() (*Policy, error) {
	return Parse(defaultRulesLabel, defaultRulesText)
}

// DefaultRulesText is the built-in table's TEXT, exactly as parsed. It is
// exported so the startup banner and the documentation can print the same
// bytes the engine reads (Rule 2: one definition, rendered, never re-typed).
func DefaultRulesText() string {
	return defaultRulesText
}
