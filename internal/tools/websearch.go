package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/scratch"
)

// Web search tool (race #6): routes to the gopi websearch plugin scripts
// (~/.gopi/plugins/websearch/scripts/ — see the plugin's skills/websearch.md).
// The scripts own all fetching, parsing and fusion and emit one slim JSON
// object each; the Go side only picks the method(s), runs the scripts under a
// last-resort timeout, and hands the JSON to the LLM. Script failures map to
// status=unavailable — the tool never crashes.
const (
	webSearchDefaultCount = 5
	webSearchMaxCount     = 20

	// webSearchMethodWiki is the method whose endpoint is a per-language site
	// (Wikipedia is one wiki PER LANGUAGE EDITION, each with its own index), so
	// it is the only method that takes a language dimension.
	webSearchMethodWiki = "wiki"
	// webSearchLangFlag is the CLI flag the wiki script accepts for that
	// dimension; webSearchLangAuto is its "derive it from the query" value.
	webSearchLangFlag = "--lang"
	webSearchLangAuto = "auto"

	// webSearchMergeTimeout bounds the whole multi-method default path
	// (every leg in webSearchMergedMethods runs concurrently, then
	// merge_results.py). It is a ceiling on the whole fan-out, not on one leg:
	// the per-leg deadlines are the legs' own (deepseeksearch/freeserp set 20s),
	// and wiki is the slowest survivor measured here at ~5.4s.
	webSearchMergeTimeout = 120 * time.Second

	// webSearchLabelMerged is the method label of the multi-method default when
	// EVERY method it ran actually contributed. A label is a CLAIM about how many
	// sources the answer rests on, so the bare spelling is reserved for the case
	// that earns it; once one leg fails the payload says so in the label itself
	// (webSearchLabelDegradedFmt) rather than reading as multi-source
	// corroboration over a single surviving leg.
	webSearchLabelMerged = "merged"
	// webSearchLabelDegradedFmt is the label for a partial outcome: the methods
	// that actually contributed, then "<contributed>/<attempted>".
	webSearchLabelDegradedFmt = webSearchLabelMerged + "[%s %d/%d]"
	// webSearchLabelNoSourceFmt is the label when NO method contributed — the
	// extreme of the same rule, and the one a reader must never confuse with a
	// fused answer.
	webSearchLabelNoSourceFmt = webSearchLabelMerged + "[no source 0/%d]"

	// webSearchStatusOK is the script contract's success status. It is the value
	// the merged route counts contributions by, so it is named here rather than
	// typed at the comparison (Rule 1/13): a typo in a bare "ok" would silently
	// count zero successes and degrade every label.
	webSearchStatusOK = "ok"

	// webSearchResultCap caps the JSON fed back to the LLM so one noisy
	// search cannot flood the context window (same spirit as the bash tool's
	// soft cap).
	//
	// IT IS A BUDGET FOR WHOLE RESULTS, NOT A BYTE BLADE. Before 2026-12-01 the
	// only thing that enforced it was capWebSearchResult, which cut the RENDERED
	// bytes at this offset: the payload lost its closing brackets, the tool's
	// own payloadStatus() could no longer parse it, and the CLI reported that
	// parse failure as status=unavailable ("the tool did not run") over a search
	// that had actually succeeded — 8 complete results sitting in the first
	// 16384 bytes, reported as nothing at all. Raising this number would have
	// moved the same blade outward; capWebSearchResult now DROPS WHOLE RESULTS
	// until the rendered payload fits, so every output is valid JSON and the
	// dropped rows are counted in the payload itself.
	webSearchResultCap = 16 * 1024

	// webFetch defaults (mirror web_fetch.py): cleaned-text budget default
	// and hard cap. The script enforces the same bounds; the Go side clamps
	// so the LLM cannot ask for an unbounded page dump.
	webFetchDefaultMaxChars = 8000
	webFetchMaxChars        = 100000

	// webFetchResultCap is the last-resort byte cap on the fetch JSON (the
	// script already tail-truncates content at webFetchMaxChars; this guards
	// against pathological escaping blowing up the context window).
	webFetchResultCap = 200 * 1024

	// webFetchTruncationMarker is web_fetch.py's TRUNCATION_MARKER, spelled
	// here because the Go-side /v1/tools/fetch fallback emits the same contract:
	// a caller must not be able to tell which source answered from the payload's
	// own shape (the script truncates from the TAIL, so the marker says so).
	webFetchTruncationMarker = "…[truncated — tail omitted]"
)

// webSearchScriptTimeout is the last-resort wall-clock cap per script.
// The scripts own the fast paths (curl --max-time, API timeouts) and
// self-report status=timeout; this only guards against a hung process.
// Generous because remote fetches (google via search-bot, the deepseek API)
// are slow by design. A var (not const) so hermetic tests can shrink it.
var webSearchScriptTimeout = 200 * time.Second

// webSearchScripts maps method name → plugin script file. doubao was removed
// with its external script (doubao_ask.py deleted — no-login policy: nothing
// unscripted may be submitted); the plugin now ships bing/google/arxiv/
// deepseek/github/wiki/merge_results only.
var webSearchScripts = map[string]string{
	"bing":     "bing_search.py",
	"google":   "google_search.py",
	"arxiv":    "arxiv_search.py",
	"deepseek": "deepseek_ask.py",
	"github":   "github_search.py",
	"wiki":     "wiki_search.py",
}

// webSearchMethodArgs appends extra per-method CLI args after the standard
// query/--count pair. github_search.py is pinned to repository search — the
// tool-level default (its script also supports code/issues, but code search
// needs a token/login, so repositories is the safe unauthenticated default).
var webSearchMethodArgs = map[string][]string{
	"github": {"--type", "repositories"},
}

// webSearchMergedMethods is the leg list the merged default runs, and the ONE
// definition of it: the fused payload's `inputs`, the survivor fallback and the
// goroutine fan-out all walk this slice, so none of them can describe a
// different set than the one that actually ran. The order IS the fallback
// policy (the first entry that answered ok is returned when the fuse cannot
// run), which is why it is stated here rather than implied by a second table.
//
// wiki is in the list because a Chinese factual query is exactly the case where
// bing's tokenizer and google's wall both fail and the Chinese edition of
// Wikipedia answers (measured: 苏中战役 分界 加力 第九十九旅 → bing filtered,
// google blocked, arxiv empty, wiki ok with the campaign article).
//
// deepseeksearch is here as a REAL retrieval leg — it returns urls, dates and
// authority scores from an index, unlike `deepseek`, which generates text and is
// deliberately NOT here. It ranks with bing/google (merge_results.py's weight is
// 1.0), so it sits ahead of wiki, which has no decided weight. It costs $0.75 per
// 1000 successful searches, and a host with no key simply reports it as
// status=unavailable in `inputs` — the merged answer still comes from whichever
// python legs survived, and the caller can see exactly that.
//
// freeserp is here as the FIRST free general-web leg that actually answers on
// this host (measured 2026-12-11: HTTP 200 in 0.31–1.03s, EN and ZH both
// non-empty, no key, its own index) — while bing returns CN-mirror noise for
// CJK, google is walled and wiki has no decided weight. It is placed
// IMMEDIATELY AFTER deepseeksearch and BEFORE wiki because:
//
//   - its results carry url/title/snippet/domain/language/published_at/score,
//     i.e. the same retrieval shape bing/google/deepseeksearch produce, so it
//     belongs in that weight class rather than behind an encyclopedia;
//   - it costs nothing, so the fallback walk reaching it early buys a real
//     source where deepseeksearch would have needed a key;
//   - wiki stays LAST because it is the narrowest (one encyclopedia entry per
//     language edition) and the slowest (5.4s measured) — it is the fallback of
//     last resort, not a first responder.
//
// The ORDER is the fallback policy (the first entry that answered ok is
// returned when the fuse cannot run), which is why it is stated here rather
// than implied by a second table.
var webSearchMergedMethods = []string{"bing", "google", "arxiv", WebSearchMethodDeepSeekSearch, WebSearchMethodFreeSerp, webSearchMethodWiki}

