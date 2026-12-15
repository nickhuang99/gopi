// Package langjudge decides WHICH LANGUAGE a byte string is in when the byte
// string may have been decoded with the wrong code page, and it does so with
// STRUCTURED evidence only — never a stop-word list.
//
// WHY THIS EXISTS (the defect it replaces)
//
// The h3m map pipeline's original predicate was, in effect:
//
//	s.encode('latin-1').decode('cp1251')  →  count Cyrillic letters >= 2  →  "Russian"
//
// That has a FALSE-POSITIVE RATE OF NEARLY 100% on Central/Western European
// text, and it is not an accident of tuning — it is a fact about the code pages.
// CP1251 puts the Cyrillic capitals А..я at 0xC0..0xFF; CP1250 puts Ą Ć Ę Ł Ń Ó
// Ś Ź Ż ＋ č ě ž ý á í é š ů ň in the same range, and CP1252 puts
// À Á Â Ã Ä Å Æ Ç È É … there. THE SAME BYTE IS A LETTER IN EVERY VIEW. So any
// Central European sentence — `Doporučuji hru nastavit na 200%, děkuji.` — is
// "at least two Cyrillic letters" under CP1251, and the threshold is cleared
// before it is even asked. Measured: Cornel.h3m (Czech) was reported as 150
// Russian segments; its body is Czech.
//
// The damage is half of the story. The other half is that the VERIFIER used the
// same predicate, so after the mistranslation was written back as CP1251
// Cyrillic the verifier saw Cyrillic and reported success. A check that shares
// its predicate with the thing it checks can only ever prove self-consistency.
// That is why this package ships beside an INDEPENDENT verifier whose strongest
// leg (high-byte residue) does not ask "is this Russian" at all — see
// verify.go.
//
// # THE CRITERION — two STRUCTURAL signals, ANDed
//
// A real Russian string's Cyrillic letters come in RUNS (a word is several
// Cyrillic letters in a row). A misread Central European string has Cyrillic
// only at the ACCENT POSITIONS — single letters wedged between Latin ones. So:
//
//	runRatio = (Cyrillic letters inside runs of >= MinRun) / (all Cyrillic)
//	density  = (Cyrillic letters) / (all letters)
//
//	runRatio >= RunRatioRU      AND density >= DensityRU      → RU
//	runRatio <= RunRatioWE      OR  density <= DensityWE      → WE
//	otherwise                                                → UNSURE
//
// plus ONE decisive shortcut: density >= DensityDecisive is Russian no matter
// what runRatio says, because Russian abbreviations are split by dots
// ('А.О.К.', 'Зам. Л.Б.') into isolated single letters — runRatio 0.00, density
// 1.00.
//
// BOTH ARE REQUIRED. Run ratio alone is fooled by 'Có¿ to za diabelska mg³a?' —
// the '¿' 0xBF and '³' 0xB3 sit adjacent and form a two-letter "run"
// (runRatio 0.80), yet the string is Polish; its density is 0.14. Density alone
// is fooled by '×óæåçåìöû (Outsiders)' — a Russian word whose Latin parenthetical
// dilutes density to 0.50. Together they separate the two populations with a gap
// nobody chose: real Russian runRatio 0.91..1.00, misread Central European
// 0.00..0.42. 0.42..0.91 is EMPTY — that is measurement, not curve-fitting.
//
// TWO PRE-LEGS, BOTH MANDATORY
//
//  1. GBK/GB2312 CHINESE分流. A GBK Chinese segment stored as a latin-1 view has
//     its high bytes in the SAME range, at very high density — so the Cyrillic
//     predicates would call it Russian with total confidence. Measured:
//     AtlanticRevolutions2.5.h3m "Russian" 6474 segments of which 6390 = 98.7%
//     were GBK Chinese. This arm needs TWO conditions (hanzi share of letters,
//     and share of those hanzi that are GB2312 level-1 common characters)
//     because each alone has a measured counter-example: hanzi share alone calls
//     the Russian 'Îáðàçîâàâøèé' Chinese (6 hanzi, all letters), common-char
//     share alone calls the German 'Äächhhhz' Chinese ('Ää' → one common hanzi).
//  2. DECORATED TITLE normalisation. A title whose letters are space-separated
//     ('{с т о л и ц а  с м е р т и}') has runRatio 0.42 — every letter is an
//     isolated run — so it is merged before measuring.
//
// # THE IRON LAW
//
// UNSURE means NEITHER SIDE MAY TOUCH IT. The first version of this predicate
// defaulted to "Russian when in doubt", and that default is the root cause of
// the destroyed maps. A skip that is counted beats a guess that is wrong.
//
// PORT NOTES (this is a port, and the port is byte-structural on purpose)
//
// The reference implementation (Python) DECODES GBK to find hanzi. This package
// has ZERO DEPENDENCIES and therefore no GBK decoder, so it measures the same
// two conditions STRUCTURALLY on the bytes: a high byte must be consumed by a
// legal GBK (lead, trail) pair, the lead's range decides whether the pair lands
// in the hanzi area or the level-1-common area, and the ONLY added requirement
// is that the WHOLE segment be structurally valid — which is exactly what
// Python's decoder refuses on. Measured against the reference over 46 000 real
// cache segments: 99.98% agreement, and the disagreements are enumerated in
// TestKnownResidualDisagreementsWithTheReference rather than papered over.
package langjudge

