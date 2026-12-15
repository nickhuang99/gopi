// Command langjudge is the INDEPENDENT verifier for a translated map product.
//
// It exists because the pipeline that produced this defect verified its own work
// with the same predicate it used to select the work — so its "residual Russian
// = 0" was a tautology, not a measurement. This command shares NO predicate with
// any extractor: its strongest leg never asks what language anything is.
//
// TWO LEGS, AND THE DUMB ONE OUTRANKS THE CLEVER ONE
//
//	Leg A (language-free): an English product's text is ASCII. Any byte >= 0x80
//	    left in a segment is RESIDUE — Russian, Czech, Chinese, an em dash, it
//	    does not matter and this leg never asks. This is the verdict.
//
//	Leg B (classified): the same census the pipeline would run, printed as a
//	    RU / WE / UNSURE / CHINESE / NOCYR / ASCII / NONLATIN distribution plus
//	    the residue list. It NAMES what survived — "WE 3 segments" locates the
//	    damage that "17 residues" only counts. If the two legs disagree, leg A
//	    wins; leg B is an explanation, never a reprieve.
//
// A product containing even ONE segment classified WE FAILS. A WE segment in an
// English product is a Central/Western European string the pipeline either
// mistranslated or should never have been handed to the Russian pipeline — which
// is precisely the shape of the destroyed-map incident.
//
// INPUT SHAPES (all read-only; this command never writes anything)
//
//	--json PATH      a latin-1-view JSON document (a map's extracted text, or a
//	                 translation cache). Every string in it, at any depth, is a
//	                 segment. Dictionary KEYS are segments too.
//	--lines PATH     one segment per line (a plain text dump)
//	-                stdin, in the shape --json selects
//
// USAGE
//
//	langjudge verify --json full-ru-cache.json --require-ascii
//	langjudge verify --json product.json --limit 40 --v
//	langjudge contradictions --json full-ru-cache.json --limit 20
//
// EXIT CODES (a pipeline can gate on them; --quiet prints nothing)
//
//	0  every leg passed
//	1  a leg FAILED (WE segment present, or residue present under --require-ascii)
//	2  usage error, or nothing was scanned (an empty scan is not a green one)
//	3  a contradiction found by --strict-contradictions
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/nickhuang99/gopi/internal/langjudge"
)

// Exit codes. Named, because a pipeline gates on them (Rule 1).
const (
	exitOK            = 0
	exitFailed        = 1
	exitUsage         = 2
	exitContradiction = 3
)

// defaultLimit is how many residue segments a report prints before summarising.
const defaultLimit = 20

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(exitUsage)
	}
	switch os.Args[1] {
	case "verify":
		os.Exit(runVerify(os.Args[2:]))
	case "contradictions":
		os.Exit(runContradictions(os.Args[2:]))
	case "-h", "--help", "help":
		usage()
		os.Exit(exitOK)
	default:
		fmt.Fprintf(os.Stderr, "langjudge: unknown subcommand %q\n\n", os.Args[1])
		usage()
		os.Exit(exitUsage)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `langjudge — independent language verifier (shares no predicate with any extractor)

  langjudge verify          [--json PATH | --lines PATH] [--require-ascii] [--limit N] [--quiet] [--v]
  langjudge contradictions  [--json PATH | --lines PATH] [--limit N]

Leg A is language-free: any byte >= 0x80 left in a product's text is residue.
Leg B is the classified census (RU/WE/UNSURE/CHINESE/...), printed to NAME what
survived. Leg A is the verdict; leg B never overrides it.

A product with even ONE WE segment fails: that is the destroyed-map signature.

Exit: 0 pass | 1 fail | 2 usage or empty scan | 3 contradiction (with --strict)
`)
}

type source struct {
	jsonPath  string
	linesPath string
}

func (s source) read() ([]string, error) {
	switch {
	case s.jsonPath == "-" || s.linesPath == "-":
		return readStdin(s.jsonPath == "-")
	case s.jsonPath != "":
		f, err := os.Open(s.jsonPath)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return readJSONSegments(f)
	case s.linesPath != "":
		f, err := os.Open(s.linesPath)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return readLineSegments(f)
	}
	return nil, fmt.Errorf("no input: pass --json PATH or --lines PATH (or - for stdin)")
}

func bindSource(fs *flag.FlagSet) *source {
	s := &source{}
	fs.StringVar(&s.jsonPath, "json", "", "a latin-1-view JSON document; every string in it is a segment")
	fs.StringVar(&s.linesPath, "lines", "", "one segment per line")
	return s
}

// readJSONSegments walks a decoded JSON document and returns every string,
// including dictionary keys — a cache's KEYS are the segments that were
// translated, so skipping them would verify the answers and ignore the
// questions.
func readJSONSegments(r io.Reader) ([]string, error) {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			out = append(out, x)
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys) // deterministic order: two runs must compare line by line
			for _, k := range keys {
				out = append(out, k)
				walk(x[k])
			}
		}
	}
	walk(doc)
	return out, nil
}

