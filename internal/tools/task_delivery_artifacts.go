// task_delivery_artifacts.go — the SECOND delivery shape: a row whose
// deliverable is the FILES its run wrote under its own session directory, not a
// git commit.
//
// WHY THIS ARM EXISTS (operator ruling 2026-12-05, after row
// 01a242f6-8a6c-7ccd-9dd3-99691dc578bd). That row's real work was 2401 map
// files installed on disk and backed up under /home/user/workspace/h3m-i18n —
// no commit in any repository. delivery proof measured "zero commits" (its two
// zero-witnesses were right: the tip WAS the ground's cut point) and REFUSED the
// `completed` writeback, so the row sat `in_progress` with its holder gone until
// an operator waived it with --force. The operator's verdict: the design assumed
// every deliverable is a clean git repo pushed to master, while "运维性质" work —
// big files, loose files — has no business in a repository at all.
//
// THE TWO SHAPES, AND WHY "MEASURED ZERO" MUST NOT LEARN TO PASS. The git shape
// keeps the guard row 01a21086 bought: a row that names a repository and made no
// commit there is REFUSED, because the success terminal would be a claim about
// work that was never made. This arm does not touch that path — it fires ONLY for
// a row that DECLARES the artifact shape in its own deliverable blob
// ({"kind":"artifacts"}), which is a statement the submitter makes before the
// run starts, never an inference the proof makes after it. A row that declares
// nothing keeps being measured against its repository.
//
// WHAT IT MEASURES, and why each half is load bearing:
//
//	the DIRECTORY  the row's OWN declared artifacts_dir when it names one, and
//	               <gopi-dir>/sessions/<task-id>/artifacts otherwise (resolved
//	               through taskSessionDir — the ONE resolution of the sessions
//	               tree, which is keyed by the LEDGER id — plus
//	               sessionlayout.ArtifactsDirName, the ONE spelling of the
//	               subdirectory, shared with the chat write boundary and
//	               internal/replay). Never a path derived from where the binary
//	               runs (operator's constraint, 2026-12-05).
//	               THE DECLARED DIRECTORY (2026-12-12, row 01a266a1 and the
//	               471-row `[closeout-refused]` census behind it): the shape was
//	               right and its LOCATION was hard-wired, so a deliverable that
//	               already lives on disk — 100 .h3m maps under
//	               /home/user/diabloforum/maps/2026-12-12/, an installed tree, a
//	               backup directory — had no shape at all. `kind` says WHICH
//	               measurement to take; `artifacts_dir` says in which directory;
//	               neither is a third shape, and neither changes the criterion
//	               below by one character.
//	the FILES      regular, NON-EMPTY files directly in it. An empty file is not
//	               a deliverable — a `.gitkeep`-style marker or a file a run
//	               created and never wrote would otherwise read as "delivered".
//	the WINDOW     each file's mtime is compared with the row's EARLIEST attempt
//	               start (deliveryProofRowStart — the same bound the produced-tip
//	               witness uses, and for the same measured reason: a resumed row
//	               reuses its ground, its branch AND its session directory, so a
//	               first attempt's artifacts are this row's own work).
//
// AND THE ZERO IS A MEASUREMENT, NEVER AN ABSTENTION. A declared-artifacts row
// whose directory is absent, holds no file, or holds only files older than the
// row's own work produced nothing — that is read off the disk, so it lands in
// deliveryProofProducedNothing and the existing REFUSE semantics apply unchanged
// (including the operator's recorded --force waiver). What is NOT measured
// (a row with no readable execution clock, an unreadable directory) stays
// `unverified`, which the refusal lets through: refusing what could not be
// measured is what wedged row 01a183fa, and that direction is unchanged here.
//
// NO NEW DEPENDENCY (Rule 35). The artifacts live in the sessions tree that
// already exists and is already saved; its reclaim owner is the EXISTING
// sessions-tree sweeper (internal/scratch's declared session rows, which collect
// only aged, unheld containers) — this arm adds no table, no process, no
// reclaimer and no config key. It adds one field to a JSON blob that already had
// an extension point and one flag on `task submit`.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nickhuang99/gopi/internal/sessionlayout"
)

// TaskDeliverableKindArtifacts is the ONE spelling of "this row's deliverable is
// the files under its session directory's artifacts tree" (Rule 1b/13: the value
// is compared against a stored blob field, so it is a constant with a single
// definition site, referenced by the submit renderer, the submit flag's
// validation, the show renderer and this arm).
const TaskDeliverableKindArtifacts = "artifacts"

// taskArtifactsNoteFmt is the ONE sentence a delivered artifact row writes onto
// its trail: the directory, the count, and the newest file, so a reviewer can
// look at exactly what was measured without re-running the arm.
const taskArtifactsNoteFmt = "row %s: the declared file-artifact deliverable is delivered — %d non-empty file(s) " +
	"under %s, the newest being %s"

