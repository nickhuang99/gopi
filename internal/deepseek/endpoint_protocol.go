package deepseek

// endpoint_protocol.go — protocol / URL intelligence for the model endpoint.
//
// WHY THIS EXISTS. gopi speaks the Anthropic Messages protocol:
// claudeMessagesURL() posts to {base}/anthropic/messages (or
// {base}/anthropic/v1/messages when the base already ends in "/anthropic", or
// {base}{messages_path} when settings.json declares that override). A user who
// points base_url at an OpenAI-protocol endpoint — measured 2026-12-18 with a
// local Ollama server: base_url=http://127.0.0.1:11434/v1 — gets
// http://127.0.0.1:11434/v1/anthropic/messages → 404 page not found, with an
// error that says nothing about what to change.
//
// WHAT THIS FILE ADDS, in order of preference:
//
//  1. An explicit declaration: settings key "endpoint_protocol" (env
//     GOPI_ENDPOINT_PROTOCOL, flag --endpoint-protocol) = anthropic | openai |
//     auto (default). Read through the ONE resolver config.EndpointProtocol.
//     "anthropic" pins the historical derived path (no probing, no bridge);
//     "openai" bridges every request through the local Anthropic↔OpenAI
//     translator immediately (internal/proxy, same code as `gopi tool proxy`).
//  2. In "auto" (the default): a POST that answers 404 from the derived path
//     triggers ONE unauthenticated probe of the sibling candidate URLs
//     (candidateMessagesURLs). A candidate that answers with a non-404 status
//     — anything that is not "no such route" — is adopted for the rest of the
//     client's life. If none does, the {base}/chat/completions surface is
//     probed: a non-404 answer there means the endpoint speaks OpenAI, and the
//     client's transport is wrapped with the in-process Anthropic→OpenAI
//     bridge (internal/proxy) instead of returning an error at all.
//  3. If nothing answers anywhere, the error carries an actionable hint naming
//     the fixes: "messages_path": "/v1/messages", "endpoint_protocol": "openai"
//     (or --endpoint-protocol openai), and `gopi tool proxy --upstream openai`.
//
// When the endpoint answers BOTH protocols the Anthropic path wins: it is the
// native wire gopi was built for, and the derived URL is tried first anyway.
//
// The probe is a POST with a minimal JSON body, because a missing route is a
// 404 while an existing route answers 400/401/405/422 — a GET would answer 405
// on every POST-only route and tell the two cases apart only by accident of the
// server.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/configreport"
	"github.com/nickhuang99/gopi/internal/proxy"
)

// protocolAutoLogTag prefixes the log lines this file emits when it adopts a
// candidate URL or the OpenAI bridge. One tag, one place (Rule 13).
const protocolAutoLogTag = "[GOPI][endpoint-protocol]"

// endpointProbeTimeout bounds ONE probe request. A probe is a side channel on
// the failure path; it must never hang the run.
const endpointProbeTimeout = 5 * time.Second

// protocolState is the client's per-instance protocol knowledge: the adopted
// URL / bridge, the OpenAI-surface probe result, and the once-only guard for
// the probe pass. Zero value = nothing known yet (the default).
type protocolState struct {
	mu sync.Mutex
	// adoptedURL, when non-empty, replaces claudeMessagesURL() for every
	// subsequent request (a candidate that answered non-404 to a probe).
	adoptedURL string
	// bridged records that the OpenAI bridge is installed on this client's
	// HTTP transport (either declared via endpoint_protocol=openai or
	// detected by the 404 probe).
	bridged bool
	// probed records that the 404 probe pass already ran (once per client,
	// whatever its outcome) so a second request on the same broken endpoint
	// does not pay for a second probe.
	probed bool
}

// resolvedMessagesURL returns the URL the client should post to now.
func (c *Client) resolvedMessagesURL() string {
	c.protocol.mu.Lock()
	adopted := c.protocol.adoptedURL
	c.protocol.mu.Unlock()
	if adopted != "" {
		return adopted
	}
	return c.claudeMessagesURL()
}

