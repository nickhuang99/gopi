#!/usr/bin/env python3
"""web_fetch — fetch a URL and return cleaned full text (0-token websearch
plugin script, the fetch side of the search/fetch split).

Search ≠ Read: web_search returns snippets (metadata only); deep research and
source verification need the actual page text. This script fetches ONE URL
and returns the cleaned article/body text, truncated to a token-budget cap.

Path (mirrors google_search.py / github_search.py):
  - URL validated locally (http/https only).
  - Body fetched on the search-bot VPS jump host (GFW'd local host cannot
    reach many overseas sites): ssh searchbot 'curl -sL --max-time N URL'.
    The URL is base64-wrapped so no shell injection can pass through.
  - HTML cleaned: script/style/nav/header/footer/noscript/iframe dropped,
    block tags → newlines, entities unescaped, whitespace collapsed.
  - Truncated from the TAIL at --max-chars (default 8000) with a marker, so
    the JSON stays slim (0-token discipline).

Output (stdout, single-line JSON, always):
  {"status":"ok|error|timeout|unavailable|tls|unreachable-target|jump-host-down","url":"...",
   "chars":N,"truncated":bool,"content":"...","elapsed_ms":N,"message":"..."}

status semantics — each names a DIFFERENT thing to adjust (the exit codes are a
closed set; see classify_curl_rc, the ONE mapping every leg uses):
  ok             — fetched + cleaned text returned (possibly truncated)
  error          — bad URL scheme, HTTP >= 400, binary/non-text body
  timeout        — curl --max-time exceeded (rc=28)
  tls            — the TLS layer refused us and the ROUTE is not the cause:
                   the peer's certificate/cipher (rc 51/59/60/83/90/91) or our
                   own CA/cert/CRL material (rc 58/64/66/77/82). It never opens
                   the fallback gate and never names SSH_HOST. The two groups
                   carry DIFFERENT next steps (apex domain vs local CA bundle),
                   because the lever differs. A handshake that did not complete
                   (rc 35/80) is NOT this status: it proves no certificate.
  jump-host-down — the ssh process itself failed (rc!=0, or the round-trip
                   exceeded its cap): the JUMP HOST could not be used. Only this
                   status is diagnosed as "unreachable / set SSH_HOST".
  unreachable-target — the TARGET (or the network to it) could not be reached:
                   resolve/connect failure (rc 6/7) or a TLS handshake that did
                   not complete (rc 35/80). THE TOOL RAN. It DOES open the
                   fallback gate (the jump host's DNS/egress differ from this
                   machine's, which is why the direct leg exists) but is NEVER
                   diagnosed as an unreachable jump host — the jump host
                   answered, it just could not reach that host either.
  unavailable    — the fetch TOOL side failed: no web_fetch.py at the resolved
                   directory, a script crash, unparseable output, a malformed
                   payload from the remote script, or a curl code we cannot
                   attribute. This is the only status that means "the tool did
                   not run here".

Usage:
  python3 web_fetch.py "<url>" [--max-chars N] [--max-time N]
"""
import argparse
import base64
import html.parser
import json
import os
import re
import signal
import subprocess
import sys
import time
import urllib.parse

