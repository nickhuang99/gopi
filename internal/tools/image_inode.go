package tools

// image_inode.go — "is the file I was started from still the SAME FILE?" — the
// (device, inode) snapshot a long-running chat keeps about its own artifact
// (row 01a22529, epic: a chat that keeps deciding with a replaced binary and
// says nothing).
//
// THE DEFECT IT CLOSES, measured (operator, 2026-11-29):
//
//	$ ls -l /proc/3267799/exe
//	lrwxrwxrwx … -> /home/user/work/gopi/bin/gopi (deleted)
//	$ cp /proc/3267799/exe /tmp/old && /tmp/old --version | head -1
//	v0.5.0-134-g7b9b4d172        # what the chat was RUNNING
//	$ ./bin/gopi --version | head -1
//	v0.5.0-138-g2df099aa7        # what `make build` had put on disk
//
// `make build` installs by write-and-rename, so it REPLACES the inode; the
// running process keeps the unlinked one and answers every `/version` from it.
// The operator read "the fix did not take" and was right: the console had no
// way to say "you are looking at an older artifact".
//
// WHY (dev,inode) AND DELIBERATELY NOT A TIMESTAMP (the operator's constraint):
// a rebuild can produce byte-identical content, and an mtime comparison would
// then report a change that does not exist — a check that cries wolf is a check
// nobody reads. os.SameFile IS the (device, inode) comparison on Unix (its own
// doc: "on Unix this means that the device and inode fields of the two
// underlying structures are identical"), so the criterion is one call and has
// no second implementation to drift.
//
// WHAT THIS ARM IS BLIND TO, stated rather than implied away (Rule 15): an
// artifact rewritten IN PLACE keeps its inode, so this comparison cannot see it.
// Measured on this host while writing this file, a `go build -o <path>` that
// changes the artifact's content installs a NEW inode (rename), while a rebuild
// of UNCHANGED content does not touch the file at all — so the install shape
// `make build` uses is exactly the one this criterion detects. The in-place
// rewrite is caught by the STAMP arm of image_selfcheck.go (revision differs),
// which is a different comparison and stays where it is; this file does not
// pretend to cover it.
//
// THIS FILE DECIDES NOTHING AND SWITCHES NOTHING: it reports a fact about one
// path. The caller (the chat console) prints it. Nothing hot-swaps, nothing
// restarts itself, nothing exits — a diagnosis the operator acts on, never a
// behaviour that acts for them.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/nickhuang99/gopi/internal/procname"
	gopiversion "github.com/nickhuang99/gopi/internal/version"
)

const (
	// imageInodeNoRevision is what the drift report says about a revision that
	// is not there — the same spelling image_selfcheck.go prints for the same
	// absence (Rule 1b: one state, one word).
	imageInodeNoRevision = selfImageNoRevision

	// imageInodePathGone is the reason clause for the arm that needs no
	// comparison at all: the path the process was started from no longer
	// resolves. `make build` produces exactly this (`bin/gopi (deleted)` in
	// /proc/self/exe), so reporting it as "unmeasurable" would be the silent
	// failure this check exists to end.
	imageInodePathGone = "the path this process was started from no longer exists — it was unlinked or renamed over while the process kept running"

	// imageInodeNoSnapshot is the reason clause for a caller that asks for a
	// verdict without having taken a snapshot: nothing was measured, so nothing
	// is claimed (Rule 15 — an unmeasured check never borrows a clean answer).
	imageInodeNoSnapshot = "no image snapshot was taken by this process, so there is nothing to compare"

	// imageInodeStatFailed names the failure of the only channel that can
	// answer. Named because the drift report AND the caller's arming note print
	// it: two wordings would read as two different states.
	imageInodeStatFailed = "the artifact's stat identity could not be read"

	// imageInodeNoPath is the reason clause for a caller that asked about no
	// path at all: nothing was named, so nothing was compared (Rule 15).
	imageInodeNoPath = "no artifact path was named, so there is no file to compare the running image with"

	// imageInodeProcUnreadable names the failure of the channel that proves the
	// image identity. It is NOT "the image is fine": when /proc/self/exe cannot
	// be read, the comparison could not be taken and the caller must say so
	// instead of measuring the file (Rule 15).
	imageInodeProcUnreadable = "this process's own /proc/self/exe could not be read, so whether the file at the path is STILL the image this process executes is unmeasurable"
)

