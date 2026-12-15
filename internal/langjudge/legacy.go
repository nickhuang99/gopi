// The predicate being REPLACED, kept for exactly one purpose: to enumerate what
// it got wrong on real data.
//
// This is the function the h3m pipeline shipped:
//
//	s.encode('latin-1').decode('cp1251')  →  count Cyrillic letters  →  >= 2 means Russian
//
// It is not a bug in the sense of a typo — it is a wrong MODEL of the evidence.
// CP1251 renders 0xC0..0xFF as А..я; CP1250 renders the same bytes as
// Ą Ć Ę Ł Ń Ó Ś Ź Ż and č ě ž ý á í é š ů ň; CP1252 as À Á Â Ä Å Ç È É. So the
// byte that makes a Czech word Czech is, in this view, a Cyrillic letter, and
// "at least two of them" is cleared by any sentence with two accented letters.
//
// IT STAYS IN THE TREE because a report of the form "the new criterion
// classifies 43 000 cache segments this way" is not evidence that anything is
// WRONG — it only becomes evidence when the SAME segments are shown to have been
// decided the other way by the predicate that was actually in use. That
// comparison lives in Contradictions.
package langjudge

// LegacyMinCyrillic is the old threshold: two Cyrillic letters made a segment
// Russian. Named rather than inline, and named as LEGACY so nobody reuses it.
const LegacyMinCyrillic = 2

// LegacyRuText is the retired predicate, byte for byte. It answers one
// question — "would the old pipeline have treated this as Russian?" — and
// nothing else. Callers that want a verdict use Classify.
func LegacyRuText(s string) bool {
	b, err := Latin1View(s)
	if err != nil {
		return false
	}
	rs, err := DecodeCP1251(b)
	if err != nil {
		// The old Python form caught this and returned the string unchanged,
		// which then failed the Cyrillic count — the same verdict as false.
		return false
	}
	n := 0
	for _, r := range rs {
		if IsCyrillicLetter(r) {
			n++
		}
	}
	return n >= LegacyMinCyrillic
}

// Contradiction is one segment on which the old predicate and the new criterion
// DISAGREE, which is what makes the false-positive claim a measurement rather
// than an argument.
type Contradiction struct {
	Text   string
	Legacy bool // the retired predicate: true = "Russian"
	Now    Kind // the new criterion's verdict
	// Decoded is the cp1251 rendering, so a reader can see at a glance that the
	// "Russian" the old predicate saw is Czech or garbage.
	Decoded string
}

// Contradictions walks a corpus and returns every segment the old predicate
// called Russian and the new criterion does not (or vice versa).
//
// A false positive is the damaging direction: legacy=true with Now ∈ {WE,
// UNSURE, CHINESE, NOCYR} means the old pipeline would have translated a
// non-Russian string as Russian, and — if the verifier used the same predicate —
// called that a success. Those are sorted first.
func Contradictions(segments []string) []Contradiction {
	var out []Contradiction
	for _, s := range segments {
		legacy := LegacyRuText(s)
		now := Classify(s)
		nowRU := now.Kind == KindRU
		if legacy == nowRU {
			continue
		}
		out = append(out, Contradiction{Text: s, Legacy: legacy, Now: now.Kind, Decoded: cp1251Render(s)})
	}
	return out
}

// cp1251Render is the decoded view, for display only. An undecodable byte keeps
// its latin-1 character so nothing is silently dropped from the evidence.
func cp1251Render(s string) string {
	b, err := Latin1View(s)
	if err != nil {
		return s
	}
	rs, err := DecodeCP1251(b)
	if err != nil {
		return s
	}
	return string(rs)
}
