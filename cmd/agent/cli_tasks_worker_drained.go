package main

// cli_tasks_worker_drained.go — the DRAINED QUEUE's census line.
//
// THE DEFECT (row 01a22d27): every drained exit printed one sentence, and that
// sentence was TRUE in two opposite worlds — 0 pending rows, and N pending rows
// no dispatcher may claim (a fixture ornament, a child whose parent was never
// released, a payload-less ledger entry). An operator read "queue drained",
// concluded "there is no work", and had nothing anywhere saying otherwise: the
// pending view had computed each row's cause (`[queue-skip]` +
// taskQueueSkipReason) and the worker faces never asked.
//
// WHAT THIS ADDS, AND WHAT IT MUST NOT DO. It appends lines beside the existing
// drained sentence — never replaces it, never rewrites it, because that line is
// byte-wise parsed by the launcher, the E2E walks and the log sweeper. It
// CONSUMES the ledger census (tools.TaskPendingSkips), which is itself a reader
// of the claim funnel's one predicate; no eligibility is decided here and none
// is changed (Rule 14/33: the pending view, the claim funnel and this line are
// three faces of one rule, never three rules).
//
// IT SAYS NOTHING WHEN THE QUEUE IS GENUINELY EMPTY. A "skipped: 0" line would
// re-create the very ambiguity this exists to remove, one word later: a reader
// must be able to tell the two worlds apart by whether the line is THERE.

import (
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/tools"
)

// The census lines (Rule 1b: the wording lives in constants, so a test can pin
// the shape and the two exits cannot drift).
const (
	// workerDrainedSkipHeadFmt is the summary: everything the operator needs in
	// one line — how many rows are pending, how many are claimable, how many the
	// gate refuses.
	workerDrainedSkipHeadFmt = "worker: queue drained, but %d pending row(s) are still queued: %d claimable, %d refused by this dispatcher's claim gate\n"
	// workerDrainedSkipAllFmt is the vacuum-inverted case, said in words: every
	// queued row is unclaimable, so the queue will stay drained until a human
	// changes the ledger.
	workerDrainedSkipAllFmt = "worker:   every one of them is unclaimable — nothing will be claimed until the cause below is repaired\n"
	// workerDrainedSkipGroupFmt is one cause and its row count. The cause text
	// is the pending view's own sentence (or the arm's own, for the arms the
	// list cannot mark), so a reader compares this line with `gopi task list
	// --status pending` and sees the same words.
	workerDrainedSkipGroupFmt = "worker:   ×%d%s\n"
	// workerDrainedSkipUnreadableFmt is the census's own failure. A worker that
	// could not read the ledger says so instead of printing nothing — silence
	// here would be indistinguishable from a genuinely empty queue, which is the
	// defect this file exists to remove (Rule 15).
	workerDrainedSkipUnreadableFmt = "worker: queue drained — could NOT read the pending census, so this run cannot say whether rows are being skipped: %v\n"
)

// workerDrainedSkipLines renders the drained queue's census: nil when the queue
// holds no pending row at all (the genuinely empty world, which the existing
// drained sentence already describes correctly), otherwise the summary plus one
// line per cause.
//
// skipTags is the SAME set the round hands to tools.TaskNextFiltered — the
// census must describe the gate this dispatcher actually applies, or it would
// report rows the funnel was happy to take.
func workerDrainedSkipLines(skipTags string) []string {
	sum, err := tools.TaskPendingSkips(skipTags)
	if err != nil {
		return []string{fmt.Sprintf(workerDrainedSkipUnreadableFmt, err)}
	}
	if sum.Empty() {
		return nil
	}
	lines := []string{fmt.Sprintf(workerDrainedSkipHeadFmt, sum.Pending, sum.Claimable(), sum.Skipped)}
	if sum.Skipped > 0 && sum.Claimable() == 0 {
		lines = append(lines, workerDrainedSkipAllFmt)
	}
	for _, g := range sum.Groups {
		// The reason strings lead with a space by construction (they are the
		// suffix the pending view appends after its marker), so trimming and
		// re-spacing here keeps ONE spelling for both faces.
		lines = append(lines, fmt.Sprintf(workerDrainedSkipGroupFmt, g.Count, " "+strings.TrimSpace(g.Reason)))
	}
	return lines
}

// workerPrintDrainedSkips writes a census rendered earlier. Taking the RENDERED
// lines (rather than re-reading the ledger here) is deliberate: the census is
// read ONCE per drained verdict, before the exit decision, so no exit path can
// print a census describing a queue it read after deciding to leave.
func workerPrintDrainedSkips(lines []string) {
	for _, line := range lines {
		hostLifecyclePrint("%s", line)
	}
}
