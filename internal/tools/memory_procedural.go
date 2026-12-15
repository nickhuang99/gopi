// Procedural memory (工作流记忆) — the fifth layer of the GLM five-layer
// memory model. distilled_qa holds declarative lessons; this table holds
// REUSABLE WORKFLOWS: named procedures with a trigger (何时启用), structured
// steps (JSON array), preconditions and the tools they exercise.
//
// Design (Bond-validated epic spec, verified against this engine):
//   - Separate table `procedural` with name UNIQUE — a workflow's name IS
//     its identity (unlike distilled_qa, whose dedup key is question+topic).
//   - Two FTS5 external-content indexes + keep-in-sync triggers, the exact
//     distilled_qa pattern: procedural_fts (unicode61, ASCII exact-token)
//     over (name, trigger, steps) and procedural_tri (trigram, CJK ≥3-char
//     substring recall). 2-char CJK falls back to a LIKE scan like search.
//   - Dedup: name UNIQUE (exact), then TWO similarity layers that answer two
//     different questions. Layer 1 is the trigram-Jaccard screen on the NAME
//     alone (threshold proceduralNameJaccardMerge) — "is this the same name
//     reworded?". Layer 2 is the shared-RARE-ENTITY screen over the STEPS —
//     "does this workflow touch the same nearly-unique things?", which is the
//     only question that can join two rows doing the same job in completely
//     different words (measured: the motivating pair sits at name-Jaccard
//     0.0377, so no threshold on layer 1 could ever reach it). Either layer
//     merging is enough; a miss inserts a new row, which is the old behaviour.
//   - Lifecycle columns reuse the M2 machinery semantics: tier/confidence
//     (feedback + cold demotion apply), version + updated_at (evolution
//     tracking: a similar-name store bumps version instead of inserting),
//     use_count/success_rate (stats columns, written by future executors —
//     never read here).
//   - Sync: rows travel in the memsync channel with a dedicated patch kind
//     and the same node:<hostname> provenance stamp; export gates on the
//     brew tag like the QA channel (no ping-pong).
package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Procedural schema constants (Rule 1: every tunable in one place).
const (
	proceduralTable = "procedural"

	// proceduralSourceTag marks procedural rows written by the store path —
	// the export gate reads it exactly like BrewSourceTag on the QA channel.
	proceduralSourceTag = "procedural"

	// proceduralStepMax caps the steps JSON (bytes) — a workflow with more
	// than ~8KB of steps is a runbook, not a memory row.
	proceduralStepMax = 8192

	// proceduralNameMaxRunes / proceduralTriggerMaxRunes clamp the fields
	// the dedup identity is built from (mirror minQuestionLen's spirit).
	proceduralNameMaxRunes    = 120
	proceduralTriggerMaxRunes = 400

	// proceduralDefaultVersion is the first version a stored row carries.
	proceduralDefaultVersion = 1

	// proceduralNameJaccardMerge is the name-similarity merge threshold. A
	// workflow's name is short and often reordered (重启网络服务 vs
	// 网络服务重启 = 1/3) — 0.3 merges reorderings while a genuinely
	// different flow shares almost no trigrams (well below 0.3).
	//
	// MEASURED, and deliberately NOT lowered (762-row ledger, 2026-12-12): this
	// threshold fires on exactly 14 of the 289941 pairs and every one of them is
	// a true duplicate (re-derived through this tree's own jaccard, and pinned
	// pair by pair in memory_procedural_dedup_layers_test.go). Below it the
	// count grows fast — 0.25 → 41 pairs, 0.20 → 102, 0.15 → 294, measured by
	// the same sweep — while the pair that started this investigation sits at
	// 0.0377 and would need the threshold cut 8x to be reached. Lowering it
	// therefore buys a wave of false merges AND still misses the target: the
	// missing signal is a DIFFERENT DIMENSION, which is layer 2 below.
	proceduralNameJaccardMerge = 0.3

	// proceduralFTSName / proceduralTriName are this table's two index names,
	// named ONCE (Rule 1b/14): the ladder takes an FTS table name as a
	// parameter, so a bare literal at that call site would be a second spelling
	// of a value the DDL above already owns.
	proceduralFTSName = "procedural_fts"
	proceduralTriName = "procedural_tri"

	// proceduralTriPrescreenASCIIWords caps the ASCII words a layer-1 prescreen
	// probe carries. 8 is dedupTokenize's original cap at the one other dedup
	// call site — the probe's CJK half is what makes it precise, so the ASCII
	// half only has to keep a tool name present.
	proceduralTriPrescreenASCIIWords = 8

	// proceduralFTSCols is the unicode61 index's column set. It carries the
	// SEGMENTED column (jiebaTokenCol — the same spelling distilled_qa_fts
	// uses, so ftsAndTerms can address both indexes without a second name) as
	// its fourth member.
	//
	// Why the column exists at all: FTS5's unicode61 tokenizer runs a
	// contiguous CJK run into ONE token, so a workflow whose trigger reads
	// 「某批地图进了列表且零崩溃」 was indexed with that whole 12-rune run as a
	// single token and was therefore unreachable by 地图 alone — MEASURED on
	// the operator's ledger: `MATCH '"地图"'` returned 0 rows from
	// procedural_fts and 747 from distilled_qa_fts, the same word.
	// devdoc/procedural-cjk-index.md carries the measurement table.
	proceduralFTSCols = "name, trigger, steps, " + jiebaTokenCol

	// proceduralLadderMinSubsetTerms is the ladder's SPECIFICITY floor on this
	// index: the winning subset must retain at least this many of the query's
	// own terms, or the route is skipped entirely.
	//
	// It is not a result-count knob. A ladder that descends to ONE token will
	// always find something — on an unrelated query it lands on a filler
	// ("查询", "的") and pulls rows that share nothing with the question, which
	// is the precision failure the epic's second acceptance criterion names
	// (`完全无关的查询 xyzzy` must yield ZERO procedural hits). Three is the
	// same floor memsearchMinANDTokens uses to decide a query has enough
	// meaningful tokens to walk at all, kept as its own constant because this
	// one judges a SUBSET, not a query.
	proceduralLadderMinSubsetTerms = 3

	// proceduralCJKBackfillBatch is the keyset page size of the token backfill
	// (the memory_jieba_backfill_paging pattern): one UPDATE per row inside a
	// bounded page, so healing a large table never materialises every row's
	// text at once.
	proceduralCJKBackfillBatch = 200

	// --- layer 2: shared RARE entity (same capability, different words) ---
	// A name carries the workflow's phrasing; the entities its STEPS name carry
	// its capability. Two rows doing the same job in different words share the
	// concrete things they touch — a file name, a window title, a tool set —
	// even when their names share almost no characters.

	// proceduralEntityMinRunes is the shortest token that counts as an entity.
	// MEASURED by sweeping the floor over the whole 762-row ledger (pair counts
	// below are rows sharing ≥2 rare entities): 3 → 42 pairs, 4 → 39, 5 → 35,
	// 6 → 31. #761/#762 is found at every value, so the floor is chosen for
	// precision, not to make the case fit: at 5 the pair still shares 9 rare
	// entities, while the short tokens the two rows happen to share in common
	// (md5, gbk at 3 runes; wine at 4) are exactly the general vocabulary this
	// floor is meant to drop.
	proceduralEntityMinRunes = 5

	// proceduralEntityMaxDocFreq is the "rare" ceiling: an entity appearing in
	// MORE than this many rows is common vocabulary, not evidence. This single
	// filter is what makes the signal usable — MEASURED document frequency on
	// the same ledger: grep 219, count 106, status 93, commit 68, build 60,
	// master 56, oneline 55, porcelain 53. The cap is also sharp where it
	// counts: over the whole table it admits 35 pairs at 2, 75 at 3 and 118 at
	// 4 — one step of this cap doubles the merge set, so it stays at the value
	// the true target sits inside rather than at the loosest one.
	proceduralEntityMaxDocFreq = 2

	// proceduralEntityMinShared is how many rare entities two rows must share
	// before layer 2 calls them the same capability. MEASURED distribution of
	// (pair → shared rare entities) over the live ledger: 2 → 25 pairs, 3 → 6,
	// 4 → 1, 5 → 2, 9 → 1 (#761/#762). So 2 is where the signal starts being
	// permissive and it is still precise: two tokens that each appear in at
	// most 2 of 762 rows landing in BOTH rows is a coincidence the corpus
	// counts as nearly impossible, whereas 3 would let a real duplicate
	// through as soon as one of the two rows abbreviates a step.
	proceduralEntityMinShared = 2

	// proceduralEntityRareDivisor is the corpus-share half of "rare": an entity
	// must also appear in at most 1/proceduralEntityRareDivisor of the rows.
	// Without it the absolute cap is meaningless on a young table — with 7 rows
	// a document frequency of 2 is 29% of the corpus, and two workflows sharing
	// their boilerplate would merge on sight. At today's 762 rows the two arms
	// agree (2/762 is 0.26%), so this binds only while the corpus is small.
	proceduralEntityRareDivisor = 5

	// proceduralEntityScanMaxRows bounds the layer-2 corpus scan. Layer 2 needs
	// each candidate entity's document frequency, which costs one pass over the
	// steps column. MEASURED on the live ledger (2026-12-12) by running this
	// very function read-only over it: 762 rows / 614518 steps bytes, 22.8ms
	// per store call warm — the whole layer-2 pass, not just the SQL. That is
	// one memory store's price, and a store is not a hot loop. Above this many
	// rows the pass would stall the store path, so the layer degrades to layer
	// 1 alone (never to a wrong answer built from a truncated corpus — a df
	// taken from a partial scan is exactly the quantity this predicate is made
	// of).
	proceduralEntityScanMaxRows = 50000
)

