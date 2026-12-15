package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/toolnames"
	"github.com/nickhuang99/gopi/internal/tools"
)

// webSearchMethods is the valid set of method values for the web_search
// subcommand. It mirrors the tool's InputSchema enum; empty method = merged
// multi-method default.
var webSearchMethods = map[string]bool{
	"bing":     true,
	"google":   true,
	"arxiv":    true,
	"deepseek": true,
	// deepseeksearch is the OFFICIAL Search API leg (a Go net/http leg in
	// internal/tools/websearch_deepseek.go), distinct from `deepseek`, which is
	// a pure LLM answer with no retrieval and no url. The value comes from the
	// tool's own constant (Rule 13: one definition).
	tools.WebSearchMethodDeepSeekSearch: true,
	// freeserp is FreeSerp — a free, no-registration, no-key full-text web index
	// (a Go net/http leg in internal/tools/websearch_freeserp.go). It is the only
	// general-web leg measured to answer both an English and a Chinese query on
	// this host. The value comes from the tool's own constant (Rule 13).
	tools.WebSearchMethodFreeSerp: true,
	"github":                      true,
	"wiki":                        true,
}

// webSearchDefaultCount is the default count (mirrors tools.webSearchDefaultCount).
const webSearchDefaultCount = 5

// webSearchMethodWiki is the only method whose endpoint is a per-language site,
// so it is the only one --lang is accepted for (mirrors
// tools.webSearchMethodWiki).
const webSearchMethodWiki = "wiki"

// webSearchLangAuto is the --lang default (mirrors tools.webSearchLangAuto): the
// Wikipedia edition follows the query's own script — a CJK query is answered by
// zh.wikipedia.org, anything else by en.wikipedia.org. The rule itself lives in
// wiki_search.py (detect_lang), which is the only place that decides it.
const webSearchLangAuto = "auto"

// webSearchMaxCount caps --count (mirrors tools.webSearchMaxCount).
const webSearchMaxCount = 20

// webPluginExitUnavailable is the exit status of a run whose payload carries
// status=unavailable — the tool could not run (no plugin scripts at the
// resolved directory, an unknown method, a script crash or timeout, a merge
// that produced nothing, unparseable output). It is the point of the
// status-to-exit mapping: a payload saying "unavailable" is a FAILURE, and a
// scripted caller branches on the status instead of on prose.
//
// ONE constant for BOTH faces of the plugin (web search and web fetch, Rule
// 14): they share the scripts directory, the python3 scripts and this failure
// class, so a caller wrapping `gopi web` branches once. It is DISTINCT from
// the usage status (1): "your argument was wrong" and "the tool could not run"
// are different facts, and a caller retrying one must not retry the other —
// while status=error (a malformed URL the tool itself refuses) stays 0, because
// the tool RAN and answered.
const webPluginExitUnavailable = 3

// webPluginExitUnparsable is the exit status of a run whose payload is NOT JSON
// at all — the tool emitted bytes no reader can parse.
//
// It is a SEPARATE code from webPluginExitUnavailable on purpose, and the
// separation is the second half of the fix measured 2026-12-01: before it, an
// unparseable payload made payloadStatus() answer "unavailable", so a caller was
// told the SEARCH had not run (and was pointed at the credential and the
// network) when the truth was that our own renderer had cut the payload it had
// already produced. 3 means "ask again / fix the key"; 4 means "this build's
// output is broken — do not retry, report it". Collapsing them sends an operator
// to debug a healthy key.
const webPluginExitUnparsable = 4

