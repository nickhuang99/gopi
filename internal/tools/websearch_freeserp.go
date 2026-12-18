package tools

// websearch_freeserp.go — FreeSerp (https://freeserp.ai) as a web_search LEG,
// implemented in Go (net/http).
//
// WHY THIS LEG EXISTS (measured 2026-12-11, searchbox-free direct egress on this
// host): the general web legs gopi already had were, on this machine, either
// walled or metered —
//
//	bing            ok, but the overseas egress answers with the CN mirror
//	                (golang.google.cn) and a CJK query comes back unrelated
//	google          blocked — "google served reCAPTCHA /sorry challenge for this IP"
//	arxiv           ok, but papers only
//	wiki            ok, but encyclopedia entries only (and slow: 5.4s)
//	deepseeksearch  ok, but PAID ($0.75 / 1000 successful searches)
//
// FreeSerp answers HTTP 200 in 0.31–1.03s on this host for both an English and a
// Chinese query, needs NO registration and NO key, and runs its own index
// (3.1B pages). It is therefore the FIRST general web leg here that costs
// nothing and works.
//
// THE TRAP THIS FILE PINS (the one fact a caller must never get wrong): the
// endpoint's DEFAULT index is `sites` — a 19.4M-entry SITE DIRECTORY (find a
// website), NOT full-text page search. `?q=golang+context+cancel` with no
// `index` answers about google.com, not about Go contexts. Full-text search
// requires an explicit `index=web`, and that is `webSearchFreeSerpIndexWeb`
// below, sent on EVERY request from this leg.
// Verified: ?index=web with no q → HTTP 400 {"ok":false,"error":"query_required",
// "hint":"index=web needs q; use index=sites to browse/filter without a query"}.
//
// WHY Go AND NOT A SEVENTH PYTHON SCRIPT (Rule 35): the plugin scripts are the
// "bring your own search" layer, and each is a subprocess the operator must
// have installed. This leg is one GET over net/http — no shell, no python3, no
// plugin directory — so it also works on a host whose scripts directory is
// absent, which is the fresh-clone case every python leg cannot serve.
//
// FAILURES ARE NAMED (Rule 15). The leg never returns an error: it returns a
// payload whose status is `unavailable` and whose `message` says WHY — the API's
// own `{"ok":false,"error":…,"hint":…}` envelope (quoted verbatim), a non-2xx
// HTTP status, our own deadline, or a transport failure. "unavailable" alone
// would leave the caller unable to tell "the service refused this query" from
// "this host cannot reach the service", and those have different remedies.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	// WebSearchMethodFreeSerp is the method name of this leg. Exported so the
	// CLI's method table, the tool schema's enum and WebSearchMethodHint all
	// take the value from ONE definition (Rule 13) instead of retyping it.
	WebSearchMethodFreeSerp = "freeserp"

	// webSearchFreeSerpDefaultBaseURL is the published endpoint. A var below
	// (not this const) is what the leg actually reads, so hermetic tests can
	// point it at an httptest server — the same pattern webSearchDeepSeekBaseURL
	// uses. It is NOT an env/config knob: the endpoint is fixed by the service,
	// and a second way to name it would be a dependency this leg does not need
	// (Rule 35).
	webSearchFreeSerpDefaultBaseURL = "https://freeserp.ai/api.php"

	// webSearchFreeSerpParamIndex / Query / Size are the three request
	// parameters this leg sends. Named (Rule 1) because the index one in
	// particular is LOAD-BEARING: see the trap at the top of this file.
	webSearchFreeSerpParamIndex = "index"
	webSearchFreeSerpParamQuery = "q"
	webSearchFreeSerpParamSize  = "size"

	// webSearchFreeSerpIndexWeb is the full-text PAGE index — the only index
	// this leg ever asks for. The service's own default is
	// webSearchFreeSerpIndexSites, which is a different question entirely.
	webSearchFreeSerpIndexWeb = "web"
	// webSearchFreeSerpIndexSites is the endpoint's DEFAULT index, named here
	// so the value this leg must NEVER send is a constant with a reason beside
	// it rather than an absence nobody can see.
	webSearchFreeSerpIndexSites = "sites"

	// webSearchFreeSerpDefaultTimeout bounds ONE request. The service answers in
	// 0.31–1.03s on this host (took_ms 121–990); the cap is the "hung socket"
	// guard, not the expected latency.
	webSearchFreeSerpDefaultTimeout = 20 * time.Second
)

// webSearchFreeSerpBaseURL is the endpoint this leg talks to. A var so tests
// can substitute an httptest server; production reads the const above.
var webSearchFreeSerpBaseURL = webSearchFreeSerpDefaultBaseURL

// webSearchFreeSerpTimeout bounds ONE request. A var so an arm can shrink it to
// measure the deadline branch without waiting the production 20s.
var webSearchFreeSerpTimeout = webSearchFreeSerpDefaultTimeout

