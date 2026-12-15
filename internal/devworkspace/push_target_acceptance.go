// push_target_acceptance.go — is the declared delivery point a repository that
// will actually ACCEPT the branch this run pushes?
//
// THE DEFECT THIS ANSWERS (measured on hp, task 01a1df53, 2026-11-15 22:11:12):
// the clone channel read `dev_repo = /home/user/work/gopi` from the settings
// document, cloned it, built in the clone, and only then pushed — and the far
// end answered
//
//	! [remote rejected]     HEAD -> master (branch is currently checked out)
//	error: failed to push some refs to '/home/user/work/gopi'
//
// because on that host `dev_repo` names the host's OWN non-bare working tree
// with `master` checked out and `receive.denyCurrentBranch` at its default
// (`refuse`). Nothing in the channel looked at the destination before the push
// that was already most of the way through. The same declaration is HARMLESS on
// a host that sets `receive.denyCurrentBranch = updateInstead` (peer1 does), so
// the answer is not "this path is wrong" — it is a question about the DESTINATION'S
// git configuration, and it can be asked before the first clone.
//
// WHAT THIS IS NOT: a refusal. A delivery point that would reject the push is a
// configuration fact, and the fix may be on either side (declare a bare/peer
// destination, or set `updateInstead` there). So this reports the measured shape
// BY NAME, at the moment the channel is turned on, and the run keeps going: the
// measurement exists to be READ, not to take the decision away (PROJECT.md Rule
// 15 — a refusal must name its cause; Rule 35 — no new persistent dependency, so
// this is a probe on an existing path, never a hook, cron or daemon).
//
// THE PROBE IS BEHAVIOURAL, NOT A STRING TEST (Rule 31). It asks the destination
// repository itself, with `git rev-parse --is-bare-repository`, `git symbolic-ref`
// and `git config --get receive.denyCurrentBranch`. `git push --dry-run` is NOT
// usable here and is named so a later reader does not reach for it: measured on
// hp, `git push --dry-run /home/user/work/gopi HEAD:master` printed
// "Everything up-to-date" and never exercised `denyCurrentBranch` at all, because
// the objects were already there. A dry run is not evidence (see the epic).
package devworkspace

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// The names this probe reads and the values it distinguishes. Rule 1/13/14: the
// git spellings are taken from constants rather than typed inline, so the
// command this package says it ran and the command it did run cannot drift.
const (
	// gitRevParseVerb is declared once in ground_rebase.go and REFERENCED here
	// (Rule 13/14: a shared spelling is not re-typed). isBareRepoFlag answers
	// "is this destination a working tree or a bare repository" — the first half
	// of the shape.
	isBareRepoFlag = "--is-bare-repository"
	// gitSymbolicRefVerb / headShortFlag / headRefName answer "which branch is
	// checked out there" — the second half.
	gitSymbolicRefVerb = "symbolic-ref"
	headShortFlag      = "--short"
	headRefName        = "HEAD"
	// gitRevParseAbbrevRefFlag + detachedHeadName are the SECOND reading of "which
	// branch is checked out": `rev-parse --abbrev-ref HEAD` prints the branch name,
	// or the literal `HEAD` when the head is detached. It is what lets the probe
	// tell "detached" (a destination that ACCEPTS the push) apart from "the probe
	// did not answer" (a destination nobody has established anything about) —
	// without it the two would collapse into one sentence and the wrong one would
	// be reported for a target that works.
	gitRevParseAbbrevRefFlag = "--abbrev-ref"
	// gitConfigVerb / gitConfigGetFlag / denyCurrentBranchKey ask the ONE
	// setting that decides whether a push to a checked-out branch is accepted.
	gitConfigVerb        = "config"
	gitConfigGetFlag     = "--get"
	denyCurrentBranchKey = "receive.denyCurrentBranch"

	// The four values `receive.denyCurrentBranch` may hold. Anything the
	// destination does not SET reads as GitDenyCurrentBranchRefuse, because that
	// is git's own default when the key is absent.
	GitDenyCurrentBranchRefuse        = "refuse"
	GitDenyCurrentBranchIgnore        = "ignore"
	GitDenyCurrentBranchWarn          = "warn"
	GitDenyCurrentBranchUpdateInstead = "updateInstead"

	// gitStatusVerb / porcelainFlag ask the destination's WORKING TREE for its
	// tracked changes — the second half of the acceptance question, and the only
	// half `receive.denyCurrentBranch` alone cannot answer: updateInstead writes
	// the checked-out work tree, and git refuses that write when the tree carries
	// tracked changes. MEASURED 2026-11-24 (git 2.43.0, fixture repository with
	// updateInstead and `master` checked out):
	//
	//	clean tree              → `master -> master` accepted
	//	`?? untracked.txt` only → accepted (untracked paths do NOT block)
	//	`M  f.txt` (staged)     → ! [remote rejected] (Working directory has staged changes)
	//	` M f.txt` (unstaged)   → ! [remote rejected] (Working directory has unstaged changes)
	//
	// so the criterion is TRACKED changes, and an untracked file must not be
	// reported as rejecting (a false alarm trains a reader to ignore the report).
	gitStatusVerb = "status"
	porcelainFlag = "--porcelain"
	// untrackedStatusPrefix is git's porcelain marker for "this path is not
	// tracked" — the ONE class the clean criterion tolerates. It is the same
	// spelling `dirtyStatusLines` uses in devworkspace.go (the channel's own clean
	// gate), so the destination probe and the gate this channel enforces can never
	// disagree about what "clean" means (Rule 13/14).
	untrackedStatusPrefix = "??"

	// PushTargetRejectCheckedOutRefusedFmt / …DirtyWorktreeFmt are the two NAMED
	// reasons a destination refuses this push, rendered from the values that were
	// actually measured (Rule 15: a refusal that does not say WHY is the silent
	// failure this file exists to end). Arity of the first: branch, the value of
	// receive.denyCurrentBranch. Arity of the second: the offending porcelain
	// entry, the count of tracked changes, the value of the key.
	PushTargetRejectCheckedOutRefusedFmt = "a push of %q is refused by git itself: the destination is a " +
		"non-bare working tree with that very branch checked out and `%s`=%q (git's default when the key is " +
		"absent), so the far end answers `! [remote rejected] HEAD -> %s (branch is currently checked out)`"
	PushTargetRejectDirtyWorktreeFmt = "a push of the checked-out branch is refused by git itself: the " +
		"destination sets `%s`=%q (so it would write its working tree) but that tree carries %d tracked " +
		"change(s), starting with %q, and the far end answers `! [remote rejected] (Working directory has " +
		"staged/unstaged changes)`"

	// sshVerb and its two options: the probe must never block on a credential
	// prompt (a peer that asks is a configuration fact, not a hang).
	sshVerb              = "ssh"
	sshBatchModeOption   = "-o"
	sshBatchModeValue    = "BatchMode=yes"
	sshConnectTimeoutKey = "ConnectTimeout="
	// remoteProbeConnectSec is the ssh connect budget in seconds, and
	// remoteProbeTotalTimeout is the whole probe's budget: a peer that is simply
	// not there must not hold the dispatch up. Both are NAMED (Rule 1) rather
	// than appearing as literals at the call site.
	remoteProbeConnectSec   = 3
	remoteProbeTotalTimeout = 6 * time.Second

	// devRepoAliasSeparator is the `<alias>:` of a `peer1:/path` declaration.
	devRepoAliasSeparator = ":"
	// devRepoUnixPathPrefix distinguishes an absolute POSIX path from an alias
	// prefix: `/home/...` starts with `/`, an alias does not. A value carrying
	// `://` is an ordinary URL and is not split at all.
	devRepoUnixPathPrefix = "/"
	devRepoSchemeMarker   = "://"
)