// webSearchUsage is the help text for the web_search CLI subcommand. It is
// printed when the subcommand is missing required arguments, passes an invalid
// method/count, or the user passes -h/--help.
const webSearchUsage = `GoPi web search — expose the web_search tool as a CLI command.
Behavior is identical to the tool_use call (same function path — it runs the
websearch plugin scripts under ` + config.WebSearchScriptsDirEnvName + ` or
$HOME/.gopi/plugins/websearch/scripts).

Usage:
  gopi web search "<query>" [--method M] [--count N] [--lang L]
      --method is one of: bing, google, arxiv, deepseek, deepseeksearch,
                          freeserp, github, wiki.
      Run a web search and print the unified JSON payload ({status,count,results})
      exactly as the tool returns it.

  gopi web search "<query>"                     # merged
      bing+google+arxiv+deepseeksearch+freeserp+wiki
      The payload's method label is "merged" only when EVERY method contributed;
      a partial run degrades it to merged[<contributors> <n>/<total>] and the
      inputs[] table always lists each method's own status.
  gopi web search "<query>" --method github     # github repository search
  gopi web search "<query>" --method wiki       # wikipedia (edition by query script)
  gopi web search "<query>" --method wiki --lang zh   # force the Chinese edition
  gopi web search "<query>" --method deepseek   # AI answer (generated, NO url)
  gopi web search "<query>" --method deepseeksearch   # DeepSeek OFFICIAL
      Search API: real retrieval hits with url/title/date/authority/rerank
  gopi web search "<query>" --method freeserp   # FreeSerp: FREE, no key,
      no registration; its own 3.1B-page full-text web index. Needs no plugin
      scripts, so it is the one general-web leg that works on a fresh clone.

Flags:
  --method X   bing | google | arxiv | deepseek | deepseeksearch | freeserp |
               github | wiki. Empty = merged multi-method default. Invalid
               values error with this usage. deepseek and deepseeksearch are
               DIFFERENT things: deepseek ASKS THE MODEL (an answer, no url);
               deepseeksearch SEARCHES DeepSeek's official index (urls,
               dates, authority 0-4) and needs no plugin scripts at all.
               freeserp is a FREE, no-key, no-registration full-text web index
               (its own crawl) and also needs no plugin scripts.
  --count N    max results to return (default 5, max 20). Ignored for
               deepseek (AI-ask method); deepseeksearch and freeserp HONOUR it.
  --lang L     --method wiki only: which Wikipedia language edition answers.
               "auto" (default) follows the query's own script — a CJK query
               goes to zh.wikipedia.org, anything else to en.wikipedia.org;
               a concrete code (zh, en, ja, and any other MediaWiki language
               code) pins that edition, which is the
               only way to ask an English-worded question about a Chinese
               subject the Chinese way. Refused for any other method.

Exit status — the payload is NOT the only signal:
  0   the payload carries results (status=ok). A search with no hits is
      status=empty, which is a natural answer, not a failure.
      status=truncated ALSO exits 0: the search ran and the source answered, and
      this build's output budget dropped some WHOLE results. The payload says so
      in its own fields — truncated=true, full_count=<what the source returned>,
      count=<how many survived>, truncated_bytes=<size of the full payload>, and
      a message naming how many were dropped. Nothing is malformed and nothing is
      hidden: narrow the query or lower --count to see the rest.
  1   a usage error (a missing <query>, an unknown flag, an invalid --method or
      --count) — the message is on stderr with this usage.
  3   the payload carries status=unavailable: the tool COULD NOT RUN (no plugin
      scripts at the resolved directory, an unknown method, a script crash or
      timeout, a merge that produced nothing). The JSON is still printed, and
      the reason is on stderr — a scripted caller can branch on the exit status
      without parsing the payload.
      status=blocked ALSO exits 3, and it is a DIFFERENT fact: the source was
      read but an anti-bot wall (Google /sorry, reCAPTCHA, enablejs stub, HTTP
      401/403/429) stood in the way, so nothing was learned about what exists.
      It is never reported as empty — "no material on the web" and "this source
      was never readable" are opposite conclusions, and the payload's message
      names which one it is.
  4   the printed output is NOT valid JSON. This is a rendering defect in this
      build, never a failed search: the tool ran (the bytes are its own output)
      and what broke is how this binary serialised them. Do not retry — retrying
      re-runs the search against a defect that will reproduce; report it. It is
      deliberately a different code from 3, which points at the credential or the
      network: the two have opposite remedies, and reporting one as the other is
      how a healthy key gets debugged for an hour.

If the search reports status=unavailable, check the scripts directory the
failure names: the plugin scripts are python3 programs that live in the
operator's profile (` + config.WebSearchScriptsDirEnvName + ` overrides it), and
inside a sandbox that directory is a read-only link to them — a sandbox created
before the link existed prints the path it could not find.

The flat spelling gopi web_search is RETIRED, and this binary refuses it by
name: gopi web_search (no -h) exits 1 with the retirement line, and gopi
web_search -h answers with this page. Its dash-cased twin gopi web-search is
refused the same way — a spelling this binary has no command for is never spent
as a prompt (and never bought as a model run). The live spelling is
` + "`gopi " + CliVerbTool + " " + CliVerbWeb + " " + webGroupSubcmdSearch + "`" + `;
gopi web search is the same command under the web group.
`

// isWebSearchSubcommand reports whether argv begins with the RETIRED legacy
// `web_search` flat verb (pre-group surface). The word is recognised so it can
// be REFUSED BY NAME with its live home (`gopi tool web search`) — never run,
// never silently handed to the agent loop (epic verb-restructure, 2026-10-05;
// the refusal half is refuseWebToolFlatVerb). It returns false so the dispatch
// chain below it is unaffected for every other argv.
func isWebSearchSubcommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if args[0] == toolnames.ToolWebSearch {
		refuseWebToolFlatVerb(toolnames.ToolWebSearch, webSearchGroupProg, args[1:], webSearchUsage)
		return false // unreachable: refuseWebToolFlatVerb exits
	}
	return false
}

