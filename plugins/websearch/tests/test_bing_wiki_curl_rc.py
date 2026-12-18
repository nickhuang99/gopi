#!/usr/bin/env python3
"""bing_search.py / wiki_search.py: curl's EXIT CODE must reach the verdict.

THE DEFECT THIS FILE PINS (measured 2026-12-01 on the jump host)

Both legs still carried the pre-fix shape `web_fetch.py`/`github_search.py`
were already repaired out of:

  * the REMOTE script never returned curl's `$?`, only `%{http_code}` — and
    `%{http_code}` reports the single literal `000` for a certificate refusal
    (rc=60), a DNS failure (rc=6), a refused connection (rc=7) AND a timeout
    (rc=28). bing additionally renamed rc=28 to `ERR:000` and mapped `000` to
    `timeout`;
  * bing's caller read `fetch_en(q, count)[0]`, throwing away the
    `forced_status`/`forced_msg` that `fetch_en` had ALREADY computed, so even
    a repaired `fetch_en` could not reach the payload;
  * wiki read the code out of `@@HTTP:` and raised
    `wikipedia API HTTP 0 via searchbox` for every one of those four causes.

So two URLs with two different remedies produced one and the same sentence, and
neither sentence named the cause. Measured identical-input evidence:

    TLS refusal   rc=60  %{http_code}=000  → same downstream words as
    DNS failure   rc=6   %{http_code}=000      a DNS failure

THE FIX, and what this file measures about it:

  1. each REMOTE script returns the exit code (`@@SRC:<code> RC:<rc>` for bing,
     `@@HTTP:<code> RC:<rc>` for wiki), asserted against the REAL script text,
     so a future edit that drops `RC:` turns this suite red instead of silently
     restoring the defect;
  2. the rc is classified by `curl_rc.classify` — the SHARED mapping (Rule 14:
     one definition; a second `if rc == 60` in either leg is the defect);
  3. the bing CALL SITE is driven end-to-end through `main()`, so a `[0]`-only
     read (the :495 defect) fails here even when `fetch_en` is already right;
  4. rc=60 and rc=6 must produce DIFFERENT sentences, and the rc=60 one must
     not name the route (jump host / unreachable / SSH_HOST): a certificate is
     not a route, and pointing a reader at the route sends them to change the
     one thing that is fine;
  5. a normal response still comes back `ok` with the body intact — a new
     status must not contaminate the healthy path.

Zero network, zero subprocess: `subprocess.run` is stubbed and the payloads are
the exact stdout/stderr shapes curl writes on this host (measured, verbatim).

Run: python3 plugins/websearch/tests/test_bing_wiki_curl_rc.py -v
Env: BING_SEARCH_SCRIPT / WIKI_SEARCH_SCRIPT select the scripts under test (the
     red-proof harness points them at a pre-fix copy; default ../scripts/...).
"""
import contextlib
import importlib.util
import io
import json
import os
import sys
import unittest
import urllib.error
from unittest import mock

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPTS = os.path.normpath(os.path.join(HERE, "..", "scripts"))
BING_SCRIPT = os.environ.get("BING_SEARCH_SCRIPT") or os.path.join(SCRIPTS, "bing_search.py")
WIKI_SCRIPT = os.environ.get("WIKI_SEARCH_SCRIPT") or os.path.join(SCRIPTS, "wiki_search.py")
CURL_RC_SCRIPT = os.path.join(SCRIPTS, "curl_rc.py")


def load_module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


bing = load_module("bing_under_test", BING_SCRIPT)
wiki = load_module("wiki_under_test", WIKI_SCRIPT)
curl_rc = load_module("curl_rc_under_test", CURL_RC_SCRIPT)

# The measured real-world shapes, verbatim from this host (2026-12-01):
#   $ curl -sS -L --max-time 8 https://self-signed.badssl.com/
#   curl: (60) SSL certificate problem: self-signed certificate
#   $ curl -sS -L --max-time 8 https://no-such-host.invalid/
#   curl: (6) Could not resolve host: no-such-host.invalid
TLS_HOST = "self-signed.badssl.com"
TLS_STDERR = (
    "X11 forwarding request failed on channel 0\n"
    f"curl: (60) SSL certificate problem: self-signed certificate\n"
    "More details here: https://curl.se/docs/sslcerts.html\n"
)
DNS_HOST = "no-such-host.invalid"
DNS_STDERR = f"curl: (6) Could not resolve host: {DNS_HOST}\n"

