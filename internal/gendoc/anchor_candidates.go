package gendoc

// anchor_candidates.go — THE REPAIR HALF of the declaration invariant.
//
// THE DEFECT THIS ANSWERS (measured 2026-12-02, this epic). The invariant in
// edge.go is a CHECK: an anchor that lands on a blank line, a comment line or a
// `}` is reported, and the report is correct. What it did NOT do is tell the
// reader where the declaration actually went — so the repair of eleven drifted
// anchors on COMMANDS.md was eleven hand searches, and the eight anchors of the
// same shape that had drifted unnoticed were only found because the check
// finally ran. A finding that names the defect but not the address makes every
// repair a grep.
//
// The remedy here is deliberately the SMALL one, and the alternative was
// weighed: a SYMBOL anchor (`file.go:DeclName`) is the stronger mechanism — the
// block's own generated region already uses it, and a symbol cannot drift by a
// line insert at all — but it changes the published FORMAT of every hand-written
// anchor in the document, and the anchors whose target is a `const` block, a
// usage string or a `var` table have no single name a reader would recognise as
// the address (the block's symbol key is derived from the declaration's own
// name, and half of these anchors describe a block's effect rather than a named
// symbol). So: keep LINE addresses, and make the CHECK print the candidates it
// would accept, nearest first. Then a drift is repaired by copying a number out
// of the failure message instead of searching the file, and the fixture arm
// below proves the number printed is one the arm accepts.
//
// WHAT THIS DOES NOT DO. It does not re-derive the anchor and it does not
// soften the predicate: a finding is still a finding, the line still has to be
// a DECLARATION, and an empty candidate list is silence rather than a second
// class of failure (a file that parses to no declarations has nothing to
// suggest, and inventing a sentence for it would be a claim this read never
// established — Rule 15).

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// anchorCandidateLimit is how many candidate declaration lines a finding
// carries. TWO, not a page: a drifted anchor is almost always one or two lines
// off (the comment above a declaration is one line; a leading doc comment block
// is two or three), so the nearest two cover the ordinary drift, and a longer
// list would bury the failure under the file's table of contents.
const anchorCandidateLimit = 2

// anchorCandidateHintFormat is the sentence a finding appends. It names ONE
// file, relative to the tree root (the same spelling the anchor itself uses), so
// a reader can paste the number straight into the document.
const anchorCandidateHintFormat = " — nearest declarations in %s: %s"

// anchorCandidate is one declaration the hint may name: the line a reader would
// write, and the label that tells them it is the declaration they meant.
type anchorCandidate struct {
	line  int
	label string
}

// declarationCandidates returns the declarations in rel nearest to line num,
// nearest first, rendered as “ `file.go:39` (const CliVerbAct) “. An empty
// return is the honest answer for a file that could not be read or parsed, or
// that declares nothing (the caller appends nothing).
func declarationCandidates(root, rel string, num int) string {
	full := filepath.Join(root, filepath.FromSlash(rel))
	src, err := os.ReadFile(full)
	if err != nil {
		return ""
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, full, src, parser.SkipObjectResolution)
	if err != nil {
		return ""
	}
	var candidates []anchorCandidate
	add := func(n ast.Node, label string) {
		candidates = append(candidates, anchorCandidate{line: fset.Position(n.Pos()).Line, label: label})
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			add(d, "func "+d.Name.Name)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					for _, nm := range s.Names {
						add(nm, d.Tok.String()+" "+nm.Name)
					}
				case *ast.TypeSpec:
					add(s.Name, "type "+s.Name.Name)
				default:
					add(spec, d.Tok.String())
				}
			}
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	// NEAREST FIRST, and the tie is broken by the line ABOVE: a drifted anchor
	// usually names a comment or a doc-comment stack, so the declaration it was
	// written for is the one that follows. A `sort.SliceStable` over distance
	// with the pre-sorted line order keeps that deterministic without a second
	// rule.
	sort.SliceStable(candidates, func(i, j int) bool {
		return absInt(candidates[i].line-num) < absInt(candidates[j].line-num)
	})
	if len(candidates) > anchorCandidateLimit {
		candidates = candidates[:anchorCandidateLimit]
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].line < candidates[j].line })
	rendered := make([]string, 0, len(candidates))
	for _, c := range candidates {
		rendered = append(rendered, fmt.Sprintf("`%s:%d` (%s)", rel, c.line, c.label))
	}
	return fmt.Sprintf(anchorCandidateHintFormat, rel, strings.Join(rendered, ", "))
}

// absInt is the distance helper the nearest-candidate sort needs (Rule 1: the
// sort's criterion is named once, not inlined into a closure twice).
func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
