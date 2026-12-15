package tools

// The drained-queue census: WHY a dispatcher found nothing to claim.
//
// THE DEFECT THIS ANSWERS (row 01a22d27): `gopi worker` printed one sentence for
// the drained queue, and that sentence is TRUE in two opposite worlds — a queue
// with 0 pending rows, and a queue with N pending rows that no dispatcher may
// claim (a fixture-ornament row, a child whose parent was never released, a
// payload-less ledger entry). The operator read "queue drained" and concluded
// "there is no work", which is exactly the wrong conclusion in the second world,
// and nothing anywhere said otherwise. `gopi task list --status pending` already
// per-row computed the answer (`[queue-skip]` + taskQueueSkipReason); the worker
// faces simply never asked.
//
// WHAT THIS FUNCTION IS, AND WHAT IT IS NOT. It is a READER: it re-runs the
// claim funnel's OWN predicate (taskRowClaimable) over the claim funnel's OWN
// row selection and order (taskClaimOrderBy) and then asks the SAME reason
// renderers the pending view uses (taskQueueSkipReason first — the list's own
// face — and only where that returns "" the remaining arms of the same
// predicate, named here so a refusal is never a bare number, Rule 15). It
// deliberately changes NO eligibility: a row this census reports as skipped is
// skipped by the funnel, and a row the funnel takes is not reported. Rule 14:
// one predicate, two faces; Rule 33: the pending view's marker and the claim
// funnel must never disagree, so neither may this line.
//
// It writes nothing: no claim, no sweep, no notify (the same read-path contract
// taskNextClaimID keeps).

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// TaskPendingSkipGroup is one CAUSE of unclaimability and how many pending rows
// carry it. Grouping — rather than one total — is the whole point: "3 rows were
// skipped" and "3 rows were skipped because their parents were never released"
// call for different operator actions (fix the parent vs file real work), so a
// bare count would only compress three actionable states into one number.
type TaskPendingSkipGroup struct {
	// Reason is the rendered cause, in the words the pending view would print
	// after its `[queue-skip]` marker (or, for an arm the list does not mark,
	// the arm's own sentence — never an empty string: an uncaused refusal falls
	// back to taskQueueSkipUnnamed, which says so).
	Reason string
	// Count is how many pending rows this cause explains.
	Count int
}

// TaskPendingSkipSummary is the drained-queue census for one dispatcher.
type TaskPendingSkipSummary struct {
	// Pending is how many rows the ledger holds in the pending status.
	Pending int
	// Skipped is how many of them this dispatcher's claim funnel refuses.
	Skipped int
	// Groups holds the skipped rows grouped by cause, most common first and
	// alphabetical within equal counts — a deterministic render, because a
	// log line that reorders itself between two identical runs is a line no
	// test can pin and no reader can diff.
	Groups []TaskPendingSkipGroup
}

// Claimable is the count the funnel would actually consider — Pending minus
// Skipped. It is a METHOD rather than a field so the two numbers cannot drift
// apart (a stored third number is a third thing to get wrong).
func (s *TaskPendingSkipSummary) Claimable() int {
	if s == nil {
		return 0
	}
	return s.Pending - s.Skipped
}

// Empty reports "the queue really is empty": the world that the drained line
// used to be unable to distinguish from the skipped world.
func (s *TaskPendingSkipSummary) Empty() bool {
	return s == nil || s.Pending == 0
}

// TaskPendingSkips counts the pending rows the claim funnel would refuse, under
// the SAME skip tags the dispatcher passes to TaskNextFiltered, and groups them
// by cause.
//
// THE SAME ARGUMENTS AS THE FUNNEL, and for the same reason: skipTags narrows
// eligibility inside the predicate, so a census run with a different set would
// report rows the funnel was happy to take (or omit rows it refuses). The worker
// passes workerExcludedTags; nothing else about the selection is caller-chosen.
func TaskPendingSkips(skipTags string) (*TaskPendingSkipSummary, error) {
	skipSet := map[string]bool{}
	for _, tg := range strings.Split(skipTags, ",") {
		if tg = strings.TrimSpace(tg); tg != "" {
			skipSet[tg] = true
		}
	}

	ctx := context.Background()
	db, err := openTasksDB(ctx, memoryDBPath())
	if err != nil {
		return nil, fmt.Errorf("task pending skips: %w", err)
	}
	defer db.Close()

	// The dependency-gate index is read BEFORE the row cursor opens — the same
	// single-connection constraint every ledger reader in this package obeys
	// (internal/tools/memory.go pins SetMaxOpenConns(1), so a second query
	// issued while the cursor is open blocks on the connection the cursor
	// holds).
	indexNeeded, err := taskDependencyIndexNeeded(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("task pending skips: parent index: %w", err)
	}
	var parentStatus map[string]string
	if indexNeeded {
		ps, err := taskParentStatuses(ctx, db)
		if err != nil {
			return nil, fmt.Errorf("task pending skips: parent status: %w", err)
		}
		parentStatus = ps
	}

	sel := `SELECT ` + taskSelectColumns + ` FROM tasks WHERE status = ?` + taskClaimOrderBy
	rows, err := db.QueryContext(ctx, sel, taskStatusPending)
	if err != nil {
		return nil, fmt.Errorf("task pending skips: select: %w", err)
	}
	defer rows.Close()

	sum := &TaskPendingSkipSummary{}
	counts := map[string]int{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("task pending skips: scan: %w", err)
		}
		sum.Pending++
		if taskLiveRowClaimable(t, parentStatus, skipSet) {
			continue
		}
		sum.Skipped++
		counts[taskPendingSkipReason(t, parentStatus, skipSet)]++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("task pending skips: %w", err)
	}
	for reason, n := range counts {
		sum.Groups = append(sum.Groups, TaskPendingSkipGroup{Reason: reason, Count: n})
	}
	// Most common first; equal counts sort by reason so two identical ledger
	// states render byte-identically (see the Groups doc).
	sort.Slice(sum.Groups, func(i, j int) bool {
		if sum.Groups[i].Count != sum.Groups[j].Count {
			return sum.Groups[i].Count > sum.Groups[j].Count
		}
		return sum.Groups[i].Reason < sum.Groups[j].Reason
	})
	return sum, nil
}