# ---------------------------------------------------------------------------
# Constants — single source of truth, no magic numbers inline (Rule 1)
# ---------------------------------------------------------------------------
DEFAULT_MAX_CHARS = 8000      # cleaned-text budget (0-token discipline)
MIN_MAX_CHARS = 200           # floor so a tiny budget still yields something
MAX_MAX_CHARS = 100000        # hard cap — protects the LLM context window
DEFAULT_MAX_TIME = 30         # remote curl --max-time (seconds)
MAX_MAX_TIME = 120            # hard cap on the remote fetch
SSH_HOST = os.environ.get("SSH_HOST", "searchbot")
# The jump host is CONFIGURATION, not a fact about this machine: a host with no
# `searchbot` ssh alias points SSH_HOST at its own jump box. Kept as one
# constant so the diagnostics below can NAME the knob instead of saying "ssh
# failed" and leaving the reader with no lever.
SSH_HOST_ENV = "SSH_HOST"
# ssh leg → direct fallback. The ssh leg is the DEFAULT route (geo policy), but
# on a host that has no jump host configured it is unusable — and the direct leg
# below is zero-dependency and works. So an UNREACHABLE jump host degrades to
# direct (loudly, see _ssh_fallback) instead of returning nothing. Set this to
# 0/false/no/off to keep the historical strict behaviour.
SSH_FALLBACK_ENV = "WEB_FETCH_SSH_FALLBACK"
SSH_FALLBACK_OFF_VALUES = frozenset({"0", "false", "no", "off"})
# Status vocabulary — named, because they are compared, printed and consumed
# (Rule 1: a meaningful string literal is a constant).
STATUS_OK = "ok"
STATUS_ERROR = "error"
STATUS_TIMEOUT = "timeout"
STATUS_UNAVAILABLE = "unavailable"
# The TARGET SITE refused our TLS handshake (curl's certificate family). It is
# its own status because it is its own FACT: the connection was established and
# a certificate came back — that is positive evidence the route WORKED, so it
# must never be reported as a transport failure, never open the fallback gate,
# and never name a lever (SSH_HOST) that cannot change a certificate.
STATUS_TLS = "tls"
# The JUMP HOST itself could not be used: no such ssh alias, DNS, refused, or
# the ssh process itself timed out. ONLY this status may be diagnosed as
# "unreachable" / "set SSH_HOST" — those words are a claim about this machine's
# configuration, and a claim that must be true.
STATUS_JUMP_HOST_DOWN = "jump-host-down"
# The TARGET (or the local network between us and it) could not be reached, or
# the TLS handshake did not complete. THE TOOL RAN — curl started, executed and
# exited with a code that names a network-side cause — so this must never be
# reported with the sentence "the tool did not run", which is a statement about
# THIS machine's tooling and sends a caller to a knob that is already correct.
# It is a separate status from `unavailable` for exactly that reason: one word
# cannot carry both "we never got going" and "we went and the target was not
# there", because the two have opposite remedies.
STATUS_UNREACHABLE_TARGET = "unreachable-target"
# THE FALLBACK GATE, and it answers exactly one question: "would running this
# URL on the OTHER leg plausibly change the outcome?" — never "what caused the
# failure?" (that is DIAGNOSABLE_STATUSES below, and conflating the two is the
# defect this file was rewritten to end).
#
#   jump-host-down, timeout    the route could not deliver; direct may
#   unreachable-target         the target/network was not reachable FROM THE
#                              JUMP HOST (or the handshake did not complete) —
#                              the jump host's DNS and egress differ from this
#                              machine's, which is the whole reason the direct
#                              leg exists, so trying it is legitimate
#   unavailable                we cannot attribute the failure at all; trying
#                              the other leg costs one request and may answer
#
# An "error" is deliberately NOT here: the jump host WORKED and a real HTTP/body
# verdict came back — re-fetching that URL from another IP could silently mask a
# genuine error, and the geo policy is why ssh was picked.
#
# A "tls" verdict is NOT here either, and it is the reason this set is now
# checked against a status that MEANS what it means: a certificate refusal
# arrives only after a TCP connection and a completed handshake, so the route
# demonstrably carried the request; the second leg meets the SAME certificate
# and can only reproduce the refusal. Adding it here inverted the evidence — the
# positive proof that the route worked was read as proof the route was broken.
SSH_UNUSABLE_STATUSES = frozenset({
    STATUS_JUMP_HOST_DOWN, STATUS_TIMEOUT, STATUS_UNREACHABLE_TARGET, STATUS_UNAVAILABLE,
})

# THE DIAGNOSIS GATE — a strictly narrower set than the fallback gate, because
# "the ssh jump host is unreachable" and "set SSH_HOST" are a claim about THIS
# MACHINE's configuration. They may be stated only when the ssh PROCESS is what
# failed. A target-side connect failure (rc 6/7) reaches the fallback gate but
# must NOT be diagnosed as an unreachable jump host — the jump host answered,
# it just could not reach that host either.
DIAGNOSABLE_STATUSES = frozenset({STATUS_JUMP_HOST_DOWN})
# Direct-fetch domains: hosts reachable from the LOCAL network (CN sites).
# Fetching these via the US jump host distorts geo-sensitive content
# (pricing pages show USD instead of CNY, CN-only variants are hidden).
# Local direct curl keeps the caller's real IP → geo-correct responses.
DIRECT_DOMAINS = tuple(
    d.strip().lower()
    for d in os.environ.get("WEB_FETCH_DIRECT_DOMAINS", "bigmodel.cn,z.ai,open.bigmodel.cn,docs.bigmodel.cn").split(",")
    if d.strip()
)
# Hard gate: localhost/private ranges must NEVER go direct — SSRF protection
# (a "CN-looking" host that resolves locally could reach internal services).
_DIRECT_BLOCK_RE = re.compile(
    r"^(localhost|127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|169\.254\.|\[::1\])", re.I)
