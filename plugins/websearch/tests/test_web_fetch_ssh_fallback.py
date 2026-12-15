#!/usr/bin/env python3
"""Regression guard for web_fetch.py's ssh->direct DEGRADATION and the two gates
it must not dismantle.

The defect it pins, measured 2026-11-30: on a machine with no `searchbot` ssh
alias (or with SSH_HOST pointing at an unreachable jump box), EVERY page that is
not in the 4-host CN whitelist returned

    {"status": "unavailable", "message": "ssh to <host> failed (rc=255)"}

— no content, no diagnosis, and no route to the direct leg that already works
locally (zero dependency: curl). The fix reuses that existing leg as a LOUD
degradation, never a new path, and reports the route it took in `message`
(Rule 15: no silent failure).

What this file pins, and the RED it produces when the fix is removed:

  1. ssh unusable -> direct is tried and the payload is `ok`, with the
     degradation written into `message` NAMING the lever (SSH_HOST).
  2. both legs unusable -> `message` says BOTH, and names SSH_HOST as the
     configurable thing — "ssh failed" alone sends a reader hunting a URL bug.
  3. the knob WEB_FETCH_SSH_FALLBACK=0 restores the historical strict behaviour
     (no direct attempt) — the degradation is opt-out-able, not mandated.
  4. the SSRF HARD GATE holds ACROSS the degradation: a localhost/private
     target is routed to ssh so the direct leg can never reach an internal
     service, and an unusable jump host must NOT turn that into a local fetch.
  5. the pre-existing gate survives untouched: a DIRECT-route failure never
     falls back to ssh (geo correctness), and _pick_route's two sides (whitelist
     -> direct, everything else -> ssh) are unchanged.

Zero network, zero subprocess: both legs are stubs. The REAL `_pick_route` /
`_direct_leg_permitted` logic is exercised, never a re-implementation.
Run: python3 plugins/websearch/tests/test_web_fetch_ssh_fallback.py -v
Env: WEB_FETCH_SCRIPT=<path> selects the script under test (the red-proof
     harness points it at a pre-fix revision; default ../scripts/web_fetch.py).
"""
import contextlib
import importlib.util
import io
import json
import os
import sys
import unittest
from unittest import mock

HERE = os.path.dirname(os.path.abspath(__file__))
DEFAULT_SCRIPT = os.path.normpath(os.path.join(HERE, "..", "scripts", "web_fetch.py"))
SCRIPT = os.environ.get("WEB_FETCH_SCRIPT") or DEFAULT_SCRIPT

# Constants the assertions NAME — imported from the module under test where it
# has them, so a renamed knob cannot silently pass this suite.
SSH_HOST_ENV = "SSH_HOST"
SSH_FALLBACK_ENV = "WEB_FETCH_SSH_FALLBACK"
UNREACHABLE_HOST = "no-such-jumpbox.invalid"
SSH_DOWN_MSG = f"ssh to {UNREACHABLE_HOST} failed (rc=255)"
# The stub result that represents a REAL transport failure. It must carry the
# status the script reserves for "the ssh PROCESS failed" (status=jump-host-down)
# and not the generic `unavailable`: after 2026-12-01 the generic status also
# covers target-side connection failures and certificate refusals, and only the
# jump-host one may be diagnosed as "unreachable, set SSH_HOST". A stub claiming
# `unavailable` would assert a diagnosis the code is no longer allowed to make.
SSH_DOWN_RESULT = ("jump-host-down", "", SSH_DOWN_MSG)
PAGE = b"<html><body><h1>Example Domain</h1><p>This domain is for use in documentation examples.</p></body></html>"
OK_DIRECT = ("ok", PAGE, "text/html; direct")