// proceduralEntityTokenRE is the entity alphabet: a lowercase alphanumeric run,
// with the identifiers and paths a step actually names (dots, dashes,
// underscores, slashes) attached to it. Lowercasing happens before the match,
// so the class covers A-Z too.
var proceduralEntityTokenRE = regexp.MustCompile(`[a-z0-9][a-z0-9_.\-/]*`)

// ProceduralStep is one step of a structured workflow. JSON-encoded into the
// steps column as an array; freeform enough for command/text steps.
type ProceduralStep struct {
	Action string `json:"action"` // what to do ("run", "check", "edit", ...)
	Detail string `json:"detail"` // how to do it (command, path, condition)
}

// ProceduralWorkflow is the store/search contract: the named workflow record.
type ProceduralWorkflow struct {
	Name          string `json:"name"`
	Trigger       string `json:"trigger"` // 何时启用
	Steps         []ProceduralStep
	StepsJSON     string   `json:"-"` // raw JSON when the caller pre-encoded
	Preconditions string   `json:"preconditions,omitempty"`
	ToolsUsed     []string `json:"tools_used,omitempty"`

	// Lifecycle / provenance (store fills, search returns).
	Tier        string   `json:"tier,omitempty"`
	Confidence  float64  `json:"confidence,omitempty"`
	Version     int      `json:"version,omitempty"`
	UseCount    int      `json:"use_count,omitempty"`
	SuccessRate float64  `json:"success_rate,omitempty"`
	Sources     []string `json:"sources,omitempty"`
	CreatedAt   float64  `json:"created_at,omitempty"`
	UpdatedAt   float64  `json:"updated_at,omitempty"`

	ID     int  `json:"id,omitempty"`
	Merged bool `json:"deduped,omitempty"` // merged into an existing workflow
}

