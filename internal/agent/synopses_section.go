package agent

import (
	"io/fs"
	"sort"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/mansource"
	"github.com/nickhuang99/gopi/man"
)

// synopsesSectionName is the registry Name of the derived SYNOPSIS index
// (Rule 1: the name is a value the registry, the density gate's exclusion set
// and the derivation test must agree on, so it is declared once).
const synopsesSectionName = "synopses"

// synopsesSectionOrder places the synopsis index after the command INDEX and
// after every rule block. The two derived sections are one reading surface in
// two depths: `commands` says WHICH verb exists and what it is for, this one
// says WHAT it accepts. Both are reference material, so both ride at the end —
// and the index comes first because a reader who does not yet know the verb
// name cannot use its synopsis.
const synopsesSectionOrder = 72

// synopsesSectionMarker is the block's bracketed heading — the one string that
// proves the derived synopses reached the assembled prompt rather than merely
// existing as a function nobody calls.
const synopsesSectionMarker = "[VERB SYNOPSES — each verb's own `gopi <verb> -h` usage rows and its flag set, " +
	"rendered from the man sources (which carry that page verbatim). Read here before probing `-h`: " +
	"the probe is only for the prose]"

// synopsesFlagPrefix opens the per-page flag line: the flags that verb's page
// documents as its own, so a reader learns `--apply` exists without opening the
// page. Spelled once because the section's own test parses it back.
const synopsesFlagPrefix = "  flags: "

// synopsesSection renders the per-verb SYNOPSIS index into the system prompt.
//
// THE DEFECT THIS REMOVES (measured: 1719 of 73732 bash calls = 2.3% were
// `gopi <verb> -h` probes). The prompt used to carry the command INDEX only —
// what each verb is FOR — so a model that knew `gopi notify` exists still had to
// spend a round trip to learn that the delivery shape is
// `--session <SESSION-ID> --message <TEXT>`. Every verb's page answers that on
// its own usage rows, and the man corpus already carries those rows VERBATIM: it
// is the generated copy of `gopi <verb> -h` (`internal/standards/testdata/
// mancensus.go` writes it, the delivery channel's man gate refuses it when it
// drifts — internal/devworkspace/man_gate.go). So the rows are read, never
// re-typed: editing a verb's usage constant moves the help page, which moves the
// man source, which moves this block, and a verb whose page stops printing a row
// loses it here in the same build.
//
// WHY THREE READERS AND NOT ONE STRING SPLIT. Each answers a different question
// about the same page, and each already existed:
//
//   - mansource.ExtractBlock + the `  gopi ` rows — the INVOCATIONS (the epic's
//     own definition of a synopsis line): `gopi notify events [--sink PATH] …`.
//   - mansource.ManFlagTokensQuiet — the flags the page documents as FLAG ROWS,
//     i.e. the ones a synopsis row may not spell (a flag documented under
//     OPTIONS never appears in a usage line). It is the reader the man gate
//     itself uses (its QUIET door: a PRODUCTION caller's stderr is the
//     operator's console, not a maintainer's gate log — see that function),
//     which is why the two surfaces cannot disagree about what a page claims to
//     list.
//   - config.EnvVarsFlagLabels — the KNOB catalog's rendered flag column, one
//     exported accessor over the one table `gopi --help-env` prints. A knob flag
//     (`--timeout`, `--api-key`) is reachable on the top-level command, so it
//     belongs on the top-level page's flag line and nowhere else.
//
// A hand-kept flag list here would be the mirror Rule 13/14 forbids, and it
// would go stale on the first renamed flag — the defect this section exists to
// remove, one level down.
//
// The length is therefore not this package's to compress: it is the corpus's
// business, exactly as `commands`'s length is `commandIndex`'s. The density gate
// excludes it BY NAME (derivedPromptSectionNames) and the gate that guards it is
// the derivation test in synopses_section_test.go, not a character ceiling.
func synopsesSection() string {
	pages := synopsisPages()
	if len(pages) == 0 {
		// An empty corpus is a state the section must not paper over: the
		// embedded man sources are the source of truth, and a section that
		// silently vanished would leave the model probing `-h` again. Returning
		// "" drops the section (the registry's emptied-section contract) and the
		// derivation test fails loudly against the real corpus.
		return ""
	}
	var b strings.Builder
	b.WriteString(synopsesSectionMarker)
	for _, p := range pages {
		b.WriteString("\n")
		b.WriteString(p.title)
		for _, row := range p.rows {
			b.WriteString("\n")
			b.WriteString(row)
		}
		if len(p.flags) > 0 {
			b.WriteString("\n")
			b.WriteString(synopsesFlagPrefix + strings.Join(p.flags, " "))
		}
	}
	return b.String()
}

// synopsisPage is one man source's contribution to the block: the verb whose
// page it is, the invocation rows it prints, and the flags it documents.
type synopsisPage struct {
	title string
	rows  []string
	flags []string
}

