#!/usr/bin/env python3
"""Regression guard for github_search.py's curl-exit-code diagnosis.

THE DEFECT THIS PINS (measured 2026-12-01, before the fix)
----------------------------------------------------------
`_ssh_fetch` had ONE failure signal: the remote script's `@@HTTP:<code>` marker,
where `%{http_code}` reports the single literal `000` for a certificate refusal
(rc=60), a DNS failure (rc=6), a refused connection (rc=7) AND a timeout (rc=28).
The local side then mapped `000` onto `timeout` and never read `proc.stderr`, so
a site whose TLS certificate does not cover the requested hostname was reported
as

    TLS timeout 000            # https://m.dajs.gov.cn/...
    DNS timeout 000            # https://no-such-host.invalid/

— the same two words for two different remedies, and no cause anywhere.

THE FIX, and what this file measures about it:

  1. the REMOTE script returns curl's exit code (`@@HTTP:<code> RC:<rc>`), and
     the marker SHAPE is asserted against the real REMOTE_SCRIPT text, so a
     future edit that drops `RC:` turns this suite red instead of silently
     restoring the defect;
  2. the rc is classified by `curl_rc.classify` — the SHARED mapping — and the
     suite fails if github_search.py grows a second copy of the `if rc == 60`
     shape (Rule 14: one definition, or the legs drift);
  3. DRIFT: every code `curl_rc` classifies is compared, status and message,
     against `web_fetch.classify_curl_rc` — the other leg's copy. A divergence
     between the two is exactly the defect class `curl_rc` exists to end, so it
     is a red here;
  4. DRIFT (the other direction): every status `curl_rc` declares is asserted to
     be declared in Go's `internal/tools/websearch.go`, so the script and the
     tool payload cannot speak different vocabularies;
  5. the CALLER renders `<status>: <message>`, never the bare `000`.

Zero network, zero subprocess: `subprocess.run` is stubbed and the responses are
the exact stdout/stderr shapes measured on the real jump host.

Run: python3 plugins/websearch/tests/test_github_search_curl_rc.py -v
Env: GITHUB_SEARCH_SCRIPT=<path> selects the script under test (the red-proof
     harness points it at a pre-fix revision; default ../scripts/github_search.py).
"""
import importlib.util
import os
import re
import sys
import unittest
from unittest import mock

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPTS = os.path.normpath(os.path.join(HERE, "..", "scripts"))
REPO = os.path.normpath(os.path.join(HERE, "..", "..", ".."))
DEFAULT_SCRIPT = os.path.join(SCRIPTS, "github_search.py")
SCRIPT = os.environ.get("GITHUB_SEARCH_SCRIPT") or DEFAULT_SCRIPT


def load_module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


gh = load_module("gh_under_test", SCRIPT)
# The SHARED mapping (imported from beside the script, as the script does), and
# the other leg's copy for the drift arm. Both are the repo copies, never the
# deployed ones under $HOME.
curl_rc = load_module("curl_rc_under_test", os.path.join(SCRIPTS, "curl_rc.py"))
web_fetch = load_module("webfetch_under_test", os.path.join(SCRIPTS, "web_fetch.py"))

# The measured real-world shapes, verbatim from the jump host (2026-12-01):
# curl's own line is what a reader can act on, and the trailing hint line is the
# one that says nothing about the cause.
TLS_HOST = "m.dajs.gov.cn"
TLS_STDERR = (
    "X11 forwarding request failed on channel 0\n"
    f"curl: (60) SSL: no alternative certificate subject name matches target "
    f"host name '{TLS_HOST}'\n"
    "More details here: https://curl.se/docs/sslcerts.html\n"
    "curl failed to verify the legitimacy of the server and therefore could not\n"
    "establish a secure connection to it. To learn more about this situation and\n"
    "how to fix it, please visit the web page mentioned above.\n"
)
DNS_HOST = "this-host-does-not-exist-xyz.invalid"
DNS_STDERR = f"curl: (6) Could not resolve host: {DNS_HOST}\n"