// ensureProceduralSchema creates the procedural table, its two FTS5
// external-content indexes and the keep-in-sync triggers. Idempotent — safe
// to run on every store/search/open (same contract as ensureSchema).
//
// IT ALSO HEALS A PRE-SEGMENTATION DATABASE IN PLACE. The unicode61 index used
// to cover only (name, trigger, steps), which made every contiguous CJK run one
// unaddressable token — the measured reason a natural Chinese question returned
// ZERO workflow rows while the same word matched 747 rows of distilled_qa. A
// database built before the segmented column therefore has to be repaired, not
// just newly written: the heal below ALTERs the column in, BACKFILLS it from the
// stored rows, then recreates the index at the wider column set and rebuilds it.
// The order is load-bearing — a 'rebuild' over an empty column would leave every
// existing row unindexed while the triggers made later stores look healthy.
func ensureProceduralSchema(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS procedural (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE,
			trigger TEXT NOT NULL DEFAULT '',
			steps TEXT NOT NULL DEFAULT '[]',
			preconditions TEXT DEFAULT '',
			tools_used TEXT DEFAULT '',
			success_rate REAL DEFAULT 0,
			use_count INTEGER DEFAULT 0,
			version INTEGER DEFAULT 1,
			tier TEXT DEFAULT 'warm',
			confidence REAL DEFAULT 0.85,
			sources TEXT DEFAULT '',
			created_at REAL DEFAULT 0,
			updated_at REAL DEFAULT 0
		)`); err != nil {
		return err
	}
	// Base column first: an external-content index may only name columns the
	// base table actually has, so the ALTER has to precede the DDL below.
	if err := proceduralAddSegmentedColumn(ctx, db); err != nil {
		return err
	}
	triCols := "name, trigger"
	stmts := []string{
		"CREATE VIRTUAL TABLE IF NOT EXISTS " + proceduralFTSName + " USING fts5(" + proceduralFTSCols +
			", content='" + proceduralTable + "', content_rowid='id')",
		"CREATE VIRTUAL TABLE IF NOT EXISTS " + proceduralTriName + " USING fts5(" + triCols +
			", content='" + proceduralTable + "', content_rowid='id', tokenize='trigram')",
	}
	stmts = append(stmts, proceduralFTSTriggerDDL()...)
	stmts = append(stmts,
		`CREATE TRIGGER IF NOT EXISTS `+proceduralTriName+`_ai AFTER INSERT ON procedural BEGIN
			INSERT INTO `+proceduralTriName+`(rowid, name, trigger)
			VALUES (new.id, new.name, new.trigger);
		END`,
		`CREATE TRIGGER IF NOT EXISTS `+proceduralTriName+`_au AFTER UPDATE ON procedural BEGIN
			INSERT INTO `+proceduralTriName+`(`+proceduralTriName+`, rowid, name, trigger)
			VALUES ('delete', old.id, old.name, old.trigger);
			INSERT INTO `+proceduralTriName+`(rowid, name, trigger)
			VALUES (new.id, new.name, new.trigger);
		END`,
		`CREATE TRIGGER IF NOT EXISTS `+proceduralTriName+`_ad AFTER DELETE ON procedural BEGIN
			INSERT INTO `+proceduralTriName+`(`+proceduralTriName+`, rowid, name, trigger)
			VALUES ('delete', old.id, old.name, old.trigger);
		END`,
	)
	for _, s := range stmts {
		if _, err := db.ExecContext(ctx, s); err != nil {
			return err
		}
	}
	if err := proceduralReindexLegacyFTS(ctx, db); err != nil {
		return err
	}
	//stylegate:ignore auxiliary DDL/PRAGMA/FTS statement; the primary statement's result is what is checked
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		return err
	}
	return nil
}

// proceduralFTSTriggerDDL is the keep-in-sync trio for the unicode61 index:
// the exact distilled_qa_ai/au/ad external-content shape (INSERT, 'delete' the
// old row then INSERT the new one, 'delete' on removal).
//
// THE SEGMENTED COLUMN IS A PLAIN COLUMN COPY, and that is a deliberate choice
// with a measured consequence behind it. An external-content FTS5 table stores
// NO text of its own: every column it indexes is read back from the content
// table by rowid, both by the trigger's INSERT and by the 'rebuild' command. So
// a trigger that COMPUTED the segmented text inline would write tokens the base
// row does not carry, and the very next 'rebuild' would re-read the base row's
// empty column and silently erase them — an index that is correct until the
// first maintenance pass and unreachable afterwards.
//
// So the column is populated WHERE THE ROW IS WRITTEN (the Go store path, via
// proceduralSegmentedText) and the triggers copy it like any other column,
// exactly as distilled_qa's jieba_token works. proceduralBackfillSegmented is
// what repairs rows written before the column existed.
// Extracted as a function because TWO callers need it — the schema batch and the
// legacy reindex, which drops and recreates the index — and a second copy of
// these strings would drift from this one (Rule 14).
func proceduralFTSTriggerDDL() []string {
	cols := "rowid, name, trigger, steps, " + jiebaTokenCol
	vals := "new.id, new.name, new.trigger, new.steps, new." + jiebaTokenCol
	oldVals := "old.id, old.name, old.trigger, old.steps, old." + jiebaTokenCol
	return []string{
		`CREATE TRIGGER IF NOT EXISTS ` + proceduralFTSName + `_ai AFTER INSERT ON procedural BEGIN
			INSERT INTO ` + proceduralFTSName + `(` + cols + `)
			VALUES (` + vals + `);
		END`,
		`CREATE TRIGGER IF NOT EXISTS ` + proceduralFTSName + `_au AFTER UPDATE ON procedural BEGIN
			INSERT INTO ` + proceduralFTSName + `(` + proceduralFTSName + `, ` + cols + `)
			VALUES ('delete', ` + oldVals + `);
			INSERT INTO ` + proceduralFTSName + `(` + cols + `)
			VALUES (` + vals + `);
		END`,
		`CREATE TRIGGER IF NOT EXISTS ` + proceduralFTSName + `_ad AFTER DELETE ON procedural BEGIN
			INSERT INTO ` + proceduralFTSName + `(` + proceduralFTSName + `, ` + cols + `)
			VALUES ('delete', ` + oldVals + `);
		END`,
	}
}

// proceduralSegmentedCols are the BASE-table columns whose text enters the
// segmented index column, in composition order: the workflow's own prose
// (name, trigger) then its retrieval-relevant detail (steps, preconditions,
// tools_used).
var proceduralSegmentedCols = []string{"name", "trigger", "steps", "preconditions", "tools_used"}

// proceduralSegmentedText composes and segments the value written into the
// segmented index column, from the row's own fields (the Go mirror of
// proceduralSegmentedExpr). Segmenter failure yields "" — the write path then
// fails loudly rather than storing a lower-fidelity token set silently, the
// same contract deriveJiebaToken has.
func proceduralSegmentedText(name, trigger, steps, preconditions, toolsUsed string) string {
	parts := []string{name, trigger, steps, preconditions, toolsUsed}
	return cjkSegmentation(jiebaTokenText(parts))
}

// proceduralAddSegmentedColumn ALTERs the segmented column onto a legacy base
// table (and does nothing on a current one). Only added, never dropped — the
// distilled_qa migration contract.
func proceduralAddSegmentedColumn(ctx context.Context, db *sql.DB) error {
	cols, err := tableColumns(ctx, db, proceduralTable)
	if err != nil {
		return fmt.Errorf("procedural: read schema: %w", err)
	}
	if cols[jiebaTokenCol] {
		return nil
	}
	if _, err := db.ExecContext(ctx,
		"ALTER TABLE "+proceduralTable+" ADD COLUMN "+jiebaTokenCol+" TEXT DEFAULT ''"); err != nil {
		return fmt.Errorf("procedural: add segmented column: %w", err)
	}
	return nil
}

// proceduralReindexLegacyFTS heals an index built BEFORE the segmented column:
// it drops the old (narrow) FTS table, recreates it at the current column set,
// backfills the segmented column from the stored rows, and rebuilds.
//
// The ORDER is the whole point. `INSERT INTO <fts>(<fts>) VALUES('rebuild')`
// re-derives the index from the BASE TABLE, so the column has to be populated
// first; a rebuild over an empty column would produce a structurally valid index
// in which no row is reachable by a CJK word — the exact silent failure this
// heal exists to prevent (and the reason the rows are counted afterwards).
func proceduralReindexLegacyFTS(ctx context.Context, db *sql.DB) error {
	haveCol, err := tableColumns(ctx, db, proceduralFTSName)
	if err != nil {
		return fmt.Errorf("procedural: read index schema: %w", err)
	}
	if haveCol[jiebaTokenCol] {
		// Current shape. The backfill still runs: a row written by a path
		// that predates this heal (or by an older binary sharing the file)
		// can carry an empty column even though the table is wide.
		return proceduralBackfillSegmented(ctx, db)
	}
	// Only the unicode61 index's own triggers are dropped: the trigram index is
	// not touched by this heal, and dropping its triggers would leave it
	// unmaintained (the caller's batch already ran, so nothing recreates them).
	for _, t := range []string{
		proceduralFTSName + "_ai", proceduralFTSName + "_au", proceduralFTSName + "_ad",
	} {
		//stylegate:ignore auxiliary DDL/PRAGMA/FTS statement; the primary statement's result is what is checked
		if _, err := db.ExecContext(ctx, "DROP TRIGGER IF EXISTS "+t); err != nil {
			return fmt.Errorf("procedural: drop trigger %s: %w", t, err)
		}
	}
	if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+proceduralFTSName); err != nil {
		return fmt.Errorf("procedural: drop legacy index: %w", err)
	}
	if _, err := db.ExecContext(ctx,
		"CREATE VIRTUAL TABLE "+proceduralFTSName+" USING fts5("+proceduralFTSCols+
			", content='"+proceduralTable+"', content_rowid='id')"); err != nil {
		return fmt.Errorf("procedural: recreate index: %w", err)
	}
	// The backfill runs with NO fts trigger in place: the rows it updates are
	// not yet indexed, and the 'rebuild' below is what fills the index from the
	// base table — one writer of this index, not two racing.
	if err := proceduralBackfillSegmented(ctx, db); err != nil {
		return err
	}
	for _, s := range proceduralFTSTriggerDDL() {
		if _, err := db.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("procedural: recreate trigger: %w", err)
		}
	}
	return proceduralRebuildFTS(ctx, db)
}

// proceduralBackfillSegmented fills the segmented column for every row that does
// not carry one yet — the repair an EXISTING database needs, because the rows it
// already holds were written before the column existed.
//
// KEYSET PAGINATION, not one big UPDATE: the value is derived in GO (the same
// cjkseg.Words call the query side makes), which SQLite cannot express, so each
// page is read, segmented and written back row by row within a bounded batch
// (proceduralCJKBackfillBatch). The loop advances on the primary key, so it
// terminates even while it is writing to the table it is reading.
//
// A row whose segmentation FAILS is reported, never silently skipped: an empty
// token column is unreachable text, and the caller must hear that instead of
// finding out through a zero-hit search months later (Rule 15).
func proceduralBackfillSegmented(ctx context.Context, db *sql.DB) error {
	lastID := 0
	for {
		rows, err := db.QueryContext(ctx,
			`SELECT id, COALESCE(name,''), COALESCE(trigger,''), COALESCE(steps,''), `+
				`COALESCE(preconditions,''), COALESCE(tools_used,'') `+
				`FROM `+proceduralTable+` WHERE id > ? AND COALESCE(`+jiebaTokenCol+`,'')='' `+
				`ORDER BY id LIMIT ?`,
			lastID, proceduralCJKBackfillBatch)
		if err != nil {
			return fmt.Errorf("procedural: segmented backfill page: %w", err)
		}
		type backfillRow struct {
			id                  int
			name, trigger, step string
			pre, tools          string
		}
		var page []backfillRow
		for rows.Next() {
			var r backfillRow
			if err := rows.Scan(&r.id, &r.name, &r.trigger, &r.step, &r.pre, &r.tools); err != nil {
				rows.Close() //stylegate:ignore read-only cursor whose iteration failed; the error below is the report
				return fmt.Errorf("procedural: segmented backfill scan: %w", err)
			}
			page = append(page, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close() //stylegate:ignore read-only cursor whose iteration failed; the error below is the report
			return fmt.Errorf("procedural: segmented backfill iterate: %w", err)
		}
		rows.Close() //stylegate:ignore read-only cursor at end of iteration; its error was read above
		if len(page) == 0 {
			return nil
		}
		for _, r := range page {
			seg := proceduralSegmentedText(r.name, r.trigger, r.step, r.pre, r.tools)
			if seg == "" {
				return fmt.Errorf("procedural: segmented backfill: row #%d produced no tokens "+
					"(the segmenter failed) — the row would be unreachable by any CJK word", r.id)
			}
			if _, err := db.ExecContext(ctx,
				`UPDATE `+proceduralTable+` SET `+jiebaTokenCol+`=? WHERE id=?`, seg, r.id); err != nil {
				return fmt.Errorf("procedural: segmented backfill write row #%d: %w", r.id, err)
			}
			lastID = r.id
		}
		if len(page) < proceduralCJKBackfillBatch {
			return nil
		}
	}
}

// proceduralRebuildFTS refills the unicode61 index from the base table. The
// external-content 'rebuild' command re-reads every content column by rowid —
// including the segmented one — so it is the ONE authoritative fill after a
// re-index (a trigger-fed fill would depend on which rows were touched).
func proceduralRebuildFTS(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx,
		`INSERT INTO `+proceduralFTSName+`(`+proceduralFTSName+`) VALUES('rebuild')`); err != nil {
		return fmt.Errorf("procedural: rebuild index: %w", err)
	}
	return nil
}

// stepsJSON renders the workflow's steps as the JSON array the steps column
// stores. Callers may pass pre-encoded JSON via StepsJSON (brew/sync path);
// nil steps → "[]" (an empty workflow is still a valid, searchable record).
func (w *ProceduralWorkflow) stepsJSON() (string, error) {
	if strings.TrimSpace(w.StepsJSON) != "" {
		return w.StepsJSON, nil
	}
	if w.Steps == nil {
		return "[]", nil
	}
	b, err := json.Marshal(w.Steps)
	if err != nil {
		return "", fmt.Errorf("procedural: marshal steps: %w", err)
	}
	return string(b), nil
}

// proceduralOpenStore opens a read-write connection and ensures the schema.
func proceduralOpenStore(ctx context.Context) (*sql.DB, error) {
	db, err := openStoreDB(ctx, memoryDBPath())
	if err != nil {
		return nil, err
	}
	if err := ensureProceduralSchema(ctx, db); err != nil {
		db.Close() //stylegate:ignore process-lifetime handle closed at shutdown; the OS reclaims the descriptor
		return nil, fmt.Errorf("procedural: schema: %w", err)
	}
	return db, nil
}

// ProceduralStore runs the memory_store type=procedural path: validate,
// dedup (name UNIQUE exact + name+trigger trigram similarity → version bump),
// insert with FTS sync. The row is tagged source=procedural (+ caller source)
// so the memsync export gate can scope it exactly like the QA channel.
func ProceduralStore(w *ProceduralWorkflow, source string) (string, error) {
	ctx := context.Background()
	db, err := proceduralOpenStore(ctx)
	if err != nil {
		return "", err
	}
	defer db.Close()

	w.Name = strings.TrimSpace(w.Name)
	w.Trigger = strings.TrimSpace(w.Trigger)
	w.Preconditions = strings.TrimSpace(w.Preconditions)
	if w.Name == "" {
		return "", fmt.Errorf("procedural_store: name is required")
	}
	if w.Trigger == "" {
		return "", fmt.Errorf("procedural_store: trigger is required (何时启用)")
	}
	steps, err := w.stepsJSON()
	if err != nil {
		return "", err
	}
	if len(steps) > proceduralStepMax {
		return "", fmt.Errorf("procedural_store: steps JSON %d bytes > %d cap — split the workflow",
			len(steps), proceduralStepMax)
	}
	w.Name = clampRunes(w.Name, proceduralNameMaxRunes)
	w.Trigger = clampRunes(w.Trigger, proceduralTriggerMaxRunes)

	// Dedup 1: exact name. The UNIQUE constraint is the identity backstop;
	// the explicit SELECT turns it into a version-bump merge (evolution
	// tracking) instead of a constraint error.
	var existing ProceduralWorkflow
	var existingSourcesText string
	err = db.QueryRowContext(ctx,
		`SELECT id, COALESCE(version,1), COALESCE(sources,'') FROM procedural WHERE name=?`, w.Name).
		Scan(&existing.ID, &existing.Version, &existingSourcesText)
	if err == nil {
		if err := proceduralMerge(ctx, db, existing.ID, existing.Version, w, source, existingSourcesText); err != nil {
			return "", err
		}
		return fmt.Sprintf("stored procedural workflow #%d (deduped into existing entry: name %q — version bumped to %d)",
			existing.ID, w.Name, existing.Version+1), nil
	}
	// Rule 16 — REVIEWED UNWRAP, one guard split into two arms. This line is
	// reached in two states: a real failure (wrapped with %w so errors.Is/As
	// keep working) and sql.ErrNoRows, whose only meaning here is "no row yet —
	// go insert". Wrapping that sentinel would put a value into the chain that
	// the caller must treat as SUCCESS, so it stays out of the chain on purpose;
	// the arm is split rather than annotated `%v` so the reason survives review
	// and no message ever renders a sentinel as a cause.
	if err != nil && err != sql.ErrNoRows {
		return "", fmt.Errorf("procedural_store: name dedup check: %w", err)
	}

	// Dedup 2: trigram similarity on name+trigger (same threshold as
	// MemoryStore's findSimilarDuplicate) — "重启网络服务" vs "网络服务重启"
	// is one workflow, not two rows.
	if simID := proceduralFindSimilar(ctx, db, w.Name, w.Trigger, steps); simID > 0 {
		var version int
		var sources string
		if err := db.QueryRowContext(ctx,
			`SELECT COALESCE(version,1), COALESCE(sources,'') FROM procedural WHERE id=?`, simID).
			Scan(&version, &sources); err != nil {
			return "", fmt.Errorf("procedural_store: similarity row read: %w", err)
		}
		if err := proceduralMerge(ctx, db, int(simID), version, w, source, sources); err != nil {
			return "", err
		}
		return fmt.Sprintf("stored procedural workflow #%d (deduped into similar entry: version bumped to %d)",
			simID, version+1), nil
	}

	// New row: insert only with the tag set the export gate can see.
	src := proceduralSourceTag
	if s := strings.TrimSpace(source); s != "" && s != proceduralSourceTag {
		src += "," + s
	}
	toolsJoined := strings.Join(cleanKeywords(w.ToolsUsed), ", ")
	// The segmented index column is derived HERE, at the one place a procedural
	// row is written (Rule 15: an empty token column is unreachable text, so a
	// segmenter failure is a store failure — never a silently unsearchable row).
	seg := proceduralSegmentedText(w.Name, w.Trigger, steps, w.Preconditions, toolsJoined)
	if seg == "" {
		return "", fmt.Errorf("procedural_store: segmenting the row produced no tokens " +
			"(cjkseg.Words failed) — refusing to store a workflow no CJK query could find")
	}
	now := float64(time.Now().Unix())
	res, err := db.ExecContext(ctx,
		`INSERT INTO procedural (name, trigger, steps, preconditions, tools_used, sources, created_at, updated_at, `+jiebaTokenCol+`)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		w.Name, w.Trigger, steps, w.Preconditions,
		toolsJoined,
		src, now, now, seg)
	if err != nil {
		return "", fmt.Errorf("procedural_store: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return "", fmt.Errorf("procedural_store: %w", err)
	}
	return fmt.Sprintf("stored procedural workflow #%d: %s", id, w.Name), nil
}