func readLineSegments(r io.Reader) ([]string, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(b), "\n")
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l = strings.TrimSuffix(l, "\r"); l != "" {
			out = append(out, l)
		}
	}
	return out, nil
}

func readStdin(isJSON bool) ([]string, error) {
	if isJSON {
		return readJSONSegments(os.Stdin)
	}
	return readLineSegments(os.Stdin)
}

func runVerify(args []string) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	src := bindSource(fs)
	requireASCII := fs.Bool("require-ascii", false,
		"the product's contract is ASCII text, so ANY high byte is residue (leg A's strong form)")
	limit := fs.Int("limit", defaultLimit, "how many residue segments to print")
	quiet := fs.Bool("quiet", false, "print nothing; exit code only")
	verbose := fs.Bool("v", false, "print the per-segment verdicts this leg B used, for spot-checking")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	segments, err := src.read()
	if err != nil {
		fmt.Fprintf(os.Stderr, "langjudge: %v\n", err)
		return exitUsage
	}
	var census langjudge.Census
	for _, s := range segments {
		census.Add(s)
	}
	audit := langjudge.VerifyCensus(census, *requireASCII)

	if !*quiet {
		fmt.Printf("segments judged : %d\n", census.Total)
		fmt.Printf("distribution    : %s\n", census.Distribution())
		fmt.Printf("leg A (residue) : %d segment(s) carry a byte >= 0x80%s\n",
			audit.ResidueCount, asciiNote(*requireASCII))
		fmt.Printf("leg B WE count  : %d\n", audit.WECount)
		if *verbose && audit.ResidueCount > 0 {
			fmt.Printf("residue segments:\n%s", langjudge.ResidueReport(census, *limit))
		} else if audit.ResidueCount > 0 {
			fmt.Printf("residue list    : pass -v to print it (a count with no list is not evidence)\n")
		}
		if audit.Failed {
			fmt.Printf("VERDICT         : FAIL\n")
			for _, r := range audit.Reasons {
				fmt.Printf("  - %s\n", r)
			}
		} else {
			fmt.Printf("VERDICT         : PASS\n")
		}
	}
	if audit.Failed {
		// An empty scan is its own failure class, and it is a USAGE-class exit
		// here so a caller can tell "nothing was checked" from "the product is
		// dirty".
		if census.Total == 0 {
			return exitUsage
		}
		return exitFailed
	}
	return exitOK
}

func asciiNote(requireASCII bool) string {
	if requireASCII {
		return " (any high byte)"
	}
	return " [leg A is in its WEAK form: pass --require-ascii when the product's text is meant to be ASCII]"
}

func runContradictions(args []string) int {
	fs := flag.NewFlagSet("contradictions", flag.ContinueOnError)
	src := bindSource(fs)
	limit := fs.Int("limit", defaultLimit, "how many contradictions to print")
	strict := fs.Bool("strict-contradictions", false,
		"exit 3 when any contradiction exists (false positives of the retired predicate)")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	segments, err := src.read()
	if err != nil {
		fmt.Fprintf(os.Stderr, "langjudge: %v\n", err)
		return exitUsage
	}
	all := langjudge.Contradictions(segments)
	if len(all) == 0 {
		fmt.Printf("no contradictions over %d segment(s): the retired predicate and this criterion agree everywhere\n", len(segments))
		fmt.Printf("NOTE: an agreement over a corpus with no accented European text proves nothing — check the corpus.\n")
		return exitOK
	}
	// The damaging direction first: legacy said Russian, this criterion does not.
	// Those are the segments the old pipeline would have translated and then
	// "verified" as success.
	falsePos := make([]langjudge.Contradiction, 0, len(all))
	falseNeg := make([]langjudge.Contradiction, 0, len(all))
	for _, c := range all {
		if c.Legacy {
			falsePos = append(falsePos, c)
		} else {
			falseNeg = append(falseNeg, c)
		}
	}
	fmt.Printf("segments judged             : %d\n", len(segments))
	fmt.Printf("contradictions              : %d\n", len(all))
	fmt.Printf("  legacy=RU, now NOT RU     : %d   <- false positives of the retired predicate\n", len(falsePos))
	fmt.Printf("  legacy=NOT RU, now RU     : %d   <- false negatives\n", len(falseNeg))
	printContradictions("false positives (the damaging direction)", falsePos, *limit)
	printContradictions("false negatives", falseNeg, *limit)
	if *strict && len(all) > 0 {
		return exitContradiction
	}
	return exitOK
}

func printContradictions(title string, cs []langjudge.Contradiction, limit int) {
	if len(cs) == 0 {
		return
	}
	fmt.Printf("\n%s:\n", title)
	shown := len(cs)
	if limit > 0 && shown > limit {
		shown = limit
	}
	for _, c := range cs[:shown] {
		fmt.Printf("  [now=%s] %q\n      cp1251 view: %q\n", c.Now, truncate(c.Text, 100), truncate(c.Decoded, 100))
	}
	if shown < len(cs) {
		fmt.Printf("  … %d more (raise --limit)\n", len(cs)-shown)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
