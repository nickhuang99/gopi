// Independent verification for the language pipeline.
//
// THE POINT OF THIS FILE, stated once and loudly: it must NOT share its verdict
// with the thing it verifies. The pipeline that produced this defect had one
// predicate; the extractor used it to decide what to translate and the verifier
// used it to decide whether the translation worked. So when the predicate was
// wrong — and it was wrong on nearly every Central European map — the verifier
// agreed with the extractor, and its agreement was not evidence of anything. A
// check that shares its instrument with its subject can only ever prove
// self-consistency.
//
// So this verifier has TWO legs, and the STRONGER one never mentions Russian:
//
//	leg A — residue (byte-level, language-free). An English product's text is
//	        ASCII. Any byte >= 0x80 left in it is residue, whatever language it
//	        used to be and however it would be classified. This is the leg that
//	        cannot be fooled by a bad language predicate, because it does not
//	        use one. A Chinese segment, a Czech segment and a Russian segment
//	        are all simply "bytes that should have been replaced".
//
//	leg B — census (classified). The same Classify the pipeline would use, run
//	        over the finished text to report the RU / WE / UNSURE / CHINESE
//	        distribution. It is here to NAME what residue survived —
//	        "WE 3 segments remain" locates the damage, while "17 high-byte
//	        segments remain" only counts it. It is an EXPLANATION, and leg A is
//	        the verdict: if the two ever disagree, leg A wins.
//
// A product containing even ONE segment classified WE is a FAILURE, because a
// WE segment in an English product is a Central/Western European string that
// the pipeline either mistranslated or never should have been given — either
// way, this is the exact shape of the destroyed-map incident.
package langjudge

import (
	"fmt"
	"sort"
	"strings"
)

// Segment is one string lifted out of a product or cache, with its verdict.
type Segment struct {
	Text    string
	Verdict Verdict
	// HighBytes is the count of bytes >= 0x80: leg A's measurement, taken
	// without asking what language the bytes are.
	HighBytes int
}

// Census is the distribution of one product or cache.
type Census struct {
	// Counts is segments per verdict kind.
	Counts map[Kind]int
	// Residues are the segments leg A found (any high byte at all), in the
	// order the scanner met them. This is the independent finding.
	Residues []Segment
	// Total is how many segments were judged — a scan that judged nothing must
	// be distinguishable from a scan that found nothing (Rule 15).
	Total int
}

// Add records one segment.
func (c *Census) Add(s string) {
	if c.Counts == nil {
		c.Counts = make(map[Kind]int)
	}
	v := Classify(s)
	c.Total++
	c.Counts[v.Kind]++
	hb := highByteCount(s)
	if hb > 0 {
		c.Residues = append(c.Residues, Segment{Text: s, Verdict: v, HighBytes: hb})
	}
}

func highByteCount(s string) int {
	n := 0
	for _, r := range s {
		if r > latin1Max {
			// Not a latin-1 view at all: every rune is already "not ASCII",
			// so count it and let the verdict say NONLATIN.
			n++
			continue
		}
		if byte(r) >= highByteMin {
			n++
		}
	}
	return n
}

// KindOrder is the print order of the distribution — fixed so two runs are
// comparable line by line.
var KindOrder = []Kind{KindRU, KindWE, KindUNSURE, KindChinese, KindNoCyr, KindASCII, KindNonLatin}

// Distribution renders the counts in KindOrder, including the zero counts (a
// missing line and a zero line must not look the same).
func (c *Census) Distribution() string {
	var b strings.Builder
	for _, k := range KindOrder {
		fmt.Fprintf(&b, "%s=%d ", k, c.Counts[k])
	}
	fmt.Fprintf(&b, "total=%d", c.Total)
	return strings.TrimSpace(b.String())
}

// Audit is the verifier's own answer, and it is deliberately not a bool: a
// caller that prints it gets the reason with it. It is a DIFFERENT type from
// Verdict on purpose — the per-segment classification and the product-level
// acceptance are two different judgements, and letting one stand in for the
// other is how "the verifier agreed with the extractor" happened.
type Audit struct {
	// Failed is true when the product must not be accepted.
	Failed bool
	// Reasons are the individual findings, each naming its own cause (Rule 15).
	Reasons []string
	// Census is the classified distribution.
	Census Census
	// WECount / ResidueCount are the two numbers a reader acts on.
	WECount      int
	ResidueCount int
}

// Failure classes. Named constants, because a caller may switch on them.
const (
	FailWESegmentRemains  = "a Western-European segment remains in the product"
	FailHighByteResidue   = "high-byte residue remains (language-free leg)"
	FailNothingWasScanned = "the scan judged no segment at all"
)

// VerifyCensus applies the two legs to a finished product's segments.
//
//	requireASCII — the product's contract is ASCII text. Leg A then treats ANY
//	               high byte as residue. A product that legitimately carries
//	               CP1252 accents sets this false, and leg A degrades to
//	               "residue of bytes the classifier calls RU/CHINESE/UNSURE",
//	               which is weaker on purpose and is reported as such.
//
// The WE-segment rule is unconditional: it is the incident's own signature.
func VerifyCensus(c Census, requireASCII bool) Audit {
	v := Audit{Census: c, WECount: c.Counts[KindWE]}
	v.ResidueCount = len(c.Residues)
	if c.Total == 0 {
		v.Failed = true
		v.Reasons = append(v.Reasons, FailNothingWasScanned+": a green over an empty scan reads exactly like a clean product")
		return v
	}
	if v.WECount > 0 {
		v.Failed = true
		v.Reasons = append(v.Reasons, fmt.Sprintf("%s: %d segment(s)", FailWESegmentRemains, v.WECount))
	}
	if requireASCII && v.ResidueCount > 0 {
		v.Failed = true
		v.Reasons = append(v.Reasons, fmt.Sprintf("%s: %d segment(s) still carry a byte >= 0x80", FailHighByteResidue, v.ResidueCount))
	}
	return v
}

// ResidueReport prints the residue segments, one per line, with the evidence
// that makes each one checkable at a glance: its high-byte count, its verdict,
// and the text itself. A count with no list is not evidence.
func ResidueReport(c Census, limit int) string {
	segs := append([]Segment(nil), c.Residues...)
	sort.SliceStable(segs, func(i, j int) bool { return segs[i].HighBytes > segs[j].HighBytes })
	var b strings.Builder
	shown := len(segs)
	if limit > 0 && shown > limit {
		shown = limit
	}
	for _, s := range segs[:shown] {
		fmt.Fprintf(&b, "  [%s hb=%d] %q\n", s.Verdict.Kind, s.HighBytes, truncate(s.Text, 120))
	}
	if shown < len(segs) {
		fmt.Fprintf(&b, "  … %d more (raise --limit to see them)\n", len(segs)-shown)
	}
	return b.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