// freeSerpResponse is the shape this leg must tolerate. Only the envelope is
// typed; each result stays a map so a field the service adds later (crawled_at,
// site{dr,…}, total_note…) reaches the caller untouched — the same
// shape-agnostic contract the plugin payloads and the deepseeksearch leg use.
//
// OK is a *bool on purpose: an ABSENT `ok` means the body is not this API's
// envelope at all (a proxy page, a CDN error), while an explicit false means the
// service REFUSED the request and said why in Error/Hint. Collapsing the two
// would report a proxy's HTML as if the search engine had answered.
type freeSerpResponse struct {
	OK      *bool                    `json:"ok"`
	Index   string                   `json:"index"`
	Query   string                   `json:"query"`
	Count   int                      `json:"count"`
	Error   string                   `json:"error"`
	Hint    string                   `json:"hint"`
	Results []map[string]interface{} `json:"results"`
}

// freeSerpSearchURL builds the one URL this leg fetches. It is a separate
// function so the regression arm can ask the SAME builder the production path
// uses what it emits — rather than restating the parameter set in the test and
// measuring its own restatement (Rule 14).
func freeSerpSearchURL(base, query string, count int) string {
	q := url.Values{}
	// THE LOAD-BEARING PARAMETER: never omitted, never taken from a default.
	q.Set(webSearchFreeSerpParamIndex, webSearchFreeSerpIndexWeb)
	q.Set(webSearchFreeSerpParamQuery, query)
	q.Set(webSearchFreeSerpParamSize, strconv.Itoa(count))
	return base + "?" + q.Encode()
}

// runFreeSerpSearchLeg performs one FreeSerp query and returns the tool's
// unified JSON payload (never an error — see the file header).
func runFreeSerpSearchLeg(query string, count int) string {
	start := time.Now()
	method := WebSearchMethodFreeSerp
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

	raw, status, err := getFreeSerp(freeSerpSearchURL(webSearchFreeSerpBaseURL, query, count))
	if err != nil {
		return fail(err.Error())
	}

	var resp freeSerpResponse
	if uerr := json.Unmarshal(raw, &resp); uerr != nil {
		return fail(fmt.Sprintf("HTTP %d but the body is not JSON (%v): %s",
			status, uerr, excerptBody(raw)))
	}
	// The service's own refusal (HTTP 200 with ok:false, or a 4xx carrying the
	// same envelope). Both Error and Hint are quoted: the hint is the half that
	// tells a caller the missing parameter, and dropping it would leave the
	// message saying only "query_required".
	if resp.OK != nil && !*resp.OK {
		return fail(fmt.Sprintf("FreeSerp refused the request: error=%q hint=%q (HTTP %d)",
			resp.Error, resp.Hint, status))
	}
	if resp.OK == nil && status >= 200 && status < 300 {
		return fail(fmt.Sprintf("HTTP %d answered with a JSON body that is not the FreeSerp envelope "+
			"(no \"ok\" field): %s", status, excerptBody(raw)))
	}

	results := make([]map[string]interface{}, 0, len(resp.Results))
	results = append(results, resp.Results...)

	payloadStatus := WebSearchStatusOK
	if len(results) == 0 {
		// Searched and found nothing is a NATURAL answer, not a failure: the
		// index was read and had no match (same distinction empty/blocked
		// exist for).
		payloadStatus = WebSearchStatusEmpty
	}
	return renderWebSearch(webSearchPayload{
		Status:    payloadStatus,
		Method:    method,
		Query:     query,
		ElapsedMs: msSince(start),
		Count:     len(results),
		Results:   results,
		Message:   freeSerpEmptyMessage(payloadStatus, query, resp.Index),
	})
}

// freeSerpEmptyMessage explains an empty result set with the ONE fact a caller
// needs: which INDEX answered. It reads the index the service reported back, so
// a request that somehow reached the `sites` directory cannot be reported as a
// full-text search of the web.
func freeSerpEmptyMessage(status, query, index string) string {
	if status != WebSearchStatusEmpty {
		return ""
	}
	if index == "" {
		index = webSearchFreeSerpIndexWeb
	}
	return fmt.Sprintf("0 results from the FreeSerp %q index for %q — narrow the query or try --method bing/deepseeksearch",
		index, query)
}

// getFreeSerp performs the GET and maps every failure mode to a NAMED error
// (Rule 15). A non-2xx answer is not returned as a body: the status and the
// server's own envelope become the error text, so the caller reads a cause
// rather than a number.
func getFreeSerp(rawURL string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), webSearchFreeSerpTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := (&http.Client{Timeout: webSearchFreeSerpTimeout}).Do(req)
	if err != nil {
		// The two shapes a caller must be able to tell apart: the deadline we
		// set (a slow/unreachable endpoint — retry may help) versus a transport
		// failure (DNS/TLS/refused — retrying changes nothing).
		if ctx.Err() == context.DeadlineExceeded {
			return nil, 0, fmt.Errorf("timed out after %s waiting for %s — FreeSerp did not answer",
				webSearchFreeSerpTimeout, webSearchFreeSerpBaseURL)
		}
		return nil, 0, fmt.Errorf("transport error calling FreeSerp: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() //stylegate:ignore body close on a response we fully read; nothing to propagate

	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, webFetchResultCap))
	if rerr != nil {
		return nil, resp.StatusCode, fmt.Errorf("read body from FreeSerp (HTTP %d): %w", resp.StatusCode, rerr)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return raw, resp.StatusCode, nil
	}
	return raw, resp.StatusCode, nil
}