// taskArtifactsZeroNoteFmt is the MEASURED-ZERO sentence for this shape. It is a
// sibling of deliveryProofZeroNote (not a reuse: that one is about a commit tip),
// and it names the directory it asked, because "produced nothing" without the
// path is unactionable for the operator who has to decide whether to waive it.
const taskArtifactsZeroNoteFmt = "delivery proof for %s (kind %s) MEASURED NOTHING TO DELIVER: %s — " +
	"the zero was measured on the disk, not assumed, so the success terminal is REFUSED while no artifact " +
	"of this run exists (the operator's --force waiver releases it and is recorded)"

// taskArtifactsUnreadableFmt is the honest non-answer: the shape WAS declared,
// but the measurement could not be taken. It never refuses.
const taskArtifactsUnreadableFmt = "delivery proof for %s (kind %s) NOT judged: %s — the question was never " +
	"answered, which is not the same as an answer of \"it did not land\""

// taskArtifactsDirForTask returns the artifacts directory a declared-artifacts
// row's deliverable lives in: the row's OWN declared directory when it named
// one, and <gopi-dir>/sessions/<task-id>/artifacts otherwise.
//
// THE DECLARED DIRECTORY IS THE WHOLE POINT OF CHANGING THIS READER (row
// 01a266a1, 2026-12-12; the 471-row census behind it). When the SHAPE was added
// on 2026-12-05 the directory was hard-wired to the session tree, so a
// deliverable that already lives on disk — 100 .h3m maps under
// /home/user/diabloforum/maps/2026-12-12/, an installed tree, a backup
// directory — had no shape at all and the close-out measured a directory the
// run never used. The declaration is still an explicit statement by a caller,
// never an inference: nothing here scans, guesses or searches.
//
// The DEFAULT branch resolves through taskSessionDir, so the tree, the id shape
// gate and the legacy migration are still the SAME ones every other task asset
// goes through (Rule 14: a second join here would be a second answer to "where
// does a task's own output live"). Neither branch creates anything: this arm
// only ever reads.
func taskArtifactsDirForTask(taskID string) (string, error) {
	if declared := taskRowDeliverableArtifactsDir(taskID); declared != "" {
		return declared, nil
	}
	dir, err := taskSessionDir(taskID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, sessionlayout.ArtifactsDirName), nil
}

// taskRowDeliverableArtifactsDir reads the row's declared artifact DIRECTORY
// ("" when the row declares none, or the ledger cannot be read).
//
// It is the per-field sibling of taskRowDeliverableKind: same lenient contract,
// same ONE reader of the blob, so "no declaration" and an unreadable ledger both
// answer "" and the caller falls through to the default under the session tree —
// the pre-existing behaviour for every row that predates this field.
func taskRowDeliverableArtifactsDir(taskID string) string {
	if strings.TrimSpace(taskID) == "" {
		return ""
	}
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
	return strings.TrimSpace(d.ArtifactsDir)
}

// taskRowDeliverableKind reads the row's declared deliverable KIND ("" when the
// row records none, or the ledger cannot be read).
//
// It is the per-field sibling of taskRowDeliverableRepo: same lenient contract,
// same ONE reader of the blob, so "no declaration" and "an unreadable ledger"
// both answer "" and the caller falls through to the git arm — which is the
// pre-existing behaviour for every row that predates this field.
func taskRowDeliverableKind(taskID string) string {
	if strings.TrimSpace(taskID) == "" {
		return ""
	}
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
	return strings.TrimSpace(d.Kind)
}

// taskDeliverableDeclaresArtifacts reports whether a deliverable JSON blob
// declares the artifact shape. Pure and exported to the package only: the
// submit renderer, the show renderer and the proof arm all ask THIS predicate,
// so the spelling of the value cannot drift between the writer and the readers.
func taskDeliverableDeclaresArtifacts(deliverableJSON string) bool {
	if strings.TrimSpace(deliverableJSON) == "" {
		return false
	}
	var d TaskDeliverableSpec
	if err := json.Unmarshal([]byte(deliverableJSON), &d); err != nil {
		return false
	}
	return strings.TrimSpace(d.Kind) == TaskDeliverableKindArtifacts
}

// taskArtifactFiles is what the measurement found on the disk.
type taskArtifactFiles struct {
	// Present lists the file names that count as deliverables (regular,
	// non-empty), sorted so the note is stable across runs.
	Present []string
	// Stale lists names that are non-empty but were last written BEFORE this
	// row began working — somebody else's files in a reused directory.
	Stale []string
	// Ignored counts entries that are not deliverables at all (directories,
	// zero-byte markers, dotfiles).
	Ignored int
	// DirExists records whether the directory was there at all.
	DirExists bool
	// Newest is the most recently modified deliverable's name ("" when none).
	Newest string
}