// webSearchGroupProg / webFetchGroupProg are the LIVE homes of the two web tool
// faces after the restructure: the `tool` group, where slice 1/5 collected the
// local tools under one noun (`gopi tool web search`, whose `web` word forwards
// to this same implementation). They are assembled from the constants that own
// each word (Rule 1b/13) rather than typed here.
var (
	webSearchGroupProg = "gopi " + CliVerbTool + " " + CliVerbWeb + " " + webGroupSubcmdSearch
	webFetchGroupProg  = "gopi " + CliVerbTool + " " + CliVerbWeb + " " + webGroupSubcmdFetch
)

// refuseWebToolFlatVerb answers the retired TOP-LEVEL flat spelling of a web
// tool (`gopi web_search`, `gopi web_fetch`). It has TWO arms, because a usage
// query is not a run (the P0-1 rule this repo states wherever a retired verb is
// `-h`-ed):
//
//   - `-h` is ANSWERED — the retirement line first, then the live home's own
//     page (the same text `gopi tool web search -h` prints) — and exits 0. The
//     operator asked what the word does; the honest answer is both "it moved"
//     and the page, and answering a question with a failure would be a lie
//     about the exit status.
//   - anything else is REFUSED (exit 1) with the retirement line and NOTHING
//     runs: no plugin script, no network, no session.
//
// WHY A REFUSAL AND NOT A FORWARD (epic verb-restructure, 2026-10-05). These
// two were deprecation aliases that PRINTED a note and then ran the same
// command as the canonical spelling. A top-level word with a home in a group
// stops being a door: two spellings for one command is exactly what the
// restructure removes. `usage` is the live home's page, passed by the caller
// from the SAME constant that page is printed from, so the two cannot drift.
func refuseWebToolFlatVerb(flat, home string, rest []string, usage string) {
	fmt.Fprintf(os.Stderr, "gopi %s: retired — use `%s` (the same tool, one spelling)\n", flat, home)
	if !hasHelpFlag(rest) {
		os.Exit(1)
	}
	fmt.Print(usage)
	os.Exit(0)
}

// hasHelpFlag reports whether a usage query was asked for in an argument list:
// `-h`/`--help` anywhere in it. It is the ONE predicate the retired flat tool
// verbs and their tests read, so "is this a run" cannot be decided differently
// in two places.
func hasHelpFlag(args []string) bool {
	for _, a := range args {
		if a == HelpFlag || a == HelpFlagLong {
			return true
		}
	}
	return false
}

// webSearchOptions is the parsed result of a web_search subcommand invocation.
type webSearchOptions struct {
	query  string
	method string
	count  int
	// lang is the Wikipedia edition for --method wiki: webSearchLangAuto (the
	// default — the script derives it from the query: CJK -> zh, else en) or a
	// concrete code such as zh/en/ja. It is refused for every other method,
	// because those scripts pin their own single endpoint and a language there
	// would be a knob that does nothing.
	lang string
}

// parseWebSearchArgs parses args for the web_search subcommand without
// touching the process (no os.Exit, no env mutation). It returns the parsed
// options or a usage-style error. Separate from dispatch so the parsing is
// unit-testable.
func parseWebSearchArgs(args []string) (*webSearchOptions, error) {
	fs := newMemoryFlagSet() // same hand-rolled `--name value` parser
	positionals, err := fs.parse(args)
	if err != nil {
		return nil, err
	}
	for _, fname := range fs.order {
		if !webSearchFlagMember(fname) {
			return nil, fmt.Errorf("unknown flag --%s", fname)
		}
	}

	if len(positionals) == 0 {
		return nil, fmt.Errorf("missing <query> argument")
	}

	opts := &webSearchOptions{
		query:  strings.TrimSpace(strings.Join(positionals, " ")),
		method: strings.TrimSpace(fs.get("method")),
		count:  webSearchDefaultCount,
		lang:   webSearchLangAuto,
	}

	// Query is required.
	if opts.query == "" {
		return nil, fmt.Errorf("missing <query> argument")
	}

	// A bare `--method` (present, no value) is a usage error, not a silent
	// "merged" fallback: the help spells the flag as `--method X`, and empty is
	// how the flag is OMITTED, never how it is passed. Found by the G5
	// help-surface probe (cli_chat_web_help_surface_basic_test.go): the sibling
	// `--count` already refused a missing value, so the two flags of one synopsis
	// disagreed about what "no value" means.
	if fs.has("method") && opts.method == "" {
		return nil, fmt.Errorf("--method needs a value")
	}

	// Method must be a known enum value, else Usage error with the enum.
	if opts.method != "" && !webSearchMethods[opts.method] {
		return nil, fmt.Errorf("invalid --method %q (must be one of %s)", opts.method, tools.WebSearchMethodHint)
	}

	// --lang: only meaningful (and only accepted) for the wiki method, whose
	// endpoint is a per-language site. Every other method answers from one fixed
	// endpoint, so accepting the flag there would silently ignore it.
	if fs.has("lang") {
		v := strings.TrimSpace(fs.get("lang"))
		if v == "" {
			return nil, fmt.Errorf("--lang needs a value (e.g. auto, zh, en)")
		}
		if opts.method != webSearchMethodWiki {
			return nil, fmt.Errorf("--lang applies only to --method wiki, not %q", opts.method)
		}
		opts.lang = v
	}

	// Count: positive integer, default 5, max 20.
	if fs.has("count") {
		v, err := strconv.Atoi(strings.TrimSpace(fs.get("count")))
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("--count must be a positive integer, got %q", fs.get("count"))
		}
		opts.count = v
		if opts.count > webSearchMaxCount {
			opts.count = webSearchMaxCount
		}
	}

	return opts, nil
}

