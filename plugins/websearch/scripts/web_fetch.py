#!/usr/bin/env python3
"""web_fetch.py — PUBLIC PLACEHOLDER for the web_fetch plugin script.

WHAT THIS FILE IS
  This is the PUBLIC-SIDE placeholder of the private `web_fetch.py`
  implementation. The real script rides a personal SSH jump host and is not
  published here. This placeholder keeps the SAME CLI contract and the SAME
  stdout JSON shape, and when no local implementation is present it prints an
  explicit, actionable JSON payload (status=unavailable) instead of pretending
  to fetch anything.

HOW TO PROVIDE YOUR OWN IMPLEMENTATION (choose ONE)
  1. Point gopi at a directory that holds your own `web_fetch.py` using the
     EXISTING knob (no new config):
         export GOPI_WEBSEARCH_SCRIPTS_DIR=/path/to/your/scripts
         (or --websearch-scripts-dir, or settings.json websearch_scripts_dir)
     gopi then runs `<that dir>/web_fetch.py` directly.
  2. Or drop your implementation at `plugins/websearch/local/web_fetch.py`
     beside this directory. `plugins/websearch/local/` is git-ignored, so it
     never gets committed; this placeholder resolves it automatically and
     forwards the call to it (same argv, same stdout).

  If neither exists, this placeholder prints:
      {"status":"unavailable","url":"...","chars":0,"truncated":false,
       "content":"","elapsed_ms":N,"message":"web_fetch: no local implementation ..."}

OUTPUT CONTRACT (single-line JSON on stdout, always)
  {"status":"ok|error|timeout|unavailable|tls|unreachable-target|jump-host-down",
   "url":"...","chars":N,"truncated":bool,"content":"...","elapsed_ms":N,"message":"..."}

USAGE
  python3 web_fetch.py "<url>" [--max-chars N] [--max-time N]
"""
import argparse
import json
import os
import subprocess
import sys
import time

DEFAULT_MAX_CHARS = 8000
DEFAULT_MAX_TIME = 30
MIN_MAX_CHARS = 200
MAX_MAX_CHARS = 100000
MAX_MAX_TIME = 120
STATUS_UNAVAILABLE = "unavailable"

# Name gopi reads for the scripts directory (internal/config: WebSearchScriptsDirEnvName).
SCRIPTS_DIR_ENV = "GOPI_WEBSEARCH_SCRIPTS_DIR"

# The git-ignored local override directory, a SIBLING of the scripts dir:
#   plugins/websearch/scripts/  <- this placeholder lives here
#   plugins/websearch/local/    <- your implementation goes here (.gitignore)
LOCAL_DIR_NAME = "local"
IMPL_NAME = "web_fetch.py"


def _local_implementation():
    """Return the path of a user-supplied sibling implementation, or ""."""
    here = os.path.dirname(os.path.abspath(__file__))
    cand = os.path.join(here, os.pardir, LOCAL_DIR_NAME, IMPL_NAME)
    if os.path.isfile(cand) and os.path.abspath(cand) != os.path.abspath(__file__):
        return os.path.abspath(cand)
    return ""


def _forward(impl, argv):
    proc = subprocess.run([sys.executable, impl] + argv,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    sys.stdout.write(proc.stdout.decode("utf-8", errors="replace"))
    sys.stderr.write(proc.stderr.decode("utf-8", errors="replace"))
    return proc.returncode


def main():
    ap = argparse.ArgumentParser(
        description="PUBLIC placeholder for web_fetch.py — see the module docstring.")
    ap.add_argument("url")
    ap.add_argument("--max-chars", type=int, default=DEFAULT_MAX_CHARS)
    ap.add_argument("--max-time", type=int, default=DEFAULT_MAX_TIME)
    args, extra = ap.parse_known_args()
    start = time.monotonic()
    max_chars = max(MIN_MAX_CHARS, min(args.max_chars, MAX_MAX_CHARS))
    max_time = max(1, min(args.max_time, MAX_MAX_TIME))

    # Validate the URL locally the same way the real script does (scheme only).
    if not (args.url.startswith("http://") or args.url.startswith("https://")):
        payload = {
            "status": "error", "url": args.url, "chars": 0, "truncated": False,
            "content": "", "elapsed_ms": 0,
            "message": "only http/https URLs are supported",
        }
        print(json.dumps(payload, ensure_ascii=False))
        return 0

    impl = _local_implementation()
    if impl:
        argv = [args.url, "--max-chars", str(max_chars), "--max-time", str(max_time)] + extra
        return _forward(impl, argv)

    payload = {
        "status": STATUS_UNAVAILABLE,
        "url": args.url,
        "chars": 0,
        "truncated": False,
        "content": "",
        "elapsed_ms": int((time.monotonic() - start) * 1000),
        "message": (
            "web_fetch: no local implementation of web_fetch.py is present "
            "(this is the public placeholder). Provide your own script at "
            "$" + SCRIPTS_DIR_ENV + "/" + IMPL_NAME + " (or pass "
            "--websearch-scripts-dir / settings key websearch_scripts_dir), "
            "or place it at plugins/websearch/" + LOCAL_DIR_NAME + "/" + IMPL_NAME +
            " beside this directory (git-ignored). The placeholder will not "
            "fetch anything on its own."
        ),
    }
    print(json.dumps(payload, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main() or 0)