// webSearchIsGoLeg reports whether a method is served IN-PROCESS (net/http)
// rather than by a plugin script. It is the ONE predicate the dispatcher and
// the pre-directory-check branch both ask (Rule 14), so "which channel answers
// this method" is decided in exactly one place.
func webSearchIsGoLeg(method string) bool {
	return method == WebSearchMethodDeepSeekSearch || method == WebSearchMethodFreeSerp
}

// runWebSearchLegPayload runs ONE leg and returns its unified payload, choosing
// the channel by the leg itself: the official Search API is a Go net/http leg
// (no python3, no plugin scripts), everything else is a plugin script.
//
// Dispatch lives HERE rather than at each call site so the merged fan-out and
// the single-method path can never disagree about which channel a method uses.
func runWebSearchLegPayload(ctx context.Context, dir, method, query string, count int, lang string) string {
	// The Go legs are chosen by name HERE, in the ONE dispatcher, so the merged
	// fan-out and the single-method path cannot disagree about which leg is
	// which — nor can adding a leg silently route it to the wrong implementation
	// (the shape a bare `if webSearchIsGoLeg(method) { return deepseekLeg() }`
	// would have: every future Go leg would answer as deepseeksearch).
	switch method {
	case WebSearchMethodDeepSeekSearch:
		return runDeepSeekSearchLeg(query, count)
	case WebSearchMethodFreeSerp:
		return runFreeSerpSearchLeg(query, count)
	}
	return runWebSearchScript(ctx, filepath.Join(dir, webSearchScripts[method]), method, query, count, lang)
}

// webSearchAskMethods answer with one distilled text (question + --max-tokens,
// no --count); the tool passes only the query and lets the script's own
// max-tokens default (800) apply.
var webSearchAskMethods = map[string]bool{"deepseek": true}

// webSearchPayload mirrors the plugin scripts' unified JSON contract:
// {"status":"ok|empty|timeout|unavailable","method":...,"elapsed_ms":N,
//
//	"results":[...],"count":N}. Results are shape-agnostic because methods
//
// differ (bing/google: title/url/snippet; arxiv: +abstract_snippet/published;
// deepseek: text; merged: +source/sources/score).
type webSearchPayload struct {
	Status    string                   `json:"status"`
	Method    string                   `json:"method"`
	Query     string                   `json:"query,omitempty"`
	ElapsedMs int64                    `json:"elapsed_ms"`
	Count     int                      `json:"count"`
	Results   []map[string]interface{} `json:"results"`
	Message   string                   `json:"message,omitempty"`
	Inputs    []webSearchInput         `json:"inputs,omitempty"`

	// Truncated is true when the tool ITSELF dropped results to stay inside
	// webSearchResultCap — the flag exists so the loss is always visible.
	//
	// WHY IT IS A FIELD AND NOT A SUFFIX NOTE (the shape this replaces, measured
	// 2026-12-01): the old cap appended "\n[web_search output truncated at N
	// bytes]" AFTER the payload, which made the output invalid JSON, which made
	// payloadStatus() return unavailable — the tool reported that a search had
	// not run when it had, with 8 complete results in its own bytes. A note
	// outside the JSON cannot be read by the JSON reader, so "the data is
	// complete, the message is not" was indistinguishable from "no data".
	Truncated bool `json:"truncated,omitempty"`
	// FullCount is how many results the source returned BEFORE this cap dropped
	// any; Count is how many the payload actually carries. They differ exactly
	// when Truncated is true, and a reader that compares them can never mistake
	// a capped answer for a small one.
	FullCount int `json:"full_count,omitempty"`
	// TruncatedBytes is the size of the payload this cap refused to emit — the
	// number that makes "how much was lost" answerable at all (Rule 15: a loss
	// that is reported only as a boolean is a loss that cannot be sized).
	TruncatedBytes int `json:"truncated_bytes,omitempty"`
	// AiOverview is the Google AI Overview block when the google leg reports
	// one — a SEPARATE field, never mixed into Results (so it cannot take part
	// in merge_results.py's dedup / scoring / n_sources). json.RawMessage so the
	// payload survives capWebSearchResult byte-for-byte; the script owns its
	// shape ({"status":"present|absent","text":...,"cited_sources":[...]}).
	AiOverview json.RawMessage `json:"ai_overview,omitempty"`

	// ScriptSource/ScriptPath/ScriptMd5/FallbackNote carry WHICH google
	// human-search script actually ran — "remote" means the jump host's own
	// installed copy (script_path + md5 on that host), "local" this host's
	// copy, "local-base64-fallback" the legacy shipping when the remote
	// script was missing. Declared here so the fields survive the re-render
	// paths (capWebSearchResult, the merged envelope) instead of being
	// dropped as unknown keys on unmarshal.
	ScriptSource string `json:"script_source,omitempty"`
	ScriptPath   string `json:"script_path,omitempty"`
	ScriptMd5    string `json:"script_md5,omitempty"`
	FallbackNote string `json:"fallback_note,omitempty"`
}

// webSearchInput reports one method's outcome inside a merged payload.
type webSearchInput struct {
	Method string `json:"method"`
	Status string `json:"status"`
	Count  int    `json:"count"`
}

// WebSearch runs the web_search tool and returns a unified JSON result string.
//
// query is the search phrase or question (required). method selects one of
// WebSearchMethodHint's values; empty runs the multi-method default
// (webSearchMergedMethods, fused via merge_results.py — dedup + relevance
// sort + source attribution). github searches GitHub repositories (repos via
// the search-bot VPS; code/issues need a token/login so repos is the default).
// wiki searches Wikipedia (MediaWiki API, search-bot VPS fallback behind the
// GFW). freeserp searches FreeSerp — a free, no-registration, no-key full-text
// web index (internal/tools/websearch_freeserp.go); like deepseeksearch it is a
// Go net/http leg, so it needs no plugin scripts at all.
// count caps results (default 5, max 20); it does not apply to the ask
// methods, which return a single distilled answer.
//
// The function never fails: every failure path — missing scripts dir, unknown
// method, script crash, timeout, merge failure — returns a JSON payload with
// status=unavailable and a message, so the LLM can fall back to another
// method instead of the harness erroring.
func WebSearch(query, method string, count int) string {
	return WebSearchInLang(query, method, count, "")
}