// proceduralMerge applies an incoming workflow onto an existing row: sources
// union + version bump + updated_at touch. Steps are NOT clobbered — the
// stored workflow stays authoritative (brew re-runs and re-stores are
// idempotent), mirroring MemoryStore's merge-not-overwrite dedup semantics.
func proceduralMerge(ctx context.Context, db *sql.DB, id, version int, w *ProceduralWorkflow, source, existingSources string) error {
	sources := mergeSourceTags(existingSources, source, proceduralSourceTag)
	_, err := db.ExecContext(ctx,
		`UPDATE procedural SET version=?, updated_at=?, sources=? WHERE id=?`,
		version+1, float64(time.Now().Unix()), sources, id)
	if err != nil {
		return fmt.Errorf("procedural_store: merge: %w", err)
	}
	return nil
}

// proceduralSegmentedIndexMissing reports whether this ledger's unicode61 index
// still predates the segmented column — the PROBE the search path uses to decide
// whether an in-place heal is needed. A database with no procedural table at all
// answers false: there is nothing to heal, and creating one from a read-only
// search is not this function's business.
func proceduralSegmentedIndexMissing(ctx context.Context, db *sql.DB) (bool, error) {
	ok, err := tableExists(ctx, db, proceduralTable)
	if err != nil || !ok {
		return false, err
	}
	idx, err := tableColumns(ctx, db, proceduralFTSName)
	if err != nil {
		return false, err
	}
	if !idx[jiebaTokenCol] {
		return true, nil
	}
	base, err := tableColumns(ctx, db, proceduralTable)
	if err != nil {
		return false, err
	}
	return !base[jiebaTokenCol], nil
}