SSH_OPTS = ["-o", "ConnectTimeout=8", "-o", "BatchMode=yes", "-T"]  # fast-fail + non-interactive
UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
      "(KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
TRUNCATION_MARKER = "…[truncated — tail omitted]"
MAX_HTTP_CODE = 399           # anything above is an HTTP error page
CURL_RC_TIMEOUT = 28          # curl exit code for --max-time expiry
# The TLS/certificate family, transcribed from `man curl` EXIT CODES — never
# from memory. Every member means "the peer's TLS material was rejected or
# unusable", i.e. a fact about the TARGET, never about the route that carried
# the bytes. rc=60 is the one that recurs on real sites: "no alternative
# certificate subject name matches target host name" (the certificate is issued
# for the parent domain, not the subdomain asked for).
CURL_RC_TLS_HANDSHAKE = 35    # SSL connect error — the handshake did not complete
CURL_RC_TLS_PEER_CERT = 51    # the peer's SSL certificate was not OK
CURL_RC_TLS_LOCAL_CERT = 58   # problem with the LOCAL certificate
CURL_RC_TLS_CIPHER = 59       # could not use the specified SSL cipher
CURL_RC_TLS_UNTRUSTED = 60    # peer certificate cannot be authenticated with known CAs
CURL_RC_TLS_FTP_LEVEL = 64    # requested FTP SSL level failed
CURL_RC_TLS_ENGINE = 66       # failed to initialise the SSL engine
CURL_RC_TLS_CA_READ = 77      # problem reading the SSL CA cert (path? access rights?)
CURL_RC_TLS_SHUTDOWN = 80     # failed to shut down the SSL connection
CURL_RC_TLS_CRL = 82          # could not load CRL file
CURL_RC_TLS_ISSUER = 83       # issuer check failed
CURL_RC_TLS_PINNED_KEY = 90   # SSL public key does not match the pinned key
CURL_RC_TLS_STATUS = 91       # invalid SSL certificate status

# THE TLS FAMILY IS SPLIT BY WHERE THE FAULT IS — not by "it mentions SSL".
# Putting every SSL-labelled code in one bucket repeats, one level down, exactly
# the mistake this file was rewritten to end: a status whose message asserts a
# fact that only some of its members carry. The three groups have three
# different levers, and two of them are not the target at all.
#
#   PEER    — the server's certificate/cipher was rejected. The lever is the
#             HOSTNAME (ask for one the certificate covers).
#   LOCAL   — OUR certificate, CA bundle or CRL is unusable. The lever is this
#             machine's TLS material (CURL_CA_BUNDLE, the system store) — the
#             server is fine and asking for another hostname changes nothing.
#   UNDETERMINED — the handshake did not complete. This does NOT prove a
#             certificate came back, so it must not borrow the peer group's
#             sentence ("the connection was established") and must stay eligible
#             for the other leg: a handshake reset on one route is exactly the
#             class that a different route can fix.
CURL_RC_TLS_PEER = frozenset({
    CURL_RC_TLS_PEER_CERT, CURL_RC_TLS_CIPHER, CURL_RC_TLS_UNTRUSTED,
    CURL_RC_TLS_ISSUER, CURL_RC_TLS_PINNED_KEY, CURL_RC_TLS_STATUS,
})
CURL_RC_TLS_LOCAL = frozenset({
    CURL_RC_TLS_LOCAL_CERT, CURL_RC_TLS_ENGINE, CURL_RC_TLS_CA_READ,
    CURL_RC_TLS_CRL, CURL_RC_TLS_FTP_LEVEL,
})
CURL_RC_TLS_UNDETERMINED = frozenset({CURL_RC_TLS_HANDSHAKE, CURL_RC_TLS_SHUTDOWN})
# Every code for which "this URL refused us at the TLS layer" is true — the two
# groups that are NOT the route. `tls` (status) is exactly this union.
CURL_RC_TLS_FAMILY = CURL_RC_TLS_PEER | CURL_RC_TLS_LOCAL
CURL_RC_HOST_RESOLVE = 6      # cannot resolve host
CURL_RC_CONNECT = 7           # failed to connect() to host or proxy
# The curl exit code is a CLOSED set and each code names a different thing to
# adjust (DNS / connectivity / timeout / certificate). Mapping a code onto a
# status is therefore one table, defined once, used by EVERY leg — a second
# copy of that mapping is how "fixed here, forgotten there" happens (Rule 14).
CURL_RC_CONNECT_FAMILY = frozenset({CURL_RC_HOST_RESOLVE, CURL_RC_CONNECT})
STDERR_EXCERPT_MAX = 300      # bytes of curl's own words carried into a message
# HTML elements whose text never belongs in a readable article are stripped
# by _DROP_PAIRED_RE / _DROP_VOID_RE in clean_html (regex — robust against
# unclosed tags in the wild).
# Block-level elements: their text gets a newline separation.
BLOCK_TAGS = frozenset({
    "p", "div", "br", "li", "tr", "section", "article", "blockquote",
    "pre", "h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "table",
    "hr", "figure", "figcaption", "main", "details", "summary",
})

