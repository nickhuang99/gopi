// task_branch_target.go — the SUBMITTER'S DECLARED WORKING BRANCH
// (`gopi task submit --branch NAME`, the `task_submit` tool's `branch`).
//
// WHAT THIS IS, AND WHAT IT IS NOT.
//
//	`deliverable.branch`   the ADDRESS the run ended up standing on — the
//	                       ground's own branch, backfilled by the claim stamp
//	                       and the completion path. It is single-valued per
//	                       ground: every parallel clone ground stands on
//	                       `master` at once.
//	`deliverable.target_branch`
//	                       the NAME the SUBMITTER asked the run to work on: a
//	                       feature branch the row develops on, which the clone
//	                       channel CREATES (when absent) from the integration
//	                       base, checks out in its ground, and publishes to.
//	                       Several rows may legitimately name the same feature
//	                       branch, one after another.
//
// WHY TWO FIELDS AND NOT ONE. Folding the submitter's request into `branch`
// would make a row that has not run yet claim a ground it does not have (the
// branch backfill reads `branch == ""` as "nothing stamped yet" — see
// taskBackfillDeliverableBranch), and every reader that asks "which branch is
// this ground on?" would then get the submitter's WISH instead of the measured
// fact. So the declaration gets its own key, and it is OPTIONAL: an empty
// target_branch is every pre-existing row, whose clone ground works on the
// integration branch byte for byte as before.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// TaskTargetBranch reads the row's declared working branch out of a deliverable
// blob ("" when none: the pre-existing shape). This is the ONE reader every
// consumer uses (the clone channel's Open config, the delivery destination,
// `task show`), so the ledger's stored declaration and what a run acts on cannot
// drift apart (Rule 14).
func TaskTargetBranch(deliverableJSON string) string {
	if strings.TrimSpace(deliverableJSON) == "" {
		return ""
	}
	return taskDeliverableParse(deliverableJSON).TargetBranch
}

// TaskTargetBranchFor reads the declared working branch for taskID off the
// ledger. "" when the row is gone, the ledger is unreadable, or the row
// declares none — the same lenient read contract as taskRowDeliverableErr's
// other callers (never a guess, Rule 15).
func TaskTargetBranchFor(taskID string) string {
	taskID = taskIDNormalize(taskID)
	if taskID == "" {
		return ""
	}
	// THE BUDGET IS THE LEDGER'S (ledgerReadTimeout), and the opener is the
	// read-only one — the same two choices taskRowDeliverableErr makes, for the
	// same reasons (a pure read must outlast the SQLite busy wait, and must not
	// take a write lock in front of every other reader).
	ctx, cancel := context.WithTimeout(context.Background(), ledgerReadTimeout)
	defer cancel()
	db, err := openTasksDBReadOnly(ctx, memoryDBPath())
	if err != nil {
		return ""
	}
	defer db.Close()
	t, err := taskByID(ctx, db, taskID)
	if err != nil || t == nil {
		return ""
	}
	var d TaskDeliverableSpec
	if err := json.Unmarshal([]byte(t.Deliverable), &d); err != nil {
		return ""
	}
	return strings.TrimSpace(d.TargetBranch)
}

// ValidateTaskBranchName refuses a target branch git itself would reject,
// BEFORE the row is written (Rule 15: the submitter hears about the typo on
// argv, not hours later as a failed `checkout -b`).
//
// The criterion is git's own: `git check-ref-format refs/heads/<name>` — the
// same command git runs to decide whether the branch can exist. Two forms git
// accepts as a ref but no worker should ever be steered onto are refused by
// name as well: the leading dash (a name that starts with `-` is an argv
// OPTION to every command that takes it as a bare argument) and a spelling
// that already carries the `refs/` prefix (the ledger stores a branch NAME).
func ValidateTaskBranchName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("task submit: --branch needs a branch name — an empty value would silently mean the integration branch; omit the flag for the default")
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("task submit: branch name %q must not start with %q — git would parse it as an OPTION, not a branch", name, "-")
	}
	if strings.HasPrefix(name, "refs/") {
		return fmt.Errorf("task submit: branch name %q is a full ref path — pass the branch NAME (e.g. %q), not its ref path", name, strings.TrimPrefix(name, "refs/heads/"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), taskBranchValidateTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "check-ref-format", "refs/heads/"+name)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("task submit: branch name %q is not a valid git branch name (git check-ref-format: %s)", name, strings.TrimSpace(string(out)))
	}
	if name == "HEAD" {
		return fmt.Errorf("task submit: branch name %q is reserved by git", name)
	}
	return nil
}

// taskBranchValidateTimeout bounds the one-shot `git check-ref-format` probe
// inside ValidateTaskBranchName. Named (Rule 1): a probe must be bounded so a
// wedged environment cannot stall a submit.
const taskBranchValidateTimeout = 15 * time.Second
