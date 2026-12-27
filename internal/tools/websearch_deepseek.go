package tools

// websearch_deepseek.go — the DeepSeek OFFICIAL Search API as a web_search LEG,
// implemented in Go (net/http), and the official /v1/tools/fetch as a web_fetch
// FALLBACK source.
//
// WHY THIS IS A DIFFERENT LEG FROM `--method deepseek` (the distinction the
// briefing makes non-negotiable, measured 2026-11-30):
//
//	`deepseek`          → deepseek_ask.py → POST /v1/chat/completions
//	                      (model/messages/max_tokens only, thinking disabled):
//	                      the model ANSWERS. status=ok, count=1, and every
//	                      result carries ZERO url — it is generation, not
//	                      retrieval, and merge_results.py counts it in
//	                      GENERATIVE_METHODS so it never inflates n_sources.
//	`deepseeksearch`    → THIS FILE → POST /v1/tools/search: an INDEX is
//	                      searched and every result carries url, title,
//	                      summary, site_name, date, authority (0-4) and
//	                      rerank_score (0-3, >=1.5 = high quality). It is a
//	                      real retrieval leg and is counted as one.
//
// Collapsing the two would be a silent semantic change: a caller who asked for
// `deepseek` (an answer) would start receiving retrieval hits, and a caller
// reading `sources` would see a generated sentence counted as corroboration.
// So the method name is NEW, and the old one is untouched.
//
// WHY Go AND NOT A SEVENTH PYTHON SCRIPT (Rule 35): the plugin's scripts are
// the "bring your own search" layer and every one of them is a subprocess the
// operator must install. This leg has no such requirement — one JSON POST over
// net/http, no shell, no python3, no plugin directory. It therefore ALSO works
// on a host whose plugin scripts directory is absent, which is the migration
// problem the operator named (a fresh clone cannot run any python leg).
//
// FAILURES ARE NAMED (Rule 15). Every path returns a payload instead of an
// error, and status=unavailable always carries WHY in `message`: no key, HTTP
// 401 (key rejected), 402 (balance), 429 (rate limited), a timeout, a transport
// failure, or an unparseable body. "unavailable" alone would leave the caller
// unable to tell a missing credential from a busy server — and those have
// different remedies.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/deepseek"
)

const (
	// WebSearchMethodDeepSeekSearch is the method name of the official Search
	// API leg. Exported so the CLI's method table and the tool schema's enum
	// take the value from ONE definition (Rule 13) instead of retyping it.
	WebSearchMethodDeepSeekSearch = "deepseeksearch"

	// webSearchDeepSeekDefaultBaseURL is the published API root. The tools
	// endpoints are NOT under the /anthropic prefix the chat client uses, so
	// this is resolved independently of deepseek.ResolveClaudeBaseURL.
	webSearchDeepSeekDefaultBaseURL = "https://api.deepseek.com"

	// webSearchDeepSeekOfficialHost is the host family of the official DeepSeek
	// API: the one a settings.json api_key may be sent to when the tools API
	// knob is unset (resolveToolsAPIKey).
	webSearchDeepSeekOfficialHost = "deepseek.com"

	// webSearchDeepSeekSearchPath / FetchPath are the two official tool
	// endpoints: search an index, and read one URL as Markdown.
	webSearchDeepSeekSearchPath = "/v1/tools/search"
	webSearchDeepSeekFetchPath  = "/v1/tools/fetch"

	// webSearchDeepSeekKeyHint names the credential channel of the tools
	// endpoints. There is deliberately NO LLM-ladder env name here
	// (ANTHROPIC_AUTH_TOKEN / DEEPSEEK_API_KEY): those belong to a DIFFERENT
	// service (on searchbox, a Tencent relay key), and sending either to
	// api.deepseek.com is the 401 this leg exists to avoid.
	webSearchDeepSeekKeyHint = "set it with --deepseek-tools-api-key, " + config.DeepSeekToolsAPIKeyEnv + ", or settings.json " + config.DeepSeekToolsAPIKeySettingsKey
)

