"""curl exit code -> (status, message) — THE ONE classification for the plugin
scripts (Rule 14: a shared mapping has exactly ONE definition).

WHY THIS FILE EXISTS
--------------------
`curl`'s exit code is a CLOSED set and each code names a DIFFERENT thing to
adjust (DNS / connectivity / timeout / certificate). Two shells of the same
mapping — one per script — is how "fixed here, forgotten there" happens, and
that failure is measured, not hypothetical: `web_fetch.py` classified rc=60 as
`tls` while `github_search.py` carried no rc at all and reported a certificate
refusal as `timeout 000` (the same literal for rc 6, 7, 28 and 60).

The vocabulary below is NOT invented here — it is the status set Go's
`internal/tools/websearch.go` declares (`WebSearchStatus*`), so a script's
verdict and the tool's payload speak one language. The drift is checked, not
trusted: `plugins/websearch/tests/test_github_search_curl_rc.py` reads the Go
file's constants and fails if a status here is not declared there, and it also
compares every verdict against `web_fetch.classify_curl_rc` (which still owns
its own copy until 01a23061 lands — a divergence between the two IS the defect
this module exists to end, so the suite turns red on it).

SHAPE
-----
    classify(rc, stderr_tail="") -> (status, message)

`rc` may arrive as an int (a local process) or a str (a remote script's `RC:`
marker) — both mean the same code. `stderr_tail` is whatever the tool already
wrote; `stderr_excerpt` extracts the line worth quoting (curl's own `curl: (60)
...` sentence, not the trailing hint that says nothing about the cause).
"""
import re

# ---------------------------------------------------------------------------
# Status vocabulary — the SAME values Go declares in internal/tools/websearch.go
# (checked by the test, never assumed). Only the ones a curl exit code can
# produce are defined; `blocked` / `truncated` / `unparsable` are HTTP/body-side
# verdicts and a transport code never yields them.
# ---------------------------------------------------------------------------
STATUS_OK = "ok"
STATUS_TIMEOUT = "timeout"
STATUS_UNAVAILABLE = "unavailable"
# The TLS layer refused us and the ROUTE is not the cause: the peer's
# certificate/cipher, or our own CA/cert/CRL material. It is its own status
# because it is its own FACT — the connection was established and a certificate
# came back, which is positive evidence the route WORKED.
STATUS_TLS = "tls"
# The TARGET (or the network to it) could not be reached: resolve/connect
# failure, or a handshake that did not complete. THE TOOL RAN.
STATUS_UNREACHABLE_TARGET = "unreachable-target"

# ---------------------------------------------------------------------------
# curl exit codes — transcribed from `man curl` EXIT CODES, never from memory.
# ---------------------------------------------------------------------------
CURL_RC_OK = 0
CURL_RC_HOST_RESOLVE = 6      # cannot resolve host
CURL_RC_CONNECT = 7           # failed to connect() to host or proxy
CURL_RC_TIMEOUT = 28          # operation timeout (--max-time)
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

# The TLS family is SPLIT BY WHERE THE FAULT IS, not by "it mentions SSL": the
# three groups have three different levers, and two of them are not the target.
#   PEER          the server's certificate/cipher was rejected -> lever: HOSTNAME
#   LOCAL         OUR certificate/CA bundle/CRL is unusable   -> lever: local TLS material
#   UNDETERMINED  the handshake did not complete — no proof a certificate came
#                 back, so it must not borrow the peer group's sentence
CURL_RC_TLS_PEER = frozenset({
    CURL_RC_TLS_PEER_CERT, CURL_RC_TLS_CIPHER, CURL_RC_TLS_UNTRUSTED,
    CURL_RC_TLS_ISSUER, CURL_RC_TLS_PINNED_KEY, CURL_RC_TLS_STATUS,
})
CURL_RC_TLS_LOCAL = frozenset({
    CURL_RC_TLS_LOCAL_CERT, CURL_RC_TLS_ENGINE, CURL_RC_TLS_CA_READ,
    CURL_RC_TLS_CRL, CURL_RC_TLS_FTP_LEVEL,
})
CURL_RC_TLS_UNDETERMINED = frozenset({CURL_RC_TLS_HANDSHAKE, CURL_RC_TLS_SHUTDOWN})
CURL_RC_TLS_FAMILY = CURL_RC_TLS_PEER | CURL_RC_TLS_LOCAL
CURL_RC_CONNECT_FAMILY = frozenset({CURL_RC_HOST_RESOLVE, CURL_RC_CONNECT})

