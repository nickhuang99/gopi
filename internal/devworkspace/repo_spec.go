// Package devworkspace — the ONE answer to "is this repo spelling a REMOTE
// delivery point rather than a local work tree path?" (Rules 13/14).
//
// THE DEFECT THIS CLOSES (measured 2026-11-24). `task_submit`/`task update
// --repo` used to accept ONLY a local git work tree: an explicit
// `peer1:/home/user/work/gopi` was refused with "not a git work tree", so a
// caller had NO legal value to pass for the remote delivery point the clone
// channel actually needs. The row then inherited the submitter's cwd — a
// non-bare local tree — and the channel either refused it at claim time
// (CloneSourceRefusalFmt) or had its push rejected by `branch is currently
// checked out` at delivery time.
//
// The same spelling question is asked at three seams and must get ONE answer:
//
//  1. task_submit's --repo validation (internal/tools/tasks.go)
//  2. task update --repo / TaskRepointDeliverableRepo (task_repo_repair.go)
//  3. ResolveCloneSource (row_source_repo.go) — a remote rowRepo must be a
//     first-class clone source, not a "declined unreadable path" that falls
//     back to dev_repo and clones the wrong repository.
//
// A remote spec is either a URL (`ssh://host/path`, and any other `scheme://`)
// or an `<alias>:<path>` declaration (`peer1:/home/user/work/gopi`,
// `git@host:repo.git`). A local absolute POSIX path starts with `/` and never
// contains a `:` before its first slash, so it is never mistaken for an alias.
package devworkspace

import (
	"path"
	"strings"
)

const (
	// RemoteRepoURLMarker / RemoteRepoAliasSeparator / RemoteRepoLocalPrefix
	// are the spelling constants behind IsRemoteRepoSpec. They are aliases of
	// the probe's own constants (Rule 13/14: one vocabulary, not a mirrored
	// literal) — a URL or alias that `ProbePushTargetAcceptance` can read is by
	// definition one that this predicate calls remote.
	RemoteRepoURLMarker       = devRepoSchemeMarker
	RemoteRepoAliasSeparator  = devRepoAliasSeparator
	RemoteRepoLocalPathPrefix = devRepoUnixPathPrefix
)

// SameRepositoryPath reports whether two repository DECLARATIONS name the same
// repository, by comparing the PATH each spelling carries.
//
// THE CASE IT EXISTS FOR (measured 2026-11-30, row 01a2294b): a row whose
// `deliverable.repo` defaulted to the submitter's cwd (`/home/user/work/gopi`)
// and a host declaring `dev_repo = peer1:/home/user/work/gopi`. One repository,
// two spellings — the row's path and the address's path are the same string, so
// the comparison is exact and needs no I/O.
//
// THE CRITERION IS IDENTITY OF THE DECLARED PATH, NOT OF THE WORKING TREE, and
// that is a deliberate limit: asking git (`rev-parse --absolute-git-dir`) would
// cost one subprocess per row — and, for a remote dev_repo, one ssh round trip —
// on the claim path of every run, to answer a question the declarations already
// answer. The one assumption is stated rather than hidden: two machines that
// carry the same absolute path may hold different repositories, and this host's
// own environment record says this machine and its peer share `/home/user`
// literally, which is why an identical spelling here means one repository. A
// caller that needs WORKING-TREE identity has `samePath` in this package's tests
// (os.SameFile) and asks it there.
//
// A URL (`ssh://host/path`) has no local path (RepoSpecLocalPath returns ""), so
// it never compares equal to anything: an unprovable identity is not an identity.
func SameRepositoryPath(a, b string) bool {
	pa, pb := RepoSpecLocalPath(a), RepoSpecLocalPath(b)
	if pa == "" || pb == "" {
		return false
	}
	return path.Clean(pa) == path.Clean(pb)
}

// RepoSpecLocalPath returns the filesystem path `spec` names ON THIS HOST, or ""
// when it names no such path.
//
// WHY IT EXISTS: a repository can be spelled two ways and mean one directory —
// `peer1:/home/user/work/gopi` (a transport address) and `/home/user/work/gopi`
// (the path that address resolves to). Asking "are these the same repository?"
// therefore needs the PATH each spelling carries, and that split is the same one
// `probeLocation` makes: it is read from here rather than re-typed (Rule 13/14).
//
// WHAT IT DELIBERATELY DOES NOT ANSWER: a URL (`ssh://host/path`, `https://…`)
// returns "" — its path part is on another host and naming it here would let a
// caller compare two things it cannot prove are the same directory. Empty is
// "no local path", never "the empty path".
func RepoSpecLocalPath(spec string) string {
	spec = strings.TrimSpace(spec)
	switch {
	case spec == "":
		return ""
	case strings.Contains(spec, RemoteRepoURLMarker):
		return ""
	case IsRemoteRepoSpec(spec):
		return spec[strings.Index(spec, RemoteRepoAliasSeparator)+1:]
	}
	return spec
}

// IsRemoteRepoSpec reports whether spec names a delivery point that must be
// reached over a transport (ssh alias or URL) and therefore cannot be checked
// with a local `os.Stat` / `git -C <dir> rev-parse`. An empty or local path is
// false; a caller that then verifies it locally keeps its exact old behaviour.
//
// WHY THIS IS A PREDICATE AND NOT A VALIDATION: reachability is a separate
// question. A remote spelling can be well-formed and still be down — that is
// the clone channel's probe to report, not a submit-time stat that would refuse
// the only legal value a caller can pass.
func IsRemoteRepoSpec(spec string) bool {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return false
	}
	if strings.Contains(spec, RemoteRepoURLMarker) {
		return true
	}
	idx := strings.Index(spec, RemoteRepoAliasSeparator)
	if idx <= 0 || idx == len(spec)-1 {
		return false
	}
	alias := spec[:idx]
	// `/home/...` has no alias prefix; only a leading non-`/` token before the
	// colon is an ssh host/alias (the same split probeLocation makes).
	return alias != "" && !strings.HasPrefix(alias, RemoteRepoLocalPathPrefix)
}