// PushTargetAcceptance is the MEASURED answer to "will this delivery point accept
// the push the channel is about to make".
type PushTargetAcceptance struct {
	// Probed is false when the destination could not be asked at all (a peer
	// that did not answer, a path that is not a repository). An unasked question
	// is never reported as a clean bill of health (Rule 15).
	Probed bool
	// IsBare: a bare repository accepts any branch at any time, so it is never
	// the misdeclared shape.
	IsBare bool
	// CheckedOutBranch is the branch HEAD points at in the destination, empty
	// when HEAD is detached or the destination is bare.
	CheckedOutBranch string
	// DetachedHead reports the measured shape "a readable non-bare repository
	// whose HEAD names no branch" — which ACCEPTS any push, because there is no
	// checked-out branch for `receive.denyCurrentBranch` to protect.
	DetachedHead bool
	// DenyCurrentBranch is the destination's own value, or
	// GitDenyCurrentBranchRefuse when the key is absent (git's default).
	DenyCurrentBranch string
	// RejectsPush is THE VERDICT AT THIS INSTANT: the destination would refuse
	// the very push the channel is about to make. It is true in exactly two
	// measured shapes, and THE TWO ARE NOT THE SAME KIND OF FACT:
	//   - a non-bare tree with the pushed branch checked out whose
	//     receive.denyCurrentBranch refuses that push (git's default), and
	//   - a non-bare tree that WOULD accept it (`updateInstead`) but carries
	//     tracked changes, because updateInstead's write is refused just the same
	//     (measured 2026-11-24: staged and unstaged arms).
	RejectsPush bool
	// RejectsPushStructurally marks the FIRST of those two shapes: the
	// destination's own CONFIGURATION cannot take this push, so no later moment
	// changes the answer. Cleaning the tree, waiting, retrying, or having the row
	// commit more work all leave it refusing.
	//
	// THE DISTINCTION IS THE WHOLE POINT, and it is measured rather than stylistic
	// (epic 01a20d35, 2026-11-24). `RejectsPush` alone conflated "this repository
	// has no way to receive a push to its checked-out branch" with "this
	// repository is momentarily dirty" — and `ResolveDeliveryDestination` read the
	// conflation as the first, re-classified a project that HAS a git server as
	// class ② ("no git server"), and redirected its deliveries to a `task/<id>`
	// ref no merge path consumes. Measured on two consecutive rows (01a20cbe,
	// 01a20d23): status `completed`, `clone-channel: attempt 1/3: push accepted`,
	// and the integration branch never moved.
	RejectsPushStructurally bool
	// RejectsPushTransiently marks the SECOND shape: the destination WOULD accept
	// this push, and only its WORKING TREE — a state that outlives no commit — is
	// in the way. The answer is "not right now", never "not ever": once that tree
	// is clean the very same refspec lands, which is why the delivery keeps the
	// integration branch as its destination (Rule 15: the run's own refusal from
	// git is the error, not a channel-invented redirection).
	RejectsPushTransiently bool
	// RejectReason is the NAMED cause of RejectsPush, rendering the measured
	// values (empty when RejectsPush is false). It is what a caller's narration
	// carries, so the cause is never re-derived twice (Rule 14).
	RejectReason string
	// DirtyTracked is how many entries of the destination's `git status
	// --porcelain` are TRACKED changes (untracked `??` entries are not counted:
	// they do not block an updateInstead write, measured 2026-11-24).
	DirtyTracked int
	// DirtySample is the first tracked entry, quoted by the reason.
	DirtySample string
	// ProbeCost counts how many git invocations this probe made, so a caller that
	// now asks it on the RESOLVER path can state what the check costs instead of
	// guessing (the resolver runs it once per run).
	ProbeCost int
	// Note is the measured detail in one sentence, always filled when Probed,
	// so a reader sees the values the verdict was derived from.
	Note string
	// RemotesProbed reports that the destination's remote LIST was read. It is
	// its own flag because "no remote" and "could not read the remotes" are
	// different facts, and the local-integration shape turns on the first: an
	// unreadable list is an abstention, never "this project has no remote".
	RemotesProbed bool
	// RemoteCount is how many remotes the destination declares (measured with
	// `git remote`). A project with a remote has a delivery path of its own, so
	// merging into its local trunk is not this channel's decision to make
	// (delivery_local_integration.go).
	RemoteCount int
}