// WebSearchInLang is WebSearch with the WIKIPEDIA EDITION override named
// explicitly. lang is the `--lang` value for the wiki method — "" or "auto"
// means "derive the edition from the query" (the script's CJK rule), while a
// concrete code ("zh", "en", "ja") pins one edition. It is consumed by NO other
// method: every other script pins its own single endpoint (bing's locale, the
// arxiv export API, api.github.com), so a language code there would be a knob
// that does nothing.
//
// It exists as a SEPARATE entry point, not as a fourth parameter of WebSearch,
// because the two callers know different things. The tool_use path (the LLM)
// does not need it — the query text already carries the language, and a
// parameter the model never has a reason to pass is a knob the prompt would
// have to invent a reason for. A human at the CLI may know better than the
// query text ("Battle of Subei 1946" is an English phrase about a Chinese
// campaign), so `gopi web search --lang` is where the override belongs.
func WebSearchInLang(query, method string, count int, lang string) string {
	start := time.Now()
	unavailable := func(msg string) string {
		return renderWebSearch(webSearchPayload{
			Status:  WebSearchStatusUnavailable,
			Method:  methodName(method),
			Query:   query,
			Results: []map[string]interface{}{},
			Message: msg,
		})
	}

	query = strings.TrimSpace(query)
	if query == "" {
		return unavailable("missing query")
	}
	// "auto" is the SAME request as "nobody named an edition": the script's own
	// default already derives it from the query, so the two collapse into "" here
	// — ONE spelling of "let the query decide", and nothing to append to argv.
	lang = strings.TrimSpace(lang)
	if lang == webSearchLangAuto {
		lang = ""
	}
	if lang != "" && method != webSearchMethodWiki {
		// Naming it rather than dropping it: a caller who pinned an edition and
		// silently got another site's results has no way to see that.
		return unavailable(fmt.Sprintf("--lang applies only to --method %s, not %q",
			webSearchMethodWiki, methodName(method)))
	}
	count = clampWebSearchCount(count)

	// A method served by a GO leg needs no plugin scripts directory — that is
	// the half of this file's contract that keeps working on a fresh clone (no
	// python3, no installed plugin). So it is dispatched BEFORE the directory
	// check, not after it: a host with no scripts at all can still search the
	// official index and read a page. The channel choice itself lives in
	// runWebSearchLegPayload (ONE dispatcher, shared with the merged fan-out).
	if webSearchIsGoLeg(method) {
		return capWebSearchResult(runWebSearchLegPayload(context.Background(), "", method, query, count, lang))
	}

	dir := webSearchScriptsDir()
	if _, err := os.Stat(dir); err != nil {
		return unavailable(fmt.Sprintf("websearch scripts dir not found: %s (%s) — install the plugin scripts there, or point %s at them",
			dir, webSearchScriptsDirSourceSentence(), config.WebSearchScriptsDirEnvName))
	}

	if method != "" {
		script, ok := webSearchScripts[method]
		if !ok {
			// The enum comes from WebSearchMethodHint (Rule 13): a leg added to
			// the dispatch must not leave this refusal naming a set the tool no
			// longer has — that drift shipped twice before the hint existed.
			return unavailable(fmt.Sprintf("unknown method %q (want %s)", method, WebSearchMethodHint))
		}
		out := runWebSearchScript(context.Background(), filepath.Join(dir, script), method, query, count, lang)
		return capWebSearchResult(out)
	}

	return capWebSearchResult(webSearchMerged(start, dir, query, count))
}

// methodName reports the effective method label for an unavailable payload
// ("" resolves to the multi-method "merged" label).
func methodName(method string) string {
	if method == "" {
		return webSearchLabelMerged
	}
	return method
}

// webSearchScriptsDir resolves the plugin scripts directory: env override
// first, else the VERSIONED tree this binary's working directory proves it is
// standing in, else <gopi data root>/plugins/websearch/scripts. The resolution —
// and the env name it reads — lives in internal/config (config.WebSearchScriptsDir,
// Rule 2: ONE reader), because the SANDBOX initializer must materialise the very
// path this function resolves for GOPI_HOME=<sandbox>; two joins with retyped
// leaves is how "dead inside a sandbox" happened.
func webSearchScriptsDir() string { return config.WebSearchScriptsDir() }

// webSearchScriptsDirSourceSentence names WHICH arm of that resolution answered
// — the fact a reader needs when the scripts look stale, because it distinguishes
// "you edited the repo tree" (repo arm) from "this gopi is installed and is
// reading the profile's copy" (profile arm) from "somebody pointed the override
// somewhere" (env arm). It re-asks the ONE resolver, so the sentence cannot
// describe an arm other than the one the caller just used.
func webSearchScriptsDirSourceSentence() string {
	_, source := config.WebSearchScriptsDirResolved()
	switch source {
	case config.WebSearchScriptsDirSourceEnv:
		return "resolved from " + config.WebSearchScriptsDirEnvName
	case config.WebSearchScriptsDirSourceRepo:
		return "the versioned tree of this checkout"
	default:
		return "the profile's copy — this gopi has no checkout beside it, so a script edited in the repository does NOT apply here"
	}
}

// clampWebSearchCount bounds count to [1, webSearchMaxCount]; non-positive
// input falls back to the default (the model may pass 0 or omit it).
func clampWebSearchCount(count int) int {
	if count <= 0 {
		return webSearchDefaultCount
	}
	if count > webSearchMaxCount {
		return webSearchMaxCount
	}
	return count
}

// webSearchKnobEnv renders the class-human Google leg's three knobs as env
// assignments for the plugin child, resolved through the ONE resolvers
// (internal/config) so flag > env > settings > default holds on every face
// (`gopi web search` returns from main() at the subcommand chain and never
// reaches the agent-path config block). Empty slice when no knob is declared
// beyond the built-in defaults the script already carries — nothing extra is
// injected then.
func webSearchKnobEnv() []string {
	var env []string
	if st := config.GoogleHumanSearch(); st.On {
		env = append(env, config.GoogleHumanSearchEnv+"="+config.EnvBoolOn)
	} else if st.Source == config.GoogleHumanSearchEnv || st.Source == config.GoogleHumanSearchSettingsKey {
		// an explicit OFF must reach the child too — otherwise a settings
		// `false` would be indistinguishable from unset to the script.
		env = append(env, config.GoogleHumanSearchEnv+"=off")
	}
	if st := config.GoogleHumanDisplay(); st.Display > 0 {
		env = append(env, config.GoogleHumanDisplayEnv+"="+strconv.Itoa(st.Display))
	}
	if st := config.GoogleHumanWaitSec(); st.Source != config.GoogleHumanWaitSecSourceDefault {
		env = append(env, config.GoogleHumanWaitSecEnv+"="+strconv.Itoa(st.Seconds))
	}
	if st := config.GoogleHumanAIOverview(); st.On {
		env = append(env, config.GoogleHumanAIOverviewEnv+"="+config.EnvBoolOn)
	} else if st.Source == config.GoogleHumanAIOverviewEnv || st.Source == config.GoogleHumanAIOverviewSettingsKey {
		env = append(env, config.GoogleHumanAIOverviewEnv+"=off")
	}
	return env
}