// webSearchDeepSeekBaseURL is the API root this leg talks to. A var (not a
// const) so hermetic tests can point it at an httptest server — the same
// pattern webSearchScriptTimeout uses. It is NOT an env/config knob: adding a
// second way to name the endpoint would be a dependency this leg does not need
// (Rule 35).
var webSearchDeepSeekBaseURL = webSearchDeepSeekDefaultBaseURL

// webSearchDeepSeekTimeout bounds ONE request (search or fetch). The official
// endpoints answer in well under a second for search and a few seconds for a
// fetch; the cap is the "hung socket" guard, not the expected latency. A var so
// tests can shrink it.
var webSearchDeepSeekTimeout = 45 * time.Second

// webSearchDeepSeekBodyExcerpt caps the API's error body echoed into a message,
// so a proxy's HTML error page cannot flood the context window.
const webSearchDeepSeekBodyExcerpt = 300

// deepSeekSearchRequest is the documented request body of /v1/tools/search.
// need_content is FALSE on purpose: `summary` already carries the matched
// passage, and `content` is the whole cleaned page — which is what web_fetch is
// for (Search ≠ Read), and which would multiply the payload for no gain.
type deepSeekSearchRequest struct {
	Query       string `json:"query"`
	Count       int    `json:"count"`
	NeedContent bool   `json:"need_content"`
}

// deepSeekSearchResponse is the shape we must tolerate. Only the envelope is
// typed: every result is kept as a map so a field the API adds tomorrow
// (authority, date, rerank_score, site_name, content…) reaches the caller
// untouched — the same shape-agnostic contract the plugin payloads use.
type deepSeekSearchResponse struct {
	Results []map[string]interface{} `json:"results"`
}

// runDeepSeekSearchLeg performs one official Search API call and returns the
// tool's unified JSON payload (never an error — see the file header).
func runDeepSeekSearchLeg(query string, count int) string {
	start := time.Now()
	method := WebSearchMethodDeepSeekSearch
	fail := func(msg string) string {
		return renderWebSearch(webSearchPayload{
			Status:    WebSearchStatusUnavailable,
			Method:    method,
			Query:     query,
			ElapsedMs: msSince(start),
			Results:   []map[string]interface{}{},
			Message:   msg,
		})
	}

	key, err := resolveToolsAPIKey()
	if err != nil {
		return fail(fmt.Sprintf("no DeepSeek API key for the tools endpoint: %v — %s", err, webSearchDeepSeekKeyHint))
	}

	body, err := json.Marshal(deepSeekSearchRequest{Query: query, Count: count})
	if err != nil {
		return fail(fmt.Sprintf("encode request: %v", err))
	}

	raw, status, err := postDeepSeekTools(webSearchDeepSeekSearchPath, key, body)
	if err != nil {
		return fail(err.Error())
	}

	var resp deepSeekSearchResponse
	if uerr := json.Unmarshal(raw, &resp); uerr != nil {
		return fail(fmt.Sprintf("HTTP %d but the body is not JSON (%v): %s",
			status, uerr, excerptBody(raw)))
	}

	results := make([]map[string]interface{}, 0, len(resp.Results))
	for _, r := range resp.Results {
		results = append(results, r)
	}
	payloadStatus := "ok"
	if len(results) == 0 {
		// A searched-and-found-nothing is a NATURAL answer, not a failure
		// (the same distinction WebSearchStatusBlocked exists for): the index
		// was read and had no match.
		payloadStatus = WebSearchStatusEmpty
	}
	return renderWebSearch(webSearchPayload{
		Status:    payloadStatus,
		Method:    method,
		Query:     query,
		ElapsedMs: msSince(start),
		Count:     len(results),
		Results:   results,
		Message:   emptySearchMessage(payloadStatus, query),
	})
}

// emptySearchMessage explains an empty result set with the ONE fact a caller
// needs: which index answered. The official API has no per-language edition to
// mis-route (unlike wiki), so the message names the endpoint instead of a site.
func emptySearchMessage(status, query string) string {
	if status != WebSearchStatusEmpty {
		return ""
	}
	return fmt.Sprintf("0 results from the DeepSeek official search index for %q — "+
		"narrow the query or try --method bing/wiki", query)
}

// deepSeekFetchResult is what the fetch leg hands back to web_fetch.
type deepSeekFetchResult struct {
	Content string
	Status  string
	Message string
}