// ImageIdent is the identity of ONE artifact file: where it is, WHICH file it
// is (device+inode, via os.SameFile), and the revision embedded in it.
//
// fi is unexported on purpose: it is the kernel's fact, and a caller that could
// compose one by hand could report a comparison nobody measured. Callers get
// identities from SelfImageIdent or SnapshotImageIdent, both of which stat.
type ImageIdent struct {
	// Path is the artifact's path as the process knows it (os.Executable's
	// answer, or the path a caller named).
	Path string
	// Revision is the VCS stamp of that artifact ("" when it carries none).
	Revision string
	// fi is the stat identity os.SameFile compares.
	fi os.FileInfo
}

// SnapshotImageIdent stats path and reads the revision embedded in it.
//
// It is the seam a test drives (`a fixture artifact, replaced by a rename`) and
// the shape a caller other than this process's own start can use. The RUNNING
// process's identity must come from SelfImageIdent instead: its revision lives
// in memory, and after a replacement its path no longer resolves to the file it
// is executing.
func SnapshotImageIdent(path string) (ImageIdent, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return ImageIdent{Path: path}, fmt.Errorf("%s: %w (%s)", imageInodeStatFailed, err, path)
	}
	rev, _ := artifactRevision(path)
	return ImageIdent{Path: path, Revision: rev, fi: fi}, nil
}