class FakeProc(object):
    def __init__(self, returncode=0, stdout="", stderr=""):
        self.returncode = returncode
        self.stdout = stdout
        self.stderr = stderr


def stub_fetch(stdout, stderr="", returncode=0):
    """Answer `_ssh_fetch` as the REAL ssh round-trip would, with the given
    remote payload already merged into stdout."""
    return mock.patch.object(gh.subprocess, "run",
                             return_value=FakeProc(returncode, stdout, stderr))


class RemoteScriptShape(unittest.TestCase):
    """The marker is the only channel curl's exit code has. Assert the real
    REMOTE_SCRIPT text, not a copy of it."""

    def test_the_remote_script_returns_curl_exit_code(self):
        self.assertIn("RC:$rc", gh.REMOTE_SCRIPT,
                      "REMOTE_SCRIPT must echo curl's exit code: `%{http_code}` "
                      "collapses rc 6/7/28/60 into the single literal 000")
        # Both branches (with and without a token) must capture $?.
        self.assertEqual(
            gh.REMOTE_SCRIPT.count("rc=$?"), 2,
            "BOTH curl branches must capture its exit code — one branch left "
            "uncaptured is how the token path would keep the old behaviour")
        self.assertIn("@@HTTP:$c RC:$rc", gh.REMOTE_SCRIPT)

    def test_an_empty_token_does_not_make_the_remote_script_abort(self):
        # `set -u` + `$2` unbound printed a noise line onto the very stderr the
        # diagnosis is read from, on every unauthenticated call.
        self.assertNotIn('"$2"', gh.REMOTE_SCRIPT,
                         "the token argument is OPTIONAL (absent GITHUB_TOKEN ⇒ "
                         "`bash -s <url>` passes one arg); `${2:-}` is the shape")