// proceduralMigrateSegmented runs the segmented-index heal from the SEARCH side,
// on a writable handle, and closes it.
//
// WHY THE SEARCH PATH NEEDS IT. Healing only on the write path would leave every
// EXISTING database broken exactly where the defect was measured: the operator
// runs `gopi memory search "<a Chinese question>"`, that path opens the ledger
// READ-ONLY (openSearchDB, query_only), and a read-only handle cannot ALTER,
// backfill or rebuild. So the search opener detects the legacy shape and pays for
// one writable hop — the same shape migrateDefaultTriggers already takes for the
// distilled index, and for the same reason.
func proceduralMigrateSegmented(ctx context.Context, path string) error {
	db, err := openDB(path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := enableWAL(ctx, db); err != nil {
		return err
	}
	return ensureProceduralSchema(ctx, db)
}

// mergeSourceTags unions new tags into a comma-joined sources string without
// duplicates (order: existing tags first, then the newcomers).
func mergeSourceTags(existing string, tags ...string) string {
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(existing, ",") {
		if part = strings.TrimSpace(part); part != "" && !seen[part] {
			seen[part] = true
			out = append(out, part)
		}
	}
	for _, t := range tags {
		for _, part := range strings.Split(t, ",") {
			if part = strings.TrimSpace(part); part != "" && !seen[part] {
				seen[part] = true
				out = append(out, part)
			}
		}
	}
	return strings.Join(out, ",")
}

// proceduralFindSimilar pre-screens with the trigram index (name+trigger
// text) and confirms with trigram-Jaccard on the NAME alone — the name is
// the workflow's identity; two flows sharing a trigger but doing different
// things ("重启 nginx" vs "重启 postgres") must coexist. The trigger text
// only widens the FTS prescreen. Returns 0 when nothing is similar enough.
//
// TWO LAYERS, and they answer two different questions. Layer 1 (this function)
// asks "is this the same NAME reworded?" — it fires on 14 pairs of the live
// ledger, all true duplicates. Layer 2 (proceduralFindSimilarByEntity) asks
// "does this workflow touch the same RARE things?" — the question layer 1
// structurally cannot answer, because a workflow doing the same job in a
// different phrasing shares almost no name characters (measured: the pair that
// motivated layer 2 sits at 0.0377, an order of magnitude below the layer-1
// threshold). Neither layer replaces the other: lowering layer 1 to reach the
// pair would merge several hundred unrelated rows, and layer 2 alone measured
// 881 pairs at the same stringency.
func proceduralFindSimilar(ctx context.Context, db *sql.DB, name, trigger, stepsJSON string) int64 {
	if id := proceduralFindSimilarByName(ctx, db, name, trigger); id > 0 {
		return id
	}
	return proceduralFindSimilarByEntity(ctx, db, stepsJSON)
}

// proceduralTriPrescreenQuery renders the trigram index's MATCH expression for
// an incoming name: the name's OVERLAPPING trigrams taken across the WHOLE
// string, OR-ed together, plus its ASCII words.
//
// WHY THE WHOLE STRING AND NOT ITS CJK RUNS (measured, 2026-12-12). The index
// is `fts5(name, trigger, tokenize='trigram')`, so it stores the overlapping
// 3-rune grams of the STORED name as one continuous sequence. A probe built
// from cjkRunsGE3's runs is cut at every NON-CJK character (`→`, `：`, a space),
// so a shared trigram that straddles one of those separators can never be sent:
// for #222/#727 the probe carried 4 and 9 grams with an EMPTY intersection while
// the two stored names share 9 grams (`→定位`, `定位→`, `→修复`, …), and for
// #95/#473 the probe shared 1 gram (`doc`) against 14 in the stored pair. Taking
// the grams across the whole string makes the probe's gram set a SUPERSET of
// every stored name's gram set that shares any trigram with it — which is
// exactly the Jaccard the confirm computes — so the prescreen can no longer be
// structurally blind to a pair the criterion selects.
func proceduralTriPrescreenQuery(name string) string {
	r := []rune(name)
	parts := make([]string, 0, len(r)+ftsDedupCandidates)
	seen := make(map[string]bool, len(r)+ftsDedupCandidates)
	add := func(term string) {
		if term == "" || seen[term] {
			return
		}
		seen[term] = true
		parts = append(parts, `"`+strings.ReplaceAll(term, `"`, "")+`"`)
	}
	for i := 0; i+trigramGram <= len(r); i++ {
		add(string(r[i : i+trigramGram]))
	}
	// ASCII runs are indexed by the trigram tokenizer as themselves, but
	// matching them as WORDS keeps a name like "doc-class banner" landing on
	// the rows that name the same tool.
	for _, w := range dedupTokenize(name, proceduralTriPrescreenASCIIWords) {
		add(w)
	}
	return strings.Join(parts, " OR ")
}

// proceduralFindSimilarByName is layer 1: the FTS5 trigram prescreen on
// name+trigger, confirmed by trigram-Jaccard on the name.
//
// ORDER BY rank, NOT id DESC (measured, 2026-12-12). This prescreen exists so a
// NEW row can find the OLDER row it duplicates — so ordering the candidate pool
// by descending rowid puts the one row the search is FOR at the very bottom of
// the list, and the LIMIT then discards it. Measured on the live 762-row ledger
// over the 14 layer-1 pairs: with the whole-string probe above and
// `ORDER BY id DESC`, limit 5 misses 14 of 14, limit 16 misses 12, limit 64
// still misses 5; with `ORDER BY rank` every limit from 5 up misses 0. The rank
// is FTS5's own relevance (bm25), which answers the question actually being
// asked — "which stored row looks most like this name" — instead of "which row
// was written most recently".
//
// The confirm below is unchanged: a candidate is a merge only when its name's
// trigram-Jaccard clears proceduralNameJaccardMerge, so widened recall reaches
// the SAME criterion, never a looser one.
func proceduralFindSimilarByName(ctx context.Context, db *sql.DB, name, trigger string) int64 {
	triOK, err := tableExists(ctx, db, "procedural_tri")
	if err != nil || !triOK {
		return 0 // no trigram index → degrade to exact-name dedup only
	}
	// trigger is accepted for signature stability with the other layers and is
	// deliberately NOT part of the probe: procedural_tri indexes name+trigger,
	// so a stored row is matched when ANY of the probe's name grams lands — the
	// trigger only widens which COLUMNS an incoming term could hit, and a term
	// from the incoming trigger would pull rows sharing a coincidental trigger
	// word into the confirm's pool. The confirm judges the NAME, which is the
	// identity (see the function comment above), so name-only is the honest
	// probe.
	matchExpr := proceduralTriPrescreenQuery(name)
	if matchExpr == "" {
		return 0
	}
	rows, err := db.QueryContext(ctx,
		`SELECT p.id, p.name FROM `+proceduralTriName+` t
		 JOIN `+proceduralTable+` p ON p.id = t.rowid
		 WHERE t.`+proceduralTriName+` MATCH ?
		 ORDER BY t.rank LIMIT ?`,
		matchExpr, ftsDedupCandidates)
	if err != nil {
		return 0 // FTS unavailable → degrade to insert-only
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			return 0
		}
		if jaccard(name, n) >= proceduralNameJaccardMerge {
			return id
		}
	}
	return 0
}