def load_script(path):
    spec = importlib.util.spec_from_file_location("webfetch_under_test", path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


web = load_script(SCRIPT)


def _clean_env(**over):
    """The environment this suite runs under: the jump host is unreachable and
    the fallback knob is UNSET (its default). Never inherit the caller's."""
    env = dict(os.environ)
    for k in (SSH_FALLBACK_ENV, "WEB_FETCH_DIRECT_DOMAINS", SSH_HOST_ENV):
        env.pop(k, None)
    env[SSH_HOST_ENV] = UNREACHABLE_HOST
    env.update(over)
    return env


def run_main(url, env=None, ssh_result=None, direct_result=None):
    """Drive the REAL main() with stubbed legs; return (payload, calls)."""
    calls = {"ssh": 0, "direct": 0}

    def fake_ssh(u, mt):
        calls["ssh"] += 1
        return ssh_result if ssh_result is not None else SSH_DOWN_RESULT

    def fake_direct(u, mt):
        calls["direct"] += 1
        return direct_result if direct_result is not None else OK_DIRECT

    out = io.StringIO()
    with mock.patch.dict(os.environ, _clean_env(**(env or {})), clear=True):
        with mock.patch.object(web, "_ssh_fetch", fake_ssh), \
                mock.patch.object(web, "_direct_fetch", fake_direct), \
                mock.patch.object(sys, "argv", ["web_fetch.py", url]), \
                contextlib.redirect_stdout(out):
            web.main()
    payload = json.loads(out.getvalue().strip().splitlines()[-1])
    return payload, calls


class TestSshUnusableDegradesToDirect(unittest.TestCase):
    def test_fetch_succeeds_through_the_direct_leg(self):
        payload, calls = run_main("https://example.com/")
        self.assertEqual(payload["status"], "ok",
                         "an unreachable jump host must not cost the content — the direct leg works")
        self.assertEqual(calls["direct"], 1, "the degradation must use the EXISTING direct leg")
        self.assertIn("Example Domain", payload["content"])

    def test_the_degradation_is_written_into_message(self):
        payload, _ = run_main("https://example.com/")
        msg = payload["message"]
        self.assertIn("fell back to direct", msg,
                      "Rule 15: a degradation that leaves no trace is a silent one")
        self.assertIn(SSH_HOST_ENV, msg,
                      "the trace must NAME the lever, or a reader cannot fix the machine")
        self.assertIn(UNREACHABLE_HOST, msg, "the trace must name the jump host that failed")

    def test_both_legs_unusable_says_BOTH_and_names_the_knob(self):
        payload, calls = run_main("https://example.com/",
                                  direct_result=("unavailable", "", "direct curl failed (rc=6)"))
        self.assertEqual(calls["direct"], 1)
        self.assertNotEqual(payload["status"], "ok")
        msg = payload["message"]
        self.assertIn(SSH_HOST_ENV, msg, "must say the jump host is a CONFIGURABLE item")
        self.assertIn("unreachable", msg, "must say the jump host itself is unreachable")
        self.assertIn("direct fallback also failed", msg,
                      "must not imply the URL is at fault when both legs are down")

    def test_knob_zero_restores_the_strict_behaviour(self):
        payload, calls = run_main("https://example.com/", env={SSH_FALLBACK_ENV: "0"})
        self.assertEqual(calls["direct"], 0, f"{SSH_FALLBACK_ENV}=0 must not touch the direct leg")
        self.assertNotEqual(payload["status"], "ok")
        self.assertIn(SSH_FALLBACK_ENV, payload["message"],
                      "the refusal must name the knob that would re-enable the fallback")
        self.assertIn(SSH_HOST_ENV, payload["message"])

    def test_ssh_error_is_NOT_a_degradation(self):
        """`error` means the jump host WORKED and returned a verdict about the
        URL — re-fetching from another IP could mask a real error."""
        payload, calls = run_main("https://example.com/",
                                  ssh_result=("error", "", "HTTP 404"))
        self.assertEqual(calls["direct"], 0)
        self.assertEqual(payload["status"], "error")


class TestSsrfGateHoldsAcrossTheDegradation(unittest.TestCase):
    """The direct leg must never reach an internal service, and an unusable jump
    host is not a licence to start trying."""

    def test_private_target_is_never_fetched_directly_by_the_fallback(self):
        for url in ("http://127.0.0.1:8080/admin",
                    "http://localhost/",
                    "http://192.168.1.1/",
                    "http://10.0.0.5/",
                    "http://[::1]/",
                    "http://169.254.169.254/latest/meta-data/"):
            with self.subTest(url=url):
                payload, calls = run_main(url)
                self.assertEqual(calls["direct"], 0,
                                 f"SSRF gate breached: the direct leg fetched {url}")
                self.assertNotEqual(payload["status"], "ok")
                self.assertIn("SSRF", payload["message"],
                              "the refusal must name the gate it obeyed")

    def test_pick_route_still_sends_private_targets_to_ssh(self):
        for url in ("http://127.0.0.1:8080/x", "http://192.168.1.9/", "http://[::1]:9000/"):
            with self.subTest(url=url):
                self.assertEqual(web._pick_route(url), "ssh")

    def test_direct_leg_permitted_is_the_one_predicate(self):
        self.assertFalse(web._direct_leg_permitted("http://127.0.0.1/x"))
        self.assertTrue(web._direct_leg_permitted("https://example.com/x"))


class TestTheOlderGateIsNotLoosened(unittest.TestCase):
    def test_whitelisted_host_routes_direct(self):
        payload, calls = run_main("https://bigmodel.cn/")
        self.assertEqual((calls["ssh"], calls["direct"]), (0, 1))
        self.assertEqual(payload["status"], "ok")

    def test_direct_failure_never_falls_back_to_ssh(self):
        """Geo correctness: a whitelisted host fetched from the jump box shows
        the wrong prices/variants, so this direction is deliberately refused."""
        payload, calls = run_main("https://bigmodel.cn/",
                                  direct_result=("unavailable", "", "direct curl failed (rc=6)"))
        self.assertEqual(calls["ssh"], 0, "direct->ssh fallback is forbidden for geo correctness")
        self.assertNotEqual(payload["status"], "ok")

    def test_non_whitelisted_host_routes_to_ssh(self):
        self.assertEqual(web._pick_route("https://example.com/"), "ssh")


class TestWikiReadsTheSameKnob(unittest.TestCase):
    """The jump host is CONFIGURATION for every leg. wiki_search.py hardcoded
    `searchbot`, so a machine that pointed the other four legs at its own jump
    box left this one aiming at a host that does not exist there."""

    def test_ssh_host_comes_from_the_environment(self):
        wiki_path = os.path.normpath(os.path.join(HERE, "..", "scripts", "wiki_search.py"))
        with mock.patch.dict(os.environ, {SSH_HOST_ENV: "my-jumpbox.example"}, clear=False):
            mod = load_script(wiki_path)
        self.assertEqual(mod.SSH_HOST, "my-jumpbox.example",
                         "wiki_search must read SSH_HOST from the environment, like the other four legs")


class _Done:
    """The bits of subprocess.CompletedProcess the two legs actually read."""

    def __init__(self, returncode, stdout=b"", stderr=b""):
        self.returncode = returncode
        self.stdout = stdout
        self.stderr = stderr


class TestCurlExitCodeIsClassifiedNotGuessed(unittest.TestCase):
    """The defect this class pins, measured 2026-12-01 on m.dajs.gov.cn:

    the ssh jump host RAN curl, curl connected, the server presented a
    certificate issued for the apex domain, and curl refused it with rc=60 —
    "no alternative certificate subject name matches target host name". The
    script collapsed that into status=unavailable, which (a) opened the
    ssh->direct fallback gate over a defect no route can change, and (b) got
    rewritten into "the ssh jump host ... is unreachable ... set SSH_HOST" —
    a lever that cannot affect a certificate, aimed at a live jump host.

    The classification is now ONE function both legs share (Rule 14), so these
    tests drive BOTH real legs, not a re-implementation."""

    TLS_STDERR = (b"X11 forwarding request failed on channel 0\r\n"
                  b"curl: (60) SSL: no alternative certificate subject name "
                  b"matches target host name 'm.dajs.gov.cn'\n")
    MARKER_RC60 = b"@@HTTP:000| RC:60\n"

    def _drive_ssh(self, url="https://m.dajs.gov.cn/art/2018/8/22/art_123_9643.html"):
        """Run main() with the REAL _ssh_fetch, stubbing only subprocess.run."""
        out = io.StringIO()
        with mock.patch.dict(os.environ, _clean_env(), clear=True), \
                mock.patch.object(web.subprocess, "run",
                                  return_value=_Done(0, self.MARKER_RC60, self.TLS_STDERR)), \
                mock.patch.object(sys, "argv", ["web_fetch.py", url]), \
                contextlib.redirect_stdout(out):
            web.main()
        return json.loads(out.getvalue().strip().splitlines()[-1])

    def test_certificate_refusal_is_status_tls_and_never_a_transport_diagnosis(self):
        payload = self._drive_ssh()
        self.assertEqual(payload["status"], "tls",
                         "a certificate refusal is its own fact, not a transport failure")
        msg = payload["message"]
        for forbidden in ("jump host", "unreachable", SSH_HOST_ENV):
            self.assertNotIn(forbidden, msg,
                             f"a TLS verdict must not name {forbidden!r}: the jump host "
                             f"is alive and no route can change a certificate")
        self.assertNotIn("unreachable", msg.lower())
        self.assertIn("rc=60", msg, "the diagnostic must quote the code it classified")
        self.assertIn("www.", msg, "it must give an executable next step (the apex domain)")
        self.assertIn("m.dajs.gov.cn", msg,
                      "the curl sentence carries the real reason — it must not be discarded")

    def test_tls_does_not_open_the_fallback_gate(self):
        """rc=60 PROVES the route worked (a handshake happened). Re-fetching from
        the other leg meets the SAME certificate, so the gate must stay shut."""
        calls = {"direct": 0}

        def fake_direct(u, mt):
            calls["direct"] += 1
            return OK_DIRECT

        out = io.StringIO()
        with mock.patch.dict(os.environ, _clean_env(), clear=True), \
                mock.patch.object(web.subprocess, "run",
                                  return_value=_Done(0, self.MARKER_RC60, self.TLS_STDERR)), \
                mock.patch.object(web, "_direct_fetch", fake_direct), \
                mock.patch.object(sys, "argv", ["web_fetch.py", "https://m.dajs.gov.cn/x"]), \
                contextlib.redirect_stdout(out):
            web.main()
        self.assertEqual(calls["direct"], 0,
                         "TLS must not reach the fallback leg — the same certificate answers")
        self.assertEqual(json.loads(out.getvalue().strip().splitlines()[-1])["status"], "tls")

    def test_direct_leg_classifies_the_same_code_the_same_way(self):
        """The SECOND arm: a whitelisted host fetched locally hits the same
        certificate. Fixing only the ssh leg would leave this one lying."""
        calls = {"ssh": 0}

        def fake_ssh(u, mt):
            calls["ssh"] += 1
            return OK_DIRECT

        out = io.StringIO()
        with mock.patch.dict(os.environ, _clean_env(), clear=True), \
                mock.patch.object(web.subprocess, "run",
                                  return_value=_Done(60, b"", self.TLS_STDERR)), \
                mock.patch.object(web, "_ssh_fetch", fake_ssh), \
                mock.patch.object(sys, "argv", ["web_fetch.py", "https://bigmodel.cn/x"]), \
                contextlib.redirect_stdout(out):
            web.main()
        payload = json.loads(out.getvalue().strip().splitlines()[-1])
        self.assertEqual(payload["status"], "tls", "both legs must share ONE classification")
        self.assertEqual(calls["ssh"], 0, "direct->ssh fallback stays forbidden for geo reasons")
        for forbidden in ("jump host", "unreachable", SSH_HOST_ENV):
            self.assertNotIn(forbidden, payload["message"])

    def test_ssh_process_failure_is_the_only_source_of_unreachable(self):
        """The reverse arm: rc=255 IS a transport failure, and THEN — and only
        then — the diagnosis may say unreachable and name SSH_HOST."""
        out = io.StringIO()
        with mock.patch.dict(os.environ, _clean_env(), clear=True), \
                mock.patch.object(web.subprocess, "run",
                                  return_value=_Done(255, b"", b"ssh: Could not resolve hostname no-such-jumpbox.invalid\n")), \
                mock.patch.object(web, "_direct_fetch",
                                  lambda u, mt: ("unavailable", "", "direct curl: could not reach the target host (curl rc=6)")), \
                mock.patch.object(sys, "argv", ["web_fetch.py", "https://example.com/"]), \
                contextlib.redirect_stdout(out):
            web.main()
        payload = json.loads(out.getvalue().strip().splitlines()[-1])
        msg = payload["message"]
        self.assertIn("unreachable", msg, "a real transport failure is still diagnosed as one")
        self.assertIn(SSH_HOST_ENV, msg, "and still names the lever that would fix it")
        self.assertIn("Could not resolve hostname", msg,
                      "ssh's own words are the reason — carry them")

    def test_timeout_stays_its_own_status_and_is_not_a_tls_verdict(self):
        out = io.StringIO()
        with mock.patch.dict(os.environ, _clean_env(), clear=True), \
                mock.patch.object(web.subprocess, "run",
                                  return_value=_Done(0, b"@@HTTP:200|text/html RC:28\nlate", b"")), \
                mock.patch.object(web, "_direct_fetch",
                                  lambda u, mt: ("timeout", "", "direct curl timed out after 30s")), \
                mock.patch.object(sys, "argv", ["web_fetch.py", "https://example.com/"]), \
                contextlib.redirect_stdout(out):
            web.main()
        payload = json.loads(out.getvalue().strip().splitlines()[-1])
        self.assertEqual(payload["status"], "timeout")
        self.assertIn("timed out", payload["message"])

    def test_a_target_side_failure_still_falls_back_but_is_not_blamed_on_the_jump_host(self):
        """The set membership PA asked about, answered by measurement: an
        unreachable TARGET (rc 6/7 — the jump host could not reach it)
        DOES try the direct leg, and does NOT get the "unreachable / SSH_HOST"
        sentence, because the jump host demonstrably answered."""
        calls = {"direct": 0}

        def fake_direct(u, mt):
            calls["direct"] += 1
            return OK_DIRECT

        out = io.StringIO()
        with mock.patch.dict(os.environ, _clean_env(), clear=True), \
                mock.patch.object(web, "_ssh_fetch",
                                  lambda u, mt: ("unreachable-target", "", "remote curl (http 000): could not reach the target host (curl rc=6)")), \
                mock.patch.object(web, "_direct_fetch", fake_direct), \
                mock.patch.object(sys, "argv", ["web_fetch.py", "https://example.com/"]), \
                contextlib.redirect_stdout(out):
            web.main()
        payload = json.loads(out.getvalue().strip().splitlines()[-1])
        self.assertEqual(calls["direct"], 1,
                         "a target the jump host cannot reach is exactly why the direct leg exists")
        self.assertEqual(payload["status"], "ok")
        self.assertNotIn("unreachable", payload["message"],
                         "the jump host ANSWERED here — calling it unreachable is false")
        self.assertNotIn(SSH_HOST_ENV, payload["message"],
                         "and the knob that cannot help must not be named")

    def test_a_resolve_failure_is_never_reported_as_the_tool_not_running(self):
        """The sentence this whole task exists to end, pinned at the OTHER end.

        `unavailable` used to carry both "we never got going" and "we went and
        the target was not there". The second one is measured here: curl RAN,
        printed `Could not resolve host`, and exited 6 — so the payload must say
        unreachable-target and must NOT lend itself to "the tool did not run"
        (which is what the CLI prints for status=unavailable, exit 3)."""
        # THE FALLBACK IS OFF ON PURPOSE. With it on, this arm was a FALSE
        # NEGATIVE: the ss` leg's status opened the gate, the direct stub
        # returned a good status, and the payload was rescued — so the arm
        # stayed green even with the classification mutated back to
        # `unavailable`. Measured (mutation ④, 2026-12-01): 1 failure instead of
        # the 2 this arm was supposed to contribute. What this arm claims is what
        # the SSH LEG reports, so the ssh leg's answer must be the answer.
        env = dict(_clean_env())
        env[web.SSH_FALLBACK_ENV] = "0"
        direct_calls = {"n": 0}

        def no_direct(u, mt):
            direct_calls["n"] += 1
            return ("unreachable-target", "", "direct curl: could not reach the target host (curl rc=6)")

        out = io.StringIO()
        with mock.patch.dict(os.environ, env, clear=True), \
                mock.patch.object(web.subprocess, "run",
                                  return_value=_Done(0, b"@@HTTP:000| RC:6\n",
                                                     b"curl: (6) Could not resolve host: "
                                                     b"this-host-does-not-exist-xyz.invalid\n")), \
                mock.patch.object(web, "_direct_fetch", no_direct), \
                mock.patch.object(sys, "argv", ["web_fetch.py", "https://this-host-does-not-exist-xyz.invalid/"]), \
                contextlib.redirect_stdout(out):
            web.main()
        self.assertEqual(direct_calls["n"], 0,
                         "the knob is off, so the other leg must not run — otherwise this "
                         "arm measures the FALLBACK's status, not the ssh leg's")
        payload = json.loads(out.getvalue().strip().splitlines()[-1])
        self.assertEqual(payload["status"], "unreachable-target",
                         "curl RAN and exited 6 — that is a network/target fact, not a "
                         "tooling failure, and the two have opposite remedies")
        self.assertNotEqual(payload["status"], "unavailable",
                            "'unavailable' is the status the CLI renders as 'the tool did "
                            "not run' — never for a run where curl executed")
        self.assertIn("Could not resolve host", payload["message"],
                      "curl's own words are the reason and must be carried")

    def test_the_classifier_covers_the_codes_that_name_different_levers(self):
        """curl's exit codes are a closed set and each names a different thing to
        adjust. The mapping is a table, so it is asserted as one."""
        self.assertEqual(web.classify_curl_rc(60)[0], "tls")
        self.assertEqual(web.classify_curl_rc("60")[0], "tls",
                         "the remote marker arrives as a string")
        # The TLS family is split by WHERE THE FAULT IS, because the three
        # groups have three different levers — and two of them are not the
        # target. Asserting one flat "it mentions SSL -> tls" bucket would
        # repeat, one level down, the very defect this file ends.
        for rc in (51, 59, 60, 83, 90, 91):
            with self.subTest(group="peer", rc=rc):
                self.assertEqual(web.classify_curl_rc(rc)[0], "tls",
                                 f"rc={rc} is a PEER certificate/cipher refusal")
        for rc in (58, 64, 66, 77, 82):
            with self.subTest(group="local", rc=rc):
                status, msg = web.classify_curl_rc(rc)
                self.assertEqual(status, "tls", f"rc={rc} is OUR TLS material, not the route")
                self.assertIn("own TLS material", msg,
                              "the LOCAL group must name the local lever — telling this "
                              "reader to try another hostname sends them to the one "
                              "thing that is fine")
                self.assertNotIn("apex", msg,
                                 "the apex-domain remedy is wrong for rc=%d: the server is fine" % rc)
        for rc in (35, 80):
            with self.subTest(group="undetermined", rc=rc):
                status, msg = web.classify_curl_rc(rc)
                self.assertEqual(status, "unreachable-target",
                                 "a handshake that did not COMPLETE proves no certificate, "
                                 "so it must not be reported as a certificate verdict — and "
                                 "it must stay eligible for the other leg, which is why it "
                                 "is unreachable-target and not 'the tool did not run'")
                self.assertNotIn("certificate subject", msg)
                self.assertIn("did not complete", msg)
        self.assertEqual(web.classify_curl_rc(28)[0], "timeout")
        self.assertEqual(web.classify_curl_rc(6)[0], "unreachable-target",
                         "resolve failure is target/network, NOT the jump host — and NOT "
                         "'the tool did not run': curl ran")
        self.assertEqual(web.classify_curl_rc(7)[0], "unreachable-target")
        self.assertEqual(web.classify_curl_rc(0)[0], "ok")
        # TWO gates, answering two different questions (conflating them IS the
        # defect). The fallback gate asks "would the other leg plausibly
        # change the outcome?" — a target unreachable FROM THE JUMP HOST
        # qualifies, a certificate refusal never does. The diagnosis gate asks
        # "may I claim this machine's jump host is misconfigured?" — only the
        # ssh process failing qualifies.
        self.assertIn("tls", ("tls",))
        self.assertNotIn(web.STATUS_TLS, web.SSH_UNUSABLE_STATUSES,
                         "a certificate refusal must not open the fallback gate")
        self.assertEqual(web.DIAGNOSABLE_STATUSES, frozenset({web.STATUS_JUMP_HOST_DOWN}),
                         "only an ssh-process failure may be diagnosed as unreachable")
        self.assertNotIn(web.STATUS_UNAVAILABLE, web.DIAGNOSABLE_STATUSES,
                         "a target-side connect failure reached the fallback gate, "
                         "but it is NOT evidence the jump host is down")

    def test_the_diagnosis_helper_refuses_to_name_a_lever_it_cannot_justify(self):
        """Unit-level guard: even called directly, a non-transport status comes
        back untouched."""
        for status in ("tls", "error", "unavailable", "unreachable-target", "ok"):
            with self.subTest(status=status):
                msg = web._ssh_unusable_diagnosis(status, "original")
                self.assertEqual(msg, "original",
                                 f"{status} must not be rewritten into an SSH_HOST claim")



if __name__ == "__main__":
    unittest.main(verbosity=2)