# Drop-tag stripping happens by regex BEFORE parsing (paired sections then
# void elements). Parser-side depth tracking is fragile: HTML in the wild has
# unclosed tags (e.g. <input> has no </input>), which would leave the drop
# depth stuck and swallow the whole page after the first unclosed tag.
_DROP_PAIRED_RE = re.compile(
    r"<(script|style|noscript|iframe|template|svg|canvas|nav|header|footer|"
    r"form|aside|dialog|menu|select|option|textarea|button)\b[^>]*>.*?</\1\s*>",
    re.S | re.I)
_DROP_VOID_RE = re.compile(
    r"<(input|br|img|hr|meta|link|source|area|base|col|embed|param|track|wbr)\b[^>]*/?>",
    re.I)

# Remote bash script (base64-wrapped to avoid injection; runs on search-bot):
#   $1 = base64 HTTP(S) URL, $2 = base64 --max-time value.
# Prints "@@HTTP:<code>|<content-type> RC:<curl-rc>" then the raw body.
# One single GET supplies code + content-type (no extra HEAD round-trip).
REMOTE_SCRIPT = r"""set -u
url=$(printf '%s' "$1" | base64 -d 2>/dev/null)
mt=$(printf '%s' "$2" | base64 -d 2>/dev/null)
[ -n "$mt" ] || mt=30
a=$(mktemp) || exit 1
trap 'rm -f "$a"' EXIT
meta=$(curl -sS -L --max-time "$mt" -A '__UA__' -o "$a" -w '%{http_code}|%{content_type}' "$url"); rc=$?
echo "@@HTTP:$meta RC:$rc"
cat "$a"
""".replace("__UA__", UA)


class _TextExtractor(html.parser.HTMLParser):
    """HTML → readable text: block tags become newlines, entities unescaped.
    Drop tags were already stripped by regex (see clean_html)."""

    def __init__(self):
        super().__init__(convert_charrefs=True)
        self._parts = []

    def handle_starttag(self, tag, attrs):
        if tag in BLOCK_TAGS:
            self._newline()

    def handle_startendtag(self, tag, attrs):
        if tag in BLOCK_TAGS:
            self._newline()

    def handle_endtag(self, tag):
        if tag in BLOCK_TAGS:
            self._newline()

    def handle_data(self, data):
        self._parts.append(data)

    def _newline(self):
        if self._parts and not self._parts[-1].endswith("\n"):
            self._parts.append("\n")

    def text(self):
        raw = "".join(self._parts)
        # Collapse runs of whitespace within a line, drop blank lines.
        lines = [re.sub(r"[ \t\u00a0]+", " ", ln).strip() for ln in raw.splitlines()]
        lines = [ln for ln in lines if ln]
        return "\n".join(lines).strip()


def clean_html(body):
    """Strip chrome/boilerplate tags and return readable plain text."""
    body = _DROP_PAIRED_RE.sub(" ", body)
    body = _DROP_VOID_RE.sub(" ", body)
    parser = _TextExtractor()
    try:
        parser.feed(body)
        parser.close()
    except Exception:
        # Malformed HTML must never crash the script — regex fallback.
        return re.sub(r"<[^>]+>", " ", body)
    return parser.text()


def looks_binary(body):
    """NUL bytes are a strong signal of a non-text (pdf/image/zip) body.
    Accepts bytes (checked before decoding) or str."""
    sample = body[:8192]
    if isinstance(sample, bytes):
        return b"\x00" in sample
    return "\x00" in sample


def validate_url(url):
    """Return (ok, error_msg). Only http/https allowed."""
    if not url or not url.strip():
        return False, "empty url"
    u = urllib.parse.urlparse(url.strip())
    if u.scheme not in ("http", "https"):
        return False, f"unsupported scheme {u.scheme!r} (only http/https)"
    if not u.netloc:
        return False, "missing host"
    return True, ""