// PushTargetWarningTransientFmt is the warning for a TRANSIENT refusal: the
// destination's configuration accepts the push and only its working tree is in
// the way. Arity: the delivery point, the cause, the integration branch, the
// `updateInstead` key.
//
// THERE IS DELIBERATELY NO TRAILING `%s`. The structural arm below ends with the
// probe's note and THIS one used to — but `ProbePushTargetAcceptance` overwrites
// `Note` with `RejectReason` whenever it rejects, so the trailing argument was
// byte-identical to the CAUSE argument above it and a reader saw the whole
// sentence twice (measured 2026-11-24 against this host's dirty delivery tree;
// `TestTransientRefusalWarningStatesItsCauseOnce` pins it).
//
// THE ADVICE IS DELIBERATELY DIFFERENT FROM THE STRUCTURAL ARM'S, because the
// repair is: a reader told to "declare another destination" here would change a
// declaration that is already right (epic 01a20d35 — that misreading redirected
// two rows' deliveries to a ref no merge path consumes).
const PushTargetWarningTransientFmt = "clone channel: the declared delivery point %s will reject " +
	"this run's push RIGHT NOW, but NOT because it cannot take it — %s. Its configuration is what a " +
	"destination with a git server sets, and the SAME push of %s lands as soon as its working tree is " +
	"clean; only that tree's present contents stand in the way. So this run keeps the integration " +
	"branch as its destination and attempts the push as declared: git's own refusal names the tree and " +
	"the path, and the repair is to make that tree clean — `git -C <that destination> status` and " +
	"commit or restore what it reports — not to re-declare `%s`, which is already correct, and not to " +
	"redirect the work to a task branch no merge path consumes."

