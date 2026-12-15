//go:build !unix

package lineedit

// This file is the NON-UNIX half of the termios binding (termios_ioctl_linux.go
// and termios_ioctl_bsd.go are the other two). There is no termios on this
// platform, so there is no attribute set to snapshot and none to restore — and
// the honest answer is a REFUSAL, not a zero-valued state.
//
// WHY A REFUSAL AND NOT A NO-OP: IsTerminal asks readTermios and treats a nil
// error as "this is a terminal, put it in raw mode". A no-op that returned no
// error would make every os.File a terminal, and Open would then hand the caller
// a Terminal that believes it owns a cooked, echoing descriptor — the operator's
// keystrokes would be echoed under the editor and every read would block in the
// line discipline. That is the half-working editor this split exists to refuse.
//
// So IsTerminal answers false and Open answers ErrNotTerminal, both BY NAME,
// and the interactive path reports the absence where the decision is made
// (raw.go's Open comment). Nothing here invents a working value.

// termiosState mirrors the SHAPE of the POSIX one (a `raw` attribute set made of
// four flag words and a control-character array) for exactly one reason: rawState
// in raw.go derives the raw-mode set from a snapshot, and that derivation must be
// written ONCE for every platform rather than duplicated behind three build tags.
//
// The fields are intentionally WIDER than any real termios field (uint64 rather
// than a platform-specific width) so the shared expressions — `&^=`, `|=`, and an
// index into Cc — type-check here as they do there. No value of this struct is
// ever produced at runtime: readTermios refuses, so rawState's parameter can never
// be obtained and the zero state is unreachable. That is why widening costs
// nothing and a fake binding would cost correctness.
type termiosState struct{ raw termiosAttrs }

// termiosAttrs is the platform-free stand-in for `unix.Termios`'s four flag words
// and its control-character array.
type termiosAttrs struct {
	Iflag uint64
	Oflag uint64
	Cflag uint64
	Lflag uint64
	Cc    [termiosCCSlots]uint8
}

// termiosCCSlots is the control-character array length the shared derivation
// indexes into. It matches the POSIX array width these hosts do not have, so the
// index constants (termCCIndexVMIN/VTIME) stay meaningful.
const termiosCCSlots = 32

// readTermios refuses: there is no terminal attribute set on this host.
func readTermios(fd int) (termiosState, error) { return termiosState{}, errNoPoll }

// writeTermios refuses: there is nothing to restore.
func writeTermios(fd int, st termiosState) error { return errNoPoll }