class Classification(unittest.TestCase):
    """_ssh_fetch must turn the marker's rc into the shared verdict."""

    def test_certificate_refusal_is_tls_and_quotes_curl(self):
        with stub_fetch("@@HTTP:000 RC:60\n", TLS_STDERR):
            st, body, msg = gh._ssh_fetch(f"https://{TLS_HOST}/art/x.html")
        self.assertEqual(st, curl_rc.STATUS_TLS, msg)
        self.assertEqual(body, "")
        self.assertIn("rc=60", msg)
        self.assertIn(TLS_HOST, msg, "curl's own sentence names the hostname the "
                                     "certificate failed to cover — it must survive")
        # The lever for a peer certificate is the HOSTNAME, never the jump host:
        # an SSH_HOST change cannot alter a certificate.
        self.assertNotIn(gh.SSH_HOST, msg,
                         "a certificate verdict must not name SSH_HOST — that is "
                         "a lever that cannot work")

    def test_dns_failure_is_unreachable_target_and_names_the_host(self):
        with stub_fetch("@@HTTP:000 RC:6\n", DNS_STDERR):
            st, _, msg = gh._ssh_fetch(f"https://{DNS_HOST}/")
        self.assertEqual(st, curl_rc.STATUS_UNREACHABLE_TARGET, msg)
        self.assertIn(DNS_HOST, msg)
        self.assertIn("rc=6", msg)

    def test_the_two_failures_do_not_collapse_into_one_line(self):
        """The acceptance criterion itself: before the fix both of these were
        `('timeout', '', '000')` — identical, and wrong for both."""
        with stub_fetch("@@HTTP:000 RC:60\n", TLS_STDERR):
            tls_line = gh._ssh_fetch(f"https://{TLS_HOST}/art/x.html")
        with stub_fetch("@@HTTP:000 RC:6\n", DNS_STDERR):
            dns_line = gh._ssh_fetch(f"https://{DNS_HOST}/")
        self.assertNotEqual(tls_line[0], dns_line[0])
        self.assertNotEqual(tls_line[2], dns_line[2])

    def test_refused_connection_and_timeout_are_distinct(self):
        with stub_fetch("@@HTTP:000 RC:7\n", "curl: (7) Failed to connect\n"):
            st7, _, msg7 = gh._ssh_fetch("https://10.255.255.1/")
        with stub_fetch("@@HTTP:000 RC:28\n", "curl: (28) Operation timed out\n"):
            st28, _, _ = gh._ssh_fetch("https://10.255.255.1/")
        self.assertEqual(st7, curl_rc.STATUS_UNREACHABLE_TARGET, msg7)
        self.assertEqual(st28, curl_rc.STATUS_TIMEOUT)
        self.assertNotEqual(st7, st28)

    def test_timeout_with_an_http_code_already_captured_is_still_a_timeout(self):
        """A --max-time expiry can arrive with `%{http_code}` already 200 (a slow
        body). Keying the timeout off `code == "000"` would call that a success."""
        with stub_fetch("@@HTTP:200 RC:28\n", "curl: (28) Operation timed out\n"):
            st, body, _ = gh._ssh_fetch("https://example.com/slow")
        self.assertEqual(st, curl_rc.STATUS_TIMEOUT)
        self.assertEqual(body, "")

    def test_success_is_ok_with_the_body_intact(self):
        payload = '<html><body>hello</body></html>'
        with stub_fetch("@@HTTP:200 RC:0\n" + payload):
            st, body, code = gh._ssh_fetch("https://example.com/")
        self.assertEqual(st, curl_rc.STATUS_OK)
        self.assertEqual(body, payload)
        self.assertEqual(code, "200")

    def test_a_marker_without_rc_is_reported_never_guessed(self):
        # This is what an un-updated deployed script sends. The defect must be
        # NAMED (Rule 15) rather than silently re-mapped onto a verdict.
        with stub_fetch("@@HTTP:000\n", TLS_STDERR):
            st, _, msg = gh._ssh_fetch("https://example.com/")
        self.assertEqual(st, curl_rc.STATUS_UNAVAILABLE)
        self.assertIn("no RC:", msg)

    def test_ssh_itself_failing_is_reported_with_its_rc(self):
        with stub_fetch("", "", returncode=255):
            st, _, msg = gh._ssh_fetch("https://example.com/")
        self.assertEqual(st, curl_rc.STATUS_UNAVAILABLE)
        self.assertIn("rc=255", msg)


class StderrExcerpt(unittest.TestCase):
    def test_curl_line_wins_over_the_trailing_hint(self):
        got = curl_rc.stderr_excerpt(TLS_STDERR)
        self.assertTrue(got.startswith("curl: (60)"), got)
        self.assertIn(TLS_HOST, got)

    def test_empty_stderr_yields_no_dangling_bracket(self):
        with stub_fetch("@@HTTP:000 RC:60\n", ""):
            _, _, msg = gh._ssh_fetch("https://example.com/")
        self.assertNotIn("[]", msg)

    def test_bytes_stderr_is_read_not_crashed(self):
        self.assertIn(TLS_HOST, curl_rc.stderr_excerpt(TLS_STDERR.encode()))


class NoSecondMapping(unittest.TestCase):
    """Rule 14: the mapping has ONE definition. A literal `rc == 60` in the
    script under test is a second copy, and a second copy is the bug."""

    def test_the_script_routes_through_the_shared_classifier(self):
        with open(SCRIPT, "r") as fh:
            src = fh.read()
        self.assertIn("curl_rc.classify", src)
        self.assertIn("curl_rc.stderr_excerpt", src)
        # No numeric curl-code comparison in the CODE: codes belong to the
        # classifier. Comments are stripped first — prose that QUOTES the shape
        # (this file's own docstring does, and so does the script's) is not a
        # second copy of the mapping.
        code_only = "\n".join(ln.split("#", 1)[0] for ln in src.splitlines())
        banned = re.findall(r"\brc\s*==\s*\d+", code_only)
        self.assertEqual(banned, [],
                         f"github_search.py compares a curl code inline ({banned}); "
                         f"the mapping lives in curl_rc.py")


