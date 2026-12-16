package lineedit

// submitcontract.go — the ONE vocabulary naming the keys that SUBMIT the line
// and that insert a NEWLINE, shared by the decoder, the editor and the chat
// banner (Rule 14: one definition, every consumer reads it).
//
// THE CONTRACT: on a terminal that answers NOTHING to the keyboard-protocol
// query (xterm; the operator's own terminal, measured 2026-10-02), a bare Enter
// (CR) MUST submit the line, and the newline key that works there is Alt+Enter
// (ESC CR). That is what "Alt+Enter inserts a newline (this terminal cannot
// report Shift+Enter)" and "Enter sends" mean; the labels below are the same
// strings the banner and the keyboard notice print, so the tip and the decoder
// cannot drift into disagreeing about which key does what.
//
// A terminal that ANSWERED the query `CSI ? u` reports Shift+Enter separately
// (CSI 13;2u), which is the key named there. A run with no terminal at all
// (KeyboardProtocolUnavailable) negotiated nothing, so it names nothing.

const (
	// KeyLabelEnter is the SUBMIT key: a bare CR, the byte every terminal sends
	// for the Enter key without any keyboard protocol.
	KeyLabelEnter = "Enter"
	// KeyLabelAltEnter is the newline key on a SILENT terminal: ESC + CR, which
	// the decoder maps to KeyNewline (decodeEscapeLocked).
	KeyLabelAltEnter = "Alt+Enter"
	// KeyLabelShiftEnter is the newline key on a terminal that ANSWERED the
	// keyboard-protocol query: CSI 13;2u (mapFinal 'u').
	KeyLabelShiftEnter = "Shift+Enter"
)

// The wire bytes each label stands for. Vars (not consts) because escByte lives
// in screen.go and escCSI is sgr.CSI, a package variable.
var (
	// EnterKeySeq is a bare CR: the submit key (decodeOneLocked → KeyEnter).
	EnterKeySeq = []byte{crByte}
	// AltEnterKeySeq is ESC + CR: KeyNewline (decodeEscapeLocked).
	AltEnterKeySeq = []byte{escByte, crByte}
	// ShiftEnterKeySeq is the kitty keyboard protocol's Shift+Enter (CSI 13;2u).
	ShiftEnterKeySeq = []byte(escCSI + "13;2u")
)

// SubmitKeyLabel returns the label of the key that submits the editing line.
// It is the same in every keyboard-protocol state on purpose: the submit path
// must be reachable from a terminal that answers nothing.
func SubmitKeyLabel() string { return KeyLabelEnter }

// NewlineKeyLabel returns the label of the key that inserts a newline WITHOUT
// submitting on a terminal in state, or "" when no negotiation ran (advice
// about a negotiation that never happened is a claim no screen can support).
func NewlineKeyLabel(state KeyboardProtocol) string {
	switch state {
	case KeyboardProtocolSupported:
		return KeyLabelShiftEnter
	case KeyboardProtocolUnsupported:
		return KeyLabelAltEnter
	default:
		return ""
	}
}

// NewlineKeySeq returns the label and wire bytes of the newline key for state,
// and ok=false for KeyboardProtocolUnavailable (nothing to name).
func NewlineKeySeq(state KeyboardProtocol) (label string, seq []byte, ok bool) {
	switch state {
	case KeyboardProtocolSupported:
		return KeyLabelShiftEnter, ShiftEnterKeySeq, true
	case KeyboardProtocolUnsupported:
		return KeyLabelAltEnter, AltEnterKeySeq, true
	default:
		return "", nil, false
	}
}