// endpointProtocolOf resolves the protocol declaration: a client's explicit
// Protocol field first (tests / direct construction), otherwise the process
// level knob through its ONE resolver (config.EndpointProtocol).
func (c *Client) endpointProtocolOf() string {
	if p := normalizeEndpointProtocol(c.Protocol); p != "" {
		return p
	}
	return config.EndpointProtocol()
}

// normalizeEndpointProtocol is the same vocabulary the config package accepts,
// switching on the exported constants (never re-typed strings — Rule 13).
func normalizeEndpointProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case config.EndpointProtocolAuto:
		return config.EndpointProtocolAuto
	case config.EndpointProtocolAnthropic:
		return config.EndpointProtocolAnthropic
	case config.EndpointProtocolOpenAI:
		return config.EndpointProtocolOpenAI
	default:
		return ""
	}
}

// candidateMessagesURLs returns the Anthropic Messages endpoints to try, in
// order, for a client whose derived URL was claudeMessagesURL(). The derived
// URL itself is ALWAYS first (the historical behaviour). The rest are siblings
// derived from the same host:
//
//	{base}/v1/messages                 the standard Anthropic wire path — what a
//	                                   local server such as Ollama exposes when
//	                                   base_url includes the OpenAI "/v1" suffix
//	{base}/anthropic/v1/messages       DeepSeek/GLM "/anthropic" convention
//	{origin}/v1/messages               host root + the standard path (for a
//	                                   base that included a protocol prefix)
//	{origin}/anthropic/messages        host root + the legacy DeepSeek path
//
// For base_url=http://127.0.0.1:11434/v1 this yields, after the derived
// http://127.0.0.1:11434/v1/anthropic/messages:
// http://127.0.0.1:11434/v1/messages (base + "/messages" — the real Anthropic
// surface on that server), http://127.0.0.1:11434/v1/v1/messages, and
// http://127.0.0.1:11434/v1/anthropic/v1/messages (the origin forms duplicate
// the earlier entries and are dropped).
//
// Duplicates are dropped and the first element is always the derived URL.
// Endpoints whose base includes a query or fragment are left alone (only the
// derived URL is returned) — path guessing on such a URL is not meaningful.
func (c *Client) candidateMessagesURLs() []string {
	derived := c.claudeMessagesURL()
	out := []string{derived}
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		return out
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return out
	}
	origin := u.Scheme + "://" + u.Host
	add := func(s string) {
		for _, seen := range out {
			if seen == s {
				return
			}
		}
		out = append(out, s)
	}
	// Siblings on the configured base first (closest to what the user wrote).
	// A base that already carries the OpenAI "/v1" prefix means the Anthropic
	// surface on the same server is {base}/messages (http://127.0.0.1:11434/v1
	// → http://127.0.0.1:11434/v1/messages).
	if strings.HasSuffix(base, "/v1") {
		add(base + "/messages")
	}
	add(base + "/v1/messages")
	if !strings.HasSuffix(base, claudeAPIPath) {
		add(base + "/anthropic/v1/messages")
	}
	// Then the host root: a base that carried a protocol prefix (/v1, /api/...).
	add(origin + "/v1/messages")
	add(origin + claudeMessagesPath)
	return out
}

// openAIBaseURL derives the OpenAI Chat Completions base to hand to the
// in-process bridge (internal/proxy.UpstreamConfig.BaseURL):
//
//	base_url ends in /v1        → that base itself (…/v1 + /chat/completions)
//	base_url ends in /anthropic → the /anthropic suffix is dropped
//	otherwise                   → {base}/v1  (an OpenAI surface lives under /v1)
//
// The bridge appends "/chat/completions" itself.
func openAIBaseURL(base string) string {
	b := strings.TrimRight(base, "/")
	b = strings.TrimSuffix(b, claudeAPIPath)
	if strings.HasSuffix(b, "/v1") {
		return b
	}
	if b == "" {
		return "/v1"
	}
	return b + "/v1"
}