// PushTargetWarning is the NAMED report a run emits at dispatch time when the
// declared delivery point would reject its own push. It is a sentence a human
// reads in the run log, so it states the measured values, the consequence the
// far end produced the last time, and both ways out.
//
// The CAUSE comes from the probe (RejectReason), never re-derived here: a
// destination can refuse the push in two different ways — a refusing
// `receive.denyCurrentBranch`, or a checked-out tree with tracked changes under
// `updateInstead` — and a warning that printed only one of them would send a
// reader to fix the wrong half (Rule 14/15).
//
// THE TWO SHAPES GET DIFFERENT ADVICE, for the same reason: the first is a fact
// about the destination's configuration and is repaired by changing it, the second
// is a fact about one moment and is repaired by cleaning one tree.
func PushTargetWarning(devRepo string, res PushTargetAcceptance) string {
	cause := res.RejectReason
	if cause == "" {
		cause = res.Note
	}
	if res.RejectsPushTransiently {
		return fmt.Sprintf(PushTargetWarningTransientFmt, devRepo, cause, DefaultBranch,
			denyCurrentBranchKey)
	}
	return fmt.Sprintf(
		"clone channel: the declared delivery point %s will REJECT this run's push — %s. "+
			"This arrives AFTER the clone, the pull and the build, and a delivery leg "+
			"cannot win it by retrying. Two ways out, both configuration: declare a "+
			"destination that is bare or is not checked out on %s, or make that "+
			"destination able to receive — `%s = %s` in its own configuration (peer1 "+
			"sets exactly that) AND a clean working tree there, because `%s` refuses "+
			"to write a tree that carries tracked changes. %s",
		devRepo, cause, DefaultBranch,
		denyCurrentBranchKey, GitDenyCurrentBranchUpdateInstead,
		GitDenyCurrentBranchUpdateInstead, res.Note)
}