// proceduralFindSimilarByEntity is layer 2: two workflows that share at least
// proceduralEntityMinShared entities which are RARE across the table itself
// (document frequency ≤ proceduralEntityMaxDocFreq) are the same capability,
// however differently their names are phrased.
//
// The signal is CO-OCCURRENCE OF TWO INDEPENDENTLY UNCOMMON THINGS, not
// similarity of wording: an entity stored in at most 2 of N rows is, by the
// corpus's own count, almost unique; two such identifiers landing in both rows
// is a fact neither phrasing could manufacture. That is also why the common
// vocabulary a workflow shares (grep, commit, build, master — df 219/68/60/56)
// contributes nothing: it is filtered by frequency, not by a stop-word list
// that would have to be maintained.
//
// Returns 0 (layer 1's answer stands) in four degraded states, each named:
// no steps on either side, a corpus too large to scan cheaply, a scan error,
// and the ordinary "nothing shares two rare entities". Degrading to 0 is
// insert-as-new, which is what the store did before this layer existed.
func proceduralFindSimilarByEntity(ctx context.Context, db *sql.DB, stepsJSON string) int64 {
	incoming := proceduralEntities(stepsJSON)
	if len(incoming) < proceduralEntityMinShared {
		return 0
	}
	rows, err := db.QueryContext(ctx,
		`SELECT id, COALESCE(steps,'') FROM procedural ORDER BY id LIMIT ?`,
		proceduralEntityScanMaxRows+1)
	if err != nil {
		return 0 // scan unavailable → the store degrades to layer 1 alone
	}
	type cand struct {
		id   int64
		ents map[string]bool
	}
	var cands []cand
	docFreq := make(map[string]int, len(incoming)*8)
	for rows.Next() {
		var id int64
		var steps string
		if err := rows.Scan(&id, &steps); err != nil {
			rows.Close() //stylegate:ignore read-only scan abandoned on a scan error, which is returned as the zero answer below
			return 0
		}
		ents := proceduralEntities(steps)
		if len(ents) == 0 {
			continue
		}
		cands = append(cands, cand{id: id, ents: ents})
		for t := range ents {
			docFreq[t]++
		}
		if len(cands) > proceduralEntityScanMaxRows {
			rows.Close() //stylegate:ignore the over-large corpus is refused whole; no partial reading is used
			return 0
		}
	}
	rows.Close() //stylegate:ignore read-only cursor at end of iteration; its error is read from rows.Err() on the next line, which is the report
	if err := rows.Err(); err != nil {
		return 0 // a partial scan is a wrong document frequency — refuse it
	}
	total := len(cands)
	if total == 0 {
		return 0
	}
	// Rare = stored in at most proceduralEntityMaxDocFreq rows AND in at most
	// 1/proceduralEntityRareDivisor of the corpus. The second half keeps the
	// signal meaningful while the table is still small: with 7 rows a df of 2
	// is not rare at all, and a workflow's own boilerplate would merge blindly.
	rare := func(t string) bool {
		n := docFreq[t]
		return n > 0 && n <= proceduralEntityMaxDocFreq && n*proceduralEntityRareDivisor <= total
	}
	// The store MERGES, it does not rank: the first row sharing at least
	// proceduralEntityMinShared rare entities is the answer.
	for _, c := range cands {
		shared := 0
		for t := range incoming {
			if c.ents[t] && rare(t) {
				shared++
				if shared >= proceduralEntityMinShared {
					return c.id
				}
			}
		}
	}
	return 0
}

// proceduralEntities extracts the entity set of a workflow's steps: the
// lowercase alphanumeric tokens (proceduralEntityMinRunes or longer) that the
// action names and step details mention. A token must carry at least one
// letter, so a bare number is a quantity rather than an identity — which is why
// #761/#762 are tied together by the window title ("heroes", "might", "magic"),
// the crash-log name and the tool set, not by the click coordinates the two
// steps happen to state identically. A coordinate still counts once it is part
// of an identity-shaped token (a path or a file name); it does not count alone.
func proceduralEntities(stepsJSON string) map[string]bool {
	out := map[string]bool{}
	text := strings.TrimSpace(stepsJSON)
	if text == "" || text == "[]" {
		return out
	}
	add := func(s string) {
		for _, tok := range proceduralEntityTokenRE.FindAllString(strings.ToLower(s), -1) {
			if len([]rune(tok)) < proceduralEntityMinRunes {
				continue
			}
			if !strings.ContainsAny(tok, "abcdefghijklmnopqrstuvwxyz") {
				continue // a bare number is a quantity, not an identity
			}
			out[tok] = true
		}
	}
	var steps []ProceduralStep
	if err := json.Unmarshal([]byte(text), &steps); err != nil {
		// Not a JSON array (freeform steps, or a legacy row): scan the raw text
		// rather than dropping the row out of the corpus silently.
		add(text)
		return out
	}
	for _, s := range steps {
		add(s.Action)
		add(s.Detail)
	}
	return out
}

