#!/usr/bin/env python3
"""Wikipedia search — 0-token websearch plugin script (W3).

Queries ONE Wikipedia language edition's MediaWiki API and returns a single
slim JSON object. THE SITE IS NOT FIXED: Wikipedia is a federation of
per-language sites, each with its own index, so a query sent to the wrong
edition returns nothing useful. The API base is therefore built from a
LANGUAGE DIMENSION (https://<lang>.wikipedia.org/w/api.php), and the language
is derived from the QUERY:

  --lang auto (default)  a CJK query (Chinese characters) -> zh.wikipedia.org,
                         any other query -> en.wikipedia.org. The rule lives in
                         detect_lang() — one function, both halves.
  --lang zh|en|ja|...    that edition, verbatim (the override, for a query whose
                         text does not look like its subject language, e.g. an
                         English query about a Chinese topic).

The result URLs are built from the SAME language, so an article link always
points at the edition that answered. Hardcoding a single edition in either
direction is the defect this replaced: measured 2026-11-30, 「苏中战役」 against
en returned totalhits=8 with an irrelevant first hit, against zh totalhits=15533
with the actual article — a 1900x gap, and en answers "empty" for most Chinese
queries.

Wikipedia is GFW-blocked from mainland China, so like github/google the fetch
goes through the search-bot VPS jump host when the direct route fails: try
direct first (works abroad, fastest), fall back to `ssh searchbox curl` (works
behind the GFW). All filtering/truncation happens inside this script so the
agent only pays tokens for the distilled result.

Usage:
  python3 wiki_search.py "retrieval augmented generation" [--count 5] [--lang auto|zh|en|...]

Output (single JSON object on stdout, always):
  {"status": "ok|empty|timeout|unavailable", "method": "wiki",
   "elapsed_ms": N,
   "lang": "zh", "site": "zh.wikipedia.org", "totalhits": N,
   "results": [{"title": "...", "url": "https://zh.wikipedia.org/wiki/...",
                "snippet": "..."}],
   "count": N}

status semantics (design doc gopi-websearch-plugin-design.md):
  ok          — >=1 result found
  empty       — query succeeded, no results ON THE SITE THAT WAS QUERIED (the
                message names that site and its totalhits, so "the article is
                not there" can be told apart from "the wrong edition was asked")
  timeout     — neither source answered within its timeout
  unavailable — any other failure (HTTP error, unparseable JSON, no ssh, ...)
"""
import argparse
import base64
import json
import os
import re
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

# curl exit code -> (status, message) is SHARED, never re-written here (Rule 14):
# `curl_rc.py` beside this file owns it.
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
try:
    import curl_rc
    import local_route
except ImportError as _curl_rc_err:  # deployed without its sibling -> say so
    json.dump({"status": "unavailable", "method": "wiki", "elapsed_ms": 0,
               "results": [], "count": 0,
               "message": f"plugin install incomplete: curl_rc.py is not beside "
                          f"wiki_search.py ({_curl_rc_err})"}, sys.stdout)
    sys.stdout.write("\n")
    sys.exit(0)

# ---------------------------------------------------------------------------
# Constants — single source of truth, no magic numbers inline (Rule 1)
# ---------------------------------------------------------------------------
HTTP_STATUS_OK = 200      # the only HTTP status that carries a usable body here
DEFAULT_COUNT = 5          # results returned when --count is omitted
MAX_COUNT = 20             # hard cap so the JSON payload stays slim (0-token)
SNIPPET_CHARS = 200        # snippet truncation length (contract limit)
DIRECT_TIMEOUT_SEC = 5          # direct API timeout; exceeded -> fall back to ssh
# The jump host is CONFIGURATION, never a constant: every other leg
# (bing/github/google/web_fetch) reads it from SSH_HOST, so a host with no
# `searchbox` ssh alias can point all five at its own jump box. Hardcoding it
# here left this leg with no configuration surface at all.
SSH_HOST = os.environ.get("SSH_HOST", "searchbox")
SSH_OPTS = ["-o", "ConnectTimeout=8", "-o", "BatchMode=yes", "-T"]  # fast-fail + non-interactive
SSH_TIMEOUT_SEC = 40       # whole ssh round-trip cap (curl --max-time + handshake)
REMOTE_CURL_MAX_TIME = 20  # remote curl --max-time per fetch
UA = ("GoPiWebSearch/1.0 (wiki_search; MediaWiki API)")