# The rc=60 sentence must not name the ROUTE: a certificate is the server's
# statement about a hostname, and no jump host / ssh alias can change it.
ROUTE_WORDS = ("jump host", "unreachable", "SSH_HOST")

OK_HTML = ('<html><body><li class="b_algo"><h2><a href="https://example.com/x">'
           'hermes agent framework</a></h2><div class="b_caption"><p>a snippet about '
           'hermes agent</p></div></li></body></html>')


class FakeProc(object):
    def __init__(self, returncode=0, stdout="", stderr=""):
        self.returncode = returncode
        self.stdout = stdout
        self.stderr = stderr


def stub_ssh(stdout, stderr="", returncode=0):
    return mock.patch.object(bing.subprocess, "run",
                             return_value=FakeProc(returncode, stdout, stderr))


def stub_ssh_wiki(stdout, stderr="", returncode=0):
    return mock.patch.object(wiki.subprocess, "run",
                             return_value=FakeProc(returncode, stdout, stderr))


# ---------------------------------------------------------------------------
# bing_search.py
# ---------------------------------------------------------------------------
class BingRemoteScriptShape(unittest.TestCase):
    """The marker is the only channel curl's exit code has. Assert the REAL
    script text — a copy of it would pass after the script changed."""

    def test_bing_remote_script_returns_curl_exit_code(self):
        self.assertIn("RC:$rc", bing.REMOTE_SCRIPT,
                      "bing REMOTE_SCRIPT must echo curl's exit code: "
                      "`%{http_code}` collapses rc 6/7/28/60 into `000`")
        self.assertIn("@@SRC:", bing.REMOTE_SCRIPT,
                      "bing REMOTE_SCRIPT must emit the @@SRC:<http_code> RC:<rc> "
                      "marker line the local side parses; the body alone carries "
                      "no code at all")