// SelfImageIdent snapshots THIS process's own artifact: the path from
// os.Executable, the identity from stat, and the revision from the build info
// the toolchain embedded in the RUNNING image.
//
// The revision comes from memory (selfImageRevision) rather than from the file
// at Path for one measured reason: after a replacement the path holds the NEW
// artifact, so reading the revision back from it would name the disk's build as
// the one this process is executing — the exact confusion this check exists to
// remove.
func SelfImageIdent() (ImageIdent, error) {
	path, err := os.Executable()
	if err != nil {
		return ImageIdent{}, fmt.Errorf("this process cannot name its own executable: %w", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return ImageIdent{Path: path}, fmt.Errorf("%s: %w (%s)", imageInodeStatFailed, err, path)
	}
	return ImageIdent{Path: path, Revision: selfImageDisplayRevision(), fi: fi}, nil
}

// selfImageDisplayRevision is the revision THIS process would PRINT — the
// toolchain's `vcs.revision` when the build carries one, else the revision the
// build recipe declared with `-X`, and "" when neither is there.
//
// It is deliberately NOT image_selfcheck.go's selfImageRevision (which is
// build-info only): that one serves a COMPARISON whose whole point is to tell
// "both sides stamped, and they differ" apart from "nothing to compare", so it
// must not collapse a declaration into an attestation. Here the value is
// SHOWN TO A READER beside the disk's value, and a reader comparing two sides
// needs the same field from the same channel on each — which, for the running
// process, is exactly what `/version` prints (cmd/agent/readBuildInfo applies
// this same fallback and marks the value `self-declared`).
func selfImageDisplayRevision() string {
	bi, ok := debug.ReadBuildInfo()
	if ok {
		if rev := buildInfoRevision(bi.Settings); rev != "" {
			return rev
		}
	}
	return strings.TrimSpace(gopiversion.Revision)
}

// ImageDrift is the answer to one question: is the file this process was
// started from still the same file the path resolves to now?
//
// Measured=false means the question could not be answered, and Unmeasurable
// says why — it is never rendered as "unchanged" (Rule 15).
type ImageDrift struct {
	Measured     bool
	Unmeasurable string
	// Snapshot is the identity taken at start; Current is the identity the path
	// resolves to now (empty when the path is gone).
	Snapshot ImageIdent
	Current  ImageIdent
	// Changed is the identity verdict: the file at the path is NOT the file this
	// process is executing (a different inode, or the path is gone).
	Changed bool
	// SameRevisionRebuild is the state that makes Changed USABLE: the artifact
	// was replaced (a `make build` of unchanged code rewrites the file), but the
	// revision it now carries is the one this process is running — so nothing
	// the operator could observe has changed. Reported SEPARATELY rather than
	// folded into Changed, because the two are different facts and only one of
	// them is worth a sentence (see DriftNotice).
	//
	// Measured with the EXISTING predicate imageSameRevisionStamp (Rule 13/14:
	// one definition, reused) — both sides stamped and equal. It is false when
	// either side carries no stamp, which is the honest answer: "rebuilt, and we
	// cannot tell whether it is the same code".
	SameRevisionRebuild bool
	// Reason names WHAT was measured, so a reader never sees the verdict
	// without its evidence.
	Reason string
}

// SelfImageIdentity is the answer to ONE question, asked by every reader that
// must decide "is the artifact at the path I was started from still the file I
// am EXECUTING?" — the dispatch seam's revision notice
// (dispatch_self_revision.go) and the deploy-drift report (deploy_drift.go) both
// ask it, and they share THIS comparison so the two answers cannot differ.
//
// THE DEFECT IT CLOSES, measured (row 01a22f65, host this host, 2026-12-01): a
// dispatcher started 06:00:21 reported `running=f1ccfa3ab` — a commit made
// 09:51:45, three hours after it started. `make build` had replaced bin/gopi and
// unlinked the old inode, so the path resolved to a file the process was NOT
// running; the notice read that file's revision and called it its own. The
// consequence is worse than a wrong number: the gate reported "current" for a
// process whose fixes it had never loaded, and every dispatch it made rendered
// the older semantics while claiming to have measured them.
//
// THE CRITERION IS (device, inode) — os.SameFile, the same one ImageDriftSince
// uses, and deliberately NOT a timestamp: a rebuild of byte-identical content
// must not read as a replacement (image_inode.go's header states that decision
// once). /proc/self/exe is the ONLY channel that cannot be fooled by a
// replacement, because the kernel hands back the inode the process is actually
// executing — the file's NAME may reach a different one.
//
// false means "the image this process runs is NOT the file at that path", and
// Reason says which of the two shapes it is (gone, or replaced by a different
// inode). A caller that gets false MUST NOT measure the file: its revision is
// somebody else's.
func SelfImageIdentity(path string) (same bool, reason string) {
	if strings.TrimSpace(path) == "" {
		return false, imageInodeNoPath
	}
	running, err := os.Stat(selfExecutableLink(procRoot))
	if err != nil {
		// The one channel that answers is unreadable. This is NOT "the image is
		// fine": the caller cannot measure, and says so (Rule 15).
		return false, fmt.Sprintf("%s: %v (%s)", imageInodeProcUnreadable, err, selfExecutableLink(procRoot))
	}
	atPath, err := os.Stat(path)
	if err != nil {
		return false, fmt.Sprintf("%s: %s", path, imageInodePathGone)
	}
	if os.SameFile(running, atPath) {
		return true, ""
	}
	// THE MEASUREMENT, not the story. What was compared is two (device, inode)
	// pairs and they differ — which is true of an artifact replaced under this
	// process AND of one this process never executed (a fixture, another
	// checkout's build). Naming only the first shape would turn a measurement
	// into an accusation about a file that may never have been running, so both
	// are stated and the reader decides which one the evidence supports.
	return false, fmt.Sprintf("%s now resolves to a DIFFERENT file (a different device/inode) than the image this process is executing — so it is either an artifact this process never ran, or one that was REPLACED under it while it kept running", path)
}

// selfExecutableLink is the procfs entry naming the file THIS process executes.
// It is a link, not a path: the kernel resolves it, so a replaced artifact makes
// it carry procDeletedSuffix instead of silently pointing at the new file.
func selfExecutableLink(root string) string {
	return filepath.Join(root, selfProcDir, procname.ExeName)
}

// ImageDriftSince compares s against the file at s.Path NOW.
//
// The comparison is os.SameFile (device+inode on Unix). An artifact that is
// merely REBUILT to identical bytes is therefore not a change, and an artifact
// replaced by write-and-rename is one — which is the whole criterion.
//
// A REPLACEMENT WHOSE REVISION IS UNCHANGED IS NOT A DRIFT, and this is not a
// convenience: `make build` installs with write-and-rename every time it runs,
// so a rebuild of untouched code replaces the inode while leaving the code
// exactly as the process already has it. Reporting that would be the nagging
// that makes a check unreadable — the same reason the criterion is an inode and
// not an mtime. The distinction is carried in the verdict (SameRevisionRebuild)
// so the caller and the notice can agree on which fact they are looking at.
func ImageDriftSince(s ImageIdent) ImageDrift {
	if s.fi == nil {
		return ImageDrift{Unmeasurable: imageInodeNoSnapshot, Snapshot: s}
	}
	now, err := os.Stat(s.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return ImageDrift{
				Measured: true,
				Snapshot: s,
				Changed:  true,
				Reason:   fmt.Sprintf("%s: %s (%v)", s.Path, imageInodePathGone, err),
			}
		}
		return ImageDrift{Snapshot: s, Unmeasurable: fmt.Sprintf("%s: %v (%s)", imageInodeStatFailed, err, s.Path)}
	}
	current := ImageIdent{Path: s.Path, fi: now}
	current.Revision, _ = artifactRevision(s.Path)
	if os.SameFile(s.fi, now) {
		return ImageDrift{Measured: true, Snapshot: s, Current: current, Reason: "the path still resolves to the very file this process was started from"}
	}
	same := imageSameRevisionStamp(s.Revision, current.Revision, current.Revision != "")
	drift := ImageDrift{
		Measured:            true,
		Snapshot:            s,
		Current:             current,
		Changed:             true,
		SameRevisionRebuild: same,
	}
	if same {
		drift.Reason = fmt.Sprintf(
			"%s was rewritten under this process, but the replacement carries the SAME revision (%s) — nothing this process could observe has changed",
			s.Path, s.Revision)
		return drift
	}
	drift.Reason = fmt.Sprintf(
		"%s was REPLACED under this process — the file this process is executing is a different inode from the one the path resolves to now (device/inode changed), and the replacement carries a different revision",
		s.Path)
	return drift
}