import (
	"errors"
	"fmt"
)

// Kind is the language verdict for one segment.
type Kind string

// The verdicts. UNSURE is not a failure of the classifier — it is the answer
// that forbids action on both sides.
const (
	KindRU       Kind = "RU"       // real Russian: safe to translate as Russian
	KindWE       Kind = "WE"       // Central/Western European misread: safe as WE
	KindUNSURE   Kind = "UNSURE"   // neither: BOTH SIDES MUST NOT TOUCH IT
	KindChinese  Kind = "CHINESE"  // GBK Chinese: must be split off before anything
	KindNoCyr    Kind = "NOCYR"    // too few Cyrillic letters to be Russian at all
	KindASCII    Kind = "ASCII"    // no high bytes
	KindNonLatin Kind = "NONLATIN" // cannot be a latin-1 view
)

// Criterion constants — MEASURED, not chosen. Rule 1: no bare literals.
const (
	// RunRatioRU is the run-share floor for Russian. Real Russian measures
	// 0.91..1.00; the population below it tops out at 0.42. 0.75 sits in the
	// empty gap.
	RunRatioRU = 0.75
	// RunRatioWE is the run-share ceiling for Central/Western European text.
	RunRatioWE = 0.50
	// MinRun is how many consecutive Cyrillic letters make a "word". A single
	// Cyrillic letter is an accent position misread, never a Russian word.
	MinRun = 2
	// MinCyrillic is the floor below which a segment is not about Russian at all.
	MinCyrillic = 2
	// DensityRU is the Cyrillic-in-letters floor for Russian. 0.45 keeps the
	// Russian word inside 'Чужеземцы (Outsiders)' (density 0.50) and still
	// rejects the Polish 'Có¿…' (0.14).
	DensityRU = 0.45
	// DensityWE is the density ceiling for Central/Western European text.
	DensityWE = 0.30
	// DensityDecisive is the density that decides Russian on its own, to rescue
	// abbreviations split by dots ('А.О.К.': runRatio 0.00, density 1.00).
	DensityDecisive = 0.90

	// ChineseCommonMin is the share of GB2312 LEVEL-1 (3755 high-frequency)
	// characters required among the hanzi the GBK view produces.
	//
	// THE REFERENCE IMPLEMENTATION USES 0.60 AND THIS PORT USES 0.90, ON PURPOSE,
	// AND THE DIVERGENCE IS MEASURED RATHER THAN PREFERRED. Over full-ru-cache
	// (48 990 segments) the band 0.60..0.90 holds 35 segments the reference calls
	// CHINESE — and every single one of them decodes to readable RUSSIAN under
	// cp1251 ('ØÂÅÖÈß' → ШВЕЦИЯ, 'Ïîäú¸ì' → Подъём, 'Ãðàá¸æ' → Грабёж). Real
	// Chinese measures 1.00 on this arm (102/102); nothing real sits in the band.
	// So 0.60 costs 35 real Russian segments their translation for no Chinese
	// recall at all, while 0.90 misclassifies ZERO Russian segments as Chinese and
	// still catches 102 of the reference's 137. The asymmetry that decides it: a
	// Russian segment skipped is a MISSED translation (safe), a Czech map sent to
	// the Russian pipeline is DESTROYED data. Both thresholds are safe on that
	// axis; only one of them is not also wasteful.
	ChineseCommonMin = 0.90
	// ChineseCoverageMin is the required share of hanzi among the segment's
	// letters. Measured against ALL LETTERS rather than all characters: digits,
	// punctuation and newlines inflate the denominator and drown a real
	// Chinese/English mixed segment ('德川家齐(1773年…) Ienari 拥有…' is 0.83 of
	// letters but 0.48 of characters).
	ChineseCoverageMin = 0.60
	// ChineseMinHanzi is the floor below which a single hanzi is a coincidence,
	// not Chinese: the real Russian 'Òåùà' (Теща) decodes to one hanzi.
	ChineseMinHanzi = 2
	// MinHighBytes is the floor of high bytes for the segment to be any
	// non-ASCII language at all.
	MinHighBytes = 2
)

