// roundpair.go — the ONE resolution from a SESSION round ordinal to the RAW
// LOG round ordinal that holds the same bytes.
//
// THE DEFECT THIS FILE REMOVES (measured 2026-12-11). A session numbers its
// `request` rows; a raw HTTP log numbers its request records (`R` and `P`).
// Both were called "round", and the export handed the session's number
// STRAIGHT to the raw-log walk as if the two sequences were the same. They are
// not: a session's log is rotated, resumed or overwritten, and a session can
// record many more rounds than the log beside it holds — measured on this
// host, `gopi session context <id> --user`:
//
//	session         session request rows   raw request records
//	9f02e537…                            2234                   2234
//	a596a78e…                             162                     98
//	6b01dd46…                             211                    136
//
// On 9f02e537 the two counts were EQUAL, so an earlier fix ("count `P` records
// too") looked correct there and was proved wrong on a596a78e, where the export
// still died with "holds 98 request(s), so there is no ROUND 162". The counts
// agreeing was a coincidence of one file, never a property to rely on.
//
// The correct answer was already in the repository: gopilog pairs a session's
// rounds to the raw log's by USAGE-TOKEN identity
// (gopilog.SessionRoundRawOrdinals — a confirmation, with a positional fallback
// that says it is positional). This file is the thin door an address resolver
// calls, and it is deliberately the ONLY one: a second pairing algorithm would
// be a second answer to "which bytes does round N mean?".
package ctxdump

import (
	"fmt"

	"github.com/nickhuang99/gopi/internal/gopilog"
)

// RoundDisagreementFormat is the refusal a resolver gives when the raw log
// answers a different round than the one it was asked for. It names both
// numbers, because "the artifact is mislabelled" is only actionable with them.
const RoundDisagreementFormat = "ctxdump: requested round %d but the log answered round %d — refusing to write a mislabelled artifact"

// rawRoundForSessionRound maps a SESSION round ordinal (the position of a
// `request` row — what TurnAddressFor's Round means) to the RAW LOG's own round
// ordinal, which is what FromRawLog's walk numbers.
//
// It refuses in three named ways rather than falling back to an index:
//
//   - no session record: the caller holds only a raw log, so a session ordinal
//     has no meaning at all;
//   - an ordinal the session does not have (out of range in BOTH directions,
//     since `--round -1` counts from the end);
//   - a round the pairing could not place (a log that holds no round for it —
//     a rotated log, or a session whose rounds predate the log beside it).
//
// rawLogPath is required because the pairing reads the raw log's usage numbers;
// the session file alone cannot answer it.
func rawRoundForSessionRound(sessionPath, rawLogPath string, round int) (int, error) {
	if sessionPath == "" {
		return 0, fmt.Errorf("ctxdump: a TURN-scoped address needs the session record to resolve round %d to a raw-log round, and none was given", round)
	}
	sess, err := gopilog.ParseFile(sessionPath)
	if err != nil {
		return 0, fmt.Errorf("ctxdump: cannot read the session record %s: %w", sessionPath, err)
	}
	total := gopilog.SessionRounds(sess)
	// The selector grammar the rest of the system uses (`--round N`, negative
	// counting from the end) resolves HERE, against the SESSION's count — the
	// axis the caller numbered in. Resolving it against the raw log's count
	// would answer a question about a different sequence.
	ord, ok := gopilog.SessionSelectorOrdinal(total, gopilog.HTTPRoundSelector{Detail: true, Round: round})
	if !ok {
		return 0, fmt.Errorf("ctxdump: round %d is outside the %d round(s) session %s records", round, total, sess.ID)
	}
	rounds, err := gopilog.RoundSummaries(rawLogPath)
	if err != nil {
		return 0, fmt.Errorf("ctxdump: cannot read the raw log %s: %w", rawLogPath, err)
	}
	if len(rounds) == 0 {
		return 0, fmt.Errorf("ctxdump: the raw log %s holds no request round, so session round %d has no bytes here", rawLogPath, ord)
	}
	ords := gopilog.SessionRoundRawOrdinals(sess, rounds)
	if ord < 1 || ord > len(ords) {
		return 0, fmt.Errorf("ctxdump: session round %d has no pairing entry in %s", ord, rawLogPath)
	}
	raw := ords[ord-1].Raw
	if raw < 1 {
		return 0, fmt.Errorf("ctxdump: session round %d could not be paired with any round of %s — the session records %d round(s) and the log holds %d, so this round's bytes are not in this log",
			ord, rawLogPath, total, len(rounds))
	}
	return raw, nil
}