# ---------------------------------------------------------------------------
# LANGUAGE DIMENSION — the API base is built from it, never hardcoded.
#
# Wikipedia is one site PER LANGUAGE EDITION, each with its own search index,
# so "which edition" is a property of the QUERY, not of this script. The two
# templates below are the only places a host is spelled: every request and every
# result URL is rendered from the SAME resolved lang, so a link can never point
# at an edition that did not answer.
# ---------------------------------------------------------------------------
LANG_AUTO = "auto"          # --lang default: derive the edition from the query
CJK_LANG = "zh"             # the edition a CJK query is sent to (the auto rule)
DEFAULT_QUERY_LANG = "en"   # the edition any non-CJK query is sent to
API_URL_TEMPLATE = "https://%(lang)s.wikipedia.org/w/api.php"
ARTICLE_URL_TEMPLATE = "https://%(lang)s.wikipedia.org/wiki/%(title)s"
# The domain every edition shares; the host is <lang> + this. Spelled once so a
# payload that reports the site it queried cannot drift from the URL templates.
WIKI_HOST_SUFFIX = ".wikipedia.org"
# A MediaWiki language code: lowercase, optional hyphenated sub-code (zh-yue,
# be-x-old). Deliberately conservative — a typo must be REFUSED, not sent to a
# guessed host where it silently answers "no results".
LANG_CODE_RE = re.compile(r"^[a-z][a-z0-9]{0,9}(?:-[a-z0-9]{1,9})?$")
# Han characters (CJK Unified Ideographs + Ext A + compatibility). This is the
# auto rule: a query made of/containing Han text is answered by zh.wikipedia.org.
CJK_RE = re.compile(r"[\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff]")

# Remote bash script (base64-wrapped to avoid injection; runs on search-bot):
#   $1 = base64 HTTP URL. Prints @@HTTP:<code> then body on the next line.
REMOTE_SCRIPT = r"""set -u
url=$(printf '%s' "$1" | base64 -d 2>/dev/null)
a=$(mktemp) || exit 1
trap 'rm -f "$a"' EXIT
c=$(curl -sS -L --max-time __MT__ -A '__UA__' -o "$a" -w '%{http_code}' "$url"); rc=$?
echo "@@HTTP:$c RC:$rc"
cat "$a"
""".replace("__MT__", str(REMOTE_CURL_MAX_TIME)).replace("__UA__", UA)


def detect_lang(query):
    """The auto rule: which edition answers this query.

    A CJK query goes to zh.wikipedia.org; anything else to en.wikipedia.org.
    ONE function so the API base and the result URLs can never disagree.
    It answers with a language CODE (never a URL) so the caller renders both.
    """
    if CJK_RE.search(query or ""):
        return CJK_LANG
    return DEFAULT_QUERY_LANG


def resolve_lang(query, requested):
    """Resolve --lang against the auto rule.

    requested == LANG_AUTO (the default) -> detect_lang(query).
    A concrete code is used verbatim, and is REFUSED when it is not a plausible
    MediaWiki language code: sending a typo to https://<typo>.wikipedia.org
    would come back as a plain 404-shaped "no results", which reads exactly like
    "Wikipedia has no article on this" — the silent-failure shape this script
    exists to avoid.
    Returns (lang, error_message_or_None).
    """
    if not requested or requested == LANG_AUTO:
        return detect_lang(query), None
    lang = requested.strip().lower()
    if not LANG_CODE_RE.match(lang):
        return "", (f"invalid --lang {requested!r}: want {LANG_AUTO} or a language "
                    f"code such as {CJK_LANG}/{DEFAULT_QUERY_LANG}/ja")
    return lang, None


def api_base(lang):
    """The MediaWiki API base for one language edition."""
    return API_URL_TEMPLATE % {"lang": lang}


def article_url(lang, title):
    """The article URL for one result, on the SAME edition that answered."""
    return ARTICLE_URL_TEMPLATE % {
        "lang": lang,
        "title": urllib.parse.quote(title.replace(" ", "_"), safe="/()"),
    }


def build_url(query, count, lang):
    """Build the MediaWiki API search URL for `lang` (JSON, snippet extraction on)."""
    params = {
        "action": "query",
        "list": "search",
        "srsearch": query,
        "srlimit": str(count),
        "srprop": "snippet",
        "format": "json",
        "origin": "*",  # CORS-friendly; harmless for server-side fetch
    }
    return api_base(lang) + "?" + "&".join(
        f"{k}={urllib.parse.quote(str(v))}" for k, v in params.items()
    )