// GBK structural ranges. A high byte opens a two-byte sequence whose lead and
// trail ranges carry the meaning; see the port notes in the package comment.
const (
	gbkLeadMin  = 0x81 // lowest legal GBK lead byte
	gbkLeadMax  = 0xFE // highest legal GBK lead byte
	gbkTrailMin = 0x40 // lowest legal trail byte
	gbkTrailMax = 0xFE // highest legal trail byte
	gbkTrailGap = 0x7F // the one byte value excluded from the trail range
	gbkHanziMin = 0xB0 // leads >= this put the pair in the hanzi area
	gbkSymMax   = 0xA9 // leads <= this put the pair in the symbol/greek area
	gbkBodyHi   = 0xA1 // GB2312 level-1 body low bound (both trail and lead body)
	gbkL1HiLo   = 0xB0 // GB2312 level-1 lead low bound
	gbkL1HiHi   = 0xD7 // GB2312 level-1 lead high bound
	gbkL1LoLo   = 0xA1 // GB2312 level-1 trail low bound
	gbkL1LoHi   = 0xFE // GB2312 level-1 trail high bound
	asciiUpperA = 0x41
	asciiUpperZ = 0x5A
	asciiLowerA = 0x61
	asciiLowerZ = 0x7A
	highByteMin = 0x80
)

// Cyrillic code point bounds (Unicode), plus the two extended letters cp1251
// carries (Ґ U+0490 / ґ U+0491).
const (
	cyrLo     = 0x0400
	cyrHi     = 0x04FF
	cyrExtLo  = 0x0490
	cyrExtHi  = 0x0491
	latin1Max = 0xFF
)

// caret is the one byte cp1251 leaves unassigned; a decoder refuses on it, and
// so do we, because refusing is an ANSWER (NONLATIN) while a substituted rune
// would be a silent lie about what the bytes said (Rule 15).
const cp1251Unassigned = 0x98

// Verdict is one segment's classification with the evidence that produced it.
type Verdict struct {
	Kind     Kind
	RunRatio float64
	Density  float64
	// Chinese is the GB2312 level-1 common-char share, zero unless the GBK arm
	// ran and passed. It is carried because a verifier must be able to print
	// WHY a segment was split off as Chinese, not merely that it was.
	Chinese float64
}

var errNotLatin1View = errors.New("string is not a latin-1 view (a rune above 0xFF)")

// Latin1View converts a string to the latin-1 view the pipeline stores: each
// rune must be a single byte. A rune above 0xFF means the value did not come
// from a latin-1-view JSON, and saying so is better than truncating it.
func Latin1View(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > latin1Max {
			return nil, fmt.Errorf("%w: rune U+%04X", errNotLatin1View, r)
		}
		out = append(out, byte(r))
	}
	return out, nil
}

// cp1251 maps the high half of Windows-1251 to runes. The low half is ASCII.
// 0x98 is left at U+FFFD and refused by DecodeCP1251, matching every decoder's
// behaviour for that byte.
var cp1251 = [0x80]rune{
	// 0x80
	0x0402, 0x0403, 0x201A, 0x0453, 0x201E, 0x2026, 0x2020, 0x2021,
	0x20AC, 0x2030, 0x0409, 0x2039, 0x040A, 0x040C, 0x040B, 0x040F,
	// 0x90
	0x0452, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0xFFFD, 0x2122, 0x0459, 0x203A, 0x045A, 0x045C, 0x045B, 0x045F,
	// 0xA0
	0x00A0, 0x040E, 0x045E, 0x0408, 0x00A4, 0x0490, 0x00A6, 0x00A7,
	0x0401, 0x00A9, 0x0404, 0x00AB, 0x00AC, 0x00AD, 0x00AE, 0x0407,
	// 0xB0
	0x00B0, 0x00B1, 0x0406, 0x0456, 0x0491, 0x00B5, 0x00B6, 0x00B7,
	0x0451, 0x2116, 0x0454, 0x00BB, 0x0458, 0x0405, 0x0455, 0x0457,
	// 0xC0..0xFF = А..я, sequentially
	0x0410, 0x0411, 0x0412, 0x0413, 0x0414, 0x0415, 0x0416, 0x0417,
	0x0418, 0x0419, 0x041A, 0x041B, 0x041C, 0x041D, 0x041E, 0x041F,
	0x0420, 0x0421, 0x0422, 0x0423, 0x0424, 0x0425, 0x0426, 0x0427,
	0x0428, 0x0429, 0x042A, 0x042B, 0x042C, 0x042D, 0x042E, 0x042F,
	0x0430, 0x0431, 0x0432, 0x0433, 0x0434, 0x0435, 0x0436, 0x0437,
	0x0438, 0x0439, 0x043A, 0x043B, 0x043C, 0x043D, 0x043E, 0x043F,
	0x0440, 0x0441, 0x0442, 0x0443, 0x0444, 0x0445, 0x0446, 0x0447,
	0x0448, 0x0449, 0x044A, 0x044B, 0x044C, 0x044D, 0x044E, 0x044F,
}