class CallerRendersStatus(unittest.TestCase):
    def test_api_message_names_the_status_not_the_bare_000(self):
        with stub_fetch("@@HTTP:000 RC:60\n", TLS_STDERR):
            _, err = gh.api_search("repositories", "modernc sqlite", 3)
        self.assertIn(curl_rc.STATUS_TLS, err)
        self.assertIn("rc=60", err)
        self.assertNotIn("github api 000", err)
        self.assertNotIn("github api timeout", err)

    def test_web_message_names_the_status_too(self):
        with stub_fetch("@@HTTP:000 RC:6\n", DNS_STDERR):
            _, err = gh.web_search("issues", "modernc sqlite", 3)
        self.assertIn(curl_rc.STATUS_UNREACHABLE_TARGET, err)
        self.assertIn(DNS_HOST, err)


class DriftAgainstWebFetch(unittest.TestCase):
    """The OTHER leg still carries its own copy (web_fetch.py, being reworked in
    parallel). A divergence between the two copies is the exact defect class the
    shared module exists to end, so it fails here rather than in the field."""

    def test_every_code_classifies_identically(self):
        for code in curl_rc.CLASSIFIED_CODES:
            with self.subTest(rc=code):
                mine = curl_rc.classify(code)
                theirs = web_fetch.classify_curl_rc(code)
                self.assertEqual(
                    mine, theirs,
                    f"rc={code}: curl_rc says {mine!r}, web_fetch says {theirs!r} — "
                    f"the two legs must not disagree about one curl code")

    def test_the_excerpt_rule_agrees(self):
        for blob in (TLS_STDERR, DNS_STDERR, "", "line one\nline two\n"):
            with self.subTest(blob=blob[:20]):
                self.assertEqual(curl_rc.stderr_excerpt(blob),
                                 web_fetch._stderr_tail(blob))


class DriftAgainstGoVocabulary(unittest.TestCase):
    """The status strings the scripts print are the ones Go declares
    (internal/tools/websearch.go `WebSearchStatus*`) — one vocabulary, or the
    tool payload and the script speak two languages."""

    GO_SRC = os.path.join(REPO, "internal", "tools", "websearch.go")

    # Statuses Go DECLARES for the fetch leg — the authority for these, and the
    # script must spell them the same way. `timeout` is deliberately out of that
    # set: Go has no constant for it because no Go comparison branches on it (it
    # is passed straight through from the script), while the PLUGIN side — every
    # script, web_fetch.py included — carries it. So the vocabulary is checked in
    # two halves and neither half may claim the other's word.
    GO_OWNS = {"tls", "unreachable-target", "ok", "unavailable"}
    PLUGIN_OWNS = {"timeout"}

    def test_declared_statuses_exist_in_go(self):
        with open(self.GO_SRC, "r") as fh:
            go_src = fh.read()
        declared = set(re.findall(r'WebSearchStatus\w+\s*=\s*"([^"]+)"', go_src))
        self.assertTrue(declared, "parsed no WebSearchStatus constants from Go — "
                                  "the parse, not the vocabulary, changed")
        mine = {v for k, v in vars(curl_rc).items()
                if k.startswith("STATUS_") and isinstance(v, str)}
        self.assertTrue(mine)
        missing = {s for s in mine & self.GO_OWNS if s not in declared}
        self.assertEqual(missing, set(),
                         f"curl_rc spells {missing}, internal/tools/websearch.go "
                         f"declares {sorted(declared)}")

    def test_the_plugin_owned_timeout_word_is_the_one_every_script_uses(self):
        with open(os.path.join(SCRIPTS, "web_fetch.py"), "r") as fh:
            self.assertIn(f'STATUS_TIMEOUT = "{curl_rc.STATUS_TIMEOUT}"', fh.read())
        self.assertEqual(curl_rc.STATUS_TIMEOUT in self.GO_OWNS, False,
                         "Go does not declare `timeout`; if it starts to, this "
                         "suite must be told rather than guess")


if __name__ == "__main__":
    unittest.main(verbosity=2)
