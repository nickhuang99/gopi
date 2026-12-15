package tools

// task_delivery_owed_abnormal.go — THE DELIVERY QUESTION FOR A RUN THAT ENDED
// BADLY (epic row 01a22d41: 「交付腿只在 run「正常结束」路径可达」).
//
// THE DEFECT, MEASURED (2026-12-01, host this host, master 5e9f3b80c):
//
//	$ gopi task list --all | grep -c 'delivery-owed:'
//	113                                  # 93 failed + 20 completed
//
// Every one of those rows carries a ground whose branch holds commits no remote
// ref reaches, and the row says so itself (`delivery.rescue: none — … the
// commits live ONLY in that ground`). The clone channel publishes ONCE, from the
// run's END hook (internal/agent/taskregister.go's `defer a.finishCloneDelivery`),
// and a run killed by a signal never reaches that hook with a usable verdict —
// measured on row 01a17a67 (session 554c461e): 2428 log lines, ZERO `delivery
// attempt` lines, and the row closed `failed` by the WRAPPER after `Error: run
// interrupted by signal`.
//
// WHICH IS WHY THIS FUNCTION LIVES HERE AND NOT IN THE WRAPPER. The wrapper
// (cmd/agent's writebackFailure) is the one process that survives an abnormal
// end, so it is the CARRIER; but a scanned-tree file may not call
// DeliveryRetryTaskID — that is the cwd-release gate's recorded retirement
// (TestGateCwdReleaseDeliveryRetryRetirement: "no scanned-tree production file
// calls these arms"). The call therefore lives in internal/tools, the same
// re-home the re-drive leg took (task_delivery_owed_redrive.go), and cmd/agent
// keeps only the carrier.
//
// WHAT IT REUSES (Rules 8/14 — no second implementation):
//
//	the REPAIR  DeliveryRetryTaskID — the idempotent library face: it asks the
//	            peer first (read-only `ls-remote`), skips a branch the peer
//	            already holds, refuses to resurrect a ref the adoption chain
//	            removed, and delivers a CLONE ground through the channel's own
//	            AttemptDelivery (clean → pull --rebase → declared build → push).
//	            It records its own outcome on the row's trail.
//	the WORDS   DeliveryRetryLine / Undelivered — the same vocabulary its own log
//	            prints, so a reader greps one disposition table (Rule 1).
//
// WHAT IT IS NOT: not a re-drive pass (that is DeliveryRedriveLeg), not a status
// writer (the row is already terminal when this is asked), and not silent — an
// attempt that leaves the work unreachable SPEAKS, and a measurement that could
// not be taken speaks differently (Rule 15's separation).

import (
	"fmt"
	"strings"
)

const (
	// DeliveryOwedAbnormalPrefix is the ONE log prefix this leg speaks under, so
	// an operator greps one word for both of its outcomes. Exported because the
	// carrier's tests and its own line compose the same word (Rule 14).
	DeliveryOwedAbnormalPrefix = "delivery-owed"

	// deliveryOwedAbnormalStartFmt announces the ATTEMPT before it runs. The
	// library face may align, rebuild and push, so a run that is already in
	// trouble must not look wedged: the line names the row and says a delivery is
	// being asked about (a leg that only spoke on failure would make its own
	// duration indistinguishable from a hang).
	deliveryOwedAbnormalStartFmt = DeliveryOwedAbnormalPrefix +
		": this run ended abnormally — asking whether row %s's ground still owes a delivery"

	// deliveryOwedAbnormalOwedFmt reports a row the attempt left unreachable. The
	// tail is DeliveryRetryLine's own render, never a second composition of the
	// same facts.
	deliveryOwedAbnormalOwedFmt = DeliveryOwedAbnormalPrefix +
		": this run ended abnormally and its ground still owes a delivery — %s"

	// DeliveryOwedDebtPhrase is the fragment ONLY the debt line carries. It exists
	// because the announcement and the debt report both speak of what an abnormal
	// end may owe — so a reader (or a test) that greps the bare idea matches BOTH,
	// and "did this leg report a debt?" would answer yes for every run it merely
	// asked about (measured: that mistake made two of this file's own tests pass
	// their positive arm for the wrong reason). Anything asserting the DEBT uses
	// this fragment; nothing outside the two format strings above spells it.
	DeliveryOwedDebtPhrase = "abnormally and its ground still owes a delivery"

	// deliveryOwedAbnormalReadFmt is the UNREADABLE arm: the leg could not ask.
	// That is a different fact from "nothing is owed" and must never print the
	// same sentence (Rule 15).
	deliveryOwedAbnormalReadFmt = DeliveryOwedAbnormalPrefix +
		": could not measure row %s, so no delivery was attempted for it — %v"
)

// deliveryOwedAbnormalRetry is the seam the leg drives. It defaults to the real
// library face; a test swaps it so THIS decision is measured without touching a
// ledger or a peer (Rule 31: a surface nobody executes is not delivered).
var deliveryOwedAbnormalRetry = DeliveryRetryTaskID

// DeliverOwedAfterAbnormalEnd asks the delivery-owed question for one row that
// has just been closed on a FAILURE or ABNORMAL arm, reporting through `say`.
//
// IT MUST RUN AFTER THE TERMINAL WRITE: DeliveryRetryTaskID reads the ROW (its
// status, its deliverable), and a row still `in_progress` with no recorded debt
// answers "not a delivery candidate" — which would make this a no-op exactly
// where it is needed.
//
// SILENCE IS A MEASUREMENT, NOT AN OMISSION: a healthy failure whose work
// already reaches the peer prints the start line and nothing else. The 113-row
// baseline is this defect's measure, and a line per healthy run would drown it.
func DeliverOwedAfterAbnormalEnd(say func(string), taskID, status string) {
	taskID = strings.TrimSpace(taskID)
	if say == nil || taskID == "" || !TaskStatusAsksForDelivery(status) {
		return
	}
	say(fmt.Sprintf(deliveryOwedAbnormalStartFmt, taskID))
	rep, err := deliveryOwedAbnormalRetry(taskID)
	if err != nil {
		say(fmt.Sprintf(deliveryOwedAbnormalReadFmt, taskID, err))
		return
	}
	if !rep.Undelivered() {
		return
	}
	say(fmt.Sprintf(deliveryOwedAbnormalOwedFmt, DeliveryRetryLine(rep)))
}

// TaskStatusAsksForDelivery reports whether a row in this status can still owe a
// deliverable. It reads the SAME vocabulary the ledger uses (the TaskStatus*
// constants), never a typed word (Rule 1), and it excludes the statuses that
// describe no run: `cancelled` was never asked for a deliverable, `pending` has
// not run, and `in_progress` is not terminal.
func TaskStatusAsksForDelivery(status string) bool {
	switch strings.TrimSpace(status) {
	case TaskStatusFailed, TaskStatusCompleted, TaskStatusVerified:
		return true
	}
	return false
}