// ProceduralSearch retrieves workflows: FTS5 exact-token over
// name+trigger+steps, trigram CJK route, LIKE 2-char fallback — the three
// recall routes of MemorySearch pointed at the procedural table, ranked by
// query-token coverage then tier then recency of updated_at.
func ProceduralSearch(query string, limit int) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", fmt.Errorf("procedural_search: query must not be empty")
	}
	if limit <= 0 {
		limit = memoryDefaultLimit
	}
	ctx := context.Background()
	db, err := openSearchDB(ctx, memoryDBPath())
	if err != nil {
		return "", err
	}
	// The handle is REASSIGNED by the legacy heal below, so the close has to
	// read the variable at return time — `defer db.Close()` would bind the
	// ORIGINAL handle and leak the replacement.
	defer func() { db.Close() }()
	// Schema is ensured on the WRITE path (ProceduralStore / import). The
	// search connection is read-only (query_only PRAGMA), so creating it
	// here is impossible — a DB with no procedural table simply has no
	// workflows to find (the exact openSearchDB semantics of MemorySearch).
	//
	// A LEGACY INDEX IS THE ONE EXCEPTION, and it must be healed HERE: a
	// database written before the segmented column exists carries an index no
	// CJK word can match, and the operator's very first natural-language search
	// is where that shows up. The heal takes one writable hop (proceduralMigrate
	// Segmented) and the read-only handle is reopened afterwards — a search that
	// quietly kept using the old index would report "no workflow" for a defect
	// the fix already knows how to repair (Rule 15).
	if legacy, lerr := proceduralSegmentedIndexMissing(ctx, db); lerr == nil && legacy {
		db.Close() //stylegate:ignore read-only handle closed before its replacement is opened
		if err := proceduralMigrateSegmented(ctx, memoryDBPath()); err != nil {
			return "", fmt.Errorf("procedural_search: migrate segmented index: %w", err)
		}
		db, err = openSearchDB(ctx, memoryDBPath())
		if err != nil {
			return "", err
		}
	}
	if ok, err := tableExists(ctx, db, proceduralTable); err != nil || !ok {
		return "No procedural workflow found for this query. " +
			"(检索面包屑: use the workflow's name / trigger keywords; workflows live in the `procedural` table.)", nil
	}

	type cand struct {
		w      ProceduralWorkflow
		tokens int
		rank   float64
	}
	var cands []cand
	seen := map[int]bool{}
	// add scans one route's rows. minCoverage, when > 0, drops a row whose
	// query-token coverage falls below it — the filter the LADDER route needs
	// (see route 1.5): the ladder is a candidate generator that descends to
	// small subsets, so it can legitimately surface a row sharing only a filler
	// with the question, and an unrelated query must still answer ZERO.
	add := func(rows *sql.Rows, err error, minCoverage int) error {
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var w ProceduralWorkflow
			var steps, toolsUsed, sources string
			var rank sql.NullFloat64
			if err := rows.Scan(&w.ID, &w.Name, &w.Trigger, &steps, &w.Preconditions, &toolsUsed,
				&w.Version, &w.Tier, &w.Confidence, &sources, &w.UpdatedAt, &rank); err != nil {
				return err
			}
			w.StepsJSON = steps
			_ = json.Unmarshal([]byte(steps), &w.Steps) //stylegate:ignore best-effort decode of an optional field; the zero value is the documented fallback
			w.ToolsUsed = splitSources(toolsUsed)
			w.Sources = splitSources(sources)
			text := w.Name + " " + w.Trigger + " " + steps + " " + w.Preconditions + " " + toolsUsed
			tokens := queryTokenCoverage(query, &MemoryHit{Topic: w.Name, Question: w.Trigger, Answer: text})
			if minCoverage > 0 && tokens < minCoverage {
				continue
			}
			// ONE row, one candidate: the routes overlap on purpose (route 1's
			// whole-run term and route 1b's segmented terms both match a row whose
			// text carries the run), and a row listed twice would be ranked twice
			// and rendered twice.
			if seen[w.ID] {
				continue
			}
			seen[w.ID] = true
			cands = append(cands, cand{w: w, tokens: tokens, rank: rank.Float64})
		}
		return rows.Err()
	}

	// Route 1: exact-token FTS5 (unicode61 over name+trigger+steps+the segmented
	// column). A query with no searchable term at all skips the route — MATCH ""
	// is an FTS5 syntax error, and this route must never be the reason a user
	// query fails (see escapeQuery's safety contract).
	if match, ok := escapeQuery(query); ok {
		qrows, qerr := db.QueryContext(ctx,
			`SELECT p.id, p.name, p.trigger, p.steps, COALESCE(p.preconditions,''), COALESCE(p.tools_used,''),
		        COALESCE(p.version,1), COALESCE(p.tier,'`+defaultTier+`'), COALESCE(p.confidence,0),
		        COALESCE(p.sources,''), COALESCE(p.updated_at,0), fts.rank
		 FROM `+proceduralFTSName+` fts JOIN procedural p ON p.id = fts.rowid
		 WHERE `+proceduralFTSName+` MATCH ? ORDER BY fts.rank LIMIT ?`,
			match, trigramRecallK)
		err = add(qrows, qerr, 0)
		if err != nil && err != sql.ErrNoRows {
			return "", fmt.Errorf("procedural_search: %w", err)
		}
	}
	// Route 1b: the SEGMENTED column's own granularity — the index stores the
	// segmenter's words, so the query asks for the segmenter's words. This is
	// what makes a natural Chinese question reach a workflow: escapeQuery's bare
	// CJK term only matches a whole stored run, which a 12-rune trigger is never
	// asked by.
	//
	// The MATCH is restricted to the segmented column (ftsAndTerms does that for
	// the same reason on the QA index): a single-rune word is a legitimate token
	// inside the compact segmented column and pure noise inside prose.
	if terms := cjkQuerySegments(query); len(terms) > 0 {
		if match := ftsAndTerms(terms); match != "" {
			qrows, qerr := db.QueryContext(ctx,
				`SELECT p.id, p.name, p.trigger, p.steps, COALESCE(p.preconditions,''), COALESCE(p.tools_used,''),
				        COALESCE(p.version,1), COALESCE(p.tier,'`+defaultTier+`'), COALESCE(p.confidence,0),
				        COALESCE(p.sources,''), COALESCE(p.updated_at,0), fts.rank
				 FROM `+proceduralFTSName+` fts JOIN procedural p ON p.id = fts.rowid
				 WHERE `+proceduralFTSName+` MATCH ? ORDER BY fts.rank LIMIT ?`,
				match, trigramRecallK)
			err = add(qrows, qerr, 0)
			if err != nil && err != sql.ErrNoRows {
				return "", fmt.Errorf("procedural_search: segmented route: %w", err)
			}
		}
	}
	// Route 1.5: the AND-subset degradation ladder, over THIS index.
	//
	// It sits AFTER 1b and BEFORE the trigram route, and the order is the
	// finding, not a preference: the ladder's terms are the index's own token
	// space (ASCII words + 2-char CJK grams), so it can only work once the
	// segmented column exists — run before 1b, or with the trigram route ahead
	// of it, every rung descends onto tokens the index cannot match and the walk
	// ends on a filler word. The three measured alternatives are in
	// devdoc/procedural-cjk-index.md.
	//
	// IT IS GATED TWICE, and both gates are load-bearing:
	//   - the pick must retain at least proceduralLadderMinSubsetTerms of the
	//     query's terms (a one-term subset is a filler match, not evidence), and
	//   - each row it returns must carry at least that much query-token coverage,
	//     so a row that merely shares the subset's filler with the question never
	//     enters the candidate pool. Without the second gate an unrelated query
	//     ("完全无关的查询 xyzzy") is answered out of rows that share 查询.
	if len(cands) == 0 {
		if match, ok := LadderMatchOn(ctx, db, proceduralFTSName, query); ok && match != "" {
			if n := ladderMatchTermCount(match); n >= proceduralLadderMinSubsetTerms {
				qrows, qerr := db.QueryContext(ctx,
					`SELECT p.id, p.name, p.trigger, p.steps, COALESCE(p.preconditions,''), COALESCE(p.tools_used,''),
					        COALESCE(p.version,1), COALESCE(p.tier,'`+defaultTier+`'), COALESCE(p.confidence,0),
					        COALESCE(p.sources,''), COALESCE(p.updated_at,0), fts.rank
					 FROM `+proceduralFTSName+` fts JOIN procedural p ON p.id = fts.rowid
					 WHERE `+proceduralFTSName+` MATCH ? ORDER BY fts.rank LIMIT ?`,
					match, trigramRecallK)
				err = add(qrows, qerr, proceduralLadderMinSubsetTerms)
				if err != nil && err != sql.ErrNoRows {
					return "", fmt.Errorf("procedural_search: ladder route: %w", err)
				}
			}
		}
	}
	// Route 2: trigram CJK recall (≥3-char runs OR-ed).
	if len(cands) == 0 {
		//stylegate:ignore existence probe; an error is read as 'absent' and the caller heals the table
		if triOK, _ := tableExists(ctx, db, proceduralTriName); triOK {
			if grams := capRouteTerms(cjkRunsGE3(query)); len(grams) > 0 {
				parts := make([]string, 0, len(grams))
				for _, g := range grams {
					parts = append(parts, `"`+strings.ReplaceAll(g, `"`, "")+`"`)
				}
				qrows, qerr := db.QueryContext(ctx,
					`SELECT p.id, p.name, p.trigger, p.steps, COALESCE(p.preconditions,''), COALESCE(p.tools_used,''),
					        COALESCE(p.version,1), COALESCE(p.tier,'`+defaultTier+`'), COALESCE(p.confidence,0),
					        COALESCE(p.sources,''), COALESCE(p.updated_at,0), tri.rank
					 FROM `+proceduralTriName+` tri JOIN procedural p ON p.id = tri.rowid
					 WHERE `+proceduralTriName+` MATCH ? ORDER BY tri.rank LIMIT ?`,
					strings.Join(parts, " OR "), trigramRecallK)
				err = add(qrows, qerr, 0)
				if err != nil && err != sql.ErrNoRows {
					return "", fmt.Errorf("procedural_search: trigram route: %w", err)
				}
			}
		}
	}
	// Route 3: LIKE fallback for 2-char CJK (trigram's lower bound).
	if len(cands) == 0 {
		if toks := cjkSegmentation(query); toks != "" {
			pattern := "%" + strings.ReplaceAll(strings.TrimSpace(toks), " ", "%") + "%"
			qrows, qerr := db.QueryContext(ctx,
				`SELECT id, name, trigger, steps, COALESCE(preconditions,''), COALESCE(tools_used,''),
				        COALESCE(version,1), COALESCE(tier,'`+defaultTier+`'), COALESCE(confidence,0),
				        COALESCE(sources,''), COALESCE(updated_at,0), 0
				 FROM procedural
				 WHERE name LIKE ? ESCAPE '\' OR trigger LIKE ? ESCAPE '\' OR steps LIKE ? ESCAPE '\'
				 ORDER BY updated_at DESC LIMIT ?`,
				pattern, pattern, pattern, trigramRecallK)
			err = add(qrows, qerr, 0)
			if err != nil && err != sql.ErrNoRows {
				return "", fmt.Errorf("procedural_search: like route: %w", err)
			}
		}
	}

	if len(cands) == 0 {
		return "No procedural workflow found for this query. " +
			"(检索面包屑: use the workflow's name / trigger keywords; workflows live in the `procedural` table.)", nil
	}

	// Rank: token coverage primary (same value-signal philosophy), tier
	// weight, updated_at recency tiebreak, BM25 rank as the last tiebreak.
	now := float64(time.Now().Unix())
	for i := range cands {
		s := float64(cands[i].tokens)*tokenCoverageWeight + cands[i].w.Confidence - 0.5
		switch cands[i].w.Tier {
		case hotTier:
			s += tierWeightHot
		case coldTier:
			s += tierWeightCold
		}
		if cands[i].w.UpdatedAt > 0 {
			// Small recency nudge: a workflow refreshed in the last 30 days
			// outranks an identical one untouched for a year (bounded ≤0.5).
			ageDays := (now - cands[i].w.UpdatedAt) / 86400
			if ageDays < 0 {
				ageDays = 0
			}
			if n := 0.5 - ageDays/720; n > 0 {
				s += n
			}
		}
		cands[i].rank = s
	}
	sort.SliceStable(cands, func(a, b int) bool { return cands[a].rank > cands[b].rank })
	if len(cands) > limit {
		cands = cands[:limit]
	}
	hits := make([]ProceduralWorkflow, 0, len(cands))
	for _, c := range cands {
		c.w.Merged = false
		hits = append(hits, c.w)
	}
	out, err := json.Marshal(hits)
	if err != nil {
		return "", fmt.Errorf("procedural_search: %w", err)
	}
	return renderProceduralSearchResult(string(out))
}

