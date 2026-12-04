package devworkspace

// upstream_hop.go — THE SECOND HOP of a clone-channel delivery.
//
// THE DEFECT THIS CLOSES (measured 2026-12-01 on this host): a clone-channel
// delivery is TWO pushes, not one, and only the first had an executor.
//
//	ground (workspace/<task-id>) --push--> delivery target (/home/user/work/github/gopi)
//	delivery target             --push--> its OWN declared upstream (git@github.com:…)
//
// `publishGround` performs the first and `pushLandedOnPeer` PROVES it: the
// destination's `refs/heads/<base>` now carries this run's commit. Both are true
// statements about the LOCAL export repository, so the row closes `completed`
// carrying `clone-channel: attempt 1/3: push accepted` — while the ref the
// public sees never moved. Measured on the same day:
//
//	$ git -C /home/user/work/github/gopi rev-parse --short master          → a5b9731d
//	$ git -C /home/user/work/github/gopi config --get branch.master.remote → origin
//	$ git -C /home/user/work/github/gopi ls-remote origin refs/heads/master → f97dbfaf
//
// The destination DECLARED its own upstream (`branch.<base>.remote` resolves) and
// nothing ever read that declaration. This file reads it and takes the hop in the
// SAME delivery attempt, so one close-out covers both pushes.
//
// WHY THE HOP IS CONDITIONAL, AND WHY THE CONDITION IS A MEASUREMENT (Rule 15):
// most delivery targets have no upstream of their own — a server's own checkout
// IS the end of the line (`gopi config show` renders that as "delivers into
// itself"). So the hop runs only when three things are MEASURED, each with its own
// abstention sentence when it is not:
//
//	① the delivery target is a LOCAL checkout this process can run git in;
//	② it declares `branch.<base>.remote` (and the remote resolves to a URL);
//	③ the push target passes internal/pushfence (the one test fence).
//
// A FAILED HOP IS A BLOCKER, NEVER A SILENT SUCCESS. It comes back with
// BlockerKindUpstream, which no caller maps to "nothing to deliver" or "already
// delivered", so the row goes down the ordinary BLOCKED path and carries
// tools.DeliveryDidNotLandReasonPref — the row stays OPEN, which is the truth:
// the commit is in the export repository and NOT at the public destination.

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/nickhuang99/gopi/internal/pushfence"
)

const (
	// branchRemoteKeyFmt / branchMergeKeyFmt are git's own per-branch upstream
	// declaration. They are the ONLY source of "where does this destination
	// deliver to" — never a settings key, never a guess at `origin` (a repo may
	// name its upstream anything).
	branchRemoteKeyFmt = "branch.%s.remote"
	branchMergeKeyFmt  = "branch.%s.merge"

	// fileURLPrefix is the scheme a `file://` remote carries; it is stripped so
	// the path can be compared and used as a directory.
	fileURLPrefix = "file://"

	// upstreamHopLocalRemote is git's spelling for "this branch's upstream is a
	// LOCAL branch of the same repository". There is no push to take, so the hop
	// abstains and says so instead of pushing somewhere invented.
	upstreamHopLocalRemote = "."

	// The sentences this leg prints. Each states what it MEASURED, because a hop
	// that did not run must never read like a hop that succeeded (Rule 15).
	upstreamHopAbsentFmt = "upstream hop: %s declares no upstream for %q (`%s` answered nothing), " +
		"so the delivery target is the end of the line — nothing was owed past it"
	upstreamHopNotLocalFmt = "upstream hop: the delivery target %q is not a local checkout this " +
		"process can run git in, so whether %s would reach its own origin was NOT measured here"
	upstreamHopLocalBranchFmt = "upstream hop: %s declares `%s`=%q for %q — a local branch, not a " +
		"remote — so there is no push to take"
	upstreamHopDoneFmt    = "upstream hop: pushed %s to %s (%s) after the first hop landed"
	upstreamHopAlreadyFmt = "upstream hop: %s already carries %s at %s, so the delivery is at both " +
		"ends — nothing was pushed"
	upstreamHopStepFmt   = "git -C %s push %s %s"
	upstreamHopLandedFmt = "the upstream %s answered %s for %s, not the %s this hop pushed " +
		"(the push exited 0 and the ref did not move there)"
)