// runDeepSeekFetchLeg reads ONE URL through the official /v1/tools/fetch and
// returns its Markdown. ok=false means "this source could not answer", with the
// reason in Message — the caller decides whether that is fatal (it is the
// FALLBACK source, so its failure is reported as part of the primary failure).
func runDeepSeekFetchLeg(url string) deepSeekFetchResult {
	key, err := resolveToolsAPIKey()
	if err != nil {
		return deepSeekFetchResult{Status: WebSearchStatusUnavailable,
			Message: fmt.Sprintf("no DeepSeek API key for the tools endpoint: %v — %s", err, webSearchDeepSeekKeyHint)}
	}
	body, err := json.Marshal(map[string]string{"url": url})
	if err != nil {
		return deepSeekFetchResult{Status: webSearchStatusError, Message: fmt.Sprintf("encode request: %v", err)}
	}
	raw, status, err := postDeepSeekTools(webSearchDeepSeekFetchPath, key, body)
	if err != nil {
		return deepSeekFetchResult{Status: WebSearchStatusUnavailable, Message: err.Error()}
	}
	var resp struct {
		Content string `json:"content"`
	}
	if uerr := json.Unmarshal(raw, &resp); uerr != nil {
		return deepSeekFetchResult{Status: WebSearchStatusUnavailable,
			Message: fmt.Sprintf("HTTP %d but the body is not JSON (%v): %s", status, uerr, excerptBody(raw))}
	}
	if strings.TrimSpace(resp.Content) == "" {
		return deepSeekFetchResult{Status: webSearchStatusError,
			Message: fmt.Sprintf("HTTP %d with an EMPTY content body — the page produced no text", status)}
	}
	return deepSeekFetchResult{Content: resp.Content, Status: "ok"}
}

// resolveToolsAPIKey returns the credential for the DeepSeek OFFICIAL tools
// endpoints (/v1/tools/search and /v1/tools/fetch).
//
// It reads the tools API's OWN knob — config.DeepSeekToolsAPIKey (three
// channels: --deepseek-tools-api-key flag > GOPI_DEEPSEEK_TOOLS_API_KEY env >
// settings.json "deepseek_tools_api_key") — and NEVER the LLM client's
// credential ladder (ANTHROPIC_AUTH_TOKEN / DEEPSEEK_API_KEY). Those env vars
// belong to the LLM endpoint's service (on searchbox, a Tencent relay), and
// sending that key to api.deepseek.com is the 401 this leg exists to avoid:
// one service's credential must never be a fallback for another service.
//
// FALLBACK (the one the knob is allowed): when the knob is unset, the settings
// document's `api_key` is used ONLY when that document's `base_url` is empty
// (the client's default is the official https://api.deepseek.com) or names a
// DeepSeek official host. When `base_url` names a relay / third-party host,
// `api_key` is THAT host's credential and the fallback is REFUSED with a named
// error (Rule 15) — the operator must set the tools API knob instead.
//
// The settings path comes from deepseek.SettingsPath — the ONE reader (Rule 14)
// shared with the client — and the placeholder predicate is config's own, so a
// documented example is refused here exactly as the client refuses it (Rule 15
// named failure, no placeholder ever sent to the socket).
func resolveToolsAPIKey() (string, error) {
	if key, src := config.DeepSeekToolsAPIKey(); key != "" {
		if placeholder, marker := config.CredentialValueIsPlaceholder(key); placeholder {
			return "", fmt.Errorf("%s holds a PLACEHOLDER (%s), "+
				"not a credential — refusing to send it to the tools API", src, marker)
		}
		return key, nil
	}
	cfg, err := deepseek.LoadConfig(deepseek.SettingsPath())
	if err != nil {
		return "", fmt.Errorf("read settings: %w", err)
	}
	if cfg == nil || cfg.APIKey == "" {
		return "", fmt.Errorf("no tools API key: set %s (or settings.json %q in a settings document whose base_url is a DeepSeek official host)",
			config.DeepSeekToolsAPIKeyEnv, config.DeepSeekToolsAPIKeySettingsKey)
	}
	if official, host := deepSeekOfficialBaseURL(cfg.BaseURL); !official {
		return "", fmt.Errorf("settings.json api_key is REFUSED for the tools API: base_url=%q names %q, "+
			"a non-DeepSeek host whose api_key belongs to that endpoint — set the tools API's own credential instead "+
			"(%s or settings.json %q)", cfg.BaseURL, host, config.DeepSeekToolsAPIKeyEnv, config.DeepSeekToolsAPIKeySettingsKey)
	}
	if placeholder, marker := config.CredentialValueIsPlaceholder(cfg.APIKey); placeholder {
		return "", fmt.Errorf("settings.json api_key holds a PLACEHOLDER (%s), "+
			"not a credential — refusing to send it to the tools API", marker)
	}
	return cfg.APIKey, nil
}

