// Package man carries the tracked man SOURCES (`man/*.md`) into the binary as
// compile-time data.
//
// WHY AN EMBED AND NOT A DIRECTORY READ (Rule 31: read the surface the operator
// reads, from an artifact that travels). `gopi` runs in other people's
// repositories — its own man page says so — so a code path that needed a verb's
// synopsis could not open `man/*.md` from the current directory: the file would
// simply not be there outside this checkout, and the failure would be silent on
// the one surface (a dispatched agent's system prompt) nobody watches. Embedding
// the corpus makes the same bytes reachable from any working directory, and it
// keeps the ONE source: these files ARE the generated copy of `gopi <verb> -h`,
// re-derived by `internal/standards/testdata/mancensus.go` and refused by the
// delivery channel's man gate when they drift (internal/devworkspace/man_gate.go).
// A second, hand-kept table in Go would be the mirror Rule 13/14 forbids.
//
// RULE 35 — no new persistent dependency: this package is stdlib-only
// (`embed`), it starts nothing, it schedules nothing, and it holds no logic. The
// files it carries were already tracked in the tree; embedding them costs the
// binary their own size and buys a synopsis block readable from anywhere.
package man

import "embed"

// Sources is every man source in the tree, keyed by file name — `gopi.md` for
// the top-level page, `gopi-<verb>.md` for a verb's own page. `ReadDir` over the
// FS root yields the same names the directory does, so a caller that lists it
// and sorts gets the corpus in a stable order.
//
//go:embed *.md
var Sources embed.FS
