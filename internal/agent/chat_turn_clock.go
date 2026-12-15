package agent

import "github.com/nickhuang99/gopi/internal/sessionevent"

// chat_turn_clock.go — the CHAT prompt's sentence about the PER-REQUEST time
// stamp, and the block it rides in.
//
// WHY IT IS A CHAT-ONLY BLOCK (Rule: do not pollute the task prompt). The task
// loop already re-reads the tick every round because every tool result carries
// it (withTick), and it carries its own planning ceiling in clockRule(). A chat
// turn is the ONE surface where a request can arrive with no tool call at all —
// so the stamp's meaning has to be taught where the stamp is actually the only
// time signal, and NOWHERE ELSE: a task run told "each request carries your tick
// and the gap since your last one" would be reading a second, differently
// spelled version of a rule it already has.
//
// It rides on BOTH chat paths (chatOpsSystemPrompt and
// assembleChatSystemPrompt), because both carry the chat-context block and both
// receive the stamp. It is not parameterised by tools: the stamp arrives whether
// tools are on the wire or not, so the sentence is true of both limbs verbatim.

const (
	// chatTurnClockMarker opens the block and is the string a test keys on. The
	// marker is separated from the body so "is the block present at all" is a
	// one-substring question.
	chatTurnClockMarker = "[CHAT CLOCK — every request carries the current tick]"

	// chatTurnClockHeartbeatLabel is how the block NAMES a body-less request. It
	// is a named constant because the sentence below and the test that pins it
	// must agree on the wording: a test matching a re-worded phrase would pass
	// against text nothing paints any more (Rule 1/13).
	chatTurnClockHeartbeatLabel = "harness heartbeat"

	// chatTurnClockHeartbeatScopeLabel is the SCOPE the heartbeat reading is
	// measured over, and it is the whole point of this sentence's second
	// revision (2026-12-13, the measured misjudgement below).
	//
	// THE MEASURED DEFECT IT REPAIRS. The block used to say "a request that
	// carries NOTHING BUT this stamp … is a harness heartbeat", full stop, and
	// the model applied that judgement to the LAST BLOCK instead of to the
	// request. Session 84e3daea turn 212 is the field case: a real long message
	// from the host (`gopi notify --session … --message …`) arrived, and the
	// stamp rode it as its own trailing `[system] ` message — so the model read
	// a body-less tail, called the whole request a heartbeat, and stayed silent
	// on a message its operator had written. Both halves are why the scope has
	// to be stated: the stamp is appending a SEPARATE message after the content,
	// and the content itself is `[system] `-prefixed too (see
	// chatTurnClockInboundNoticeLabel), so "harness prefix, no operator words in
	// the tail" described BOTH shapes at once.
	chatTurnClockHeartbeatScopeLabel = "the WHOLE request, not its last block"

	// chatTurnClockPrefetchBetweenLabel names the THIRD trap the field request
	// had, and it is the one that makes the misjudgement look airtight: the stamp
	// is the LAST message of the request, but the message it belongs to is not
	// the second-to-last — the turn's own prefetched `memory(action=search)` pair
	// (assistant tool_use + its tool_result, seeded by seedPrefetchedRetrieval)
	// sits between them. Measured on session 84e3daea request 4977 (turn 212):
	// msg[408] the inbound text, msg[409] the seeded call, msg[410] the seeded
	// result AND the stamp in one user message. A model reading "what is just
	// above the stamp" therefore finds MACHINERY, and "no operator text" is true
	// of that neighbourhood while being false of the request.
	chatTurnClockPrefetchBetweenLabel = "a prefetched retrieval pair"

	// chatTurnClockStampLineLabel is how the block states the stamp's own wire
	// shape: a LINE, appended as its own trailing message. Named (Rule 1/13)
	// because the prompt, the regression test and clock.go's Render must agree
	// that the stamp is a line and never a request body.
	chatTurnClockStampLineLabel = "one `[system] ` line appended as its own trailing message"

	// chatTurnClockMachineryScopeLabel CLOSES the escape hatch the previous
	// revision left open, and it came from the live session itself rather than
	// from reading the prose.
	//
	// THE MEASURED RESIDUAL. One round after the scope sentence landed, session
	// 84e3daea was asked (through `gopi notify`) what the NEW text would do with
	// the turn-212 request, and which of its own sentences could still be read
	// the wrong way. Its answer, verbatim
	// (ev/notify-reply-round3-verbatim.txt): "what sits directly above it may
	// well be machinery … 我上次把正文归为'上一条消息已处理'时，正可以拿这句当借口：把
	// PM 正文当成'stamp 上方 machinery 的一部分/旧上下文'". The scope sentence told it to
	// look through the whole request, but the machinery sentence still licensed
	// dismissing a REAL message as machinery — and dismissing it as "old" is
	// precisely the mechanism turn 212 failed by (it SAW the 1778-character
	// message and filed it as the previous turn's).
	//
	// So the word is DEFINED, with its exclusions stated, instead of left as a
	// noun the reader fills in. Named (Rule 1/13) so the block, the test and this
	// comment cannot drift apart.
	chatTurnClockMachineryScopeLabel = "a tool call or its result, a retrieval block, or a system notice"

	// chatTurnClockEarlierMessageLabel is the SECOND half of the closing
	// sentence, and it names the exact rationalisation turn 212 used out loud:
	// the model's own thinking at the time read "PM 上一条消息是'确认收工 + 附教训…'"
	// — i.e. it placed the message it could see in the PAST ("上一轮已处理") and
	// judged only the stamp. A raw scope instruction ("look through the whole
	// request") does not refute that placement, so the block has to say the
	// placement itself is wrong. Named (Rule 1/13) because the regression test
	// pins this very phrasing.
	chatTurnClockEarlierMessageLabel = "an UNANSWERED message"

	// chatTurnClockInboundNoticeLabel is the SECOND shape that arrives
	// harness-prefixed, and the one the heartbeat rule must never swallow: a
	// message an external process delivered to this session. It is
	// sessionevent's own notice word — the ONE definition (Rule 1b/14) — instead
	// of a spelling retyped here.
	//
	// WHY IT DELIBERATELY OMITS harnessMessagePrefix, which the delivered
	// message really does carry: the completed marker is what two shipped arms
	// COUNT to prove a delivery is not injected twice
	// (sessionInboxInjectionMarker, asserted by
	// TestSessionInboxIsDeliveredOncePerTurn and
	// TestSessionMessageIsInjectedOnceWhenTheTurnOpensWithIt). The prompt is
	// part of the request body those arms read, so quoting the marker verbatim
	// here made a clean single delivery count 2 and turned both arms red —
	// measured on this change. The notice WORD is unmistakable on its own, and
	// the sentence below says the block is harness-prefixed in words, so neither
	// the reader nor the arms lose anything.
	chatTurnClockInboundNoticeLabel = sessionevent.HarnessInboxNoticeWord

	// chatTurnClockRulesText is the block's body. It names the tick shape through
	// tickShapeLabel (Rule 1/13 — the tick's spelling has ONE definition, in
	// clock.go, and the prompt here is one of its readers) and states the ONE
	// behaviour the stamp exists to change: a time assumption from an earlier
	// request is not carried forward without being re-checked against the gap.
	//
	// It ALSO states what a request carrying NOTHING BUT the stamp is: the
	// harness's own heartbeat, which is not a turn. The stamp is the only thing
	// such a request contains, so this is the one place that can say it — and
	// without the sentence the surface answers a tick with prose and files a
	// note block for a round no operator asked for.
	//
	// THE SENTENCE NAMES THE SELF-RECORD BLOCK IN WORDS, NEVER ITS MARKER. The
	// chat prompt's own contract carries that marker exactly once, and a second
	// mention here made TestChatPlainPathServesSelfRecordContract count two —
	// measured: "the contract must appear exactly once on the chat prompt, got 2".
	// The marker is also what an extractor reads, so a prompt that repeats it is
	// a prompt with two blocks. One spelling, at its definition (Rule 1/13).
	chatTurnClockRulesText = chatTurnClockMarker +
		" Every request you receive ends with the current session tick " + tickShapeLabel +
		" and, after the first, how long passed since your previous request (+Ns)." +
		" Time passes between operator messages whether or not you were asked anything," +
		" so read that stamp before repeating an earlier time assumption" +
		" (\"I just ran the tests\") — the gap tells you whether it still holds." +
		" The tick is ALSO followed by the ABSOLUTE wall-clock time of that request" +
		" (ISO-8601 to the second, with its zone offset), which is the reading to use" +
		" when you need a date or an hour of the day rather than an interval:" +
		" the tick alone cannot tell you what day it is, and the tick restarts at" +
		" zero in a resumed session while the wall-clock time does not." +
		" A request that carries NOTHING BUT this stamp — no operator text at all —" +
		" is a " + chatTurnClockHeartbeatLabel + ", not a turn:" +
		" the harness is keeping the session's clock alive, nobody has asked you anything." +
		" Do not open a turn for it, do not answer it, and do not produce a" +
		" self-record note block for it — stay silent." +
		" JUDGE THAT OVER " + chatTurnClockHeartbeatScopeLabel + "." +
		" The stamp is " + chatTurnClockStampLineLabel + ", so it always comes" +
		" AFTER whatever else this request carries — and what sits directly above" +
		" it may well be machinery (" + chatTurnClockPrefetchBetweenLabel + ", a tool" +
		" result, a notice) rather than the message it follows. MACHINERY MEANS EXACTLY" +
		" " + chatTurnClockMachineryScopeLabel + " — never text somebody typed. A" +
		" message an operator or an external process wrote is NEVER machinery," +
		" however much machine output sits between it and the stamp." +
		" So do not judge from the neighbourhood of the stamp: LOOK UP THROUGH THE" +
		" WHOLE REQUEST. If ANY message of it carries words somebody wrote, the" +
		" request is NOT a heartbeat and you must answer it, however long the gap" +
		" and whatever the stamp says." +
		" Nor may you file such a message as the PREVIOUS turn's and call the rest" +
		" clock noise: words somebody wrote that this request carries and you have" +
		" not answered are " + chatTurnClockEarlierMessageLabel + " of THIS request," +
		" not a completed exchange — the stamp following them does not retire them." +
		" The harness prefix alone does not make a block a heartbeat either: a" +
		" message beginning `" + chatTurnClockInboundNoticeLabel + "` is REAL INBOUND" +
		" TEXT an external process delivered to this session — a host, a peer, a" +
		" person on the other end — and that is a turn-opening message you answer," +
		" not clock noise to ignore. Likewise an unmarked block is the operator's" +
		" own words and always outranks the stamp. Silence is correct ONLY when the" +
		" stamp is the entire request." +
		" Answer only when the request carries words someone wrote."
)

// chatTurnClockRules renders the block. It takes no argument and builds no
// runtime value (unlike the chat-context block, which reads the process's host
// and repo): the sentence is the same bytes on every chat request of every run,
// which is exactly what keeps it out of the way of the prompt cache.
func chatTurnClockRules() string { return chatTurnClockRulesText }