// deepSeekOfficialBaseURL reports whether an LLM base_url is one whose
// settings.json api_key may be sent to the official DeepSeek tools API:
// empty (the client's default is https://api.deepseek.com) or a host under
// deepseek.com. It returns the host for the refusal sentence.
func deepSeekOfficialBaseURL(baseURL string) (official bool, host string) {
	trimmed := strings.TrimSpace(baseURL)
	if trimmed == "" {
		return true, ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Hostname() == "" {
		return false, trimmed
	}
	host = strings.ToLower(u.Hostname())
	return host == webSearchDeepSeekOfficialHost || strings.HasSuffix(host, "."+webSearchDeepSeekOfficialHost), host
}

// postDeepSeekTools performs the POST and maps every failure mode to a NAMED
// error (Rule 15). A non-2xx answer is not returned as a body: the status and
// the server's own message become the error text.
func postDeepSeekTools(path, key string, body []byte) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), webSearchDeepSeekTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		webSearchDeepSeekBaseURL+path, strings.NewReader(string(body)))
	if err != nil {
		return nil, 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	resp, err := (&http.Client{Timeout: webSearchDeepSeekTimeout}).Do(req)
	if err != nil {
		// The two shapes a caller must be able to tell apart: the deadline we
		// set (a slow/unreachable API — retry may help) versus a transport
		// failure (DNS/TLS/refused — retrying changes nothing).
		if ctx.Err() == context.DeadlineExceeded {
			return nil, 0, fmt.Errorf("timed out after %s waiting for %s — the official tools endpoint did not answer",
				webSearchDeepSeekTimeout, path)
		}
		return nil, 0, fmt.Errorf("transport error calling %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }() //stylegate:ignore body close on a response we fully read; nothing to propagate

	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, webFetchResultCap))
	if rerr != nil {
		return nil, resp.StatusCode, fmt.Errorf("read body from %s (HTTP %d): %w", path, resp.StatusCode, rerr)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return raw, resp.StatusCode, nil
	}
	return nil, resp.StatusCode, fmt.Errorf("HTTP %d from %s: %s",
		resp.StatusCode, path, deepSeekStatusReason(resp.StatusCode, raw))
}

// deepSeekStatusReason turns the API's own error envelope into the named cause,
// and names the remedy for the three statuses an operator actually hits.
// The server's message is quoted after the classification, never instead of it.
func deepSeekStatusReason(status int, raw []byte) string {
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	detail := excerptBody(raw)
	if json.Unmarshal(raw, &envelope) == nil && envelope.Error.Message != "" {
		detail = envelope.Error.Message
	}
	switch status {
	case http.StatusUnauthorized:
		return "the API key was REJECTED (401) — check --deepseek-tools-api-key / " + config.DeepSeekToolsAPIKeyEnv + " / settings.json " + config.DeepSeekToolsAPIKeySettingsKey + "; server said: " + detail
	case http.StatusPaymentRequired:
		return "the account balance is insufficient (402) — top up, or use another method; server said: " + detail
	case http.StatusForbidden:
		return "the key is not permitted to call this endpoint (403); server said: " + detail
	case http.StatusTooManyRequests:
		return "rate limited (429) — the API refused this call; retry later or lower --count; server said: " + detail
	default:
		return detail
	}
}

// excerptBody bounds a body echoed into a message (an error page, not a result).
func excerptBody(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if len(s) <= webSearchDeepSeekBodyExcerpt {
		return s
	}
	return s[:webSearchDeepSeekBodyExcerpt] + "…"
}
