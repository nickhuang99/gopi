package main

// cli_tasks_published.go — the `gopi task published` verb: THE PUBLICATION-SIDE
// SELF-PROOF, as ONE command.
//
// WHY THIS FILE EXISTS. The seam it calls (internal/tools/published_blob_check.go)
// answers a question the delivery machinery could not: "does the PUBLIC branch
// actually serve this local ref's content?" The measured failure (2026-12-01) was
// not that the answer was unknown — it was that NOTHING ASKED. A redaction commit
// sat on a local branch, the delivery point refused the fast-forward, and every
// witness in reach was green for a reason that had nothing to do with the public
// side: the commit existed (so its title said "sanitized"), the local file was
// the redacted one (so its mtime said "recent"), and the branch was AHEAD of the
// public tip (which is exactly the state under suspicion). The public branch went
// on serving a screenshot naming the operator's home directory for hours.
//
// So this verb reads the ONE witness that cannot be green while the leak is
// live: the git OBJECT ID the public side serves at the path, compared byte for
// byte with the object id the local ref holds there.
//
//	$ gopi task published --ref a095ed3c --path docs/images/worker-status.png
//	NOT PUBLISHED — this ref holds blob 91ec459bbf2d (43140 bytes) at
//	docs/images/worker-status.png, while origin/master (tip 8008da96e4cd)
//	serves a DIFFERENT blob 3ae6f3b0c327 (41336 bytes): the public branch does
//	not serve this ref's content
//
// THE THREE-VALUED ANSWER IS THE CONTRACT, and the exit status is its second
// face so a script need not parse prose (Rule 1: an exit code with a meaning is
// a named constant):
//
//	0  published     — the two blob ids are identical
//	1  not-published — both sides MEASURED, the ids differ (a finding)
//	3  unverified    — at least one side could not be read; nothing is claimed
//	2  usage
//
// "unverified" must never be printable as "published": an unreachable remote, a
// public tip this object store does not hold, a local ref that does not resolve
// — each is a reason the question was not answered, never evidence of a "yes"
// (Rule 15). The runner prints the state word first, so the distinction survives
// a reader who only reads the first token.
//
// WHAT IT IS NOT: it is not a publisher. It moves no ref, pushes nothing, clones
// nothing, and creates no branch. Its single possible write is a BOUNDED object
// fetch when the public tip is absent locally, and it says so on the line it
// prints (`fetched` in --json, `(fetched …)` in the sentence), because "did this
// check touch my object store?" is a question a caller must not have to infer.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/nickhuang99/gopi/internal/tools"
)

// taskPublishedProg is the surface's canonical spelling, used at every sentence
// this file writes (Rule 1: a decision value is named once).
const taskPublishedProg = "gopi task " + "published"

// The verb's flag spellings, named once (Rules 1/13/14). They are referenced by
// taskFlagMember, by the parser arm and by the usage block, so the page can
// never advertise a spelling the parser refuses.
const (
	taskPublishedRefFlagName    = "ref"
	taskPublishedPathFlagName   = "path"
	taskPublishedJSONFlagName   = "json"
	taskPublishedRemoteFlagName = "remote"
)

// taskPublishedDefaultPublicBranch is the branch ON THE PUBLIC SIDE when the
// caller names none. It is `master` because that is the integration branch this
// repository's export publishes to — the very branch the measured incident left
// serving the un-redacted screenshot.
const taskPublishedDefaultPublicBranch = "master"

// taskPublishedExit* are the four statuses this verb can leave behind. They are
// distinct on purpose: a run that could not measure the question must not be
// mistakable, in a script, for a run that answered "no" — and neither may be
// mistakable for "yes".
const (
	taskPublishedExitPublished    = 0
	taskPublishedExitNotPublished = 1
	taskPublishedExitUsage        = 2
	taskPublishedExitUnverified   = 3
)

// taskPublishedJSON is the machine-readable face. The blob id and size of BOTH
// sides are carried, plus the tip and whether a fetch happened, so a consumer
// re-derives nothing from prose.
type taskPublishedJSON struct {
	State        string `json:"state"`
	Remote       string `json:"remote"`
	PublicBranch string `json:"public_branch"`
	Path         string `json:"path"`
	LocalRef     string `json:"local_ref"`
	PublicTip    string `json:"public_tip"`
	LocalBlob    string `json:"local_blob"`
	LocalSize    int64  `json:"local_size"`
	PublicBlob   string `json:"public_blob"`
	PublicSize   int64  `json:"public_size"`
	PublicHasIt  bool   `json:"public_has_path"`
	Fetched      bool   `json:"fetched"`
	Same         bool   `json:"same_blob"`
	Note         string `json:"note"`
}