// upstreamHop takes the SECOND push of a delivery attempt: from the repository the
// first hop landed in, to the upstream THAT repository declares for its own base
// branch.
//
// It runs ONLY after the first hop has been proven landed (`pushLandedOnPeer`), so
// a failed first hop still reports its own truth. It answers three shapes, the
// same three AttemptDelivery's callers already understand:
//
//	(nil, nil)  — nothing owed (no declaration, not a local target, a local
//	              upstream) or the hop landed; the log says which.
//	(blk, nil)  — the hop was REFUSED: the destination is fine, the delivery is not
//	              at the public end. Never an error, because the workspace's work is
//	              intact and the failing step is a push.
//	(nil, err)  — the question could not be ANSWERED at all (a destination whose
//	              base branch cannot be read), which is not about the work either.
func upstreamHop(ctx context.Context, cfg Config, dir, base string) (*Blocker, error) {
	target := strings.TrimSpace(deliveryOriginURL(ctx, dir, cfg.DevRepo))
	dest := upstreamLocalCheckout(target)
	if dest == "" {
		upstreamHopNote(cfg.Log, fmt.Sprintf(upstreamHopNotLocalFmt, target, base))
		return nil, nil
	}
	remote, ok := upstreamConfigValue(ctx, dest, fmt.Sprintf(branchRemoteKeyFmt, base))
	if !ok || remote == "" {
		upstreamHopNote(cfg.Log, fmt.Sprintf(upstreamHopAbsentFmt, dest, base,
			fmt.Sprintf(branchRemoteKeyFmt, base)))
		return nil, nil
	}
	if remote == upstreamHopLocalRemote {
		upstreamHopNote(cfg.Log, fmt.Sprintf(upstreamHopLocalBranchFmt, dest,
			fmt.Sprintf(branchRemoteKeyFmt, base), remote, base))
		return nil, nil
	}
	// THE REMOTE-SIDE BRANCH: git records it as `refs/heads/<name>`, and a
	// declaration that names none means "the same name on the remote".
	remoteBranch := strings.TrimSpace(base)
	if merge, mok := upstreamConfigValue(ctx, dest, fmt.Sprintf(branchMergeKeyFmt, base)); mok && merge != "" {
		remoteBranch = strings.TrimPrefix(merge, refsHeadsPrefix)
	}
	url, uerr := runCommand(ctx, dest, gitBinary, gitRemoteVerb, gitGetURLVerb, remote)
	if uerr != nil {
		return &Blocker{
			Kind: BlockerKindUpstream,
			Step: fmt.Sprintf(upstreamHopStepFmt, dest, remote, base),
			Words: fmt.Sprintf("the destination declares `%s`=%q but that remote does not resolve in %s (%v)",
				fmt.Sprintf(branchRemoteKeyFmt, base), remote, dest, uerr),
		}, nil
	}
	if why := pushfence.Refusal(strings.TrimSpace(url)); why != "" {
		return &Blocker{
			Kind:  BlockerKindUpstream,
			Step:  fmt.Sprintf(upstreamHopStepFmt, dest, remote, base),
			Words: fmt.Sprintf(pushFenceReasonFmt, why),
		}, nil
	}
	// WHAT THE HOP MUST MOVE: the destination's own tip for `base`. That is the
	// commit the first hop landed, and the only value the upstream can be asked
	// about afterwards.
	want, code := deliveryRefTip(ctx, dest, refsHeadsPrefix+base)
	if code != 0 || want == "" {
		return nil, fmt.Errorf(CloneChannelPrefix+"the delivery target %s carries no readable %s%s "+
			"(rev-parse exit %d), so the commit the second hop would publish is unknown",
			dest, refsHeadsPrefix, base, code)
	}
	remoteRef := refsHeadsPrefix + remoteBranch
	// THREE ANSWERS, AND ONLY ONE OF THEM IS A PUSH. Two are decidable by reading
	// the upstream (`ls-remote`), and the third is decidable ONLY from git's own
	// refusal, because "the upstream has moved ahead" and "the upstream holds an
	// unrelated history" look identical to a repository that has not fetched —
	// measured in this leg's own fixture: an orphan commit at the upstream is an
	// object this delivery target has never seen, so no local `merge-base` can
	// answer anything about it. git CAN answer, and it answers at the push.
	//
	//	the upstream already carries `want`  → both ends have it, nothing owed
	//	no such ref there                    → a creation; push it
	//	otherwise                            → push, and let git adjudicate
	upTip := deliveryPeerTipFrom(ctx, dest, remote, remoteRef)
	switch {
	case upTip == want:
		upstreamHopNote(cfg.Log, fmt.Sprintf(upstreamHopAlreadyFmt, remote, remoteRef, deliveryShortSha(want)))
		return nil, nil
	}
	refspec := base + ":" + remoteRef
	step := fmt.Sprintf(upstreamHopStepFmt, dest, remote, refspec)
	out, err := runCommand(ctx, dest, gitBinary, pushVerb, remote, refspec)
	if err != nil {
		// THE TOOL'S OWN WORDS, verbatim: the reader must recognise the refusal
		// git itself printed (a credential, a hook, a protected branch).
		return &Blocker{Kind: BlockerKindUpstream, Step: step, Words: tail(out)}, nil
	}
	// `push` EXITING 0 IS NOT THE DELIVERY HERE EITHER — the first hop already
	// learned that lesson (row 01a1a647) and this hop inherits it rather than
	// repeating it: ask the upstream what it carries NOW.
	if landed, why := upstreamHopLanded(ctx, dest, remote, remoteRef, want); !landed {
		return &Blocker{Kind: BlockerKindUpstream, Step: step, Words: why}, nil
	}
	upstreamHopNote(cfg.Log, fmt.Sprintf(upstreamHopDoneFmt, base, remote, strings.TrimSpace(url)))
	return nil, nil
}