class BingVerdict(unittest.TestCase):

    def test_bing_certificate_refusal_is_tls_and_quotes_curl(self):
        with stub_ssh(f"@@SRC:000 RC:{curl_rc.CURL_RC_TLS_UNTRUSTED}\n", TLS_STDERR):
            _html, status, msg = bing.fetch_en("hermes agent", 5)
        self.assertEqual(status, curl_rc.STATUS_TLS,
                         f"rc=60 must be {curl_rc.STATUS_TLS}, got {status!r}: {msg}")
        self.assertIn("certificate", msg.lower())
        self.assertIn("curl: (60)", msg,
                      "curl's own sentence is the whole diagnosis — it must survive")
        for word in ROUTE_WORDS:
            self.assertNotIn(word, msg,
                             f"an rc=60 message must not name the route ({word!r}): "
                             f"changing the jump host cannot change a certificate")

    def test_bing_dns_failure_is_unreachable_target_and_names_the_host(self):
        with stub_ssh(f"@@SRC:000 RC:{curl_rc.CURL_RC_HOST_RESOLVE}\n", DNS_STDERR):
            _html, status, msg = bing.fetch_en("hermes agent", 5)
        self.assertEqual(status, curl_rc.STATUS_UNREACHABLE_TARGET, msg)
        self.assertIn(DNS_HOST, msg)

    def test_bing_the_two_failures_do_not_collapse_into_one_line(self):
        with stub_ssh(f"@@SRC:000 RC:{curl_rc.CURL_RC_TLS_UNTRUSTED}\n", TLS_STDERR):
            _h1, s1, m1 = bing.fetch_en("hermes agent", 5)
        with stub_ssh(f"@@SRC:000 RC:{curl_rc.CURL_RC_HOST_RESOLVE}\n", DNS_STDERR):
            _h2, s2, m2 = bing.fetch_en("hermes agent", 5)
        self.assertNotEqual((s1, m1), (s2, m2),
                            "rc=60 and rc=6 must not render one identical sentence")

    def test_bing_success_is_ok_with_the_body_intact(self):
        with stub_ssh(f"@@SRC:200 RC:{curl_rc.CURL_RC_OK}\n" + OK_HTML, ""):
            html, status, msg = bing.fetch_en("hermes agent", 5)
        self.assertEqual((status, msg), ("", ""), "a healthy fetch forces nothing")
        self.assertEqual(html, OK_HTML, "the marker line must be stripped, the body kept")
        self.assertTrue(bing.parse_results(html, 5),
                        "the returned body must still parse into organic results")

    def test_bing_a_marker_without_rc_is_reported_never_guessed(self):
        with stub_ssh("@@SRC:000\n", TLS_STDERR):
            _html, status, msg = bing.fetch_en("hermes agent", 5)
        self.assertEqual(status, curl_rc.STATUS_UNAVAILABLE, msg)
        self.assertIn("no RC:", msg)
        self.assertNotIn("timed out", msg.lower(),
                         "the old code renamed every 000 to 'timed out'; that "
                         "guess is the defect, not the fix")

    def test_bing_caller_keeps_the_forced_status(self):
        """The :495 defect, exercised through main().

        `fetch_en` returning a verdict is not enough: the source table read
        `fetch_en(q, count)[0]` and dropped it, so the payload still said
        'no bing source produced any organic result block'. Driving main() is
        the only way to see that.
        """
        tls_msg = "remote curl: the target SITE refused our TLS certificate check"
        argv = ["bing_search.py", "hermes agent", "--count", "5"]
        buf = io.StringIO()
        with mock.patch.object(bing, "_local_en_host",
                               side_effect=urllib.error.URLError("direct blocked")), \
             mock.patch.object(bing, "fetch_en",
                               return_value=("", curl_rc.STATUS_TLS, tls_msg)), \
             mock.patch.object(sys, "argv", argv), \
             contextlib.redirect_stdout(buf):
            bing.main()
        payload = json.loads(buf.getvalue())
        self.assertIn("certificate", payload["message"].lower(),
                      "main() dropped the forced_status fetch_en computed "
                      f"(message={payload['message']!r})")
        self.assertNotEqual(payload["status"], "ok")


# ---------------------------------------------------------------------------
# wiki_search.py
# ---------------------------------------------------------------------------
class WikiRemoteScriptShape(unittest.TestCase):

    def test_wiki_remote_script_returns_curl_exit_code(self):
        self.assertIn("RC:$rc", wiki.REMOTE_SCRIPT,
                      "wiki REMOTE_SCRIPT must echo curl's exit code; without it "
                      "`%{http_code}` makes rc 6/7/28/60 the same literal 000")