// runWebSearchScript runs one plugin script (all python3 — the plugin ships
// .py entrypoints) and returns its stdout JSON verbatim. Every failure (start
// error, timeout, non-zero exit, empty output, unparseable JSON) degrades to
// a status=unavailable payload — never an error and never a crash.
func runWebSearchScript(ctx context.Context, path, method, query string, count int, lang string) string {
	args := []string{query, "--count", strconv.Itoa(count)}
	if methodExtra, ok := webSearchMethodArgs[method]; ok {
		args = append(args, methodExtra...)
	}
	if webSearchAskMethods[method] {
		args = []string{query}
	}
	// The wiki method is the one whose ENDPOINT is a per-language site, so it is
	// the one that takes a --lang. An empty lang is not passed at all: the
	// script's own default (auto) is what derives the edition from the query,
	// and spelling it twice would put the rule in two places.
	if lang != "" && !webSearchAskMethods[method] {
		args = append(args, webSearchLangFlag, lang)
	}

	out, err := runPluginScript(ctx, path, args, webSearchScriptTimeout, webSearchKnobEnv()...)
	if err != nil {
		return unavailableJSON(method, fmt.Sprintf("%s: %v", method, err))
	}
	if !json.Valid([]byte(out)) {
		return unavailableJSON(method, fmt.Sprintf("%s produced unparseable output", method))
	}
	return out
}