// taskArtifactsMeasure reads one row's artifacts directory and classifies what it
// holds against the row's own execution window.
//
// ok=false with a reason means the measurement could not be taken (no readable
// clock, an unreadable directory) — the caller then answers `unverified`, never a
// refusal. ok=true with zero Present means the zero was MEASURED.
func taskArtifactsMeasure(taskID, dir string) (found taskArtifactFiles, why string, ok bool) {
	start, clockSource, clockOK := deliveryProofRowStart(taskID)
	if !clockOK {
		return found, fmt.Sprintf("row %s carries no readable execution clock (created_at / claimed_at / "+
			"in_progress_at all empty and no in_progress transition on its trail), so which files it wrote "+
			"cannot be told from files that were already there", taskID), false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			// THE MEASURED ZERO, FIRST SHAPE: the directory this row's deliverable
			// would live in was never created. That is a fact about the disk.
			return found, fmt.Sprintf("the declared artifacts directory %s does not exist, so this run wrote "+
				"no file there", dir), true
		}
		return found, fmt.Sprintf("the declared artifacts directory %s could not be read: %v", dir, err), false
	}
	found.DirExists = true
	limit := start - deliveryProofClockSkewSeconds
	newestMod := 0.0
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			found.Ignored++
			continue
		}
		info, ierr := e.Info()
		if ierr != nil || info.IsDir() {
			found.Ignored++
			continue
		}
		if info.Size() <= 0 {
			// An empty file is not a deliverable (see the header): a run that
			// created a path and never wrote it produced nothing.
			found.Ignored++
			continue
		}
		mod := float64(info.ModTime().Unix())
		if mod < limit {
			found.Stale = append(found.Stale, name)
			continue
		}
		found.Present = append(found.Present, name)
		if mod >= newestMod {
			newestMod = mod
			found.Newest = name
		}
	}
	sort.Strings(found.Present)
	sort.Strings(found.Stale)
	if len(found.Present) == 0 {
		if len(found.Stale) > 0 {
			return found, fmt.Sprintf("%s holds %d non-empty file(s) but every one of them was last written "+
				"before this row began working (%s), so none of them is this run's artifact (%s)",
				dir, len(found.Stale), clockSource, strings.Join(found.Stale, ", ")), true
		}
		if found.Ignored > 0 {
			return found, fmt.Sprintf("%s holds %d entr(ies) and not one of them is a non-empty file "+
				"(directories, zero-byte markers and dotfiles are not deliverables)", dir, found.Ignored), true
		}
		return found, fmt.Sprintf("%s is empty, so this run wrote no file there", dir), true
	}
	return found, "", true
}

// deliveryProofArtifacts is the arm itself: it answers a declared-artifacts row
// from the disk and leaves every other row untouched.
//
// handled=false means the row does not declare the artifact shape — the caller
// then runs the git measurement exactly as before, which is what keeps row
// 01a21086's zero-commit guard intact for every repo-bearing row.
func deliveryProofArtifacts(out deliveryProofOutcome, taskID string) (deliveryProofOutcome, bool) {
	if taskRowDeliverableKind(taskID) != TaskDeliverableKindArtifacts {
		return out, false
	}
	dir, err := taskArtifactsDirForTask(taskID)
	if err != nil {
		out.State = deliveryProofUnverified
		out.Note = fmt.Sprintf(taskArtifactsUnreadableFmt, taskID, TaskDeliverableKindArtifacts,
			fmt.Sprintf("the row's session directory could not be resolved: %v", err))
		return out, true
	}
	found, why, ok := taskArtifactsMeasure(taskID, dir)
	switch {
	case !ok:
		out.State = deliveryProofUnverified
		out.Note = fmt.Sprintf(taskArtifactsUnreadableFmt, taskID, TaskDeliverableKindArtifacts, why)
		return out, true
	case len(found.Present) == 0:
		out.State = deliveryProofProducedNothing
		out.Note = fmt.Sprintf(taskArtifactsZeroNoteFmt, taskID, TaskDeliverableKindArtifacts, why)
		return out, true
	}
	out.State = deliveryProofDelivered
	out.Artifacts = found.Present
	out.ArtifactsDir = dir
	out.Note = fmt.Sprintf(taskArtifactsNoteFmt, taskID, len(found.Present), dir, found.Newest)
	if len(found.Stale) > 0 {
		// SAID, never silently dropped (Rule 15): a directory that also holds
		// files older than this row is a reused directory, and the reader should
		// know the count measured excludes them.
		out.Note += fmt.Sprintf(" (%d older file(s) in the same directory were not counted as this run's work: %s)",
			len(found.Stale), strings.Join(found.Stale, ", "))
	}
	return out, true
}
