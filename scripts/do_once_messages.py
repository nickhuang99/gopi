#!/usr/bin/env python3
"""Read-only ONCE-per-invocation call to DigitalOcean Serverless Inference /v1/messages.

What this is: the "难问一次" advisor surface from the 2026-12-25 DO-inference
briefing — ONE Anthropic-compatible POST to inference.do-ai.run/v1/messages.
It is NOT wired into gopi's chat/provider path (nothing in internal/ or cmd/
calls it); the operator runs it by hand.

What it is NOT:
  * no retry loop, no streaming, no tool loop — exactly ONE HTTP request per
    invocation is the whole budget (the September measurement died at 12
    iterations on a 429 from the DO serverless limiter);
  * no write anywhere — it reads a key and prints the response;
  * no dependency on gopi's settings.json (that file points at DeepSeek).

Key source (first non-empty wins, Rule 2 one reader per value):
  1. --key
  2. $DO_MODEL_ACCESS_KEY
  3. the "api_key" field of --settings (default ~/.gopi/.do_settings.json,
     the historical DO settings file)
A missing key is a loud refusal (exit 2), never a request without auth.

Usage:
    python3 scripts/do_once_messages.py --prompt "Explain the CAP theorem."
    DO_MODEL_ACCESS_KEY=... python3 scripts/do_once_messages.py --prompt hi
    python3 scripts/do_once_messages.py --settings ~/.gopi/.do_settings.json \
        --model deepseek-v4-flash-0731 --max-tokens 64 --prompt hi
"""
import argparse
import json
import os
import sys
import time
import urllib.error
import urllib.request

DEFAULT_BASE_URL = "https://inference.do-ai.run"
DEFAULT_MESSAGES_PATH = "/v1/messages"
DEFAULT_MODEL = "deepseek-v4-flash-0731"
DEFAULT_MAX_TOKENS = 64
DEFAULT_TIMEOUT_SEC = 60
DEFAULT_SETTINGS = "~/.gopi/.do_settings.json"
KEY_ENV = "DO_MODEL_ACCESS_KEY"
ANTHROPIC_VERSION = "2023-06-01"

# Exit codes: 0 = HTTP 200, 1 = HTTP error / network failure, 2 = usage (no key).
EXIT_OK = 0
EXIT_HTTP = 1
EXIT_USAGE = 2


class MissingKey(RuntimeError):
    """No key from flag, env, or settings — nothing was sent."""


def key_from_settings(path: str) -> str:
    """Read the api_key field of a JSON settings file; absent file -> empty."""
    full = os.path.expanduser(path)
    if not os.path.exists(full):
        return ""
    with open(full, encoding="utf-8") as f:
        doc = json.load(f)
    value = doc.get("api_key", "")
    return value if isinstance(value, str) else ""


def resolve_key(flag_key: str, settings_path: str) -> str:
    for candidate in (flag_key, os.environ.get(KEY_ENV, ""), key_from_settings(settings_path)):
        if candidate and candidate.strip():
            return candidate.strip()
    raise MissingKey(
        "no API key: pass --key, set %s, or put api_key in %s "
        "(DO Model Access Key, created under Cloud console INFERENCE -> Manage -> "
        "Model Access Keys)" % (KEY_ENV, settings_path)
    )


def build_request(base_url: str, path: str, key: str, model: str, prompt: str, max_tokens: int):
    url = base_url.rstrip("/") + path
    body = {
        "model": model,
        "max_tokens": max_tokens,
        "messages": [{"role": "user", "content": prompt}],
    }
    req = urllib.request.Request(
        url,
        data=json.dumps(body).encode("utf-8"),
        method="POST",
        headers={
            "Content-Type": "application/json",
            "Authorization": "Bearer " + key,
            "anthropic-version": ANTHROPIC_VERSION,
        },
    )
    return req, body


def post_once(req, timeout: int):
    """Return (status, raw_body, elapsed_sec). Network errors propagate."""
    t0 = time.monotonic()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read().decode("utf-8", "replace"), time.monotonic() - t0
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace"), time.monotonic() - t0


def text_of(doc: dict) -> str:
    parts = [b.get("text", "") for b in doc.get("content", []) if b.get("type") == "text"]
    return "".join(parts)


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(
        description="One read-only POST to DigitalOcean Serverless Inference /v1/messages (no retry, no loop)"
    )
    ap.add_argument("--prompt", required=True, help="user prompt (one message)")
    ap.add_argument("--key", default="", help="DO Model Access Key (overrides env/settings)")
    ap.add_argument("--settings", default=DEFAULT_SETTINGS,
                    help="JSON file whose api_key is used when --key and $%s are unset" % KEY_ENV)
    ap.add_argument("--model", default=DEFAULT_MODEL, help="model id (default %s)" % DEFAULT_MODEL)
    ap.add_argument("--base-url", default=DEFAULT_BASE_URL, help="base URL (default %s)" % DEFAULT_BASE_URL)
    ap.add_argument("--max-tokens", type=int, default=DEFAULT_MAX_TOKENS, help="max_tokens (default %d)" % DEFAULT_MAX_TOKENS)
    ap.add_argument("--timeout", type=int, default=DEFAULT_TIMEOUT_SEC, help="socket timeout in seconds")
    ap.add_argument("--json", action="store_true", help="print the raw JSON response body")
    args = ap.parse_args(argv)

    try:
        key = resolve_key(args.key, args.settings)
    except MissingKey as e:
        print("refused: %s" % e, file=sys.stderr)
        return EXIT_USAGE

    req, _ = build_request(args.base_url, DEFAULT_MESSAGES_PATH, key, args.model, args.prompt, args.max_tokens)
    try:
        status, raw, elapsed = post_once(req, args.timeout)
    except (urllib.error.URLError, TimeoutError, OSError) as e:
        print("network error after %.2fs: %s" % (time.monotonic(), e), file=sys.stderr)
        return EXIT_HTTP

    print("POST %s%s model=%s max_tokens=%d"
          % (args.base_url.rstrip("/"), DEFAULT_MESSAGES_PATH, args.model, args.max_tokens))
    print("http=%d elapsed=%.2fs" % (status, elapsed))
    if status != 200:
        print("error body: %s" % raw.strip()[:800], file=sys.stderr)
        return EXIT_HTTP

    try:
        doc = json.loads(raw)
    except json.JSONDecodeError:
        print("response was not JSON: %s" % raw.strip()[:400], file=sys.stderr)
        return EXIT_HTTP

    if args.json:
        print(raw)
    else:
        usage = doc.get("usage", {})
        print("model=%s" % doc.get("model", ""))
        print("usage=%s" % json.dumps(usage, ensure_ascii=False, sort_keys=True))
        print("text: %s" % text_of(doc))
    return EXIT_OK


if __name__ == "__main__":
    sys.exit(main())