# Every code this module has a verdict for — the drift test iterates it.
CLASSIFIED_CODES = tuple(sorted(
    CURL_RC_TLS_FAMILY | CURL_RC_TLS_UNDETERMINED | CURL_RC_CONNECT_FAMILY
    | {CURL_RC_OK, CURL_RC_TIMEOUT}
))

STDERR_EXCERPT_MAX = 300      # bytes of curl's own words carried into a message
_CURL_LINE_RE = re.compile(r"^curl:", re.I)


def stderr_excerpt(blob, limit=STDERR_EXCERPT_MAX):
    """The one stderr line worth quoting, bounded — or "" when there is none.

    curl already said what went wrong ("curl: (60) SSL: no alternative
    certificate subject name matches target host name 'm.dajs.gov.cn'"), and
    that sentence is the whole diagnosis. PREFER the line that starts with
    `curl:` over the last line of whatever else shares stderr: curl ends its
    certificate failure with a hint line ("...please visit the web page
    mentioned above") that names no cause at all, and ssh writes X11-forwarding
    noise onto the same stream.
    """
    if isinstance(blob, bytes):
        blob = blob.decode("utf-8", errors="replace")
    lines = [ln.strip() for ln in (blob or "").splitlines() if ln.strip()]
    if not lines:
        return ""
    for ln in reversed(lines):
        if _CURL_LINE_RE.match(ln):
            return ln[:limit]
    return lines[-1][:limit]


def _said(stderr_tail):
    return f" [{stderr_tail}]" if stderr_tail else ""


def classify(rc, stderr_tail=""):
    """curl exit code -> (status, message). THE ONE mapping (Rule 14).

    An unrecognised code is NOT evidence about the target, so it stays in the
    "cannot attribute this" bucket rather than borrowing either verdict.
    """
    try:
        code = int(str(rc).strip())
    except (TypeError, ValueError):
        code = -1
    said = _said(stderr_tail)
    if code in CURL_RC_TLS_PEER:
        # The PEER's certificate/cipher was rejected. Nothing about the route
        # (jump host, ssh alias, SSH_HOST) can change a certificate, so this
        # message names none of it. No `-k` is ever added: silently accepting an
        # unverified certificate is the worse trade.
        return STATUS_TLS, (
            f"the target SITE refused our TLS certificate check (curl rc={code}){said} "
            f"— the connection was established, so this is the server's certificate, "
            f"not the network route; next step: try the parent/apex domain "
            f"(the certificate is often issued for the main host only, and "
            f"www.<domain> is the usual working spelling), or fetch a hostname the "
            f"certificate actually covers"
        )
    if code in CURL_RC_TLS_LOCAL:
        # OUR TLS material is unusable — same status (no route can fix it),
        # DIFFERENT sentence: naming the apex domain here would send the reader
        # to the one thing that is fine.
        return STATUS_TLS, (
            f"this machine could not use its own TLS material (curl rc={code}){said} "
            f"— the server was not the problem, so another hostname will not help; "
            f"next step: check the local CA bundle this process reads "
            f"(CURL_CA_BUNDLE, or the system store) and the local certificate "
            f"and CRL files it names"
        )
    if code in CURL_RC_TLS_UNDETERMINED:
        # The handshake did not COMPLETE: not proof a certificate came back, so
        # it must not claim one — and a reset on one route is a failure another
        # route can genuinely fix.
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
        return STATUS_UNREACHABLE_TARGET, (
            f"could not reach the target host (curl rc={code}){said}"
        )
    if code == CURL_RC_OK:
        return STATUS_OK, ""
    return STATUS_UNAVAILABLE, f"unclassified curl failure (curl rc={code}){said}"


def status_phrase(status, message):
    """`<status>: <message>` — the shape a CALLER renders.

    A caller that printed the raw http_code (`github api 000`) named no cause:
    `000` is one literal for a certificate refusal, a DNS failure, a refused
    connection and a timeout. The status is the part a reader can act on, so it
    rides in front of the sentence that explains it."""
    return f"{status}: {message}" if message else status
