#!/usr/bin/env python3
"""Functional test for scripts/do_once_messages.py — no network needed.

What must hold:
  1. no key anywhere -> loud refusal, exit 2, ZERO requests sent
  2. key resolution order: --key > env > settings file api_key
  3. one POST to <base>/v1/messages, Anthropic headers + body shape, 200 parsed
  4. a non-200 response (401/429) exits 1 and prints the body to stderr
  5. exactly ONE request is made per invocation (no retry loop)
"""
import importlib.util
import io
import json
import os
import sys
import threading
from contextlib import redirect_stdout, redirect_stderr
from http.server import BaseHTTPRequestHandler, HTTPServer

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, "lib"))
from tmp_ban import make_scratch_dir  # noqa: E402

SCRIPT = os.path.join(HERE, "do_once_messages.py")


def load_mod():
    spec = importlib.util.spec_from_file_location("do_once_messages", SCRIPT)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


class _Recorder:
    def __init__(self):
        self.requests = []
        self.status = 200
        self.body = json.dumps({
            "model": "deepseek-v4-flash-0731",
            "content": [{"type": "text", "text": "pong"}],
            "usage": {"prompt_tokens": 3, "completion_tokens": 2},
        })


def start_mock(rec: _Recorder):
    class Handler(BaseHTTPRequestHandler):
        def do_POST(self):
            length = int(self.headers.get("Content-Length", "0"))
            payload = self.rfile.read(length).decode("utf-8")
            rec.requests.append({
                "path": self.path,
                "headers": dict(self.headers.items()),
                "body": json.loads(payload) if payload else None,
            })
            data = rec.body.encode("utf-8")
            self.send_response(rec.status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def log_message(self, *a):   # keep test output clean
            pass

    srv = HTTPServer(("127.0.0.1", 0), Handler)
    t = threading.Thread(target=srv.serve_forever, daemon=True)
    t.start()
    return srv


def main():
    mod = load_mod()
    rec = _Recorder()
    srv = start_mock(rec)
    base = "http://127.0.0.1:%d" % srv.server_address[1]
    scratch = make_scratch_dir("do-once-test")
    settings_path = os.path.join(scratch, "do_settings.json")
    with open(settings_path, "w", encoding="utf-8") as f:
        json.dump({"api_key": "settings-key", "base_url": base}, f)

    checks = 0
    try:
        # 1. no key -> exit 2, nothing sent (env cleared, settings file absent)
        saved_env = os.environ.pop(mod.KEY_ENV, None)
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = mod.main(["--prompt", "hi", "--base-url", base,
                             "--settings", os.path.join(scratch, "missing.json")])
        assert code == 2, code
        assert "no API key" in err.getvalue(), err.getvalue()
        assert len(rec.requests) == 0, rec.requests
        checks += 1

        # 2. key precedence: flag beats env beats settings
        saved_env = os.environ.pop(mod.KEY_ENV, None)
        os.environ[mod.KEY_ENV] = "env-key"
        assert mod.resolve_key("flag-key", settings_path) == "flag-key"
        assert mod.resolve_key("", settings_path) == "env-key"
        os.environ.pop(mod.KEY_ENV, None)
        assert mod.resolve_key("", settings_path) == "settings-key"
        checks += 1

        # 3. success path: ONE POST, Anthropic shape, 200 parsed
        buf = io.StringIO()
        with redirect_stdout(buf):
            code = mod.main(["--prompt", "ping", "--base-url", base, "--key", "k-1",
                             "--model", "deepseek-v4-flash-0731", "--max-tokens", "8"])
        assert code == 0, (code, buf.getvalue())
        assert len(rec.requests) == 1, len(rec.requests)
        r = rec.requests[0]
        assert r["path"] == "/v1/messages", r["path"]
        assert r["headers"].get("Authorization") == "Bearer k-1", r["headers"]
        assert r["headers"].get("Anthropic-Version") == mod.ANTHROPIC_VERSION, r["headers"]
        assert r["body"]["model"] == "deepseek-v4-flash-0731"
        assert r["body"]["max_tokens"] == 8
        assert r["body"]["messages"] == [{"role": "user", "content": "ping"}]
        assert "pong" in buf.getvalue(), buf.getvalue()
        checks += 1

        # 4. non-200 (401) -> exit 1, body on stderr, still ONE request
        rec.requests.clear()
        rec.status = 401
        rec.body = json.dumps({"id": "Unauthorized", "message": "Unable to authenticate you"})
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = mod.main(["--prompt", "ping", "--base-url", base, "--key", "bad"])
        assert code == 1, code
        assert "Unauthorized" in err.getvalue(), err.getvalue()
        assert len(rec.requests) == 1, len(rec.requests)
        checks += 1

        # 5. 429 is surfaced the same way, no retry
        rec.requests.clear()
        rec.status = 429
        rec.body = json.dumps({"message": "rate limit exceeded (source=digitalocean)"})
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = mod.main(["--prompt", "ping", "--base-url", base, "--key", "k-1"])
        assert code == 1, code
        assert "429" in out.getvalue(), out.getvalue()
        assert "rate limit" in err.getvalue(), err.getvalue()
        assert len(rec.requests) == 1, len(rec.requests)
        checks += 1

        assert checks == 5, "expected 5 checks, ran %d" % checks
        print("test_do_once_messages: %d checks PASS" % checks)
        return 0
    finally:
        srv.shutdown()
        if saved_env is not None:
            os.environ[mod.KEY_ENV] = saved_env


if __name__ == "__main__":
    sys.exit(main())
