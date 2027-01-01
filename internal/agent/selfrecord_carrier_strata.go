// selfrecord_carrier_strata.go — D 时间分层渲染: the self-record carrier's
// three age tiers.
//
// THE MEASURED PROBLEM. selfRecordCarrierTokenBudget bounds the carrier, and the
// plain rule spends that budget newest-first: the newest notes that fit are
// rendered at maxSelfRecordNoteChars and every older note is dropped whole. On
// the real 1,986-note record that kept 339 notes (B, 49,927 tokens) and left
// the first 80% of the session out of the context entirely; the 34-question
// exam measured direct 23.5% / resolvable 76.5%
// (docs/highlight-selfrecord-proposal-20270101.md).
//
// THE STRATA ANSWER. The same 50,000-token budget is SPLIT BY AGE instead of
// spent newest-first. Notes are ordered oldest-first (the order the record file
// and selfRecord.notes hold them) and cut at two boundaries by note INDEX:
//
//	oldest 60% of notes   short headline only (selfRecordCarrierTierOldMaxRunes)
//	middle 30% of notes   headline + up to selfRecordCarrierTierMidMaxAnchors
//	                      zero-tolerance anchors (task ids, e-mail, URLs, absolute
//	                      paths, hashes, measured numbers)
//	newest 10% of notes   the FULL collapsed note (maxSelfRecordNoteChars)
//
// Each tier may spend its BUDGET SHARE of what remains after the fixed parts
// (header, the footer reservation and — while the whole record does not fit —
// the per-tier omission footers): the oldest tier its share, the middle tier
// its share, and the newest tier whatever is left (it is the most expensive per
// note). A tier that cannot spend its share leaves the rest to the NEXT tier in
// the allocation order (oldest → middle → newest), so unused tokens are never
// wasted. WITHIN a tier the NEWEST notes win: an overflow is cut from the OLD
// end of that tier and counted in that tier's footer (Rule 15 — the loss is
// stated with its count, and the record file is named).
//
// THE POINTER LINE STILL APPEARS ONCE, in the header (selfRecordCarrierPointer-
// Line, not repeated per tier and not per bullet).
//
// When the whole record fits under the budget nothing overflows: every note is
// kept, in every tier, and the render is the legacy all-notes render (the same
// bytes the budgeted newest-first path produced — which is what the existing
// short-record tests pin). The strata only earn their keep when the budget
// bites.
package agent

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	// selfRecordCarrierTierOldShare / MidShare are the fraction of NOTES (by
	// index, oldest-first) that fall in the oldest / middle tier; the rest is
	// the newest tier (10% — the 60/30/10 cut the proposal measured:
	// docs/highlight-selfrecord-proposal-20270101.md §1, D 时间分层).
	selfRecordCarrierTierOldShare = 0.60
	selfRecordCarrierTierMidShare = 0.30

	// selfRecordCarrierTierOldBudgetShare / MidBudgetShare are the fractions of
	// the usable carrier budget the oldest / middle tier may spend; the newest
	// tier takes the remainder (the measured D allocation: 35% / 30% / remainder).
	// A tier that fits under its share returns the rest to the next tier.
	selfRecordCarrierTierOldBudgetShare = 0.35
	selfRecordCarrierTierMidBudgetShare = 0.30

	// selfRecordCarrierTierOldMaxRunes is the oldest tier's headline cap: the
	// opening of the note clipped to this many runes (a verdict-shaped opener,
	// not a sentence). 40 is the top of the measured 24–40 range the proposal
	// left to the implementation.
	selfRecordCarrierTierOldMaxRunes = 40

	// selfRecordCarrierTierMidMaxRunes is the middle tier's headline cap: 60
	// runes, the same width the highlight strategy C measured (60 chars + ≤4
	// anchors).
	selfRecordCarrierTierMidMaxRunes = 60

	// selfRecordCarrierTierMidMaxAnchors is how many zero-tolerance anchors a
	// middle-tier line may carry after its headline (≤4).
	selfRecordCarrierTierMidMaxAnchors = 4

	// selfRecordCarrierHeadlineMinClause is the shortest opening clause a
	// headline will split on — below it the separator is noise ("t1；…") and the
	// opening is kept whole up to the rune cap.
	selfRecordCarrierHeadlineMinClause = 12

	// selfRecordCarrierAnchorMinRunes drops short hits ("5张") that carry no
	// identity — an anchor is a token a reader could grep the file for.
	selfRecordCarrierAnchorMinRunes = 5
)

// The three tier labels — the renderer's own small enum, in their own const
// block so iota starts at 0 (they index fixed-size arrays).
const (
	selfRecordCarrierTierOld = iota
	selfRecordCarrierTierMid
	selfRecordCarrierTierNew
	selfRecordCarrierTierCount
)