def _direct_fetch(url, max_time):
    """Fetch from the LOCAL network (CN sites — geo-correct, no jump host).
    Returns (status, body, msg) — same contract as _ssh_fetch."""
    cmd = ["curl", "-sS", "-L", "--max-time", str(max_time), "-A", UA, url]
    try:
        proc = subprocess.run(cmd, capture_output=True, timeout=max_time + 10)
    except subprocess.TimeoutExpired:
        return STATUS_TIMEOUT, "", f"direct curl timed out after {max_time}s"
    if proc.returncode == CURL_RC_TIMEOUT:
        return STATUS_TIMEOUT, "", f"direct curl timed out after {max_time}s"
    if proc.returncode != 0:
        # ONE classifier for both legs (Rule 14): a TLS refusal must not become
        # a transport failure just because this leg ran locally.
        status, msg = classify_curl_rc(proc.returncode, _stderr_tail(proc.stderr))
        return status, "", f"direct curl: {msg}"
    body = proc.stdout
    if looks_binary(body):
        return STATUS_ERROR, "", "body is not text (binary content)"
    return STATUS_OK, body, "text/html; direct"


def _direct_leg_permitted(url):
    """SSRF HARD GATE, as a predicate — the ONE definition of "may this URL touch
    the local network at all". A localhost/private/link-local netloc is NEVER
    fetched by the direct leg, whatever routed here: the fallback below reuses
    this, so degrading the ssh leg can never open a door _pick_route closes.

    Gate on the RAW netloc (covers [::1]:8080 — splitting on ":" first would
    mangle bracketed IPv6 into "[" and slip past the regex)."""
    return not _DIRECT_BLOCK_RE.match(urllib.parse.urlparse(url).netloc.lower())


def _pick_route(url):
    """Route decision: direct (local IP, geo-correct) for DIRECT_DOMAINS hosts,
    ssh jump host for everything else. Private/localhost always ssh-side so the
    direct path can never reach internal services (SSRF hard gate)."""
    netloc = urllib.parse.urlparse(url).netloc.lower()
    if not _direct_leg_permitted(url):
        return "ssh"
    if netloc.startswith("["):  # bracketed IPv6 literal
        host = netloc[1:netloc.index("]")]
    else:
        host = netloc.split(":")[0]
    if any(host == d or host.endswith("." + d) for d in DIRECT_DOMAINS):
        return "direct"
    return "ssh"


def _ssh_fetch(url, max_time):
    """Run the remote curl on search-bot via ssh. Returns (status, body, msg)."""
    url_b64 = base64.b64encode(url.encode("utf-8")).decode()
    mt_b64 = base64.b64encode(str(max_time).encode("utf-8")).decode()
    remote_b64 = base64.b64encode(REMOTE_SCRIPT.encode("utf-8")).decode()
    # Whole round-trip cap: remote curl (max_time) + ssh handshake (~2-8s).
    ssh_timeout = max_time + 15
    cmd = ["ssh"] + SSH_OPTS + [SSH_HOST,
           "echo %s | base64 -d | bash -s %s %s" % (remote_b64, url_b64, mt_b64)]
    try:
        proc = subprocess.run(cmd, capture_output=True, timeout=ssh_timeout)
    except subprocess.TimeoutExpired:
        return STATUS_JUMP_HOST_DOWN, "", f"ssh to {SSH_HOST} exceeded {ssh_timeout}s (remote curl max-time {max_time}s)"
    if proc.returncode != 0:
        # The SSH PROCESS failed — that, and only that, is evidence the jump
        # host could not be used. Carry its own stderr: "no such host", "Bad
        # configuration option" and "Permission denied" all arrive here, and
        # they are three different levers.
        return STATUS_JUMP_HOST_DOWN, "", (
            f"ssh to {SSH_HOST} failed (rc={proc.returncode})"
            f"{_stderr_tail_phrase(proc.stderr)}"
        )
    # Capture as BYTES: binary bodies (pdf/image) would crash a text=True
    # decode — the script must never raise. The marker line is ASCII.
    raw = proc.stdout
    # Split off ONLY the "@@HTTP:..." marker line; everything after the first
    # \n is body (single-line/minified HTML included — find+slice keeps it
    # intact; the old lines[2] indexing silently dropped such bodies).
    newline_idx = raw.find(b"\n")
    if newline_idx < 0:
        return STATUS_UNAVAILABLE, "", f"unexpected payload from {SSH_HOST}: no marker line (the remote script failed before curl ran)"
    marker = raw[:newline_idx].decode("utf-8", errors="replace").strip()
    body = raw[newline_idx + 1:]
    m = re.match(r"^@@HTTP:(.+)$", marker)
    if not m:
        return STATUS_UNAVAILABLE, "", f"unexpected payload from {SSH_HOST}: {marker}"
    meta_rc = m.group(1)
    if " RC:" not in meta_rc:
        return STATUS_UNAVAILABLE, "", f"unexpected payload from {SSH_HOST}: {marker}"
    meta, rc = meta_rc.rsplit(" RC:", 1)
    code, _, content_type = meta.partition("|")
    if rc.strip() == str(CURL_RC_TIMEOUT):
        # A remote curl that timed out is its own status on BOTH sides of the
        # http-code check: --max-time expiry can arrive with an http code
        # already captured (a slow body), so keying it off `code == "000"` would
        # silently report a timeout as a success.
        return STATUS_TIMEOUT, "", f"remote curl timed out after {max_time}s"
    if code == "000":
        # The remote curl failed BEFORE an HTTP status existed. WHY it failed is
        # in its exit code — the ONE classifier both legs share (Rule 14). The
        # ssh-level stderr is still readable here, and it is where curl states
        # the reason in words (a TLS refusal on this host reads exactly like
        # this), so it rides along with the classification.
        status, cmsg = classify_curl_rc(rc, _stderr_tail(proc.stderr))
        return status, "", f"remote curl (http 000): {cmsg}"
    code_i = int(code) if code.isdigit() else 0
    if code_i > MAX_HTTP_CODE:
        return STATUS_ERROR, "", f"HTTP {code} (content-type: {content_type or 'unknown'})"
    return STATUS_OK, body, content_type


