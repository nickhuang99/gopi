// archive_heads_scan.go — the refs/heads half of the archive classification.
//
// WHY THIS FILE EXISTS (measured defect 01a262ef, 2026-12-11). The classification
// face (`gopi task archive --check`) called itself a census of "every branch" and
// enumerated exactly ONE namespace: refs/tags/archive/ — the tags of branches
// that were ALREADY decided and deleted. The branches still in `refs/heads/`, the
// only ones that can hold undecided work, were in no enumeration at all, so the
// intersection with them was 0 by construction and the report printed
// "every branch accounted for" over a population that excluded every live
// branch. A reader points that sentence at "which branches are in flight", which
// is exactly the question it could not answer.
//
// This file adds the MISSING namespace read, and nothing else: it enumerates
// refs/heads/ in ONE `for-each-ref` call through the package's existing runner
// (repoSweepGit — Rule 35: no second git seam), derives each branch name from the
// FULL ref name, and names the refs it excludes rather than dropping them.
//
// IT IS A READ. It creates no ref, moves none, deletes none (the epic's
// constraint 1): the only verbs in this file are `for-each-ref` and the resolve
// probes the exclusion criterion needs.
package tools

import (
	"fmt"
	"sort"
	"strings"
)

const (
	// archiveHeadsScanVerb is the ONE verb that enumerates a git namespace in a
	// single call (Rule 1: named here, not typed at the call site).
	archiveHeadsScanVerb = "for-each-ref"

	// archiveHeadsRefFormat prints the FULL ref name FIRST, deliberately.
	// `%(refname:short)` SHORTENS to a disambiguated form when a tag shares the
	// branch's name (`heads/x` instead of `x`), so a parser keyed on the short
	// form reads a different string in a repo that happens to carry such a tag —
	// and that repo is exactly the one this classifier runs in. The branch name is
	// derived from the full ref by stripping the prefix, which cannot be
	// ambiguous (the archive side's archiveBranchOfEntry carries the same lesson
	// for the same reason).
	archiveHeadsRefFormat = "%(refname)" + archiveFieldSep + "%(objectname)" + archiveFieldSep + "%(contents:subject)"

	// archiveHeadsFieldCount is how many tab-separated fields archiveHeadsRefFormat
	// yields. Named independently of the archive namespace's archiveEntryFieldCount
	// on purpose: the two formats are different strings, and aliasing them would
	// turn a future change to one into a silent reinterpretation of the other's
	// lines.
	archiveHeadsFieldCount = 3
)

// archiveHeadsCount is what ONE refs/heads/ scan measured. The three numbers are
// separate because they answer three different questions, and folding any two of
// them together is how a scan that dropped lines (or was never asked) reads as a
// clean one (Rule 15).
type archiveHeadsCount struct {
	// live is every branch ref that is NOT an integration ref, in the namespace's
	// stable order.
	live []ArchiveEntry
	// excluded names the integration refs the criterion set aside — NAMED, never
	// silently dropped, so a reader can subtract them and get the same answer.
	excluded []string
	// lines is how many non-empty lines the scan returned, and parsed is how many
	// of them yielded archiveHeadsFieldCount fields. lines > parsed means the
	// enumeration held refs this parser could not read: a MEASURED gap, not an
	// empty namespace (the coverage predicate reads both numbers).
	lines  int
	parsed int
}

// archiveHeadEntries enumerates every branch of repo and splits it into the live
// branches and the integration refs the criterion excludes.
//
// A git failure is RETURNED (Rule 15): an unreadable refs/heads/ is not "a repo
// with no branches", and the caller must be able to say so instead of printing a
// census over nothing. An EMPTY namespace is not an error — `git init` with no
// commit has none — so emptiness is carried in the count and judged by the
// coverage predicate, never folded into the error channel either.
func archiveHeadEntries(repo string) (archiveHeadsCount, error) {
	var out archiveHeadsCount
	raw, err := repoSweepGit(repo, archiveHeadsScanVerb, "--format="+archiveHeadsRefFormat, refsHeadsPrefix)
	if err != nil {
		return out, fmt.Errorf("refs/heads namespace scan: %w", err)
	}
	integration := IntegrationClaimTargetRef(repo)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		out.lines++
		f := strings.SplitN(line, archiveFieldSep, archiveHeadsFieldCount)
		if len(f) < archiveHeadsFieldCount {
			continue
		}
		out.parsed++
		ref, tip, subject := strings.TrimSpace(f[0]), strings.TrimSpace(f[1]), f[2]
		branch := strings.TrimPrefix(ref, refsHeadsPrefix)
		if branch == ref {
			// A line whose first field is not under refs/heads/ cannot be one of
			// this namespace's refs; it is counted as PARSED (the fields read) and
			// skipped, which keeps it visible in the numbers above.
			continue
		}
		if archiveHeadsExempt(branch, integration) {
			out.excluded = append(out.excluded, branch)
			continue
		}
		out.live = append(out.live, ArchiveEntry{Tag: "", Branch: branch, TipSHA: tip, Subject: subject})
	}
	sort.Slice(out.live, func(i, j int) bool { return out.live[i].Branch < out.live[j].Branch })
	sort.Strings(out.excluded)
	return out, nil
}

// archiveHeadsExempt is the EXCLUSION CRITERION: a branch that IS the integration
// ref is not a live work branch, so classifying it as one would report the trunk
// as an in-flight deliverable on every run.
//
// The criterion is a MEASUREMENT, not a name list: a branch is exempt when the
// resolver that answers "which ref is the integration branch here?"
// (IntegrationClaimTargetRef) names it, or when it carries one of the two
// integration spellings the rest of the machinery already refuses to treat as a
// merge candidate (repo_sweep.go's masterBranchName / mainBranchName — the ONE
// pair of constants, referenced rather than re-typed: Rule 1/13/14).
//
// It is deliberately NOT "the current HEAD" and NOT "whatever the remote is on":
// both are properties of a checkout, and this classifier is asked of bare repos
// and grounds as often as of a checkout.
func archiveHeadsExempt(branch, integrationRef string) bool {
	if integrationRef == refsHeadsPrefix+branch {
		return true
	}
	return branch == masterBranchName || branch == mainBranchName
}
