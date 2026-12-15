package main

// Command produced-nothing-census runs the REAL tools.TaskDeliveryProof over the
// N most recent rows of a LIVE ledger and prints, per row, the produced-nothing
// note whenever it carries the row-repository clause — i.e. whenever the row's
// own `deliverable.repo` is a repository different from the one the proof
// measured.
//
// WHY IT EXISTS (Rule 31, and the epic 2026-11-24 second half): the arm that
// turns that clause from an abstention ("a DIFFERENT repository that nothing here
// measured") into a READING is task_row_repo_window_commits.go, and a unit test
// cannot prove it fires on real rows — it proves it fires on a fixture. This
// program is the rule's own evidence: the production entry point, the operator's
// ledger, no writes.
//
// It lives under testdata/ because it is a MAIN package: the Go tool ignores
// testdata, so it is never built by `go build ./...` and never run by
// `go test ./internal/tools/`. Nothing in the build executes it.
//
// RUN (read-only; prints the census):
//
//	go run internal/tools/testdata/produced-nothing-census.go \
//	    --db /home/user/.gopi/memory.db --limit 200
//
// It WRITES NOTHING: no ledger row, no ref, no file.

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/nickhuang99/gopi/internal/tools"
)

// pncRowRepoClause is the marker the measurement plants in the sentence, so a
// reader of this output can grep one token rather than parse prose. It is spelled
// here, not imported, because the constant it corresponds to is unexported and
// this program's job is to recognize it in TEXT (its absence is what the control
// arm asserts).
const pncRowRepoClause = "MEASURED now against this run's own execution window"

// The THREE spellings the clause can take, so the census counts facts rather
// than parsing prose. They are spelled here, not imported, because the constants
// they correspond to are unexported and this program's job is to recognize them
// in the TEXT the production function printed.
const (
	// pncRowRepoAttributedToken is the shape where a commit's `task:` trailer
	// names THIS row — the only shape that is a finding about this run's output.
	pncRowRepoAttributedToken = "this run DID commit in that repository"
	// pncRowRepoUnverifiedToken is the shape this epic added: commits fell inside
	// the window and NOT ONE carries this row's trailer, so the attribution was
	// never verified. The pre-fix arm would have reported these as the token
	// above, which is exactly the false positive that closed work items with no
	// deliverable.
	pncRowRepoUnverifiedToken = "attribution was never verified"
)

func main() {
	dbPath := flag.String("db", "", "the LIVE ledger to read (GOPI_MEMORY_DB), read-only")
	limit := flag.Int("limit", 200, "measure at most N rows, newest first")
	flag.Parse()
	if *dbPath == "" {
		fmt.Fprintln(os.Stderr, "usage: produced-nothing-census --db <ledger path> [--limit N]")
		os.Exit(2)
	}
	// THE PRODUCTION FUNCTION resolves the ledger through its own env channel, so
	// the program points it at the requested file rather than re-implementing the
	// read path (Rule 14).
	if err := os.Setenv("GOPI_MEMORY_DB", *dbPath); err != nil {
		fmt.Fprintln(os.Stderr, "setenv:", err)
		os.Exit(1)
	}
	ids, err := recentIDs(*dbPath, *limit)
	if err != nil {
		fmt.Fprintln(os.Stderr, "read the ledger:", err)
		os.Exit(1)
	}
	fmt.Printf("# produced-nothing clause census — %d row(s) measured\n", len(ids))
	// THE THREE CLASSES of the clause, and they are counted separately because
	// they are three different facts a reader acts differently on (Rule 15): a
	// commit attributable to THIS row (attributed, the only one that is a
	// finding), commits the window caught whose attribution was never verified,
	// and a repository that carried no in-window commit at all.
	var measured, clause, attributed, unverified, empty int
	for _, id := range ids {
		out, err := tools.TaskDeliveryProof(id)
		if err != nil {
			fmt.Printf("%s\tERROR\t%v\n", id, err)
			continue
		}
		measured++
		if !contains(out.Note, pncRowRepoClause) {
			continue
		}
		clause++
		switch {
		case contains(out.Note, pncRowRepoAttributedToken):
			attributed++
		case contains(out.Note, pncRowRepoUnverifiedToken):
			unverified++
		default:
			empty++
		}
		fmt.Printf("%s\t%s\t%s\n", id, out.State, out.Note)
	}
	fmt.Printf("# rows measured %d, carrying the row-repo measurement %d: attributed to the row %d, "+
		"attribution never verified %d, no in-window commit %d\n",
		measured, clause, attributed, unverified, empty)
}

// recentIDs reads the N newest task ids, READ-ONLY (mode=ro): this program must
// not be able to touch the operator's ledger, and the DSN is what guarantees it.
func recentIDs(dbPath string, limit int) ([]string, error) {
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT task_id FROM tasks ORDER BY rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// contains is the census's own predicate read of the sentence it looks for.
func contains(hay, needle string) bool {
	return needle == "" || strings.Contains(hay, needle)
}