def _ssh_fallback_enabled():
    """Read the WEB_FETCH_SSH_FALLBACK knob at CALL time (not import time), so a
    test can flip it with os.environ without re-importing the module."""
    return os.environ.get(SSH_FALLBACK_ENV, "").strip().lower() not in SSH_FALLBACK_OFF_VALUES


def _stderr_tail(blob, limit=STDERR_EXCERPT_MAX):
    """The LAST non-empty line of a tool's own stderr, bounded — curl already
    said what went wrong ("curl: (60) SSL: no alternative certificate subject
    name matches target host name 'm.dajs.gov.cn'") and that sentence was being
    thrown away (Rule 15: a diagnostic the tool already wrote is not ours to
    discard). Empty string when there is nothing to quote."""
    if isinstance(blob, bytes):
        blob = blob.decode("utf-8", errors="replace")
    lines = [ln.strip() for ln in (blob or "").splitlines() if ln.strip()]
    if not lines:
        return ""
    # Prefer curl's OWN line ("curl: (60) SSL: ...") over the last line of
    # whatever else shares stderr: ssh writes X11-forwarding noise, and curl's
    # trailing hint line ("how to fix it, please visit the web page mentioned
    # above.") says nothing about the cause. The cause is the `curl: (NN)` line,
    # and that is the one a reader can act on.
    for ln in reversed(lines):
        if ln.startswith("curl:"):
            return ln[:limit]
    return lines[-1][:limit]


def _stderr_tail_phrase(blob):
    """` [<last stderr line>]` — or an empty string when there is none, so a
    message never grows a dangling bracket."""
    tail = _stderr_tail(blob)
    return f" [{tail}]" if tail else ""