// ProbePushTargetAcceptance asks the DELIVERY POINT ITSELF whether it would accept
// a push of branch `branch`. `devRepo` is the declaration exactly as the settings
// document carries it — either a local path or `<alias>:<path>`.
//
// It never fails: an unanswerable destination comes back with Probed=false and the
// reason in Note, because "I could not ask" is a different finding from "it will
// refuse" and swallowing that difference is the silent failure this whole epic is
// about (Rule 15).
func ProbePushTargetAcceptance(ctx context.Context, devRepo, branch string) PushTargetAcceptance {
	var res PushTargetAcceptance
	devRepo = strings.TrimSpace(devRepo)
	if devRepo == "" {
		res.Note = "no delivery point is declared, so there is nothing to ask"
		return res
	}
	if branch == "" {
		branch = DefaultBranch
	}

	// Where to run the probe, and the directory to ask about inside it.
	probeDir, repoDir := probeLocation(devRepo)

	probeCtx, cancel := context.WithTimeout(ctx, remoteProbeTotalTimeout)
	defer cancel()

	// ① bare or working tree?
	res.ProbeCost++
	if isBare, ok := probeGitBool(probeCtx, probeDir, repoDir, isBareRepoFlag); ok {
		res.IsBare = isBare
	} else {
		res.Note = fmt.Sprintf(
			"the delivery point %s could not be asked whether it is a bare repository "+
				"(the probe did not answer), so this run has NOT established that it "+
				"would accept the push", devRepo)
		return res
	}
	// ② the destination's REMOTES: a project with one has a delivery path of its
	// own, which is what the local-integration shape (delivery_local_integration.go)
	// needs to know. It is a read of the local config and costs no network, so it is
	// taken here rather than by a second probe.
	res.ProbeCost++
	if remotes, ok := probeGitString(probeCtx, probeDir, repoDir, gitRemoteVerb); ok {
		res.RemotesProbed = true
		res.RemoteCount = len(strings.Fields(remotes))
	}
	if res.IsBare {
		res.Probed = true
		res.Note = fmt.Sprintf("the delivery point %s is a bare repository, which accepts %s at any time",
			devRepo, branch)
		return res
	}

	// ② which branch is checked out there?
	res.ProbeCost++
	checkedOut, headOK := probeGitString(probeCtx, probeDir, repoDir,
		gitSymbolicRefVerb, headShortFlag, headRefName)
	res.CheckedOutBranch = strings.TrimSpace(checkedOut)
	if !headOK || res.CheckedOutBranch == "" {
		// A readable NON-BARE repository whose HEAD names no branch has a DETACHED
		// head, and git accepts a push of any branch into such a destination
		// (there is no checked-out branch for `receive.denyCurrentBranch` to
		// protect). The two shapes are told apart by asking git the second way —
		// `rev-parse --abbrev-ref HEAD` answers the literal `HEAD` for a detached
		// head and fails when there is no repository to read at all — and the
		// distinction matters: reporting a detached destination as "unestablished"
		// would decline a target that will in fact accept the push.
		res.ProbeCost++
		abbrev, abbrevOK := probeGitString(probeCtx, probeDir, repoDir,
			gitRevParseVerb, gitRevParseAbbrevRefFlag, headRefName)
		if !abbrevOK || strings.TrimSpace(abbrev) != headRefName {
			res.Note = fmt.Sprintf(
				"the delivery point %s is a non-bare repository but its HEAD could not be read "+
					"(`%s %s %s` and `%s %s %s` both declined), so this run has NOT established "+
					"whether it would accept a push of %q",
				devRepo, gitSymbolicRefVerb, headShortFlag, headRefName,
				gitRevParseVerb, gitRevParseAbbrevRefFlag, headRefName, branch)
			return res
		}
		res.Probed = true
		res.DetachedHead = true
		res.Note = fmt.Sprintf(
			"the delivery point %s is a non-bare repository with a DETACHED head (no branch "+
				"checked out), which accepts a push of %s — there is no checked-out branch "+
				"for `%s` to refuse", devRepo, branch, denyCurrentBranchKey)
		return res
	}

	// ③ the destination's own setting; absent means git's default.
	res.ProbeCost++
	deny, denyOK := probeGitString(probeCtx, probeDir, repoDir,
		gitConfigVerb, gitConfigGetFlag, denyCurrentBranchKey)
	res.DenyCurrentBranch = strings.TrimSpace(deny)
	if !denyOK || res.DenyCurrentBranch == "" {
		res.DenyCurrentBranch = GitDenyCurrentBranchRefuse
	}

	// ④ THE WORKING TREE, and it is asked ONLY when the branch this run pushes is
	// the one checked out: a destination holding some OTHER branch cannot have
	// its own tree written by this push, so its dirt is somebody else's business
	// and must not be reported as a refusal.
	//
	// An unreadable tree is UNKNOWN, and unknown never means clean (Rule 15): the
	// note says the acceptance of the updateInstead write was NOT established.
	treeKnown := true
	if res.CheckedOutBranch == branch {
		res.ProbeCost++
		porcelain, ok := probeGitString(probeCtx, probeDir, repoDir, gitStatusVerb, porcelainFlag)
		if ok {
			res.DirtyTracked, res.DirtySample = countTrackedChanges(porcelain)
		} else {
			treeKnown = false
		}
	}
	res.Probed = true

	// THE VERDICT. Each arm is decided by a value measured above, and each names
	// its own cause so a caller never has to reconstruct which half fired.
	switch {
	case res.CheckedOutBranch != branch:
		res.Note = fmt.Sprintf(
			"measured at %s: bare=%t, %s checked out=%q (not the pushed %q), `%s`=%q",
			devRepo, res.IsBare, headRefName, res.CheckedOutBranch, branch,
			denyCurrentBranchKey, res.DenyCurrentBranch)
	case res.DenyCurrentBranch == GitDenyCurrentBranchRefuse:
		res.RejectsPush = true
		// STRUCTURAL: the destination's configuration itself refuses a push of its
		// own checked-out branch. Nothing the run or its agent can do — cleaning
		// the tree, committing, waiting, retrying — changes this answer; only a
		// change to the DESTINATION can.
		res.RejectsPushStructurally = true
		res.RejectReason = fmt.Sprintf(PushTargetRejectCheckedOutRefusedFmt,
			branch, denyCurrentBranchKey, res.DenyCurrentBranch, branch)
	case !treeKnown:
		// An unreadable tree is only DECISIVE where the setting promises to write
		// it. Measured (this arm's first version applied the question to every
		// non-bare destination and turned an `ignore` destination with one dirty
		// file into a false "will reject"): `ignore` updates the ref and never
		// touches the tree, `warn` accepts and says so, and `refuse` was answered
		// above — only `updateInstead` refuses a tree it would have to overwrite.
		// So on the other values an unreadable tree is reported and not acted on,
		// and on `updateInstead` it is an UNESTABLISHED answer, never a pass.
		if res.DenyCurrentBranch == GitDenyCurrentBranchUpdateInstead {
			res.Note = fmt.Sprintf(
				"measured at %s: bare=%t, %s checked out=%q, `%s`=%q, but the working tree "+
					"could NOT be read — so this run has NOT established that the %q write "+
					"would be accepted",
				devRepo, res.IsBare, headRefName, res.CheckedOutBranch,
				denyCurrentBranchKey, res.DenyCurrentBranch, res.DenyCurrentBranch)
			break
		}
		res.Note = fmt.Sprintf(
			"measured at %s: bare=%t, %s checked out=%q, `%s`=%q, working tree unreadable — "+
				"which cannot refuse a push under this setting, since only `%s` writes the tree",
			devRepo, res.IsBare, headRefName, res.CheckedOutBranch,
			denyCurrentBranchKey, res.DenyCurrentBranch, GitDenyCurrentBranchUpdateInstead)
	case res.DirtyTracked > 0 && res.DenyCurrentBranch != GitDenyCurrentBranchUpdateInstead:
		// THE SECOND SEMANTIC CORRECTION, and it is the same fact as the arm
		// above: a destination with tracked changes accepts the push under
		// `ignore` (the ref moves, the tree is left alone) and under `warn` it is
		// accepted with a message. Only `updateInstead` has to write the
		// checked-out tree and therefore refuses a tree carrying tracked changes.
		res.Note = fmt.Sprintf(
			"measured at %s: bare=%t, %s checked out=%q, `%s`=%q, tracked changes in that tree=%d "+
				"(which cannot refuse a push: only `%s` writes the tree)",
			devRepo, res.IsBare, headRefName, res.CheckedOutBranch,
			denyCurrentBranchKey, res.DenyCurrentBranch, res.DirtyTracked,
			GitDenyCurrentBranchUpdateInstead)
	case res.DirtyTracked > 0:
		res.RejectsPush = true
		// TRANSIENT: this destination WOULD take the push — its setting promises to
		// write the checked-out tree — and only that tree's current contents stand
		// in the way. The moment is what refuses, not the configuration: the very
		// same refspec lands once the tree is clean, so a channel that answered
		// this by changing its DESTINATION would be answering a temporary fact
		// with a permanent one (epic 01a20d35: that is the misclassification that
		// sent two completed rows to `task/<id>`).
		res.RejectsPushTransiently = true
		res.RejectReason = fmt.Sprintf(PushTargetRejectDirtyWorktreeFmt,
			denyCurrentBranchKey, res.DenyCurrentBranch, res.DirtyTracked, res.DirtySample)
	default:
		res.Note = fmt.Sprintf(
			"measured at %s: bare=%t, %s checked out=%q, `%s`=%q, tracked changes in that tree=%d",
			devRepo, res.IsBare, headRefName, res.CheckedOutBranch,
			denyCurrentBranchKey, res.DenyCurrentBranch, res.DirtyTracked)
	}
	if res.RejectsPush {
		res.Note = res.RejectReason
	}
	return res
}