// taskPendingSkipReason names WHY this dispatcher refuses a pending row — the
// census's renderer, and nothing more.
//
// IT ASKS THE PENDING VIEW FIRST, DELIBERATELY: taskQueueSkipReason is the
// `[queue-skip]` marker's own face (fixture, then the parent/group gate), so the
// worker's line and the operator's listing name a row with the SAME words. Only
// when that face answers "" — meaning the row was refused by an arm the LIST
// cannot see, because it depends on the DISPATCHER's skip set, its payload or
// its merger ownership — is the remaining ladder consulted, in the ORDER
// taskRowClaimable applies it. That order is the cause's own order: the
// predicate's first true arm is the one a reader must repair first.
//
// The verdict is NOT re-decided here: the caller only asks this after
// taskRowClaimable refused the row, and the last resort names the disagreement
// instead of inventing a cause (Rule 15 — never a bare marker, never a guess).
func taskPendingSkipReason(t *Task, ledgerStatus map[string]string, skipSet map[string]bool) string {
	if reason := strings.TrimSpace(taskQueueSkipReason(t, ledgerStatus)); reason != "" {
		return reason
	}
	// THE LIVENESS ARMS: a row that is ALREADY BEING EXECUTED is refused by
	// taskLiveRowClaimable even though every row-field arm above passes it —
	// so without this line the census would report the very rows the guard
	// exists for as "unnamed", which is the silent failure it closes.
	if reason := taskLiveClaimDenial(t); reason != "" {
		return reason
	}
	if tags := taskSkipSetHits(t.Tags, skipSet); len(tags) > 0 {
		return fmt.Sprintf(taskSkipReasonSkippedTagFormat, strings.Join(tags, ","))
	}
	if strings.TrimSpace(t.Payload) == "" {
		return taskSkipReasonEmptyPayload
	}
	if resolveRowIsMergerOwned(t.Tags) {
		return taskSkipReasonMergerOwned
	}
	return strings.TrimSpace(taskQueueSkipUnnamed)
}

// taskSkipSetHits returns the row's own tags that the dispatcher's skip set
// matches (sorted, so the sentence is stable). It answers "which tag", never
// "is the row eligible" — matchesSkipTags owns that verdict and this only names
// the hits it found.
func taskSkipSetHits(rowTags string, skipSet map[string]bool) []string {
	if len(skipSet) == 0 {
		return nil
	}
	var hits []string
	for _, tg := range strings.Split(rowTags, ",") {
		tg = strings.TrimSpace(tg)
		if tg != "" && skipSet[tg] {
			hits = append(hits, tg)
		}
	}
	sort.Strings(hits)
	return hits
}

// The census's own sentences for the arms the PENDING VIEW cannot mark (Rule 1b:
// one spelling each, so the dispatcher line and any future refusal cannot drift).
const (
	// taskSkipReasonSkippedTagFormat names the anti-misclaim arm: the row is
	// another dispatcher's (or a human's) work, so waiting is correct and doing
	// anything to it is a mistake.
	taskSkipReasonSkippedTagFormat = " carries tag %s, which THIS dispatcher skips (pa-queue/quarantine anti-misclaim) — another dispatcher's or the operator's work; a worker must not claim it"
	// taskSkipReasonEmptyPayload names bug028's arm: a ledger row with no
	// briefing is not dispatchable work (serving one hard-refuses in the run
	// path), so it never reaches a claim.
	taskSkipReasonEmptyPayload = " empty payload — a ledger entry with no briefing is not dispatchable work (re-submit it with --payload, or give the row a summary that IS its briefing)"
	// taskSkipReasonMergerOwned names the merge-resolve arm: the merge-conflict +
	// auto-spawn pair belongs to the merger, and a worker claiming it would take
	// work no worker can finish.
	taskSkipReasonMergerOwned = " merger-owned row (merge-conflict + auto-spawn) — the merge path resolves it, never a worker"
)