// The per-tier omission footers: how many notes were cut from that tier's old
// end, and where the full text lives (Rule 15). Verbs: %d omitted, %d kept,
// %d budget / rune cap, %s self-record file name.
const (
	selfRecordCarrierTierOldOmittedFormat = "(%d oldest note(s) of the record are omitted from this message's oldest tier (short headlines only); every note is stored IN FULL in this session's `%s` — read it there for anything earlier.)\n"
	selfRecordCarrierTierMidOmittedFormat = "(%d middle-tier note(s) are omitted from this message (headline + anchors only); every note is stored IN FULL in this session's `%s`.)\n"
	selfRecordCarrierTierNewOmittedFormat = "(%d newest-tier note(s) were cut from the old end of the newest tier for the %d-token carrier budget — %d rendered in full; every note is stored IN FULL in this session's `%s`.)\n"

	// selfRecordCarrierTierLegendLine states the age-tier scheme ONCE, in the
	// header, when the record was actually tiered — a reader must know a short
	// line is a clipped headline and where the whole note lives (Rule 15).
	selfRecordCarrierTierLegendLine = "(age-tiered: the oldest notes show a short headline only, the middle tier shows headline + anchors, the newest notes appear in full; every note is stored IN FULL in this session's `" + selfRecordFileName + "`.)\n"
)

// selfRecordCarrierAnchorPatterns are the zero-tolerance anchors a middle-tier
// line keeps, in priority order: identifiers a reader needs verbatim (task ids,
// UUIDs, e-mail addresses, URLs, absolute paths, hashes, measured numbers).
// Compiled once at package init — a regex class is a constant, not per-note work.
var selfRecordCarrierAnchorPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\b01a[0-9a-f]{6}-[0-9a-f]{4}-?[0-9a-f]*|\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`),
	regexp.MustCompile(`<[^> ]+@[^> ]+>`),
	regexp.MustCompile(`https?://[^\s，。)）]+`),
	regexp.MustCompile(`/[A-Za-z0-9_.\-]+(?:/[A-Za-z0-9_.\-]+)+`),
	regexp.MustCompile(`\b[0-9a-f]{7,32}\b`),
	regexp.MustCompile(`\b\d+(?:[.,]\d+)?\s?(?:张|个|条|B|KB|MB|GB|行|%|ms|s|次|天)\b`),
}

// selfRecordCarrierHeadline is the first clause of a note's flattened text,
// capped at maxRunes: the note's verdict-shaped opener (split on a clause
// separator when the opening clause is at least
// selfRecordCarrierHeadlineMinClause runes, else the raw opening).
func selfRecordCarrierHeadline(note string, maxRunes int) string {
	flat := selfNoteFullFlatten(note)
	runes := []rune(flat)
	cut := len(runes)
	for _, sep := range []string{"。", "；", "：", "，", " | ", "; "} {
		idx := strings.Index(flat, sep)
		if idx <= 0 {
			continue
		}
		n := len([]rune(flat[:idx]))
		if n < selfRecordCarrierHeadlineMinClause || n >= cut {
			continue
		}
		cut = n
	}
	if cut > maxRunes {
		cut = maxRunes
	}
	return string(runes[:cut])
}

// selfRecordCarrierAnchors extracts up to maxAnchors zero-tolerance anchors from
// a note, in pattern-priority order, deduplicated.
func selfRecordCarrierAnchors(note string, maxAnchors int) []string {
	if maxAnchors <= 0 {
		return nil
	}
	flat := selfNoteFullFlatten(note)
	seen := make(map[string]bool, maxAnchors)
	var out []string
	for _, re := range selfRecordCarrierAnchorPatterns {
		if len(out) >= maxAnchors {
			break
		}
		for _, m := range re.FindAllString(flat, maxAnchors) {
			if len([]rune(m)) < selfRecordCarrierAnchorMinRunes || seen[m] {
				continue
			}
			seen[m] = true
			out = append(out, m)
			if len(out) >= maxAnchors {
				break
			}
		}
	}
	return out
}

// selfRecordCarrierTierBounds returns the [lo, hi) note-index range (oldest-
// first index) of the three tiers for n notes.
func selfRecordCarrierTierBounds(n int) [selfRecordCarrierTierCount][2]int {
	var b [selfRecordCarrierTierCount][2]int
	oldEnd := int(float64(n)*selfRecordCarrierTierOldShare + 1e-9)
	newStart := n - int(float64(n)*(1.0-selfRecordCarrierTierOldShare-selfRecordCarrierTierMidShare)+1e-9)
	if oldEnd > n {
		oldEnd = n
	}
	if newStart < oldEnd {
		newStart = oldEnd
	}
	if newStart > n {
		newStart = n
	}
	b[selfRecordCarrierTierOld] = [2]int{0, oldEnd}
	b[selfRecordCarrierTierMid] = [2]int{oldEnd, newStart}
	b[selfRecordCarrierTierNew] = [2]int{newStart, n}
	return b
}