// routeStatusIsMissing reports whether an HTTP status (and its response body)
// means "this route does not exist on the server". 404 is the canonical one;
// 405 (Method Not Allowed on a route that only accepts another method) and 501
// (Not Implemented) are the two other shapes a path-guessing miss takes.
// Anything else — 200, 400, 401, 403, 422 — means the route IS there and the
// request reached a handler.
//
// MEASURED EXCEPTION (2026-12-18, local Ollama): a route that EXISTS answers
// HTTP 404 with a body naming a missing MODEL — `{"type":"error","error":
// {"type":"not_found_error","message":"model 'devstral-small-2:24b' not
// found"}}` — so a bare status test would call a live Anthropic route "missing"
// and skip it. When the body names a not-found model (or OpenAI's "model not
// found" message) the route is THERE; it is the model that is absent.
func routeStatusIsMissing(status int, body []byte) bool {
	if status != http.StatusNotFound && status != http.StatusMethodNotAllowed && status != http.StatusNotImplemented {
		return false
	}
	lb := strings.ToLower(string(body))
	if strings.Contains(lb, "not_found_error") && strings.Contains(lb, "model") {
		return false
	}
	if strings.Contains(lb, "model") && strings.Contains(lb, "not found") {
		return false
	}
	return true
}

// probeEndpointURL sends ONE POST with a minimal JSON body (carrying the
// client's credential when set) and returns the HTTP status and the bounded
// response body. The model name is the caller's — some servers answer 404 with
// "model '…' not found" on an EXISTING route, which looks like a missing route
// by status alone; the body tells the two apart (routeStatusIsMissing).
func (c *Client) probeEndpointURL(ctx context.Context, target, model string) (int, []byte) {
	pctx, cancel := context.WithTimeout(ctx, endpointProbeTimeout)
	defer cancel()
	if model == "" {
		model = "probe"
	}
	body, err := json.Marshal(map[string]any{
		"model":      model,
		"max_tokens": 1,
		"messages":   []map[string]any{{"role": "user", "content": "ping"}},
	})
	if err != nil {
		return 0, nil
	}
	req, err := http.NewRequestWithContext(pctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(claudeVersionHeader, claudeAPIVersion)
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	hc := c.rawHTTPClient()
	resp, err := hc.Do(req)
	if err != nil {
		return 0, nil
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, non200BodyProbeMax)) //stylegate:ignore bounded read of an error/diagnostic body; a short read is acceptable (one probe cap: non200BodyProbeMax)
	return resp.StatusCode, rb
}

// rawHTTPClient returns the client's underlying HTTP client WITHOUT the
// protocol bridge (a probe must never be routed through the bridge it is
// deciding whether to install).
func (c *Client) rawHTTPClient() *http.Client {
	if c.HTTPClient == nil {
		return http.DefaultClient
	}
	if br, ok := c.HTTPClient.Transport.(*openAIBridgeRoundTripper); ok {
		clone := *c.HTTPClient
		clone.Transport = br.base
		return &clone
	}
	return c.HTTPClient
}

// installOpenAIBridge wraps this client's HTTP transport so every Anthropic
// Messages request is translated to the OpenAI Chat Completions protocol and
// forwarded upstream by internal/proxy (the same translator `gopi tool proxy`
// runs), entirely IN-PROCESS — no listening port, no extra process. Idempotent.
func (c *Client) installOpenAIBridge() {
	c.protocol.mu.Lock()
	if c.protocol.bridged {
		c.protocol.mu.Unlock()
		return
	}
	c.protocol.bridged = true
	c.protocol.mu.Unlock()

	upstream := proxy.UpstreamConfig{
		BaseURL: openAIBaseURL(c.BaseURL),
		// Model stays empty: the proxy uses the request's own model field, which
		// is the model gopi was configured with (main or vision).
		Model: "",
		Key:   c.APIKey,
	}
	srv := proxy.NewServer(upstream, false, nil)
	handler := srv.Handler()

	if c.HTTPClient == nil {
		c.HTTPClient = &http.Client{}
	}
	base := c.HTTPClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	c.HTTPClient.Transport = &openAIBridgeRoundTripper{base: base, handler: handler}
}