// countTrackedChanges reads `git status --porcelain` output and answers how many
// entries are TRACKED changes, plus the first one quoted.
//
// The distinction is measured, not stylistic (2026-11-24, git 2.43.0): an
// untracked path does not block an `updateInstead` write, while a staged or
// unstaged change does. The status codes are the first two characters of each
// porcelain line; a line whose codes are both `??` is an untracked entry.
func countTrackedChanges(porcelain string) (count int, sample string) {
	for _, line := range strings.Split(porcelain, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, untrackedStatusPrefix) {
			continue
		}
		count++
		if sample == "" {
			sample = line
		}
	}
	return count, sample
}

// probeLocation splits a delivery-point declaration into (where the git command
// runs, which directory it asks about).
//
//   - ""                  → the local repository named by the path, asked in place
//   - "<alias>:<path>"    → run on <alias> over ssh, asking about <path>
//
// A URL (`ssh://…`, `https://…`) is answered as the local case with the probe
// running nowhere useful, which surfaces as Probed=false — an honest "not asked"
// rather than a guess about a remote host we have no shell on.
func probeLocation(devRepo string) (probeDir, repoDir string) {
	if !strings.Contains(devRepo, devRepoSchemeMarker) {
		if idx := strings.Index(devRepo, devRepoAliasSeparator); idx > 0 {
			alias := devRepo[:idx]
			rest := devRepo[idx+1:]
			// An absolute path never contains the separator before its first
			// slash, so this only splits on a real `<alias>:` prefix.
			if alias != "" && !strings.HasPrefix(alias, devRepoUnixPathPrefix) {
				return alias, rest
			}
		}
	}
	return "", devRepo
}