def classify_curl_rc(rc, stderr_tail=""):
    """THE ONE curl-exit-code → (status, message) classification (Rule 14).

    curl's exit code is a CLOSED set and each code names a DIFFERENT thing to
    adjust (DNS / connectivity / timeout / certificate). Both legs route through
    here, so a code cannot be classified one way on the ssh side and another on
    the direct side — the defect this function exists to end was exactly that
    duplication, and its symptom was a certificate error reported as an
    unreachable jump host.

    `rc` may arrive as an int (a local process) or a str (the remote script's
    `RC:` marker); both shapes mean the same code."""
    try:
        code = int(str(rc).strip())
    except (TypeError, ValueError):
        code = -1
    said = f" [{stderr_tail}]" if stderr_tail else ""
    if code in CURL_RC_TLS_PEER:
        # The PEER's certificate/cipher was rejected. Nothing about the route
        # (jump host, ssh alias, SSH_HOST) can change a certificate — so this
        # message names none of it, and says what WOULD change the outcome.
        # No `-k` is ever added: pinning the host as unfetchable is honest, and
        # silently accepting an unverified certificate is the worse trade.
        return STATUS_TLS, (
            f"the target SITE refused our TLS certificate check (curl rc={code}){said} "
            f"— the connection was established, so this is the server's certificate, "
            f"not the network route; next step: try the parent/apex domain "
            f"(the certificate is often issued for the main host only, and "
            f"www.<domain> is the usual working spelling), or fetch a hostname the "
            f"certificate actually covers"
        )
    if code in CURL_RC_TLS_LOCAL:
        # OUR TLS material is unusable. Same status (no route can fix it, and a
        # route change would only reproduce it), DIFFERENT sentence: naming the
        # apex domain here would send the reader to the one thing that is fine.
        return STATUS_TLS, (
            f"this machine could not use its own TLS material (curl rc={code}){said} "
            f"— the server was not the problem, so another hostname will not help; "
            f"next step: check the local CA bundle this process reads "
            f"(CURL_CA_BUNDLE, or the system store) and the local certificate "
            f"and CRL files it names"
        )
    if code in CURL_RC_TLS_UNDETERMINED:
        # The handshake did not COMPLETE. That is not proof a certificate came
        # back, so it must not claim one — and it stays target/route-side,
        # because a handshake reset on one route is a failure another route can
        # genuinely fix (the reason the direct leg exists).
        return STATUS_UNREACHABLE_TARGET, (
            f"the TLS handshake did not complete (curl rc={code}){said} "
            f"— the cause is not determined from this code alone (a reset on the "
            f"way, a protocol mismatch, or a rejected cipher are all possible), "
            f"so this is reported as a connection failure rather than as a "
            f"certificate verdict"
        )
    if code == CURL_RC_TIMEOUT:
        return STATUS_TIMEOUT, f"timed out (curl rc={code}){said}"
    if code in CURL_RC_CONNECT_FAMILY:
        # Resolve/connect failed: the TARGET (or the local network) is
        # unreachable — a different claim from "the jump host is down", and a
        # different claim from "the tool did not run" (curl DID run).
        return STATUS_UNREACHABLE_TARGET, (
            f"could not reach the target host (curl rc={code}){said}"
        )
    if code == 0:
        return STATUS_OK, ""
    # An unrecognised code is NOT evidence about the target, so it stays in the
    # "we cannot attribute this" bucket rather than borrowing either verdict.
    return STATUS_UNAVAILABLE, f"unclassified curl failure (curl rc={code}){said}"


def _ssh_unusable_diagnosis(status, msg):
    """Rewrite a TRANSPORT failure into a message that names the actual
    configuration lever (Rule 15: no silent failure).

    THE GUARD IS THE POINT. "the ssh jump host is unreachable" and "set
    SSH_HOST" are a claim about THIS MACHINE's configuration, so they may only
    be stated when the evidence supports them — i.e. when the ssh process
    itself (not the remote curl) is what failed. A status outside
    DIAGNOSABLE_STATUSES returns the original message untouched: a TLS verdict,
    a target-side connect failure or an HTTP verdict are facts that an SSH_HOST
    change cannot alter, so pointing a reader at that knob is advice that cannot
    work — and it is worse than saying nothing, because the reader acts on it."""

    if status not in DIAGNOSABLE_STATUSES:
        return msg
    return (
        f"{msg} — the ssh jump host {SSH_HOST!r} is unreachable, so the ssh route "
        f"is unavailable on this machine (it is CONFIGURATION, not a constant: set "
        f"{SSH_HOST_ENV}=<your jump host> to use one, or leave it unset to run "
        f"direct-only)"
    )


