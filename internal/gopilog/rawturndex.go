package gopilog

// rawturndex.go — WHICH CANONICAL TURN A RAW-LOG ROUND BELONGS TO.
//
// A raw HTTP log numbers its request records from ONE (`gopi session raw <id> N`),
// and the session JSONL numbers its `request` rows from ONE as the CANONICAL round
// (SessionRounds). The two sequences are NOT the same length — the raw log also
// records sends the JSONL never saw (non-streaming meta calls, retries, guard
// probes) — so a raw round's turn MUST be resolved through the ONE pairing
// (pairRawRounds) and the ONE turn index (BuildTurnRoundIndex), never by handing
// the raw ordinal to a turn lookup as if it were a session round.
//
// This is the join a live follower needs: `gopi session tail --from raw` prints
// a block per raw round, and the block's header must name the CANONICAL TURN the
// round belongs to (the number `gopi session log <id> --turns` prints), not the
// window-local 1-based counter the raw stream used to carry.

// RawTurnIndex answers "which canonical turn does raw-log round R belong to?" for
// one session and its raw log's round list.
//
// It is built once per session/raw-log pair (buildRawTurnIndex) and answers from
// its own map, so a follower resolving a header per round does not re-pair per
// round.
type RawTurnIndex struct {
	// byRaw maps a raw round's 1-based ordinal (HTTPRound.Number) to its
	// canonical 1-based turn. A raw round NO turn covers (a meta call the JSONL
	// never recorded, a probe, a round whose content was dropped) is ABSENT
	// rather than present with a zero — absence and "turn 0" are different
	// answers (Rule 15).
	byRaw map[int]int
	// total is how many turns the session recorded (SessionTurns), the N a
	// "turn k of N" header names. 0 when the log recorded none.
	total int
	// paired is how many raw rounds resolved to a turn, so a caller can state
	// coverage rather than implying every raw round has one.
	paired int
}

// BuildRawTurnIndex joins a session's canonical turns to a raw log's rounds.
//
// sess may be nil (a raw log with no session record beside it): the index then
// resolves NOTHING, and a header built from it states the absence rather than
// inventing a turn. rounds is the raw log's rounds in file order (HTTPRound.Number
// carries each one's 1-based raw ordinal).
func BuildRawTurnIndex(sess *Session, rounds []HTTPRound) RawTurnIndex {
	if sess == nil || len(rounds) == 0 {
		return RawTurnIndex{byRaw: map[int]int{}}
	}
	ix := BuildTurnRoundIndex(sess)
	out := RawTurnIndex{byRaw: make(map[int]int, len(rounds)), total: ix.Total()}
	// ords[i] is the raw round paired to the session's i-th ITERATION (the
	// slice is indexed by s.Iterations — pairRawRounds allocates len(s.
	// Iterations)), NOT to a canonical round ordinal: the two numberings differ
	// whenever a round carried no content, and handing an iteration index to
	// TurnOfRound would ask about the wrong round. So each iteration's own
	// canonical ordinal (RequestOrdinal, stamped by the reader) is what the turn
	// index is asked about, and the turn it answers is keyed by the RAW round.
	ords := SessionRoundRawOrdinals(sess, rounds)
	for i := range ords {
		if i >= len(sess.Iterations) {
			break
		}
		raw := ords[i].Raw
		if raw <= 0 {
			continue
		}
		canon := sess.Iterations[i].RequestOrdinal
		if canon <= 0 {
			continue
		}
		turn, ok := ix.TurnOfRound(canon)
		if !ok {
			continue
		}
		if _, taken := out.byRaw[raw]; taken {
			continue
		}
		out.byRaw[raw] = turn
		out.paired++
	}
	return out
}

// TurnOf answers the canonical turn for raw-log round raw (its 1-based ordinal),
// and ok=false when no turn covers it or raw names no round at all.
func (r RawTurnIndex) TurnOf(raw int) (turn int, ok bool) {
	turn, ok = r.byRaw[raw]
	return turn, ok
}

// Total is how many turns the session recorded (the "of N" a header may name).
func (r RawTurnIndex) Total() int { return r.total }

// Paired is how many raw rounds resolved to a canonical turn.
func (r RawTurnIndex) Paired() int { return r.paired }
