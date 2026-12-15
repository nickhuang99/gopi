package main

// chat_image_drift.go — the CHAT CONSOLE's own answer to "is the binary I am
// talking to still the binary on disk?" (row 01a22529).
//
// THE DEFECT, measured by the operator (2026-11-29):
//
//	$ ls -l /proc/3267799/exe
//	lrwxrwxrwx … -> /home/user/work/gopi/bin/gopi (deleted)
//	$ cp /proc/3267799/exe /tmp/old && /tmp/old --version | head -1
//	v0.5.0-134-g7b9b4d172        # the chat he was reading
//	$ ./bin/gopi --version | head -1
//	v0.5.0-138-g2df099aa7        # what `make build` had installed
//
// He had landed the fix, rebuilt, and read the old behaviour on screen — with
// nothing anywhere saying the console was a different artifact from the disk.
// The resident faces already check their own image (cmd/agent/image_selfcheck.go)
// but a CHAT is not a resident decider: it never claims to have re-read the
// disk, so it has to be ASKED. `/version` is that question — it is the one
// command whose subject IS the artifact (chat_version.go) — so the drift rides
// there.
//
// WHAT IS SNAPSHOTTED AND WHEN: identity only (device+inode, via os.SameFile),
// taken ONCE when the chat session is set up. It cannot be taken lazily: an
// artifact replaced before the first query would then be snapshotted AFTER the
// replacement, and the check would compare the new file with itself forever.
//
// WHY INODE AND NEVER A TIMESTAMP (the operator's constraint, and the reason is
// measurable): a rebuild of unchanged content produces byte-identical output,
// and a "newer mtime" would then report a change that does not exist. A check
// that cries wolf is a check nobody reads. `make build` installs with
// write-and-rename, so a rebuild that DOES change the artifact replaces the
// inode — exactly what os.SameFile sees (internal/tools/image_inode.go records
// the measurement and the one shape it is blind to: an in-place rewrite, which
// keeps its inode and is covered by the STAMP arm instead).
//
// WHAT IT DOES NOT DO: no hot swap, no self-restart, no exit, no nagging. The
// notice is a string rendered by /version and empty on every healthy run; the
// action it names (restart) is the operator's.

import (
	"fmt"
	"os"
	"sync"

	"github.com/nickhuang99/gopi/internal/tools"
)

const (
	// chatImageProg labels the notice with the carrier that is speaking, so a
	// captured log names WHICH console is stale (the same reason
	// chatProgLabel exists for the rest of the console's messages).
	chatImageProg = chatProgLabel

	// chatImageArmFailedNotice is what the console says when it could not
	// snapshot its own artifact at start. It is SAID rather than swallowed
	// (Rule 15): a run that cannot arm the check must not be mistaken for a run
	// whose check found everything current.
	chatImageArmFailedNotice = "gopi chat: the image drift check is NOT armed — %v; this console cannot tell you whether the binary on disk has been replaced under it\n"
)

// chatImageWatch is the console's ONE image snapshot plus the seam a test drives
// it through.
//
// It is process state, not session state, because the fact it holds is about
// the ARTIFACT the process is running — the same category chat_version.go draws
// when it keeps /version in the shared table instead of the REPL's vocabulary.
type chatImageWatch struct {
	mu sync.Mutex
	// ident is the identity taken at start; zero (fi == nil inside) means the
	// watch was never armed.
	ident tools.ImageIdent
	// armed records that Arm ran to completion, so "not armed" and "armed and
	// unchanged" are distinguishable states rather than both empty output.
	armed bool
	// snapshot and drift are the two seams: production takes tools.SelfImageIdent
	// and tools.ImageDriftSince; a test injects a fabricated identity and a
	// fabricated verdict, so the arm is asserted on the KEPT FACT (both
	// revisions present in the sentence) rather than on whatever binary happens
	// to be running.
	snapshot func() (tools.ImageIdent, error)
	drift    func(tools.ImageIdent) tools.ImageDrift
}

// chatImage is the process's ONE watch. A chat process serves one console.
var chatImage = newChatImageWatch()

// newChatImageWatch binds the production seams.
func newChatImageWatch() *chatImageWatch {
	return &chatImageWatch{snapshot: tools.SelfImageIdent, drift: tools.ImageDriftSince}
}

// defaulted fills unset seams so a zero-value watch behaves like a constructed
// one (the same shape workerImageRoundCheck uses).
func (w *chatImageWatch) defaulted() *chatImageWatch {
	if w.snapshot == nil {
		w.snapshot = tools.SelfImageIdent
	}
	if w.drift == nil {
		w.drift = tools.ImageDriftSince
	}
	return w
}

// Arm takes the snapshot. It returns the failure so the caller can SAY it; it
// never refuses to start a chat over a diagnosability gap (Rule 15b, the same
// trade armChatExitMarker makes).
func (w *chatImageWatch) Arm() error {
	w.defaulted()
	ident, err := w.snapshot()
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ident = ident
	w.armed = true
	return nil
}

// Notice re-reads the path NOW and renders the drift sentence, or the EMPTY
// string when the artifact is unchanged (or when the check was never armed).
//
// The empty string is the primary contract of this file: /version runs it on
// every invocation, so anything printed on a healthy run would be the nagging
// the epic explicitly forbids.
func (w *chatImageWatch) Notice() string {
	w.defaulted()
	w.mu.Lock()
	ident, armed := w.ident, w.armed
	w.mu.Unlock()
	if !armed {
		return ""
	}
	return w.drift(ident).DriftNotice(chatImageProg)
}

// armChatImageDrift snapshots this process's artifact at chat start and reports
// a failure out loud. It is a no-op for a `--replay` run in the sense that
// matters: a replay re-renders a recording, so its answer is never a claim about
// the artifact — but arming costs one stat, and an armed watch that finds
// nothing changed prints nothing.
func armChatImageDrift() {
	if err := chatImage.Arm(); err != nil {
		fmt.Fprintf(os.Stderr, chatImageArmFailedNotice, err)
	}
}

// chatImageDriftNotice is the seam /version renders through, so the command's
// body stays a report of the artifact plus (when true) this one sentence.
func chatImageDriftNotice() string { return chatImage.Notice() }