// openAIBridgeRoundTripper is an http.RoundTripper that serves every request
// through an in-process http.Handler (the proxy's Anthropic→OpenAI server)
// instead of the network. The response is buffered: the proxy's streaming
// writer emits the full SSE body, which the client's SSE parser then consumes
// exactly as it would a network stream.
type openAIBridgeRoundTripper struct {
	base    http.RoundTripper
	handler http.Handler
}

// RoundTrip implements http.RoundTripper.
func (rt *openAIBridgeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	// Non-message requests (file upload/delete) are not translated by the
	// proxy; hand them to the underlying transport.
	if !strings.Contains(req.URL.Path, "/messages") {
		return rt.base.RoundTrip(req)
	}
	bridgeReq := req.Clone(req.Context())
	bridgeReq.URL.Path = "/v1/messages"
	bridgeReq.RequestURI = ""
	bridgeReq.Host = ""
	if bridgeReq.Body == nil {
		bridgeReq.Body = http.NoBody
	}
	cw := &bridgeResponseWriter{header: make(http.Header)}
	rt.handler.ServeHTTP(cw, bridgeReq)
	status := cw.status
	if status == 0 {
		status = http.StatusOK
	}
	body := cw.buf.Bytes()
	return &http.Response{
		StatusCode:    status,
		Status:        fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        cw.header,
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}, nil
}

// bridgeResponseWriter is the minimal http.ResponseWriter the in-process
// handler writes to: it records the status, headers and body in memory and
// implements http.Flusher (the proxy's SSE path requires it).
type bridgeResponseWriter struct {
	header http.Header
	status int
	buf    bytes.Buffer
}

func (w *bridgeResponseWriter) Header() http.Header { return w.header }

func (w *bridgeResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.buf.Write(p)
}