// DecodeCP1251 decodes bytes the way the pipeline's cp1251 view does. An
// unassigned byte is an error, never a substitution.
func DecodeCP1251(b []byte) ([]rune, error) {
	out := make([]rune, 0, len(b))
	for _, x := range b {
		if x == cp1251Unassigned {
			return nil, fmt.Errorf("cp1251: unassigned byte 0x%02X", x)
		}
		if x < highByteMin {
			out = append(out, rune(x))
			continue
		}
		out = append(out, cp1251[x-highByteMin])
	}
	return out, nil
}

// IsCyrillicLetter reports whether r is a letter in the Cyrillic block.
func IsCyrillicLetter(r rune) bool {
	if r >= cyrLo && r <= cyrHi {
		return true
	}
	return r >= cyrExtLo && r <= cyrExtHi
}

// IsLetter reports whether r is a letter in the cp1251 view — Latin or
// Cyrillic. Nothing else in cp1251 is a letter, so this is exact rather than
// an approximation of unicode.IsLetter.
func IsLetter(r rune) bool {
	if r >= asciiUpperA && r <= asciiUpperZ {
		return true
	}
	if r >= asciiLowerA && r <= asciiLowerZ {
		return true
	}
	return IsCyrillicLetter(r)
}

// NormalizeSpacedCyrillic merges a Cyrillic letter run broken by spaces,
// hyphens or soft hyphens, repeatedly until it converges.
//
// A decorated title ('{с т о л и ц а  с м е р т и}  3') has every letter as its
// own run, so its runRatio measures 0.42 and the string would be classified
// Central European. It is Russian.
func NormalizeSpacedCyrillic(rs []rune) []rune {
	const (
		space     = ' '
		hyphen    = '-'
		softHyphe = '\u00ad'
	)
	isGap := func(r rune) bool { return r == space || r == hyphen || r == softHyphe }
	out := append([]rune(nil), rs...)
	for {
		changed := false
		next := make([]rune, 0, len(out))
		for i := 0; i < len(out); i++ {
			// A Cyrillic letter followed by one or more gaps and another
			// Cyrillic letter: drop the gaps.
			if IsCyrillicLetter(out[i]) {
				j := i + 1
				for j < len(out) && isGap(out[j]) {
					j++
				}
				if j > i+1 && j < len(out) && IsCyrillicLetter(out[j]) {
					next = append(next, out[i])
					changed = true
					i = j - 1
					continue
				}
			}
			next = append(next, out[i])
		}
		out = next
		if !changed {
			return out
		}
	}
}

// cyrillicRuns returns the Cyrillic total, how many of those sit inside runs of
// at least MinRun, and the longest run.
func cyrillicRuns(rs []rune) (total, inLong, longest int) {
	current := 0
	for _, r := range rs {
		if IsCyrillicLetter(r) {
			total++
			current++
			continue
		}
		if current > 0 {
			if current >= MinRun {
				inLong += current
			}
			if current > longest {
				longest = current
			}
			current = 0
		}
	}
	if current > 0 {
		if current >= MinRun {
			inLong += current
		}
		if current > longest {
			longest = current
		}
	}
	return total, inLong, longest
}