// webSearchFlagMember reports whether a flag name is valid for the web_search
// subcommand.
func webSearchFlagMember(flag string) bool {
	switch flag {
	case "method", "count", "lang":
		return true
	}
	return false
}

// runWebSearchSubcommand parses the subcommand's own flags and dispatches to
// the shared tools.WebSearch function so CLI behavior is identical to
// tool_use. It exits the process with a non-zero status on argument/usage
// errors, and — the half that was missing — with webSearchExitUnavailable when
// the payload says the tool could not run. The JSON is printed either way: the
// exit status is the machine-readable signal, the payload stays the detail, and
// dropping the payload would lose the reason the caller is being told about.
func runWebSearchSubcommand(args []string) {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Print(webSearchUsage)
			os.Exit(0)
		}
	}

	opts, err := parseWebSearchArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gopi web search: %v\n%s", err, webSearchUsage)
		os.Exit(1)
	}

	out := tools.WebSearchInLang(opts.query, opts.method, opts.count, opts.lang)
	fmt.Println(out)
	if tools.UnparsableStatus(out) {
		// FIRST, because it is the one failure that is about THIS BINARY rather
		// than about the world. What is broken is our own rendering — either the
		// bytes are not JSON at all, or they are JSON without this tool's status
		// field. Saying "the tool did not run" here (the pre-fix behaviour, via
		// payloadStatus's unavailable fallback) sends an operator to check a
		// credential that is fine.
		fmt.Fprintf(os.Stderr, "gopi web search: the payload is not a usable web_search payload (not JSON, or JSON without a status field) — this is a rendering defect in this build, not a failed search; do not retry, report it (payload status=%s); exit=%d\n",
			tools.WebSearchStatusUnparsable, webPluginExitUnparsable)
		os.Exit(webPluginExitUnparsable)
	}
	if tools.TruncatedStatus(out) {
		// The search RAN and the source answered; the output budget dropped whole
		// results. Exit 0 because the payload is usable and complete as rendered —
		// the loss is stated INSIDE it (truncated/full_count/count/message), which
		// is exactly where a scripted caller reads it. A non-zero status here
		// would say "failure" about a successful search.
		fmt.Fprintf(os.Stderr, "gopi web search: results were capped by the output budget — see truncated/full_count/count in the JSON above; exit=0\n")
	}
	if tools.UnavailableStatus(out) {
		// The payload carries the reason (its `message`); stderr carries the
		// contract, so a caller reading only one stream still learns that the
		// tool did not run.
		fmt.Fprintf(os.Stderr, "gopi web search: the tool did not run (payload status=%s) — see the message in the JSON above; exit=%d\n",
			tools.WebSearchStatusUnavailable, webPluginExitUnavailable)
		os.Exit(webPluginExitUnavailable)
	}
	if tools.BlockedStatus(out) {
		// A walled source is NOT "no results" (Rule 15: never let one sentence
		// stand for two different facts). It exits non-zero for the same reason
		// unavailable does: a scripted caller must be able to tell "searched and
		// found nothing" from "never got to read the source" without parsing
		// prose — the payload's own message names the wall.
		fmt.Fprintf(os.Stderr, "gopi web search: the source was blocked by an anti-bot wall, NOT empty (payload status=%s) — see the message in the JSON above; exit=%d\n",
			tools.WebSearchStatusBlocked, webPluginExitUnavailable)
		os.Exit(webPluginExitUnavailable)
	}
}