// ladderMatchTermCount counts the terms in a MATCH expression the ladder hands
// back. The ladder only ever emits quoted single tokens joined by " AND "
// (memsearchSubsetPick: strings.Join(kept, " AND ")), and each token has its
// quotes stripped before it is re-quoted, so no term can contain the separator.
// An empty expression is zero terms.
func ladderMatchTermCount(match string) int {
	if strings.TrimSpace(match) == "" {
		return 0
	}
	return strings.Count(match, `" AND "`) + 1
}

// renderProceduralSearchResult formats the JSON hits into the tool result
// text — the meta line carries version/tier/tools so the LLM can judge.
func renderProceduralSearchResult(out string) (string, error) {
	var hits []ProceduralWorkflow
	if err := json.Unmarshal([]byte(out), &hits); err != nil {
		return "", fmt.Errorf("procedural_search: unparseable output: %w", err)
	}
	if len(hits) == 0 {
		return "No procedural workflow found.", nil
	}
	rendered := make([]string, 0, len(hits))
	for _, h := range hits {
		meta := fmt.Sprintf("#%d %s v%d tier=%s conf=%.2f", h.ID, h.Name, h.Version, h.Tier, h.Confidence)
		if len(h.ToolsUsed) > 0 {
			meta += " tools=" + strings.Join(h.ToolsUsed, ",")
		}
		if len(h.Sources) > 0 {
			meta += " sources=" + strings.Join(h.Sources, ",")
		}
		steps := h.Steps
		if len(steps) == 0 && h.StepsJSON != "" {
			_ = json.Unmarshal([]byte(h.StepsJSON), &steps) //stylegate:ignore best-effort decode of an optional field; the zero value is the documented fallback
		}
		var sb strings.Builder
		sb.WriteString(meta + "\n触发: " + h.Trigger)
		if h.Preconditions != "" {
			sb.WriteString("\n前提: " + h.Preconditions)
		}
		for i, s := range steps {
			sb.WriteString(fmt.Sprintf("\n%d. %s: %s", i+1, s.Action, s.Detail))
		}
		rendered = append(rendered, sb.String())
	}
	return strings.Join(rendered, "\n---\n"), nil
}