class WikiVerdict(unittest.TestCase):

    def test_wiki_certificate_refusal_names_the_certificate(self):
        with stub_ssh_wiki(f"@@HTTP:000 RC:{curl_rc.CURL_RC_TLS_UNTRUSTED}\n", TLS_STDERR):
            with self.assertRaises(RuntimeError) as ctx:
                wiki.fetch_via_ssh("https://en.wikipedia.org/w/api.php?x=1")
        msg = str(ctx.exception)
        self.assertIn("certificate", msg.lower(), msg)
        self.assertIn("curl: (60)", msg)
        for word in ROUTE_WORDS:
            self.assertNotIn(word, msg,
                             f"rc=60 must not name the route ({word!r}): {msg}")

    def test_wiki_dns_failure_is_a_different_sentence(self):
        with stub_ssh_wiki(f"@@HTTP:000 RC:{curl_rc.CURL_RC_HOST_RESOLVE}\n", DNS_STDERR):
            with self.assertRaises(RuntimeError) as ctx:
                wiki.fetch_via_ssh("https://en.wikipedia.org/w/api.php?x=1")
        msg = str(ctx.exception)
        self.assertIn(DNS_HOST, msg)
        self.assertNotIn("certificate", msg.lower(),
                         "a DNS failure is not a certificate failure")

    def test_wiki_the_two_failures_do_not_collapse_into_one_line(self):
        seen = []
        for rc, err in ((curl_rc.CURL_RC_TLS_UNTRUSTED, TLS_STDERR),
                        (curl_rc.CURL_RC_HOST_RESOLVE, DNS_STDERR)):
            with stub_ssh_wiki(f"@@HTTP:000 RC:{rc}\n", err):
                with self.assertRaises(RuntimeError) as ctx:
                    wiki.fetch_via_ssh("https://en.wikipedia.org/w/api.php?x=1")
            seen.append(str(ctx.exception))
        self.assertNotEqual(seen[0], seen[1],
                            "rc=60 and rc=6 must not raise one identical sentence")

    def test_wiki_http_error_still_names_the_code(self):
        with stub_ssh_wiki(f"@@HTTP:429 RC:{curl_rc.CURL_RC_OK}\n", ""):
            with self.assertRaises(RuntimeError) as ctx:
                wiki.fetch_via_ssh("https://en.wikipedia.org/w/api.php?x=1")
        self.assertIn("429", str(ctx.exception),
                      "a real HTTP status must keep being reported as one")

    def test_wiki_success_returns_the_body(self):
        body = '{"query":{"search":[]}}'
        with stub_ssh_wiki(f"@@HTTP:200 RC:{curl_rc.CURL_RC_OK}\n" + body, ""):
            got = wiki.fetch_via_ssh("https://en.wikipedia.org/w/api.php?x=1")
        self.assertEqual(got, body, "the marker line must be stripped, the body kept")

    def test_wiki_a_marker_without_rc_is_reported_never_guessed(self):
        with stub_ssh_wiki("@@HTTP:000\n", TLS_STDERR):
            with self.assertRaises(RuntimeError) as ctx:
                wiki.fetch_via_ssh("https://en.wikipedia.org/w/api.php?x=1")
        self.assertIn("no RC:", str(ctx.exception))


class BingAttribution(unittest.TestCase):
    """When every leg fails, which failure the payload names.

    The rc=60 arm above can only be observed at `fetch_en` unless the payload's
    attribution is checked too: a payload that named the LOCAL direct-route
    exception would hide the certificate verdict `fetch_en` just computed, and
    the reader would again be handed the wrong lever.
    """

    def test_the_jump_host_verdict_outranks_a_local_route_exception(self):
        fails = [
            ("direct www.bing.com", "unavailable", "bing(direct www.bing.com) unreachable: direct route blocked"),
            ("direct cn.bing.com", "unavailable", "bing(direct cn.bing.com) unreachable: direct route blocked"),
            ("search-bot", curl_rc.STATUS_TLS,
             "bing(en) remote curl (http 000): " + curl_rc.classify(
                 curl_rc.CURL_RC_TLS_UNTRUSTED, "curl: (60) SSL certificate problem: self-signed certificate")[1]),
        ]
        status, msg = bing.worst_transport_verdict(fails)
        self.assertEqual(status, curl_rc.STATUS_TLS)
        self.assertIn("certificate", msg.lower())
        self.assertNotIn("direct route blocked", msg,
                         "the payload must name the cause, not the empty local route")

    def test_an_ssh_own_failure_is_distinct_from_a_target_failure(self):
        """ssh rc=255 means curl NEVER RAN — a different fact from rc=6."""
        ssh_fail = [("search-bot", "unavailable",
                     "bing(en) ssh to search-bot failed (rc=255)")]
        dns_fail = [("search-bot", curl_rc.STATUS_UNREACHABLE_TARGET,
                     "bing(en) remote curl (http 000): could not reach the target host (curl rc=6)")]
        s1, m1 = bing.worst_transport_verdict(ssh_fail)
        s2, m2 = bing.worst_transport_verdict(dns_fail)
        self.assertNotEqual((s1, m1), (s2, m2),
                            "'the jump host is down' and 'the target is unreachable' "
                            "must not render one sentence")
        self.assertEqual(s2, curl_rc.STATUS_UNREACHABLE_TARGET,
                         "a classified target failure outranks an unclassified one")

    def test_parse_only_failures_keep_the_transport_parse_wording(self):
        self.assertIsNone(bing.worst_transport_verdict(
            [("direct www.bing.com", bing.STATUS_EMPTY, "no organic block")]),
            "empty/filtered are relevance outcomes, not transport verdicts")


if __name__ == "__main__":
    unittest.main(verbosity=2)