// DriftNotice is the line a chat console prints when the image changed under
// it: what it is running, what the disk holds, and the ONE action that changes
// it. Both revisions are named, because the operator's first question is
// "replaced relative to WHAT?".
//
// A drift that is not changed renders as the EMPTY string, and that is a
// contract, not an accident: the caller prints this on every query, so any
// output at all on a healthy run would be the nagging the epic forbids.
//
// A SAME-REVISION REBUILD IS ALSO SILENT, for the same reason: `make build` of
// untouched code rewrites the artifact, and telling the operator "the file was
// replaced" when the replacement is the very code he is running would train him
// to ignore the sentence that matters (measured: the fixture in
// image_inode_test.go reproduces it — same revision, different inode).
func (d ImageDrift) DriftNotice(prog string) string {
	if !d.Measured || !d.Changed || d.SameRevisionRebuild {
		return ""
	}
	return fmt.Sprintf("%s: you are running image revision %s from %s, but the file at that path was REPLACED while this process kept running and now carries %s — restart this chat to pick it up; nothing switches automatically, so every answer you see is still coming from %s (%s)",
		prog,
		revisionForReport(d.Snapshot.Revision),
		d.Snapshot.Path,
		revisionForReport(d.Current.Revision),
		revisionForReport(d.Snapshot.Revision),
		d.Reason)
}