func (w *bridgeResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

// Flush implements http.Flusher (the body is buffered; nothing to flush).
func (w *bridgeResponseWriter) Flush() {}

// probeOn404 handles the 404 the derived Anthropic URL produced. It runs ONCE
// per client. Outcomes:
//
//   - an Anthropic candidate answered non-404 → adopted as this client's URL;
//     returns (adopted=true, "") so the caller retries once;
//   - no Anthropic candidate answered, but {base}/chat/completions answered
//     non-404 → the OpenAI bridge is installed and (bridged=true) the caller
//     retries once through it;
//   - nothing answered → returns (false, false) — the caller emits the
//     actionable hint (messagesNotFoundHint).
func (c *Client) probeOn404(ctx context.Context, derived, model string) (adopted, bridged bool) {
	c.protocol.mu.Lock()
	if c.protocol.probed {
		c.protocol.mu.Unlock()
		return false, false
	}
	c.protocol.probed = true
	c.protocol.mu.Unlock()

	// 1. Anthropic candidates (the derived URL itself is skipped — it already 404'd).
	for _, cand := range c.candidateMessagesURLs() {
		if cand == derived {
			continue
		}
		st, rb := c.probeEndpointURL(ctx, cand, model)
		if st == 0 || routeStatusIsMissing(st, rb) {
			continue
		}
		c.protocol.mu.Lock()
		c.protocol.adoptedURL = cand
		c.protocol.mu.Unlock()
		why := fmt.Sprintf("answered HTTP %d", st)
		if st == http.StatusNotFound {
			why = "answered HTTP 404 naming a missing model — the route exists"
		}
		log.Printf("%s derived URL %s answered 404; candidate %s %s — using it for this endpoint (set \"%s\":\"/v1/messages\" or \"%s\" in settings.json to skip the probe)",
			protocolAutoLogTag, derived, cand, why, configreport.SettingsKeyMessagesPath, config.EndpointProtocolSettingsKey)
		return true, false
	}

	// 2. No Anthropic route anywhere. Does the endpoint speak OpenAI instead?
	chatURL := strings.TrimRight(openAIBaseURL(c.BaseURL), "/") + "/chat/completions"
	st, rb := c.probeEndpointURL(ctx, chatURL, model)
	if st != 0 && !routeStatusIsMissing(st, rb) {
		c.installOpenAIBridge()
		log.Printf("%s endpoint %s answered neither Anthropic candidate; %s answered HTTP %d — the endpoint speaks OpenAI Chat Completions, bridging in-process (internal/proxy) for this client",
			protocolAutoLogTag, derived, chatURL, st)
		return false, true
	}
	return false, false
}

// recoverFromNotFound is the 404-recovery hook the send paths call when their
// request answered HTTP 404. It returns true when a candidate URL or the OpenAI
// bridge was installed and the caller should retry once. Explicit protocol
// declarations are never second-guessed: "anthropic" means no probing, and
// "openai" already installed the bridge before sending.
func (c *Client) recoverFromNotFound(ctx context.Context, status int, model string) bool {
	if status != http.StatusNotFound {
		return false
	}
	if c.endpointProtocolOf() != config.EndpointProtocolAuto {
		return false
	}
	c.protocol.mu.Lock()
	already := c.protocol.probed
	c.protocol.mu.Unlock()
	if already {
		return false
	}
	adopted, bridged := c.probeOn404(ctx, c.claudeMessagesURL(), model)
	return adopted || bridged
}

// endpointHintFmt is the ONE actionable 404 hint. Named so the tests and the
// call sites read the same sentence (Rule 13).
//
// %s (1) = the URL that answered 404
// %s (2) = base_url
// %s (3) = the settings key for the path override
// %s (4) = the settings key for the explicit protocol declaration
// %s (5) = the CLI flag for the explicit protocol declaration
// %s (6) = the env var for the explicit protocol declaration
// %s (7) = the OpenAI base URL the proxy hint should name
const endpointHintFmt = "deepseek: endpoint %s answered HTTP 404 — no Anthropic Messages route there (base_url=%s). Fix (pick one): " +
	"(1) if the server serves Anthropic at the standard path: add \"%s\": \"/v1/messages\" to settings.json; " +
	"(2) if the server is OpenAI-only (e.g. Ollama http://127.0.0.1:11434/v1): set \"%s\": \"openai\" in settings.json " +
	"(or run with --%s openai / %s=openai) to bridge through the built-in Anthropic-to-OpenAI translator, " +
	"or run `gopi tool proxy --upstream openai --openai-base-url %s --openai-model <model> --openai-key <key>` and point base_url at the proxy; " +
	"(3) split the base: set base_url to the server root (e.g. http://127.0.0.1:11434) WITH \"%s\": \"/v1/messages\""

// messagesNotFoundHint builds the actionable hint for an Anthropic URL that
// answered 404 and whose probes found nothing.
func (c *Client) messagesNotFoundHint(derived string) string {
	return fmt.Sprintf(endpointHintFmt,
		derived,
		c.BaseURL,
		configreport.SettingsKeyMessagesPath,
		config.EndpointProtocolSettingsKey,
		config.EndpointProtocolFlagName,
		config.EndpointProtocolEnv,
		openAIBaseURL(c.BaseURL),
		configreport.SettingsKeyMessagesPath)
}

// notFoundError wraps a failed request's error with the actionable endpoint
// hint. Called only when the failure status was HTTP 404.
//
// Two 404 shapes get NO route hint, because neither is a missing Anthropic
// route:
//
//   - the in-process OpenAI bridge is installed and the UPSTREAM answered 404
//     (e.g. Ollama's {"error":{"message":"model '…' not found"}});
//   - the 404 body itself names a missing MODEL on a route that exists
//     (routeStatusIsMissing(404, body) == false — measured against local
//     Ollama's /v1/messages).
func (c *Client) notFoundError(err error, body []byte) error {
	c.protocol.mu.Lock()
	bridged := c.protocol.bridged
	c.protocol.mu.Unlock()
	if bridged || !routeStatusIsMissing(http.StatusNotFound, body) {
		return err
	}
	return fmt.Errorf("%w\n%s", err, c.messagesNotFoundHint(c.resolvedMessagesURL()))
}

// maybeInstallDeclaredBridge installs the in-process OpenAI bridge when the
// operator DECLARED endpoint_protocol=openai (settings/env/flag). "auto" and
// "anthropic" leave the transport alone.
func (c *Client) maybeInstallDeclaredBridge() {
	if c.endpointProtocolOf() == config.EndpointProtocolOpenAI {
		c.installOpenAIBridge()
	}
}