// runPluginScript runs one plugin python3 script with the given args under a
// wall-clock timeout, returning its trimmed stdout. On failure (start error,
// timeout, non-zero exit) it returns an error — callers map it to their own
// unavailable/error payload. The script runs in its own process group so the
// timeout can kill the WHOLE group, not just the interpreter (same pattern
// as the bash tool).
func runPluginScript(ctx context.Context, path string, args []string, timeout time.Duration, extraEnv ...string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "python3", append([]string{path}, args...)...)
	cmd.SysProcAttr = childGroupSysProcAttr()
	if len(extraEnv) > 0 {
		// The knobs travel to the plugin script through the SAME env names the
		// config resolvers read (flag > env > settings > default, Rule 2): a
		// settings-only declaration must reach a CLI subcommand (`gopi web
		// search`) whose process never ran ApplyEnv.
		cmd.Env = append(os.Environ(), extraEnv...)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("script start failed: %w", err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case <-runCtx.Done():
		// Last-resort kill: the script's own timeouts should have fired first
		// and returned a status JSON; reaching here means the process hung.
		// The group id is RE-VERIFIED before delivery: it is this child's pid, and the
		// kernel may have recycled that number to an unrelated group (see killGroupGuard.go).
		_, _ = signalProcessGroup(cmd.Process.Pid, cmd.Process.Pid, syscall.SIGKILL) //stylegate:ignore signal to a process group we are already abandoning; ESRCH is the expected error
		<-done
		return "", fmt.Errorf("script timed out after %s", timeout)
	case err := <-done:
		if err != nil {
			return "", fmt.Errorf("script exited: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
	}

	return strings.TrimSpace(stdout.String()), nil
}

// WebSearchMethodHint is the method enum EVERY surface quotes — the CLI's
// refusal, the CLI usage text and this package's own doc comment. It is a
// single definition so a leg added here cannot leave a help page or a refusal
// naming an enum that no longer matches the dispatch table (Rule 13: the value
// that drifts is the one that was retyped).
const WebSearchMethodHint = "bing|google|arxiv|deepseek|" + WebSearchMethodDeepSeekSearch + "|" + WebSearchMethodFreeSerp + "|github|wiki"

// WebSearchStatusOK is the payload status that means "the source answered and
// what came back is usable". It is a constant rather than a literal because
// three surfaces compare against it (a leg's own exit gate, the merged
// survivor walk, and the fallback's success branch), and a comparison spelled
// inline is the one place a typo reads green forever (Rule 1/13).
const WebSearchStatusOK = "ok"

// WebSearchStatusUnavailable is the payload status that means "the tool could
// not run": a missing scripts directory, an unknown method, a script that
// crashed or timed out, a merge that produced nothing. It is exported because a
// CALLER — the CLI, which turns it into a non-zero exit status — must branch on
// the same spelling the payload carries, and a retyped literal is how the two
// sides drift (Rule 1b).
const WebSearchStatusUnavailable = "unavailable"

// WebSearchStatusBlocked is the payload status that means "the source was NOT
// read": an anti-bot wall (Google's /sorry challenge, a reCAPTCHA interstitial,
// an enablejs stub, HTTP 401/403/429) stopped the fetch before any result set
// existed. It is DELIBERATELY distinct from "empty" — a search that came back
// with no hits is a natural answer ("nothing matched"), while a blocked search
// says nothing at all about what exists. Collapsing the two is the silent
// false-negative this status was added to end (a model reads "empty" as "there
// is no material on the web" and stops, when the truth is "this source was
// never read").
const WebSearchStatusBlocked = "blocked"

// WebSearchStatusEmpty is the payload status that means "the source WAS read and
// had no match" — a natural answer, deliberately distinct from
// WebSearchStatusBlocked (the source was never read) and from
// WebSearchStatusUnavailable (the leg could not run at all). Named here (Rule 1)
// because more than one leg emits it and a caller branches on it.
const WebSearchStatusEmpty = "empty"

// WebSearchStatusTruncated is the payload status that means "the tool ran and
// the source answered, but OUR OWN output budget dropped results".
//
// It is a SUCCESS status with a loss attached, and it exists because the two
// facts it sits between were, until 2026-12-01, collapsed into one lie:
//
//	ok           everything the source returned is in this payload
//	truncated    the source returned MORE; Truncated/FullCount/Count say how
//	             much survived and TruncatedBytes says how big the full payload
//	             would have been
//	unavailable  the tool could not run at all (no key, 401, timeout, no scripts)
//
// The pre-fix code reported the middle case as the last one: a byte cut made the
// payload unparseable, payloadStatus() fell back to "unavailable", and the CLI
// exited 3 announcing that a search had not run — over 8 complete results. A
// caller reads "unavailable" as "retry, or use another method", so the lie cost
// a full re-search every single time. Truncation is never attributable to the
// source, and it never means "nothing".
const WebSearchStatusTruncated = "truncated"

// WebSearchStatusUnparsable is a DIAGNOSTIC status, never a payload status: it
// is what payloadStatus() answers when the bytes it was handed are not JSON.
//
// It replaces the old fallback to unavailable, which was the sentence "the tool
// did not run" spoken about a payload that PROVES the tool ran (the bytes are
// the tool's own output). The two readings have opposite remedies — an
// unparseable payload is OUR renderer's bug, a missing credential is the
// operator's key — and only one of them is worth telling the caller to retry.
//
// It is exported so both callers (the CLI's exit mapping and any future
// interpreter) branch on the same spelling instead of retyping it (Rule 1b/13).
const WebSearchStatusUnparsable = "unparsable"

// WebSearchStatusTLS is the payload status that means the TLS layer refused us
// and the FETCH ROUTE is not the cause — a verdict no retry and no re-route can
// change. It carries two sub-cases with two different levers, and the payload's
// message names which one applies:
//
//   - the PEER's certificate/cipher was rejected (curl 51/59/60/83/90/91): curl
//     connected and the server answered, refusing the name asked for
//     (`curl: (60) no alternative certificate subject name matches target host
//     name` on the recurring real-world case). The lever is the HOSTNAME.
//   - OUR OWN CA/certificate/CRL material was unusable (curl 58/64/66/77/82).
//     The server is fine; the lever is the local bundle, and another hostname
//     changes nothing.
//
// A handshake that did not COMPLETE (curl 35/80) is deliberately NOT this
// status: it proves no certificate came back, so it stays `unavailable` and
// keeps the other leg eligible.
//
// It is its OWN status because the two facts it used to be folded into are both
// wrong and both expensive. Reported as `unavailable`, it (a) opened the
// ssh->direct degradation gate over a defect no route can change, inverting the
// evidence — a certificate refusal can only happen once the TLS exchange has got
// that far — and (b) got rewritten into "the ssh jump host is unreachable, set
// SSH_HOST", sending a reader to a knob that cannot affect a certificate while
// pinning the URL as permanently unfetchable. Reported as `error` it would be indistinguishable
// from an HTTP verdict, whose remedy (the URL) is also wrong: the remedy here is
// the HOSTNAME (the parent/apex domain the certificate was issued for).
//
// It is exported so the CLI branches on the same spelling the payload carries
// (Rule 1b/14), and its VALUE is the name the fetch script emits.
const WebSearchStatusTLS = "tls"

// WebSearchStatusUnreachableTarget is the payload status that means the fetch
// TOOL RAN and could not get to the target: a resolve/connect failure (curl
// rc=6/7) or a TLS handshake that did not complete (curl rc=35/80), on either
// leg. It is the fetch face's counterpart of a transport verdict.
//
// It is its OWN status, separate from `unavailable`, because the two carry
// OPPOSITE remedies and used to be one word. `unavailable` is a statement about
// THIS machine's tooling ("no script at the resolved directory, a crash, output
// we cannot parse") — retry, fix the path, check the install. This one is a
// statement about the NETWORK and the TARGET ("curl ran and exited with a code
// that names a network-side cause") — retry later, or try another route. A
// caller told `unavailable` goes and edits a path that is already correct, and a
// scripted caller that branches on the exit code could not tell them apart.
//
// A handshake that did not COMPLETE lives here rather than in `tls`: rc 35/80
// prove no certificate came back, so they are not a certificate verdict — and
// unlike a certificate refusal, a handshake reset on one route is exactly the
// class a different route can fix, which is why this status keeps the fallback
// gate eligible.
const WebSearchStatusUnreachableTarget = "unreachable-target"

// UnreachableTargetStatus reports whether a rendered tool payload says the fetch
// ran and the TARGET could not be reached (status=unreachable-target) — a fact
// about the network, never about this machine's tooling.
func UnreachableTargetStatus(payload string) bool {
	return payloadStatus(payload) == WebSearchStatusUnreachableTarget
}

// TLSStatus reports whether a rendered tool payload says the TARGET SITE
// refused the TLS certificate check (status=tls) — a fact about the server, not
// about this machine's route or configuration.
//
// The distinction is the whole point of the status: `unavailable` tells a caller
// "the tool could not run, retry or change the machine", which is false here —
// the tool ran to completion and the site answered with a refusal. A caller told
// "unavailable" retries forever, or edits a jump-host setting; a caller told
// "tls" asks for a hostname the certificate covers (usually the apex domain).
func TLSStatus(payload string) bool {
	return payloadStatus(payload) == WebSearchStatusTLS
}

// webSearchStatusError is the payload status of a request the tool REFUSED
// (a missing URL, a non-http scheme). It is deliberately NOT the unavailable
// status: the tool ran and answered, so the CLI keeps exit status 0 for it —
// a caller retrying an unavailable tool must not retry a refused argument.
const webSearchStatusError = "error"

// UnavailableStatus reports whether a rendered tool payload carries
// status=unavailable, without the caller having to unmarshal it: the payload is
// one line of JSON produced by this package, and every caller that must react to
// failure (the CLI's exit status) needs the answer for BOTH web faces (search
// and fetch) through ONE function.
func UnavailableStatus(payload string) bool {
	return payloadStatus(payload) == WebSearchStatusUnavailable
}

// BlockedStatus reports whether a rendered tool payload says the source was
// walled off (status=blocked) rather than read-and-empty. The distinction is
// the whole point of that status: "empty" is a natural answer the caller may
// accept, "blocked" is a source that was never read, so a CLI must fail on it
// exactly as it fails on unavailable — otherwise the operator's script sees
// exit 0 over a search that never reached Google (the silent false negative
// this pair of statuses exists to prevent).
func BlockedStatus(payload string) bool {
	return payloadStatus(payload) == WebSearchStatusBlocked
}

// TruncatedStatus reports whether a rendered tool payload says WE dropped
// results to fit the output budget (status=truncated).
//
// A truncated payload is NOT a failure: the source answered, the kept results
// are complete records, and the payload names the loss. It is reported
// separately so a caller can tell "everything the index had is here" from
// "there was more" without either reading prose or re-running the search.
func TruncatedStatus(payload string) bool {
	return payloadStatus(payload) == WebSearchStatusTruncated
}

// UnparsableStatus reports whether a rendered tool payload could not be parsed
// AT ALL — the case that used to be laundered into unavailable.
//
// The distinction is the whole fix (Rule 15): "this process emitted bytes that
// are not JSON" is a defect in OUR renderer, provable from the bytes on hand,
// while "the tool could not run" is a claim about the network or the
// credential. Collapsing them told an operator to go and check a key that was
// fine, over a payload that was sitting there in full.
func UnparsableStatus(payload string) bool {
	return payloadStatus(payload) == WebSearchStatusUnparsable
}

// unavailableJSON renders a status=unavailable payload (the tool's only
// failure representation).
func unavailableJSON(method, msg string) string {
	return renderWebSearch(webSearchPayload{
		Status:  WebSearchStatusUnavailable,
		Method:  method,
		Results: []map[string]interface{}{},
		Message: msg,
	})
}

// webSearchMerged runs the multi-method default: every method in
// webSearchMergedMethods concurrently, then fuses the survivors with
// merge_results.py (dedup + relevance sort + source attribution).
//
// THE PAYLOAD ALWAYS CARRIES THE PER-METHOD OUTCOME TABLE, on all three paths
// (fused ok, fuse unavailable with a surviving leg, fuse unavailable and
// nothing survived). A payload that says only "method: merged" makes a claim
// about how many sources the answer rests on while telling the reader nothing
// about whether those sources ran — and with bing's relevance gate, google's
// /sorry wall and arxiv's zero Chinese-relevance, the default route degenerates
// to ONE source often enough that the claim was routinely false (measured: the
// 苏中战役 query returned bing filtered / google blocked / arxiv empty under a
// bare "merged" label). So:
//
//   - the label degrades to merged[<contributors> <n>/<total>] unless EVERY
//     method contributed (webSearchLabelMerged is earned, never assumed), and
//   - inputs[] is present on every path, listing each method's own status.
//
// The merge layer already computes the same table (merge_results.py emits
// inputs[]); the Go side re-derives it from the payloads it ran so the fallback
// paths say the same thing in the same shape rather than growing a second
// vocabulary.
func webSearchMerged(start time.Time, dir, query string, count int) string {
	ctx, cancel := context.WithTimeout(context.Background(), webSearchMergeTimeout)
	defer cancel()

	// webSearchMergedMethods is the merged default's leg list, and it is a
	// SINGLE definition (Rule 14) so the fused payload's `inputs` can never
	// describe a different set than the one that actually ran.
	methods := webSearchMergedMethods
	// Index-keyed slice (NOT a map): the goroutines write concurrently, and
	// Go maps are not safe for concurrent writes even to distinct keys.
	// Same pattern as executeToolBatchParallel's results slice.
	payloads := make([]string, len(methods))
	var wg sync.WaitGroup
	for i, m := range methods {
		wg.Add(1)
		go func(i int, m string) {
			defer wg.Done()
			payloads[i] = runWebSearchLegPayload(ctx, dir, m, query, count, "")
		}(i, m)
	}
	wg.Wait()

	inputs := webSearchOutcomeTable(methods, payloads)
	label := webSearchMergedLabel(inputs)

	merged, err := mergeWebSearchResults(ctx, dir, query, count, payloads, methods)
	if err == nil {
		// The fuse's own inputs[] describes the same run; the ONE thing it cannot
		// know is the degraded label, so that is all this stamps.
		return stampMergedLabel(stampElapsed(merged, start), label, inputs)
	}

	// Fallback: the fuse could not run. Return the best surviving single method
	// (methods are already in preference order), carrying the SAME outcome table
	// and the SAME label rule — the fallback is a delivery path, not a second
	// spelling of what happened.
	for i := range methods {
		if payloadStatus(payloads[i]) == webSearchStatusOK {
			return stampMergedEnvelope(payloads[i], label, inputs, query, start)
		}
	}

	return renderWebSearch(webSearchPayload{
		Status:    WebSearchStatusUnavailable,
		Method:    label,
		Query:     query,
		ElapsedMs: msSince(start),
		Results:   []map[string]interface{}{},
		Message:   fmt.Sprintf("no method returned usable results (merge: %v)", err),
		Inputs:    inputs,
	})
}

// webSearchOutcomeTable builds the per-method outcome table from the payloads
// actually run, in the methods slice's order (preference order, NOT the order
// the goroutines happened to finish in).
func webSearchOutcomeTable(methods, payloads []string) []webSearchInput {
	inputs := make([]webSearchInput, 0, len(methods))
	for i, m := range methods {
		inputs = append(inputs, webSearchInput{
			Method: m,
			Status: payloadStatus(payloads[i]),
			Count:  payloadCount(payloads[i]),
		})
	}
	return inputs
}

// webSearchMergedLabel states, in the method field itself, how many methods
// actually contributed. A reader (a model or a scripted caller) that reads only
// `method` must not be told "multi-source" by a run that had one source.
//
// The bare label is reserved for the case that earns it: EVERY method ok with
// at least one result. That is deliberately strict — the question the label
// answers is "how many sources does this answer rest on", so a leg that ran and
// found nothing legitimately is not a corroborating source.
func webSearchMergedLabel(inputs []webSearchInput) string {
	contributors := make([]string, 0, len(inputs))
	for _, in := range inputs {
		if in.Status == webSearchStatusOK && in.Count > 0 {
			contributors = append(contributors, in.Method)
		}
	}
	if len(contributors) == len(inputs) && len(inputs) > 0 {
		return webSearchLabelMerged
	}
	if len(contributors) == 0 {
		return fmt.Sprintf(webSearchLabelNoSourceFmt, len(inputs))
	}
	return fmt.Sprintf(webSearchLabelDegradedFmt,
		strings.Join(contributors, ","), len(contributors), len(inputs))
}

// stampMergedLabel rewrites the two fields the fuse cannot decide for us: the
// method label (it always says "merged") and the per-method outcome table.
//
// The table is written from the Go side's OWN measurement on EVERY path, even
// when the fuse emitted one: merge_results.py derives its inputs[] from the
// files it was handed, so the two agree — but they agree as two implementations
// of one fact, and a divergence (a fake script in a test, a future fuse change)
// would leave the payload claiming one thing and the run having done another.
// One writer per fact (Rule 14): the Go side is the only place that knows which
// methods were RUN.
func stampMergedLabel(payload, label string, inputs []webSearchInput) string {
	var env webSearchPayload
	if err := json.Unmarshal([]byte(payload), &env); err != nil {
		return payload
	}
	env.Method = label
	env.Inputs = inputs
	return renderWebSearch(env)
}

// stampMergedEnvelope renders one surviving method's results inside the
// multi-method envelope: the winner's status/results, the degraded label, and
// the shared outcome table.
func stampMergedEnvelope(payload, label string, inputs []webSearchInput, query string, start time.Time) string {
	env := webSearchPayload{
		Method:    label,
		Query:     query,
		ElapsedMs: msSince(start),
		Results:   []map[string]interface{}{},
		Inputs:    inputs,
	}
	// Decode the survivor into the envelope so its results and status survive
	// verbatim; an unparseable survivor keeps the empty-result shape (status
	// then says unavailable, which payloadStatus already reported in inputs).
	if err := json.Unmarshal([]byte(payload), &env); err != nil {
		env.Status = WebSearchStatusUnavailable
	}
	env.Method = label
	env.Query = query
	env.ElapsedMs = msSince(start)
	env.Inputs = inputs
	return renderWebSearch(env)
}

// mergeWebSearchResults writes the per-method payloads to temp files and runs
// merge_results.py over them; it returns the merged JSON (or an error when the
// script cannot run or its output is unparseable).
func mergeWebSearchResults(ctx context.Context, dir, query string, count int, payloads []string, methods []string) (string, error) {
	mergePath := filepath.Join(dir, "merge_results.py")
	if _, err := os.Stat(mergePath); err != nil {
		// The ACTIONABLE half of the message: this is the failure a sandbox with
		// an empty scripts directory produces (three real scripts, no merge), and
		// the caller's fix is the same as for a missing directory — put the
		// plugin's scripts at the resolved path, or point the knob at them.
		return "", fmt.Errorf("merge_results.py not found: %w — install the plugin scripts there, or point %s at them (%s)",
			err, config.WebSearchScriptsDirEnvName, dir)
	}

	tmp, err := scratch.MkdirTemp(scratch.RuntimeClassWebSearch, "gopi-websearch-merge-*")
	if err != nil {
		return "", fmt.Errorf("temp dir: %w", err)
	}
	defer os.RemoveAll(tmp)

	files := make([]string, 0, len(methods))
	for i, m := range methods {
		p := filepath.Join(tmp, m+".json")
		if err := os.WriteFile(p, []byte(payloads[i]), 0o600); err != nil {
			return "", fmt.Errorf("write %s: %w", p, err)
		}
		files = append(files, p)
	}

	args := append(files, "--query", query, "--max-results", strconv.Itoa(count))
	runCtx, cancel := context.WithTimeout(ctx, webSearchMergeTimeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(runCtx, "python3", append([]string{mergePath}, args...)...)
	cmd.SysProcAttr = childGroupSysProcAttr()
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("merge start: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-runCtx.Done():
		// The group id is RE-VERIFIED before delivery: it is this child's pid, and the
		// kernel may have recycled that number to an unrelated group (see killGroupGuard.go).
		_, _ = signalProcessGroup(cmd.Process.Pid, cmd.Process.Pid, syscall.SIGKILL) //stylegate:ignore signal to a process group we are already abandoning; ESRCH is the expected error
		<-done
		return "", fmt.Errorf("merge timed out")
	case err := <-done:
		if err != nil {
			return "", fmt.Errorf("merge exited: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
	}
	out := strings.TrimSpace(stdout.String())
	if !json.Valid([]byte(out)) {
		return "", fmt.Errorf("merge produced unparseable output")
	}
	return out, nil
}

// payloadStatus extracts the status field of a script JSON payload. When the
// bytes are not JSON it answers WebSearchStatusUnparsable — NEVER unavailable.
//
// Why this is a fix and not a cosmetic rename (the defect, measured 2026-12-01):
// capWebSearchResult used to cut the rendered payload at 16384 bytes, so an
// oversized search arrived here as a TRUNCATED JSON document. This function then
// returned "unavailable", the CLI exited 3, and the process announced that the
// tool had not run — over a payload whose first 16KB held 8 complete results.
// "The tool could not run" and "our own renderer emitted bytes nobody can parse"
// are different facts with different remedies (check the key/network vs. fix the
// renderer), and one of them was being reported as the other in every oversized
// search. The two are now separate states (Rule 15: never let one sentence stand
// for two facts), and capWebSearchResult no longer produces the second one at all.
func payloadStatus(payload string) string {
	var p struct {
		Status string `json:"status"`
	}
	if json.Unmarshal([]byte(payload), &p) != nil {
		return WebSearchStatusUnparsable
	}
	if p.Status == "" {
		// JSON, but not this tool's payload: still a renderer/contract defect, not
		// a failed search — an empty status would otherwise read as "not
		// unavailable, so fine" further down the chain.
		return WebSearchStatusUnparsable
	}
	return p.Status
}

// payloadCount extracts the count field of a script JSON payload.
func payloadCount(payload string) int {
	var p struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal([]byte(payload), &p) //stylegate:ignore best-effort decode of an optional field; the zero value is the documented fallback
	return p.Count
}

// renderWebSearch marshals a payload to the tool's single-line JSON output.
func renderWebSearch(p webSearchPayload) string {
	if p.Results == nil {
		p.Results = []map[string]interface{}{}
	}
	b, err := json.Marshal(p)
	if err != nil {
		// Unreachable in practice (payload holds only marshalable fields);
		// keep the contract: never crash, always JSON.
		return fmt.Sprintf(`{"status":`+WebSearchStatusUnavailable+`,"method":%q,"results":[],"count":0,"message":"render failed: %v"}`, p.Method, err)
	}
	return string(b)
}

// capWebSearchResult enforces webSearchResultCap STRUCTURALLY: it drops WHOLE
// results until the rendered payload fits, and records the loss in the payload's
// own fields.
//
// THE DEFECT THIS REPLACES (measured 2026-12-01, the acceptance command below):
//
//	$ gopi tool web search '苏中战役 七战七捷 国军 史料' --method deepseeksearch --count 8
//	{"status":"ok",…"count":8,"results":[ … 8 complete results … ]   ← 16430 bytes
//	[web_search output truncated at 16384 bytes]                     ← appended AFTER the JSON
//	$ echo $?   → 3   ("the tool did not run")
//
// The old body cut the string at 16384 bytes and appended a bracketed note. That
// has three consequences, and all three are lies in the same direction:
//
//  1. the output stops being JSON (the cut lands mid-string, mid-escape or
//     mid-UTF-8-sequence — 16382 is an invalid continuation byte in the measured
//     payload), so every reader of the payload is broken;
//  2. payloadStatus() could not parse it and answered unavailable, so the CLI
//     announced that a search had not run, over 8 results it was holding;
//  3. the note was OUTSIDE the JSON, so even a lenient reader that recovered the
//     prefix could not see that anything had been dropped.
//
// Rendered bytes are the wrong thing to cut because a JSON document has
// STRUCTURE: results are independent records, so the honest budget rule is "drop
// whole records and say how many", never "keep 16KB of syntax". What survives is
// always a parseable payload whose `count` equals len(results), whose
// `full_count` says how many the source returned, and whose `truncated` flag plus
// `message` say what was dropped and how big the full payload was.
func capWebSearchResult(out string) string {
	if len(out) <= webSearchResultCap {
		return out
	}

	var p webSearchPayload
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		// The bytes are not a payload this tool renders, so there is no structure
		// to shed. Report it as what it is — OUR renderer's defect — and never as
		// "the tool could not run": the bytes on hand prove the tool ran.
		return renderWebSearch(webSearchPayload{
			Status:  WebSearchStatusUnparsable,
			Results: []map[string]interface{}{},
			Message: fmt.Sprintf("web_search produced %d bytes that are not JSON (%v) — the payload is REFUSED rather than cut; this is a renderer defect, not a failed search",
				len(out), err),
		})
	}

	fullCount := len(p.Results)
	fullBytes := len(out)
	// A payload that already carries a reason keeps it: the truncation sentence is
	// APPENDED, so "status=blocked, and also we dropped rows" still names the wall.
	baseMessage := p.Message

	// The status the caller must read when rows were dropped: a search that RAN
	// and answered, with a loss we caused. A payload whose own status was not ok
	// (blocked, empty, an error the leg reported) keeps its status — the flag and
	// the message carry the truncation, and overwriting a named cause with
	// "truncated" would trade one incomplete sentence for another.
	truncatedStatus := p.Status
	if p.Status == WebSearchStatusOK {
		truncatedStatus = WebSearchStatusTruncated
	}

	// Drop from the TAIL (the source's own relevance order, so the most relevant
	// rows survive) until the rendered payload fits. At most fullCount+1 renders,
	// each of them a small marshal.
	for keep := fullCount; keep >= 0; keep-- {
		dropped := fullCount - keep
		candidate := p
		candidate.Count = keep
		candidate.Results = p.Results[:keep]
		candidate.Truncated = dropped > 0
		candidate.FullCount = fullCount
		candidate.TruncatedBytes = fullBytes
		if dropped > 0 {
			candidate.Status = truncatedStatus
			candidate.Message = truncationMessage(baseMessage, fullCount, keep, fullBytes)
		}
		rendered := renderWebSearch(candidate)
		if len(rendered) <= webSearchResultCap {
			return rendered
		}
	}

	// Unreachable: keep==0 renders an empty result list plus short metadata, which
	// is far below the cap. Composed explicitly anyway so no path can return an
	// oversized or invalid payload.
	return renderWebSearch(webSearchPayload{
		Status:         truncatedStatus,
		Method:         p.Method,
		Query:          p.Query,
		ElapsedMs:      p.ElapsedMs,
		Count:          0,
		Results:        []map[string]interface{}{},
		Truncated:      true,
		FullCount:      fullCount,
		TruncatedBytes: fullBytes,
		Message:        truncationMessage(baseMessage, fullCount, 0, fullBytes),
		Inputs:         p.Inputs,
	})
}

// truncationMessage states the loss in ONE sentence a caller can act on: how many
// results the source returned, how many survived, and how big the payload was.
// A boolean flag alone would say "something was dropped" without saying whether
// the caller lost one row or ninety (Rule 15).
func truncationMessage(base string, fullCount, kept, fullBytes int) string {
	msg := fmt.Sprintf("kept %d of %d result(s): the full payload was %d bytes, over the %d-byte output budget, "+
		"so the tool dropped %d WHOLE result(s) — narrow the query or lower --count to see the rest",
		kept, fullCount, fullBytes, webSearchResultCap, fullCount-kept)
	if base != "" {
		return base + " — " + msg
	}
	return msg
}

// msSince reports elapsed milliseconds since start (mirrors the scripts'
// elapsed_ms field).
func msSince(start time.Time) int64 {
	return time.Since(start).Milliseconds()
}

// stampElapsed rewrites a payload's elapsed_ms with the WHOLE call's wall clock.
//
// The per-leg and merge scripts each measure only their OWN step: a leg's
// elapsed_ms covers that leg, and merge_results.py's covers the fuse alone
// (its `start` is inside merge()). Neither is the number a caller reading
// elapsed_ms expects — the duration of the call — so the merged/fallback
// returns restamp it here, from the ONE start the caller handed down.
//
// A payload that cannot be parsed or does not carry the field is RETURNED
// UNCHANGED rather than replaced: this is a reporting fix, and a tool that
// never fails (see WebSearch's contract) must not start failing to decorate a
// number.
func stampElapsed(payload string, start time.Time) string {
	var p map[string]interface{}
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return payload
	}
	if _, ok := p["elapsed_ms"]; !ok {
		return payload
	}
	p["elapsed_ms"] = msSince(start)
	b, err := json.Marshal(p)
	if err != nil {
		return payload
	}
	return string(b)
}

// ---------------------------------------------------------------------------
// web_fetch — the fetch side of the search/fetch split (Search ≠ Read).
// web_search returns snippets; web_fetch reads ONE URL's cleaned full text.
// ---------------------------------------------------------------------------

// webFetchPayload mirrors web_fetch.py's unified JSON contract:
// {"status":"ok|error|timeout|unavailable","url":"...","chars":N,
//
//	"truncated":bool,"content":"...","elapsed_ms":N,"message":"..."}
type webFetchPayload struct {
	Status    string `json:"status"`
	URL       string `json:"url"`
	Chars     int    `json:"chars"`
	Truncated bool   `json:"truncated"`
	Content   string `json:"content"`
	ElapsedMs int64  `json:"elapsed_ms"`
	Message   string `json:"message,omitempty"`
}

// WebFetch fetches a single http(s) URL and returns its cleaned full text as
// a unified JSON result string. The page is fetched on the search-bot VPS
// jump host (GFW'd local host cannot reach many overseas sites), boilerplate
// HTML is stripped, and the text is tail-truncated to maxChars (default 8000)
// so the payload stays slim. The script owns status semantics: ok (content
// returned, possibly truncated), error (bad scheme / HTTP >= 400 / binary
// body), timeout (remote curl --max-time), unavailable (jump-host/connection
// failure). The function never fails — every failure path returns a JSON
// payload with an explanatory message, so the LLM can fall back instead of
// the harness erroring.
// webFetchOfficialLegResult is ONE ask of the official /v1/tools/fetch fallback:
// either a ready-to-return payload, or the refusal's own status and reason. It
// is a struct rather than two calls so the endpoint is paid for ONCE — asking
// again just to build the error message would charge the operator twice for one
// refusal (and the second ask could answer differently from the first).
type webFetchOfficialLegResult struct {
	payload string // non-empty: return it as the tool's result
	status  string // failed: the leg's own status, never a blanket "empty"
	message string // failed: the leg's own reason, verbatim
}

// webFetchOfficialLeg asks POST /v1/tools/fetch and builds the SAME payload
// web_fetch.py builds — same truncation contract (TAIL cut at maxChars, the
// script's own TRUNCATION_MARKER), same fields. A caller therefore cannot tell
// which source answered from the payload's shape, which is the point of a
// fallback: the contract is the tool's, not the source's.
func webFetchOfficialLeg(url string, maxChars int, start time.Time) webFetchOfficialLegResult {
	r := runDeepSeekFetchLeg(url)
	if r.Status != WebSearchStatusOK {
		return webFetchOfficialLegResult{status: r.Status, message: r.Message}
	}
	truncated := len(r.Content) > maxChars
	content := r.Content
	if truncated {
		content = content[:maxChars] + webFetchTruncationMarker
	}
	return webFetchOfficialLegResult{payload: capWebFetchResult(renderWebFetch(webFetchPayload{
		Status:    WebSearchStatusOK,
		URL:       url,
		Chars:     len(content),
		Truncated: truncated,
		Content:   content,
		ElapsedMs: msSince(start),
	}))}
}

func WebFetch(url string, maxChars int) string {
	start := time.Now()
	fail := func(status, msg string) string {
		return renderWebFetch(webFetchPayload{
			Status:    status,
			URL:       url,
			ElapsedMs: msSince(start),
			Message:   msg,
		})
	}

	url = strings.TrimSpace(url)
	if url == "" {
		return fail(webSearchStatusError, "missing url")
	}
	if !isHTTPURL(url) {
		return fail(webSearchStatusError, "only http/https URLs are supported")
	}
	maxChars = clampWebFetchMaxChars(maxChars)

	dir := webSearchScriptsDir()
	script := filepath.Join(dir, "web_fetch.py")
	if _, err := os.Stat(script); err != nil {
		// The plugin script is absent (a fresh clone, a sandbox with no plugin):
		// the official /v1/tools/fetch is the FALLBACK source and is asked
		// directly. Its own failure is reported, naming BOTH facts — the script
		// that is missing and why the fallback could not answer.
		res := webFetchOfficialLeg(url, maxChars, start)
		if res.payload != "" {
			return res.payload
		}
		return fail(res.status, fmt.Sprintf(
			"web_fetch.py not found: %s (%s) — install the plugin scripts there, or point %s at them; "+
				"AND the official /v1/tools/fetch fallback could not read it: %s",
			script, webSearchScriptsDirSourceSentence(), config.WebSearchScriptsDirEnvName, res.message))
	}

	ctx, cancel := context.WithTimeout(context.Background(), webSearchScriptTimeout)
	defer cancel()
	out, err := runPluginScript(ctx, script,
		[]string{url, "--max-chars", strconv.Itoa(maxChars)}, webSearchScriptTimeout)
	if err != nil {
		return fail(WebSearchStatusUnavailable, err.Error())
	}
	if !json.Valid([]byte(out)) {
		return fail(WebSearchStatusUnavailable, "web_fetch.py produced unparseable output")
	}
	return capWebFetchResult(out)
}

// isHTTPURL reports whether s is an absolute http/https URL with a host
// (the web_fetch security gate — mirrors web_fetch.py's local validation).
func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// clampWebFetchMaxChars bounds maxChars to [1, webFetchMaxChars]; non-positive
// input falls back to the default (the model may pass 0 or omit it). The
// script applies its own floor (MIN_MAX_CHARS=200) on the low end.
func clampWebFetchMaxChars(maxChars int) int {
	if maxChars <= 0 {
		return webFetchDefaultMaxChars
	}
	if maxChars > webFetchMaxChars {
		return webFetchMaxChars
	}
	return maxChars
}

// renderWebFetch marshals a fetch payload to the tool's single-line JSON
// output (same never-crash, always-JSON contract as renderWebSearch).
func renderWebFetch(p webFetchPayload) string {
	b, err := json.Marshal(p)
	if err != nil {
		return fmt.Sprintf(`{"status":`+webSearchStatusError+`,"url":%q,"chars":0,"truncated":false,"content":"","message":"render failed: %v"}`, p.URL, err)
	}
	return string(b)
}

// capWebFetchResult truncates the tool result at webFetchResultCap with a
// note (same spirit as capWebSearchResult). The script's own max-chars cap
// bounds content, so this only fires on pathological escaping.
func capWebFetchResult(out string) string {
	if len(out) <= webFetchResultCap {
		return out
	}
	cut := out[:webFetchResultCap]
	if i := strings.LastIndexByte(cut, '\n'); i > len(cut)-200 {
		cut = cut[:i]
	}
	return cut + fmt.Sprintf("\n[web_fetch output truncated at %d bytes]", webFetchResultCap)
}