// upstreamLocalCheckout answers the DIRECTORY of a local delivery target, or "" when
// the target is not one this process can run git inside (`peer:/path`,
// `ssh://…`, `https://…`, a bare relative path).
//
// The criterion is the same one internal/pushfence states for "where do the bytes
// land": a target whose local side is an absolute path (or a `file://` URL) names a
// directory HERE. Everything else names a host, and a host cannot be asked from
// this process without inventing an ssh channel this leg does not own.
func upstreamLocalCheckout(target string) string {
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(target, fileURLPrefix); ok {
		if filepath.IsAbs(rest) {
			return filepath.Clean(rest)
		}
		return ""
	}
	if !filepath.IsAbs(target) {
		return ""
	}
	return filepath.Clean(target)
}

// upstreamConfigValue reads one git config key in dir. ok=false means the key is
// ABSENT or git could not answer — the caller must not read that as a value
// (Rule 15: "not declared" and "could not be read" both abstain, never guess).
func upstreamConfigValue(ctx context.Context, dir, key string) (string, bool) {
	out, err := runCommand(ctx, dir, gitBinary, gitConfigVerb, gitConfigGetFlag, key)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(out), true
}

// upstreamHopLanded asks the upstream whether it carries the commit the hop pushed.
// A tip that is ours, or an ancestor relationship in our favour (a concurrent push
// landed on top), is a delivery; everything else — including "the upstream does not
// answer" — is a failure with its own sentence.
func upstreamHopLanded(ctx context.Context, dest, remote, ref, want string) (bool, string) {
	tip := deliveryPeerTipFrom(ctx, dest, remote, ref)
	if tip == "" {
		return false, fmt.Sprintf("`%s %s %s` printed no %s: the upstream does not carry that ref at all",
			gitListRemoteVerb, remote, ref, ref)
	}
	if tip == want {
		return true, ""
	}
	if _, err := runCommand(ctx, dest, gitBinary, gitMergeBaseVerb, gitIsAncestorFlag, want, tip); err == nil {
		return true, ""
	}
	return false, fmt.Sprintf(upstreamHopLandedFmt, remote, deliveryShortSha(tip), ref, deliveryShortSha(want))
}

// upstreamHopNote prints one abstention/outcome sentence, prefixed like every other
// line this channel speaks. A nil writer is a caller that asked for no log — the
// verdict still travels in the returned values.
func upstreamHopNote(w io.Writer, sentence string) {
	if w == nil || strings.TrimSpace(sentence) == "" {
		return
	}
	fmt.Fprintf(w, CloneChannelPrefix+"%s\n", sentence)
}