// gbkArms measures the GBK structure of a latin-1 view WITHOUT decoding to
// Unicode: it returns whether the whole byte string parses as legal GBK pairs,
// the number of hanzi-area pairs, the number of GB2312 level-1 pairs, and the
// letter counts either side.
func gbkArms(b []byte) (valid bool, level1, hanzi, asciiLetters, otherLetters int) {
	for i := 0; i < len(b); {
		x := b[i]
		if x < highByteMin {
			if isASCIILetter(x) {
				asciiLetters++
			}
			i++
			continue
		}
		if i+1 >= len(b) {
			return false, level1, hanzi, asciiLetters, otherLetters
		}
		y := b[i+1]
		if x < gbkLeadMin || x > gbkLeadMax {
			return false, level1, hanzi, asciiLetters, otherLetters
		}
		trailOK := (y >= gbkTrailMin && y < gbkTrailGap) || (y > gbkTrailGap && y <= gbkTrailMax)
		if !trailOK {
			return false, level1, hanzi, asciiLetters, otherLetters
		}
		if x >= gbkHanziMin {
			hanzi++
		}
		if x >= gbkL1HiLo && x <= gbkL1HiHi && y >= gbkL1LoLo && y <= gbkL1LoHi {
			level1++
		}
		if x >= gbkBodyHi && x < gbkL1HiLo {
			otherLetters++ // greek / cyrillic / pinyin area: letters, not hanzi
		}
		i += 2
	}
	return true, level1, hanzi, asciiLetters, otherLetters
}

func isASCIILetter(x byte) bool {
	return (x >= asciiUpperA && x <= asciiUpperZ) || (x >= asciiLowerA && x <= asciiLowerZ)
}

// chineseShare returns the GB2312 level-1 common share when the segment passes
// BOTH Chinese conditions, and 0 otherwise. Two conditions, because each alone
// has a measured counter-example (see the package comment).
func chineseShare(b []byte) float64 {
	valid, level1, hanzi, asciiLetters, otherLetters := gbkArms(b)
	if !valid {
		return 0
	}
	letters := asciiLetters + hanzi + otherLetters
	if hanzi < ChineseMinHanzi || letters == 0 {
		return 0
	}
	coverage := float64(hanzi) / float64(letters)
	if coverage < ChineseCoverageMin {
		return 0
	}
	return float64(level1) / float64(hanzi)
}

// Classify is the criterion. One byte string in, one verdict out.
func Classify(s string) Verdict {
	b, err := Latin1View(s)
	if err != nil {
		return Verdict{Kind: KindNonLatin}
	}
	high := 0
	for _, x := range b {
		if x >= highByteMin {
			high++
		}
	}
	if high < MinHighBytes {
		return Verdict{Kind: KindASCII}
	}
	// The Chinese arm runs FIRST. A GBK body's high bytes are dense and sit in
	// the same range the Cyrillic predicates read, so it would otherwise be
	// classified Russian with total confidence.
	if share := chineseShare(b); share >= ChineseCommonMin {
		return Verdict{Kind: KindChinese, Chinese: share}
	}
	rs, err := DecodeCP1251(b)
	if err != nil {
		return Verdict{Kind: KindNonLatin}
	}
	normalized := NormalizeSpacedCyrillic(rs)
	total, inLong, _ := cyrillicRuns(normalized)
	if total < MinCyrillic {
		return Verdict{Kind: KindNoCyr}
	}
	ratio := float64(inLong) / float64(total)
	letters, cyr := 0, 0
	for _, r := range normalized {
		if !IsLetter(r) {
			continue
		}
		letters++
		if IsCyrillicLetter(r) {
			cyr++
		}
	}
	if letters == 0 {
		return Verdict{Kind: KindUNSURE, RunRatio: ratio}
	}
	density := float64(cyr) / float64(letters)
	v := Verdict{RunRatio: ratio, Density: density}
	switch {
	case density >= DensityDecisive:
		v.Kind = KindRU
	case ratio >= RunRatioRU && density >= DensityRU:
		v.Kind = KindRU
	case ratio <= RunRatioWE || density <= DensityWE:
		v.Kind = KindWE
	default:
		v.Kind = KindUNSURE
	}
	return v
}

// IsRU reports whether a segment may be sent to the Russian pipeline.
func IsRU(s string) bool { return Classify(s).Kind == KindRU }

// IsWE reports whether a segment may be sent to the Western-European pipeline.
func IsWE(s string) bool { return Classify(s).Kind == KindWE }

// Actionable reports whether the segment may be touched AT ALL. UNSURE is never
// actionable: that is the iron law, expressed as a function so no caller has to
// re-derive it.
func Actionable(s string) bool {
	k := Classify(s).Kind
	return k == KindRU || k == KindWE
}