// runTaskPublished is the verb's whole body: build the request from the parsed
// flags, ask the ONE seam, print the answer, exit with the matching status.
//
// `--repo` names the clone the read-only git commands run in and defaults to the
// process's own working directory (the ordinary case: the operator is standing
// in the repository being questioned). `--branch` is the branch ON THE PUBLIC
// SIDE and defaults to master — the same default this repository's integration
// branch has, and the one the measured incident was about.
func runTaskPublished(opts *tasksOptions) {
	fs := opts.flags
	repo := strings.TrimSpace(fs.get(mergeAtomRepoFlagName))
	if repo == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: resolve the working directory: %v\n", taskPublishedProg, err)
			os.Exit(taskPublishedExitUsage)
		}
		repo = wd
	}
	publicBranch := strings.TrimSpace(fs.get(taskBranchFlagName))
	if publicBranch == "" {
		publicBranch = taskPublishedDefaultPublicBranch
	}
	req := tools.PublishedBlobRequest{
		RepoDir:      repo,
		Remote:       strings.TrimSpace(fs.get(taskPublishedRemoteFlagName)),
		PublicBranch: publicBranch,
		Path:         strings.TrimSpace(fs.get(taskPublishedPathFlagName)),
		LocalRef:     strings.TrimSpace(fs.get(taskPublishedRefFlagName)),
	}

	res, err := tools.PublishedBlobCheck(context.Background(), req)
	if err != nil {
		// A MISSING REQUIRED FIELD (or a directory that is not a repository):
		// a usage error, printed with the page's synopsis so the reader sees
		// the shape rather than only the complaint.
		fmt.Fprintf(os.Stderr, "%s: %v\n\n%s\n", taskPublishedProg, err, taskPublishedSynopsis())
		os.Exit(taskPublishedExitUsage)
	}

	if fs.has(taskPublishedJSONFlagName) {
		payload := taskPublishedJSON{
			State:        string(res.State),
			Remote:       res.Remote,
			PublicBranch: res.PublicBranch,
			Path:         res.Path,
			LocalRef:     res.LocalRef,
			PublicTip:    res.PublicTip,
			LocalBlob:    res.Local.Blob,
			LocalSize:    res.Local.Size,
			PublicBlob:   res.Public.Blob,
			PublicSize:   res.Public.Size,
			PublicHasIt:  res.Public.Exists,
			Fetched:      res.Fetched,
			Same:         res.Same(),
			Note:         res.Note,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(payload); err != nil {
			fmt.Fprintf(os.Stderr, "%s: write the JSON answer: %v\n", taskPublishedProg, err)
			os.Exit(taskPublishedExitUnverified)
		}
	} else {
		fmt.Println(res.Note)
		if res.Fetched {
			// The fetch is REPORTED, never silent: the check's one possible write
			// is a fact its reader is entitled to.
			fmt.Printf("(fetched the public tip %s into this object store to read it — no ref was moved)\n",
				taskPublishedShortID(res.PublicTip))
		}
	}

	switch res.State {
	case tools.PublishedBlobPublished:
		os.Exit(taskPublishedExitPublished)
	case tools.PublishedBlobNotPublished:
		os.Exit(taskPublishedExitNotPublished)
	default:
		os.Exit(taskPublishedExitUnverified)
	}
}

// taskPublishedShortID abbreviates a sha the way every sentence in this tree
// does (12 hex digits: unambiguous at this repository's size).
func taskPublishedShortID(id string) string {
	if len(id) <= tools.PublishedBlobShortIDLen {
		return id
	}
	return id[:tools.PublishedBlobShortIDLen]
}

// taskPublishedSynopsis is this verb's OWN synopsis, composed from the same
// flag-name constants the parser reads (Rules 1/13/14), so no page can
// advertise a spelling the parser refuses. It is what a usage error prints.
//
// It is a FUNCTION and not a const spliced into the family page on purpose: the
// family page's own gate (`internal/taskverbs/ceiling_test.go`,
// TestTaskVerbCeiling) proves reachability by scanning the RAW STRING LITERAL
// `cmd/agent/cli_tasks.go` carries, so an entry assembled at runtime by
// concatenation is invisible to it — measured here, that gate went red with
// "`published` is in FamilyVerbs/SyncVerbs but the `gopi task` help page carries
// no `gopi task published` entry". The family page therefore carries the entry
// INLINE and this function carries the long form the refusal prints.
func taskPublishedSynopsis() string {
	return `  gopi task published --ref R --path P [--remote NAME] [--branch B]
                   [--repo DIR] [--json]
      Does the PUBLIC branch actually serve this local ref's content? It asks
      the public side (` + "`git ls-remote`" + `) for the tip, then compares the git
      OBJECT ID of P on both sides byte for byte — the only witness that cannot
      be green while the content is not live. Exit: 0 published, 1
      not-published (both sides measured, the ids differ), 3 unverified (a side
      could not be read — nothing is claimed), 2 usage.
      READ-ONLY: it moves no ref and pushes nothing; it may FETCH the public tip
      into this object store (bounded, reported) when it is absent locally.
      --ref R        the LOCAL revision to compare (a sha, a branch, a tag)
      --path P       repository-relative path of the file under judgement
      --remote NAME  the remote git knows (default ` + tools.PublishedBlobDefaultRemote + `)
      --branch B     the branch ON THE PUBLIC SIDE (default ` + taskPublishedDefaultPublicBranch + `)
      --repo DIR     the clone the read-only git commands run in (default: cwd)
      --json         machine-readable answer (both blob ids and sizes, the tip,
                     whether a fetch happened)`
}
