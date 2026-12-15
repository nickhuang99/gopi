package stylegate

// The GATE'S OWN ADDRESS — the package, the two arm names and the filter a
// caller outside this package needs in order to RUN the whole-tree measurement,
// spelled once here so the caller and the arms cannot drift apart (Rule 14: a
// value two packages must agree on has exactly ONE definition, in a package
// both can import).
//
// WHY THIS FILE EXISTS AT ALL. Every arm in this package is a TEST, so the only
// way to run the gate is to name two test functions in a `-run` filter and a
// package operand. Before this file those three strings existed nowhere but in
// a human's shell history and in `devdoc/` prose — which is why the delivery
// path never ran them: an operator had to remember them. A caller that needs
// the same invocation (internal/devworkspace's delivery leg) reads them from
// here rather than typing a fourth copy (Rule 13).
//
// THE TWO ARMS, and both are needed:
//
//	GateTestName    — the ratchet: scans the whole module and fails when any
//	                  rule exceeds its measured ceiling.
//	RatchetTestName — the headroom arm: fails when a ceiling has DRIFTED from
//	                  its measurement (a ceiling looser than the reading is
//	                  unreviewed headroom, and headroom must not accumulate).
//
// Running only the first would let a ceiling be raised "temporarily" (the
// reading drops, the ceiling stays at N) and stay raised; running only the
// second would never see a NEW violation.
const (
	// GateTestName is the ratchet arm (gate_test.go).
	GateTestName = "TestStyleGate"

	// RatchetTestName is the ceiling-equals-measurement arm
	// (ratchet_headroom_redproof_test.go).
	RatchetTestName = "TestEveryCeilingEqualsItsMeasurement"

	// GateDirName is the module-relative directory the scanner AND its two arms
	// live in. It is a DIRECTORY name (no leading `./`) so a caller that needs
	// to ask "is the gate even present in this tree?" can stat it; GatePackage
	// below is derived from it, never typed a second time.
	GateDirName = "internal/stylegate"

	// GatePackage is the `go` package operand, derived from GateDirName.
	GatePackage = "./" + GateDirName

	// GateRunFilterFormat selects exactly the two arms above. The anchors are
	// not decoration: unanchored, `TestStyleGate` would also select any future
	// `TestStyleGateXxx`, which is a different measurement wearing a prefix.
	GateRunFilterFormat = "^(%s|%s)$"
)
