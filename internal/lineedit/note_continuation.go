package lineedit

// note_continuation.go — THE CONTINUATION GUTTER OF A NOTE ROW, and why it is
// BLANK CELLS plus an ATTRIBUTE rather than a glyph.
//
// THE DEFECT THIS FILE REPLACES (measured 2026-11-27, task 01a21a06). A note
// (tool-activity) row wider than the band used to open its continuation rows with
// the glyph `↳ ` — written into CELLS at column 0, so the character was part of
// the row's text and part of every selection a reader made. The operator's
// complaint was exactly that: selecting a long command off the screen and pasting
// it into a shell carried U+21B3, and the break often landed after a `|`, so the
// paste was not the command. The measured red proof (the simplest one that is not
// a coincidence of shell quoting) is a compound command whose wrap falls before a
// reserved word:
//
//	for i in 1 2 3; do echo "$i"; ↳done     →  bash -n: syntax error: unexpected end of file
//	for i in 1 2 3; do echo "$i";   done     →  bash -n: (clean)
//
// (a `↳` after a `|` happens to parse — it becomes a command name — which is why
// a red proof that used only pipes would measure nothing.)
//
// WHY A BLANK INDENT STILL SAYS "THIS ROW CONTINUES THE ONE ABOVE":
//
//  1. the note block has ONE left edge at column 0, and a fresh row opens there
//     with the caller's own glyph (`⚙ ` for a tool call). Two blank cells at
//     column 0 therefore cannot be a fresh row — there is no note row whose first
//     cell is blank;
//  2. the DIM attribute (NoteIndent, the palette's field below the answer's own
//     weight) draws the indent visibly quieter than the command it introduces, so
//     the reader still sees the row as a tail rather than as a new call;
//  3. and the cells carry NOTHING a shell would trip on: a selection joins back
//     into the command, which is the property the old glyph destroyed.
//
// IT IS THE SAME TWO CELLS the glyph occupied, so no existing row moves: the
// width contract (cutNoteRowCopied's reservation) is unchanged, and a transcript
// laid out before this change keeps its column arithmetic.

// NoteWrapIndent is the gutter a note row carries when it CONTINUES the row above
// it: exactly the two cells every other gutter occupies (TurnMarker, ThinkingGutter,
// ToolGlyph-width), so the activity block keeps one left edge, and BLANK because
// the row's cells are the command itself (see this file's header).
//
// It is a named constant (Rule 1/13) and it is the ONE definition: the live band
// (answer.go's lineGutter), the row cutter's width reservation (cutNoteRowCopied)
// and internal/replayplay's wrap prefix all read it, so a change to the gutter's
// width cannot leave one path reserving a different number of cells (Rule 14 —
// the live screen and the replay must not diverge).
const NoteWrapIndent = "  "

// NoteIndentCell is how wide the continuation gutter is, in cells. It is derived
// from NoteWrapIndent rather than spelled a second time, so the two cannot drift.
const NoteIndentCell = len(NoteWrapIndent)

// noteIndentCells answers the bytes of one continuation gutter under pal: the
// NoteWrapIndent cells under the palette's NoteIndent emphasis (dim on the
// attribute-only tables, that table's muted end where it has one).
//
// WHY IT TAKES THE PALETTE rather than reading r.pal at the call site: the gutter
// is drawn from four places (writeGutter via writeRow's first row, its wrap path,
// writeNoteRunRow) and every one of them must emit the same bytes for the same
// palette, or two rows of one block would differ in emphasis.
func noteIndentCells(pal Palette) string {
	return pal.NoteIndent.Wrap(NoteWrapIndent)
}