// synopsisPages reads the embedded man corpus into one entry per page, in file
// order (which is verb order, because the generator names each page after its
// verb and `sort.Strings` over `gopi*.md` groups them stably).
//
// A page whose SYNOPSIS block is missing is SKIPPED and named by its absence
// from the block rather than by an empty entry: `man/gopi-merge.md` is in the
// tree for a verb that no longer dispatches, and printing a title with no rows
// under it would advertise exactly the dead end the command index removed its
// row for.
func synopsisPages() []synopsisPage {
	names := manSourceNames()
	pages := make([]synopsisPage, 0, len(names))
	for _, name := range names {
		raw, err := man.Sources.ReadFile(name)
		if err != nil {
			// Unreadable is not "absent": the file is embedded, so an error here
			// is a build-shape defect, and the page is left out with the rest of
			// the corpus still rendered (Rule 15 — the alternative, a silent
			// empty block, is the failure this section exists to remove).
			continue
		}
		doc := string(raw)
		body, err := mansource.ExtractBlock(doc, mansource.SynopsisBegin, mansource.SynopsisEnd)
		if err != nil {
			continue
		}
		rows := synopsisInvocationRows(body)
		if len(rows) == 0 {
			continue
		}
		pages = append(pages, synopsisPage{
			title: synopsisPageTitle(name),
			rows:  rows,
			flags: synopsisPageFlags(rows, doc, name),
		})
	}
	return pages
}

// manSourceNames lists the embedded man sources, sorted. Sorted because the
// block must be byte-identical on every assembly (the prompt-cache prefix
// depends on it) and `embed.FS`'s ReadDir order is the filesystem's.
func manSourceNames() []string {
	entries, err := fs.ReadDir(man.Sources, ".")
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), mansource.SourceFileSuffix) {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// synopsisPageTitle renders a page's file name as the verb it documents:
// `gopi.md` is the top-level page (`gopi`), `gopi-task.md` is `gopi task`. The
// second spelling is the one the CLI itself uses in every usage row, so a reader
// can paste the title's word into a shell.
//
// The top-level page is the case that needs the branch: its stem IS the program
// name, so stripping the prefix would leave nothing and the naive join would
// print `gopigopi` — measured while writing this, and the reason the reader
// below is not "strip then concatenate".
func synopsisPageTitle(name string) string {
	stem := strings.TrimSuffix(name, mansource.SourceFileSuffix)
	if stem == mansource.CommandName {
		return stem
	}
	verb := strings.TrimPrefix(stem, mansource.SourceFileStemPrefix)
	if verb == stem || verb == "" {
		// A page whose name carries neither the program name nor the prefix is
		// titled by its own stem rather than by a half-stripped guess: the
		// caller sees the real file identity instead of `gopi`,
		return stem
	}
	return mansource.CommandName + " " + verb
}

// synopsisInvocationRows keeps the synopsis block's INVOCATION lines — the rows
// the epic defines as "the lines beginning with `gopi `" — and drops everything
// else the block carries.
//
// WHY THE ROW IS THE WHOLE RULE (and not "row plus its wrap"). Measured while
// writing this: the formatter wraps a long row onto a deeper-indented
// continuation, and the SAME block indents a row's description prose; the two
// are distinguished only by where they begin, and every relaxation that tried to
// keep wraps kept prose with them — `--kind takes ONE of the two species, never a
// list:` and `[filtered] dropped by the filter, [hidden] a chat row whose log is
// not` both begin with the character a wrap begins with. A block that teaches a
// model the difference between an invocation and a paragraph cannot afford that
// ambiguity, so the rule is the syntactic one the CLI itself uses: an invocation
// begins with the program name.
//
// THE COST IS STATED AND IT IS SMALL: a wrapped row's tail is not printed, so a
// flag that appears ONLY in a wrap (`--stop-on`, `--all`) is not on this line —
// and it does not need to be, because the page documents every one of its flags
// as a flag row and synopsisPageFlags reads them there. The FLAG COVERAGE gate
// pins that: the block names more flags than the rows alone spell.
func synopsisInvocationRows(body string) []string {
	var rows []string
	for _, line := range mansource.CodeLines(body) {
		trimmed := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(trimmed, mansource.CommandName+" ") {
			continue
		}
		rows = append(rows, "  "+trimmed)
	}
	return rows
}

// synopsisPageFlags returns the flags one page documents: those its invocation
// rows spell, then those it lists as flag rows (mansource.ManFlagTokensQuiet),
// then —
// for the top-level page only — the knob catalog's flag column.
//
// Order is first-mention, so a reader scanning the line meets the flags in the
// order the page does; the union is deduplicated because a flag spelled in a
// usage row is often also documented under OPTIONS, and repeating it would make
// the line longer without teaching anything.
func synopsisPageFlags(rows []string, doc, name string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(flag string) {
		if flag == "" || seen[flag] {
			return
		}
		seen[flag] = true
		out = append(out, flag)
	}
	for _, row := range rows {
		for _, flag := range mansource.FlagSpellings(row) {
			add(flag)
		}
	}
	for _, flag := range mansource.ManFlagTokensQuiet(doc) {
		add(flag)
	}
	if name == mansource.TopLevelSourceName {
		for _, label := range config.EnvVarsFlagLabels() {
			if label.Flag == config.EnvVarsNoFlagMarker {
				continue
			}
			add(label.Flag)
		}
	}
	return out
}