def main():
    # --cov-mark-route is a TEST hook, not a fetch: with it, main() resolves
    # the geo route for each given URL and prints "<url>|<route>" per probe,
    # then exits — zero network, zero subprocess. The contract suite asserts
    # the direct/ssh + SSRF routing on REAL _pick_route logic, not a stub.
    if "--cov-mark-route" in sys.argv:
        i = sys.argv.index("--cov-mark-route")
        urls = sys.argv[i + 1:]
        if "--" in urls:
            urls = urls[:urls.index("--")]
        for u in urls:
            try:
                print("%s|%s" % (u, _pick_route(u)))
            except Exception as e:  # never crash the probe
                print("%s|ERROR:%s" % (u, e))
        return

    signal.signal(signal.SIGPIPE, signal.SIG_DFL)  # | head 友好退出
    ap = argparse.ArgumentParser(
        description="Fetch a URL and return cleaned full text (search/fetch split — the read side)."
    )
    ap.add_argument("url", help="http(s) URL to fetch, e.g. a web_search result URL")
    ap.add_argument("--max-chars", type=int, default=DEFAULT_MAX_CHARS,
                    help=f"max cleaned-text chars (default {DEFAULT_MAX_CHARS})")
    ap.add_argument("--max-time", type=int, default=DEFAULT_MAX_TIME,
                    help=f"remote curl --max-time seconds (default {DEFAULT_MAX_TIME})")
    args = ap.parse_args()

    start = time.monotonic()
    max_chars = max(MIN_MAX_CHARS, min(args.max_chars, MAX_MAX_CHARS))
    max_time = max(1, min(args.max_time, MAX_MAX_TIME))
    url = args.url.strip()

    payload = {"status": STATUS_UNAVAILABLE, "url": url, "chars": 0,
               "truncated": False, "content": "", "elapsed_ms": 0}

    ok, err = validate_url(url)
    if not ok:
        payload["status"] = STATUS_ERROR
        payload["message"] = err
    else:
        route = _pick_route(url)
        route_note = ""
        if route == "direct":
            status, body, msg = _direct_fetch(url, max_time)
            if status != STATUS_OK:
                # direct path failed → never silently fall back for geo reasons;
                # report the failure so the LLM knows the content is absent.
                payload["status"] = status
                payload["message"] = msg + " (direct route)"
                payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
                print(json.dumps(payload, ensure_ascii=False))
                return
        else:
            status, body, msg = _ssh_fetch(url, max_time)
            if status in SSH_UNUSABLE_STATUSES:
                # The JUMP HOST itself is unusable (no ssh alias here, DNS, or a
                # transport timeout) — not a verdict about the URL. That is the
                # configuration defect this fallback closes: a host with no
                # `searchbot` could read no page at all. Degrade to the direct leg
                # that already exists (no new path), KEEP the trace in `message`
                # (Rule 15), and gate it on the knob so an operator can hold the
                # historical strict behaviour.
                diagnosis = _ssh_unusable_diagnosis(status, msg)
                if not _ssh_fallback_enabled():
                    payload["status"] = status
                    payload["message"] = (
                        diagnosis + f"; {SSH_FALLBACK_ENV}=0 disables the direct "
                        f"fallback, so nothing was fetched"
                    )
                    payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
                    print(json.dumps(payload, ensure_ascii=False))
                    return
                if not _direct_leg_permitted(url):
                    # SSRF HARD GATE, held across the degradation: a localhost /
                    # private / link-local target is routed to ssh precisely so
                    # the direct leg can never reach an internal service, and a
                    # fallback is not a licence to relax that. Refused by name.
                    # (Returns here: the shared tail below would overwrite the
                    # message with the raw ssh text and drop the gate's name.)
                    payload["status"] = status
                    payload["message"] = (
                        f"{diagnosis}; the direct fallback was NOT attempted — "
                        f"this URL names a localhost/private address, which the "
                        f"direct leg is forbidden to fetch (SSRF gate)"
                    )
                    payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
                    print(json.dumps(payload, ensure_ascii=False))
                    return
                else:
                    f_status, f_body, f_msg = _direct_fetch(url, max_time)
                    status, body, msg = f_status, f_body, f_msg
                    if f_status == STATUS_OK:
                        route_note = f"[ssh route unusable: {diagnosis}; fell back to direct — geo may differ from the jump host]"
                    else:
                        # BOTH legs failed. Name that honestly — "ssh failed" alone
                        # sends the reader looking for a URL problem when the real
                        # one is a missing jump host (and, without one, the geo
                        # route it was selected for is simply not available).
                        payload["status"] = f_status
                        payload["message"] = (
                            f"{diagnosis}; the direct fallback also failed ({f_msg}) "
                            f"— this URL was routed to the jump host for geo "
                            f"correctness, which is not available on this machine "
                            f"until {SSH_HOST_ENV} names a reachable one"
                        )
                        payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
                        print(json.dumps(payload, ensure_ascii=False))
                        return
        if status == STATUS_OK:
            if looks_binary(body):
                payload["status"] = STATUS_ERROR
                payload["message"] = "body is not text (binary content)"
            else:
                if isinstance(body, bytes):
                    body = body.decode("utf-8", errors="replace")
                text = clean_html(body)
                truncated = len(text) > max_chars
                if truncated:
                    text = text[:max_chars] + TRUNCATION_MARKER
                payload["status"] = STATUS_OK
                payload["chars"] = len(text)
                payload["truncated"] = truncated
                payload["content"] = text
                if msg:
                    payload["message"] = f"content-type: {msg}"
                if route_note:
                    payload["message"] = f"{route_note} {payload['message']}"
        else:
            payload["status"] = status
            payload["message"] = msg

    payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
    json.dump(payload, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