def fetch_direct(url):
    """GET the MediaWiki API directly; raises on failure."""
    req = urllib.request.Request(url, headers={"User-Agent": UA})
    with urllib.request.urlopen(req, timeout=DIRECT_TIMEOUT_SEC) as resp:
        return resp.read()


def fetch_via_ssh(url):
    """GET the MediaWiki API via the search-bot jump host; raises on failure.

    Returns the body. Raises on ssh failure, on a curl transport failure (the
    verdict comes from `curl_rc.classify`, fed with curl's EXIT CODE) or on a
    non-200 HTTP status.

    The exit code is the whole diagnosis: `%{http_code}` reports the single
    literal `000` for a certificate refusal (rc=60), a DNS failure (rc=6), a
    refused connection (rc=7) AND a timeout (rc=28), so a caller reading only the
    http code raised `wikipedia API HTTP 0 via searchbox` for all four — one
    sentence, no cause, and a reader with no lever at all.
    """
    b64 = base64.b64encode(url.encode()).decode()
    if local_route.decides_local()[0]:
        # This host IS the jump host (local_route.decides_local): run the same
        # remote-script curl locally — `ssh $SSH_HOST` here is an ssh to itself
        # (rc=255). Same marker line, same classify path below.
        rc_out, out_b, err_b = local_route.local_fetch_binary(
            ["bash", "-c", REMOTE_SCRIPT, "bash", b64], SSH_TIMEOUT_SEC)
        if rc_out is None:
            raise subprocess.TimeoutExpired(["local"], SSH_TIMEOUT_SEC)
        out = out_b.decode("utf-8", errors="replace")
        stderr_text = err_b.decode("utf-8", errors="replace")
    else:
        script_b64 = base64.b64encode(REMOTE_SCRIPT.encode()).decode()
        # Pipe the script into bash -s so $1 is set (plain `ssh host script arg`
        # concatenates and leaves $1 unbound under `set -u`).
        cmd = ["ssh"] + SSH_OPTS + [SSH_HOST,
               "echo %s | base64 -d | bash -s %s" % (script_b64, b64)]
        proc = subprocess.run(
            cmd, capture_output=True, text=True, timeout=SSH_TIMEOUT_SEC
        )
        if proc.returncode != 0:
            raise RuntimeError(f"ssh {SSH_HOST} failed (rc={proc.returncode}): {proc.stderr.strip()[:200]}")
        out = proc.stdout
        stderr_text = proc.stderr
    marker = "@@HTTP:"
    idx = out.find(marker)
    if idx < 0:
        raise RuntimeError("ssh searchbox: no @@HTTP marker in output")
    line, _, rest = out[idx:].partition("\n")
    meta = line[len(marker):]
    body = rest
    if " RC:" not in meta:
        # A deployed script older than this fix, or a truncated marker. The rc is
        # the only thing that tells one transport failure from another, so its
        # absence is REPORTED instead of guessed at (Rule 15).
        raise RuntimeError(
            f"ssh searchbox: unexpected marker {line.strip()!r} "
            f"(no RC: from the remote script — cannot tell what curl hit)")
    code, _, rc = meta.rpartition(" RC:")
    code, rc = code.strip(), rc.strip()
    if rc != str(curl_rc.CURL_RC_OK):
        # curl failed. WHY is entirely in its exit code, so the verdict is the
        # SHARED mapping's (Rule 14) and carries curl's own sentence with it.
        status, msg = curl_rc.classify(rc, curl_rc.stderr_excerpt(stderr_text))
        raise RuntimeError(
            f"wikipedia API via searchbox (http {code}): "
            f"{curl_rc.status_phrase(status, msg)}")
    if code != str(HTTP_STATUS_OK):
        raise RuntimeError(f"wikipedia API HTTP {code} via searchbox")
    return body


def clean_text(text):
    """Strip HTML tags + unescape entities + collapse whitespace (snippet)."""
    if not text:
        return ""
    text = re.sub(r"<[^>]+>", "", text)
    import html as html_mod
    text = html_mod.unescape(text)
    return " ".join(text.strip().split())


