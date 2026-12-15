package tools

// task_delivery_proof_refusal_sticks.go — A REFUSAL IS NOT UNDONE BY THE ARM'S
// OWN CLEAN-UP.
//
// THE DEFECT THIS FILE EXISTS FOR (measured 2026-12-12 on this host, row
// 01a266a1-31dc-74fe-9d66-f0147ec61f15; its trail, verbatim):
//
//	03:43:12  in_progress
//	04:07:21  delivery-proof-produced-nothing | … the tip … is the very commit
//	          this run's ground was cut from …
//	04:07:21  delivery-blocked               | writeback refused, the row is
//	          still open — … (the REFUSAL, on the queue)
//	04:09:59  worktree-removal               | clone-channel-reclaim — the
//	          close-out then DELETED the ground
//	04:10:05  delivery-proof-unverified      | … the tip this run produced
//	          cannot be named: its ground is gone, its removal-audit record
//	          names a commit that belongs to a DIFFERENT repository …
//	04:10:05  completed
//
// ONE close-out, TWO judgements, 164 seconds apart, no operator anywhere near
// it. The first judgement MEASURED a zero and refused the success terminal. The
// second could not answer at all — the ARM'S OWN CLEAN-UP had removed the only
// directory the measurement could read — and `deliveryProofUnverified` is a
// PASS-THROUGH by design (that deliberate repair is what keeps row 01a183fa's
// class from being wedged: an unanswerable question is not a refusal). So the
// strongest available sentence ("this run produced nothing") was replaced by the
// weakest one ("I could not look"), and the row closed `completed`.
//
// WHY THE PASS-THROUGH ITSELF MUST NOT BE NARROWED. `unverified` means "the
// question could not be answered", and refusing it would refuse every row whose
// destination is temporarily unreadable — the measured cost is row 01a183fa,
// refused while its work sat on the integration branch. That repair stands. What
// was missing is the OTHER half of the criterion: an unanswerable RE-measurement
// must not be allowed to OVERWRITE a refusal that was reached on evidence. The
// two are different situations and the arm had one name for both.
//
// THE RULE, stated once: within ONE attempt, if this row's trail already carries
// a REFUSAL (`delivery-proof-produced-nothing` or `delivery-blocked`) and this
// close-out can no longer measure a delivery, the refusal STANDS. Nothing is
// re-derived, nothing is widened: the reader only asks whether a refusal is
// already on the trail of the attempt now closing.
//
// ATTEMPT SCOPE, and it is not decoration. A resume is a NEW attempt and starts
// from zero — the trial it inherits was judged, and re-judging it is the
// operator's (`--force`) or the channel's (a delivery) business. So the boundary
// is the row's NEWEST `in_progress` trail entry (the transition writer stores the
// status VALUE as the event name — see taskEventLatestDetail's comment); only
// refusals written AFTER it belong to the attempt that is now closing. A row with
// no such entry at all (a legacy trail) has no boundary to draw, and the whole
// row is in scope — the conservative direction, since a false refusal keeps a row
// open with a reason an operator can read, while a false pass closes it.
//
// THE OPERATOR'S ESCAPE STILL WORKS, and it is unchanged in meaning: `--force` /
// GOPI_TASK_DELIVERY_PROOF_ALLOW releases the row under the SAME recorded waiver
// every other refusing arm writes (`deliveryProofAllowedNote`, whose first words
// are `delivery proof WAIVED by …`). What the escape can no longer do without
// saying so is let a MEASURED zero dissolve into an abstention.
//
// RULE 35 — NO NEW DEPENDENCY: one extra READ of the existing trail and one
// extra `task_events` INSERT through the existing writers. No table, no key, no
// process.

import (
	"context"
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/cliverbs"
)

// DeliveryProofRefusalSticksEvent is the trail record for a close-out that had to
// REFUSE on a refusal it inherited rather than on a measurement of its own. It is
// its OWN name on purpose (Rule 15): `delivery-proof-unverified` means "no proof
// was produced" — either a waiver (`WAIVED`, written by deliveryProofAllowedNote)
// or an abstention — and a reader must be able to tell "the operator let this
// through" and "the arm could not look any more, but its earlier refusal stood"
// without parsing a sentence. It is a member of verdictTrailEventNames, so
// `task show` renders it.
const DeliveryProofRefusalSticksEvent = "delivery-proof-refusal-sticks"

// deliveryProofRefusalScanLimit bounds how many of the attempt's refusal records
// this reader looks at (Rule 1: a named cap, not a bare number at the call site).
// Two records suffice for the ordinary trail (the measured note and its queue
// handoff); the window is wider so a refused-then-retried attempt that wrote
// several does not hide its measured zero behind its own queue records.
const deliveryProofRefusalScanLimit = 16

