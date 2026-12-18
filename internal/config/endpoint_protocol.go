package config

// endpoint_protocol.go — the MODEL ENDPOINT PROTOCOL knob's NAME, in exactly one
// place (Rules 1b/13/14).
//
// WHY THIS EXISTS. gopi speaks the Anthropic Messages protocol
// (internal/deepseek claudeMessagesURL: {base}/anthropic/messages or
// {base}/anthropic/v1/messages). A local server such as Ollama exposes BOTH an
// OpenAI surface (/v1/chat/completions) and a native Anthropic one
// (/v1/messages), and a user who pastes the OpenAI base URL
// (http://127.0.0.1:11434/v1) into settings.json gets the path
// http://127.0.0.1:11434/v1/anthropic/messages → 404 page not found — with no
// hint about what to change. This knob lets the operator DECLARE the protocol
// explicitly; when it is left unset (the default, "auto") the deepseek client
// probes the sibling candidate paths after a 404 and, if the endpoint turns out
// to be an OpenAI-only one, bridges it through internal/proxy in-process.
//
// The NAMES live here because the catalog row (internal/config/settings.go),
// the flag parser (internal/config/flags.go), ApplyEnv (internal/config/env.go)
// and the resolver in internal/deepseek (which imports internal/config, never
// the other way round) must all mean the SAME three strings.
//
// CHANNELS, highest first — the same three the rest of internal/config uses:
//
//	rank 1  CLI flag  --endpoint-protocol auto|anthropic|openai
//	rank 2  env       GOPI_ENDPOINT_PROTOCOL
//	rank 3  settings  "endpoint_protocol"
//	rank 4  unset → "auto"
//
// The flag is published into the env by the flag parser (ApplyEnv, flag layer),
// so ONE reader downstream — config.EndpointProtocol() — sees all three.
//
// Rule 15 discipline: a value the resolver does not understand is REPORTED on
// stderr and the NEXT channel decides — never silently read as unset.

import (
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	// EndpointProtocolSettingsKey is the settings.json key
	// ("endpoint_protocol": "auto" | "anthropic" | "openai").
	EndpointProtocolSettingsKey = "endpoint_protocol"
	// EndpointProtocolEnv is the env channel (GOPI_ENDPOINT_PROTOCOL) — and
	// the ONE representation the CLI flag is published into (ApplyEnv), so a
	// single reader sees all three channels (Rule 2).
	EndpointProtocolEnv = "GOPI_ENDPOINT_PROTOCOL"
	// EndpointProtocolFlagName is the CLI spelling WITHOUT dashes
	// ("endpoint-protocol"); the parser composes --endpoint-protocol NAME.
	EndpointProtocolFlagName = "endpoint-protocol"
)

// The knob's accepted values. "auto" is the default: derive the path the
// historical way, then on a 404 probe the sibling candidate paths.
const (
	// EndpointProtocolAuto — infer, and fall back/probe on 404 (default).
	EndpointProtocolAuto = "auto"
	// EndpointProtocolAnthropic — the endpoint speaks the Anthropic Messages
	// protocol at the historical derived path; no probing, no OpenAI bridge.
	EndpointProtocolAnthropic = "anthropic"
	// EndpointProtocolOpenAI — the endpoint speaks the OpenAI Chat Completions
	// protocol; the client bridges Anthropic↔OpenAI in-process (internal/proxy).
	EndpointProtocolOpenAI = "openai"
)

// endpointProtocolWarnOut is where the refusal diagnostic goes; a variable so a
// test can capture the sentence without capturing the process's stderr.
var endpointProtocolWarnOut io.Writer = os.Stderr

// endpointProtocolRefusalFmt is the ONE refusal sentence. It names the channel,
// the value, the accepted vocabulary and what happens next, so a typo is never
// silently read as "unset".
const endpointProtocolRefusalFmt = "[gopi] config: %s=%q is not one of %s/%s/%s — " +
	"the next channel decides (the default is %s)\n"

// warnEndpointProtocolRefusal writes the refusal diagnostic to
// endpointProtocolWarnOut. It is the ONE site that emits the sentence, so the
// reason its write failure is not reported lives here once.
func warnEndpointProtocolRefusal(channel, raw string) {
	//stylegate:ignore the refusal diagnostic IS this channel's report: a failed write to the diagnostic sink (stderr or a test's captured buffer) has no other surface to be reported on
	_, _ = fmt.Fprintf(endpointProtocolWarnOut, endpointProtocolRefusalFmt,
		channel, raw, EndpointProtocolAuto, EndpointProtocolAnthropic,
		EndpointProtocolOpenAI, EndpointProtocolAuto)
}

// normalizeEndpointProtocol maps a raw value to one of the three accepted
// spellings, or "" when it is not one of them ("" also for empty input).
func normalizeEndpointProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case EndpointProtocolAuto:
		return EndpointProtocolAuto
	case EndpointProtocolAnthropic:
		return EndpointProtocolAnthropic
	case EndpointProtocolOpenAI:
		return EndpointProtocolOpenAI
	default:
		return ""
	}
}

// EndpointProtocol resolves the model endpoint protocol knob through the ONE
// precedence order (Rule 2): env (which the flag is published into by ApplyEnv
// / the flag parser) > settings.json key > "auto".
//
// An unusable env value is reported (once per call, naming the env channel) and
// the settings key is consulted; an unusable settings value is reported too and
// "auto" is returned. The function reads the process env and the settings file
// directly (no cache) so a long-lived process observes an edited settings file,
// and so a unit test can drive it through the SAME reader an operator's run
// uses (by pointing GOPI_SETTINGS at a temp document).
func EndpointProtocol() string {
	if raw := strings.TrimSpace(os.Getenv(EndpointProtocolEnv)); raw != "" {
		if v := normalizeEndpointProtocol(raw); v != "" {
			return v
		}
		warnEndpointProtocolRefusal(EndpointProtocolEnv, raw)
	}
	path := ResolveSettingsPath()
	if cfg, err := FromSettingsFile(path); err == nil && cfg != nil {
		raw := strings.TrimSpace(cfg.EndpointProtocol)
		if raw != "" {
			if v := normalizeEndpointProtocol(raw); v != "" {
				return v
			}
			warnEndpointProtocolRefusal(EndpointProtocolSettingsKey, raw)
		}
	}
	return EndpointProtocolAuto
}