// selfRecordCarrierTierOf returns the tier of oldest-first note index i of n.
func selfRecordCarrierTierOf(i, n int) int {
	b := selfRecordCarrierTierBounds(n)
	if i < b[selfRecordCarrierTierOld][1] {
		return selfRecordCarrierTierOld
	}
	if i < b[selfRecordCarrierTierMid][1] {
		return selfRecordCarrierTierMid
	}
	return selfRecordCarrierTierNew
}

// selfRecordCarrierTierText renders ONE note's BODY for its tier (no bullet
// mark): the text the carrier shows, and the text the liveness check looks for.
func selfRecordCarrierTierText(note string, tier int) string {
	switch tier {
	case selfRecordCarrierTierOld:
		return selfRecordCarrierHeadline(note, selfRecordCarrierTierOldMaxRunes)
	case selfRecordCarrierTierMid:
		line := selfRecordCarrierHeadline(note, selfRecordCarrierTierMidMaxRunes)
		if an := selfRecordCarrierAnchors(note, selfRecordCarrierTierMidMaxAnchors); len(an) > 0 {
			line += " | " + strings.Join(an, " ")
		}
		return line
	default:
		capped, _ := collapseSelfNoteCount(note)
		return capped
	}
}

// selfRecordStrataItem is one note's place in a stratified carrier: the tier
// that owns it, the body text the carrier shows for it, whether it survived the
// budget, and what its line cost.
type selfRecordStrataItem struct {
	tier    int
	text    string
	line    string
	tokens  int
	dropped int
	kept    bool
}

// selfRecordStratumSelection is the ONE selection answer for the stratified
// renderer — the per-note items, whether anything was omitted, per-tier kept
// and omitted counts and the token total. Shared by the renderer and by
// ensureSelfRecordPresent's liveness check (Rule 14: one arithmetic).
type selfRecordStratumSelection struct {
	items     []selfRecordStrataItem
	allKept   bool
	kept      [selfRecordCarrierTierCount]int
	omitted   [selfRecordCarrierTierCount]int
	firstKept [selfRecordCarrierTierCount]int
	total     int
}

// selfRecordStratifiedSelect picks the per-note selection under budgetTokens.
// budgetTokens <= 0 disables the budget: every note is kept in its tier's form.
func (a *Agent) selfRecordStratifiedSelect(headerText string, notes []string, budgetTokens int) selfRecordStratumSelection {
	n := len(notes)
	sel := selfRecordStratumSelection{items: make([]selfRecordStrataItem, n)}
	for t := 0; t < selfRecordCarrierTierCount; t++ {
		sel.firstKept[t] = -1
	}
	if n == 0 {
		sel.allKept = true
		return sel
	}
	headerTokens := a.selfRecordTokenCount(headerText)

	// The whole record under the LEGACY render (every note collapsed at
	// maxSelfRecordNoteChars) fits → keep every note, no tiering, no footers.
	// This is what makes a short record render exactly as before.
	legacyTokens := make([]int, n)
	legacyText := make([]string, n)
	legacyTotal := headerTokens
	truncatedLegacy := 0
	for i, note := range notes {
		capped, dropped := collapseSelfNoteCount(note)
		legacyText[i] = capped
		line := selfRecordCarrierLine(capped)
		legacyTokens[i] = a.selfRecordTokenCount(line)
		legacyTotal += legacyTokens[i]
		if dropped > 0 {
			truncatedLegacy++
		}
	}
	if truncatedLegacy > 0 {
		legacyTotal += a.selfRecordTokenCount(fmt.Sprintf(selfRecordTruncatedNotesFormat, truncatedLegacy, maxSelfRecordNoteChars, selfRecordFileName))
	}
	if budgetTokens <= 0 || legacyTotal <= budgetTokens {
		sel.allKept = true
		sel.total = legacyTotal
		for i, note := range notes {
			_, dropped := collapseSelfNoteCount(note)
			sel.items[i] = selfRecordStrataItem{
				tier:    selfRecordCarrierTierNew,
				text:    legacyText[i],
				line:    selfRecordCarrierLine(legacyText[i]),
				tokens:  legacyTokens[i],
				dropped: dropped,
				kept:    true,
			}
		}
		return sel
	}

	// The record overflows: every note gets its tier rendering, and the three
	// tier footers become part of the carrier, so their widest spelling is
	// reserved up front — the arithmetic reserves what it will emit.
	for i, note := range notes {
		t := selfRecordCarrierTierOf(i, n)
		text := selfRecordCarrierTierText(note, t)
		line := selfRecordCarrierLine(text)
		_, dropped := collapseSelfNoteCount(note)
		sel.items[i] = selfRecordStrataItem{
			tier:    t,
			text:    text,
			line:    line,
			tokens:  a.selfRecordTokenCount(line),
			dropped: dropped,
		}
	}
	reserve := a.selfRecordTokenCount(selfRecordCarrierTierLegendLine) +
		a.selfRecordTokenCount(fmt.Sprintf(selfRecordCarrierTierOldOmittedFormat, n, selfRecordFileName)) +
		a.selfRecordTokenCount(fmt.Sprintf(selfRecordCarrierTierMidOmittedFormat, n, selfRecordFileName)) +
		a.selfRecordTokenCount(fmt.Sprintf(selfRecordCarrierTierNewOmittedFormat, n, budgetTokens, n, selfRecordFileName))
	usable := budgetTokens - headerTokens - reserve
	if usable < 0 {
		usable = 0
	}
	bounds := selfRecordCarrierTierBounds(n)
	// ALLOCATION ORDER oldest → middle → newest: the old tiers are cheap (short
	// headlines) and their whole purpose is to keep old history readable at all,
	// so they pick FIRST under their share; whatever they do not spend flows to
	// the next tier and the newest tier takes the remainder. WITHIN a tier the
	// NEWEST note wins — an overflow is cut from the tier's OLD end.
	order := [selfRecordCarrierTierCount]int{selfRecordCarrierTierOld, selfRecordCarrierTierMid, selfRecordCarrierTierNew}
	shares := [selfRecordCarrierTierCount]float64{selfRecordCarrierTierOldBudgetShare, selfRecordCarrierTierMidBudgetShare, 1.0}
	left := usable
	for _, t := range order {
		lo, hi := bounds[t][0], bounds[t][1]
		limit := left
		if capped := int(float64(usable)*shares[t] + 1e-9); capped < limit {
			limit = capped
		}
		start := hi
		spent := 0
		for i := hi - 1; i >= lo; i-- {
			if spent+sel.items[i].tokens > limit {
				break
			}
			spent += sel.items[i].tokens
			start = i
		}
		for i := start; i < hi; i++ {
			sel.items[i].kept = true
		}
		sel.kept[t] = hi - start
		sel.omitted[t] = start - lo
		if start < hi {
			sel.firstKept[t] = start
		}
		left -= spent
	}
	sel.total = budgetTokens - left - headerTokens - reserve
	return sel
}