// deliveryProofRefusalSticks answers "" when nothing sticks (the ordinary
// pass-through case), or the SENTENCE the caller records and returns when this
// attempt already carries a refusal and this close-out cannot measure a delivery.
//
// `unknownNote` is the arm's own reason for the current non-answer; it is carried
// into the sentence so the row explains BOTH halves — what could not be measured
// now, and what WAS measured earlier.
//
// A ledger that cannot be read is REPORTED and answers "" (Rule 15): "I could not
// read the trail" is not evidence of a past refusal, and inventing one would wedge
// a row on a broken read. The existing pass-through then applies, exactly as
// before this file existed.
func deliveryProofRefusalSticks(taskID, unknownNote string) string {
	taskID = taskIDNormalize(taskID)
	if taskID == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()
	db, err := openTasksDB(ctx, memoryDBPath())
	if err != nil {
		taskNotifyLog("delivery proof: the trail of %s could not be read for a prior refusal: %v", taskID, err)
		return ""
	}
	defer db.Close() //nolint:errcheck // read-only handle; a close error carries no decision

	// THE ATTEMPT BOUNDARY. COALESCE keeps a trail with no `in_progress` entry at
	// 0, which puts the whole row in scope (see the file header).
	var boundary int64
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(id), 0) FROM task_events WHERE task_id = ? AND event = ?`,
		taskID, taskStatusInProgress).Scan(&boundary); err != nil {
		taskNotifyLog("delivery proof: the attempt boundary of %s could not be read: %v", taskID, err)
		return ""
	}
	var (
		event string
		at    float64
	)
	rows, err := db.QueryContext(ctx,
		`SELECT event, created_at FROM task_events WHERE task_id = ? AND id > ? AND event IN (?, ?) `+
			`ORDER BY id DESC LIMIT ?`,
		taskID, boundary, DeliveryProducedNothingEvent, DeliveryRetryBlockedEvent, deliveryProofRefusalScanLimit)
	if err != nil {
		taskNotifyLog("delivery proof: the prior refusals of %s could not be read: %v", taskID, err)
		return ""
	}
	defer rows.Close() //nolint:errcheck // read-only handle
	found := false
	// THE MEASURED FINDING IS PREFERRED TO ITS QUEUE RECORD. Both events are
	// written by the SAME refusal (the note, then the queue handoff that embeds
	// it), so on an ordinary trail `delivery-blocked` is the NEWER of the two —
	// and naming it would answer "which body measured this?" with the name of the
	// queue. The measured zero is the FINDING; the queue record is its
	// consequence. Rule 15: a refusal says what was found.
	for rows.Next() {
		var e string
		var t float64
		if serr := rows.Scan(&e, &t); serr != nil {
			taskNotifyLog("delivery proof: a prior refusal of %s could not be read: %v", taskID, serr)
			return ""
		}
		if !found || e == DeliveryProducedNothingEvent {
			// The first row seen is the newest (ORDER BY id DESC); a measured zero
			// anywhere in the window wins over it.
			event, at, found = e, t, true
		}
	}
	if rerr := rows.Err(); rerr != nil {
		taskNotifyLog("delivery proof: the prior refusals of %s could not be read: %v", taskID, rerr)
		return ""
	}
	if !found {
		return ""
	}
	return deliveryProofRefusalSticksNote(taskID, event, at, unknownNote)
}

// deliveryProofRefusalLabel names the earlier record in ONE phrase, so the
// sentence a reviewer reads says WHICH refusal stood — "produced nothing" and
// "not at the destination" are different findings with different remedies, and a
// single word for both would send a reader to the wrong one (Rule 15).
func deliveryProofRefusalLabel(event string) string {
	switch event {
	case DeliveryProducedNothingEvent:
		return "this run was already measured to have produced nothing (" + DeliveryProducedNothingEvent + ")"
	case DeliveryRetryBlockedEvent:
		return "its deliverable was already measured to be away from the destination it declared (" +
			DeliveryRetryBlockedEvent + ")"
	}
	return "a delivery was already refused (" + event + ")"
}

// deliveryProofRefusalSticksNote is the sentence. It names (a) what this
// close-out could NOT measure, (b) WHICH earlier refusal stood and when, (c) the
// trail name it is being recorded under, and (d) the operator's door. Rule 15 —
// a refusal that does not say all four is a refusal a reader has to guess at.
func deliveryProofRefusalSticksNote(taskID, event string, at float64, unknownNote string) string {
	return fmt.Sprintf("delivery proof REFUSED for %s: this close-out could not measure a delivery (%s), and "+
		"%s at %s — an unanswerable RE-measurement does not overturn a refusal reached on evidence, so the row "+
		"stays OPEN and this record is its reason (%s). Deliver the work, or record the operator's decision "+
		"(%s / %s), which this arm writes on the trail as WAIVED instead.",
		taskID, strings.TrimSpace(unknownNote), deliveryProofRefusalLabel(event), formatTaskTime(at),
		DeliveryProofRefusalSticksEvent, cliverbs.TaskUpdateForceFlag, deliveryProofAllowEnv)
}