// probeGitString runs one git query against the destination and returns its
// trimmed stdout. ok=false means the probe could not answer, which callers must
// treat as UNKNOWN and never as a negative (Rule 15).
func probeGitString(ctx context.Context, probeDir, repoDir string, args ...string) (string, bool) {
	out, err := probeGit(ctx, probeDir, repoDir, args...)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(out), true
}

// probeGitBool is probeGitString for the yes/no questions, spelled separately so
// a caller cannot accidentally read "" as false.
func probeGitBool(ctx context.Context, probeDir, repoDir string, flag string) (bool, bool) {
	out, ok := probeGitString(ctx, probeDir, repoDir, gitRevParseVerb, flag)
	if !ok {
		return false, false
	}
	switch strings.TrimSpace(out) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

// probeGit is the ONE place the probe becomes a command. A local destination is
// asked in place; a remote one is asked through ssh with BatchMode and a connect
// budget, so a peer that wants a password is a reported fact, not a stall.
func probeGit(ctx context.Context, probeDir, repoDir string, args ...string) (string, error) {
	gitArgs := append([]string{"-C", repoDir}, args...)
	if probeDir == "" {
		return run(ctx, "", "git", gitArgs...)
	}
	sshArgs := []string{
		sshBatchModeOption, sshBatchModeValue,
		sshBatchModeOption, sshConnectTimeoutKey + fmt.Sprint(remoteProbeConnectSec),
		probeDir,
		"git",
	}
	sshArgs = append(sshArgs, gitArgs...)
	return run(ctx, "", sshVerb, sshArgs...)
}