// renderSelfRecordCarrierStratified is the D render: header (with the ONE
// pointer line) → kept notes in file order (oldest first) → the per-tier
// omission footers (oldest, middle, newest; only for tiers that omitted) → the
// truncated-notes footer. A record that fits under the budget renders as the
// legacy all-notes message (no tier footers).
func (a *Agent) renderSelfRecordCarrierStratified(budgetTokens int) string {
	headerText := a.selfRecordCarrierHeader()
	notes := a.selfRecord.notes
	sel := a.selfRecordStratifiedSelect(headerText, notes, budgetTokens)
	var b strings.Builder
	b.WriteString(headerText)
	if !sel.allKept {
		b.WriteString(selfRecordCarrierTierLegendLine)
	}
	truncated := 0
	for i := range sel.items {
		if !sel.items[i].kept {
			continue
		}
		if sel.allKept && sel.items[i].dropped > 0 {
			truncated++
		}
		b.WriteString(sel.items[i].line)
	}
	if !sel.allKept {
		if sel.omitted[selfRecordCarrierTierOld] > 0 {
			b.WriteString(fmt.Sprintf(selfRecordCarrierTierOldOmittedFormat, sel.omitted[selfRecordCarrierTierOld], selfRecordFileName))
		}
		if sel.omitted[selfRecordCarrierTierMid] > 0 {
			b.WriteString(fmt.Sprintf(selfRecordCarrierTierMidOmittedFormat, sel.omitted[selfRecordCarrierTierMid], selfRecordFileName))
		}
		if sel.omitted[selfRecordCarrierTierNew] > 0 {
			b.WriteString(fmt.Sprintf(selfRecordCarrierTierNewOmittedFormat, sel.omitted[selfRecordCarrierTierNew], budgetTokens, sel.kept[selfRecordCarrierTierNew], selfRecordFileName))
		}
		// notes shown in the newest tier may still be cut at the per-note render
		// budget (maxSelfRecordNoteChars) — count those the same way the legacy
		// renderer does.
		for i := range sel.items {
			if sel.items[i].kept && sel.items[i].tier == selfRecordCarrierTierNew && sel.items[i].dropped > 0 {
				truncated++
			}
		}
	}
	if truncated > 0 {
		b.WriteString(fmt.Sprintf(selfRecordTruncatedNotesFormat, truncated, maxSelfRecordNoteChars, selfRecordFileName))
	}
	return b.String()
}