def snippet(text):
    """Truncate snippet to SNIPPET_CHARS, appending '...' when cut."""
    text = clean_text(text)
    if len(text) > SNIPPET_CHARS:
        return text[:SNIPPET_CHARS] + "..."
    return text


def parse_results(json_bytes, lang):
    """Parse the API JSON into (slim result list, totalhits).

    totalhits is the edition's own match count: it is what tells "this edition
    has 15533 matches" apart from "this edition has 8", and it is reported
    upward so an empty answer can name the site and its count instead of
    leaving the caller to conclude the article does not exist.
    """
    data = json.loads(json_bytes)
    block = data.get("query") or {}
    items = block.get("search") or []
    totalhits = int((block.get("searchinfo") or {}).get("totalhits") or 0)
    results = []
    for item in items:
        title = clean_text(item.get("title", ""))
        if not title:
            continue
        results.append({
            "title": title,
            "url": article_url(lang, title),
            "snippet": snippet(item.get("snippet", "")),
        })
    return results, totalhits


def fetch_best(query, count, lang):
    """Try direct, then search-bot for ONE edition.

    Returns (results, totalhits, source). Raises when both routes fail.
    """
    url = build_url(query, count, lang)
    last_err = None
    try:
        return (*parse_results(fetch_direct(url), lang), "direct")
    except (socket.timeout, TimeoutError, urllib.error.URLError,
            urllib.error.HTTPError, OSError, json.JSONDecodeError) as e:
        last_err = e
    try:
        return (*parse_results(fetch_via_ssh(url), lang), "searchbox")
    except (subprocess.TimeoutExpired, RuntimeError, OSError,
            json.JSONDecodeError) as e:
        raise RuntimeError(f"direct ({last_err!r}) and searchbox ({e!r}) both failed")


def main():
    ap = argparse.ArgumentParser(
        description="Search one Wikipedia language edition, return slim JSON (0-token plugin)."
    )
    ap.add_argument("query", help="search query, e.g. \"retrieval augmented generation\"")
    ap.add_argument("--count", type=int, default=DEFAULT_COUNT,
                    help=f"max results (default {DEFAULT_COUNT}, capped at {MAX_COUNT})")
    ap.add_argument("--lang", default=LANG_AUTO,
                    help=(f"Wikipedia edition: {LANG_AUTO} (default — a CJK query goes to "
                          f"{CJK_LANG}, anything else to {DEFAULT_QUERY_LANG}) or an explicit "
                          f"language code such as {CJK_LANG}/{DEFAULT_QUERY_LANG}/ja"))
    args = ap.parse_args()

    count = max(1, min(args.count, MAX_COUNT))
    start = time.monotonic()
    payload = {"status": "unavailable", "method": "wiki",
               "elapsed_ms": 0, "results": [], "count": 0}

    lang, lang_err = resolve_lang(args.query, args.lang)
    if lang_err:
        # A bad --lang is the CALLER's argument, so say so and stop: falling
        # back to the auto rule would answer a question nobody asked.
        payload["message"] = lang_err
    else:
        payload["lang"] = lang
        payload["site"] = lang + WIKI_HOST_SUFFIX
        try:
            results, totalhits, source = fetch_best(args.query, count, lang)
            payload["status"] = "ok" if results else "empty"
            payload["totalhits"] = totalhits
            payload["results"] = results
            payload["count"] = len(results)
            payload["source"] = source
            if not results:
                # Name the site AND its count: "no results" on the wrong edition
                # and "no results" on the right one are different facts, and an
                # empty payload that says neither reads as "Wikipedia has no such
                # article" — the silent false negative this script replaced.
                payload["message"] = (
                    f"0 results from {payload['site']} for {args.query!r} "
                    f"(totalhits={totalhits}) — pass --lang to query another edition")
        except subprocess.TimeoutExpired as e:
            payload["status"] = "timeout"
            payload["message"] = f"wikipedia search timeout (ssh {SSH_TIMEOUT_SEC}s): {e}"
        except RuntimeError as e:
            payload["status"] = "unavailable"
            payload["message"] = f"wikipedia search failed on {payload['site']}: {e}"
        except Exception as e:  # noqa: BLE001 — plugin must always emit JSON
            payload["status"] = "unavailable"
            payload["message"] = f"wikipedia search failed on {payload['site']}: {e!r}"

    payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
    json.dump(payload, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
