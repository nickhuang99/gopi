#!/usr/bin/env python3
"""local_route: on the jump host itself, the five ssh legs must fetch locally.

THE DEFECT THIS PINS (measured 2026-12-22 on searchbox)
-------------------------------------------------------
Every jump-host leg ran `ssh $SSH_HOST` (default `searchbox`). On searchbox
itself that name does not resolve:

    $ ssh searchbox 'true'
    ssh: Could not resolve hostname searchbox: Temporary failure in name resolution   rc=255

so web_fetch / bing / github / google / wiki all answered `unavailable ... ssh
to searchbox failed (rc=255)` while the very same machine could `curl
https://example.com/` with exit 0. The fix is ONE shared predicate
(`local_route.decides_local()`) beside the scripts: when this host IS the jump
host (or the operator declared the local route), run the SAME curl/bash script
locally instead of sshing to itself.

What this file pins — all without network:

  1. `decides_local()` branches: WEBSEARCH_LOCAL=1/0; SSH_HOST=local/empty;
     hostname identity (`searchbox` vs `search-bot`, the jump host's
     gethostname); a name that does NOT resolve is NOT "us" (the workstation
     case keeps the historical ssh route);
  2. web_fetch `_pick_route`: localhost/private stays `ssh` (SSRF gate held
     across the change) — a declaration never loosens it; a public URL on the
     local route is `local`, not `ssh`; a whitelisted geo host stays `direct`;
  3. each script's local arm produces the SAME payload verdict as the ssh arm
     would (same marker shape, same classify vocabulary) when `subprocess.run`
     is stubbed to play the local bash;
  4. the `import local_route` is present in all five scripts, and the suite
     itself reads the REPO copies, never the deployed ones under $HOME.

Run: python3 plugins/websearch/tests/test_local_route.py -v
Env: LOCAL_ROUTE_SCRIPTS=<dir> points the module loader at another copy
     (the red-proof harness); default ../scripts.
"""
import importlib.util
import io
import json
import os
import socket
import subprocess
import sys
import unittest
from unittest import mock

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPTS = os.environ.get("LOCAL_ROUTE_SCRIPTS") or os.path.normpath(
    os.path.join(HERE, "..", "scripts"))


def load(name, filename):
    spec = importlib.util.spec_from_file_location(name, os.path.join(SCRIPTS, filename))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


lr = load("local_route_under_test", "local_route.py")
wf = load("webfetch_under_test", "web_fetch.py")
bing = load("bing_under_test", "bing_search.py")
gh = load("github_under_test", "github_search.py")
wiki = load("wiki_under_test", "wiki_search.py")
google = load("google_under_test", "google_search.py")


class _FakeProc:
    def __init__(self, returncode=0, stdout=b"", stderr=b""):
        self.returncode = returncode
        self.stdout = stdout
        self.stderr = stderr


class TestDecidesLocal(unittest.TestCase):
    def _env(self, **kw):
        base = {"SSH_HOST": "searchbox", "WEBSEARCH_LOCAL": ""}
        base.update(kw)
        return mock.patch.dict(os.environ, base, clear=False)

    def test_explicit_switch_wins_both_directions(self):
        with self._env(WEBSEARCH_LOCAL="1"):
            self.assertTrue(lr.decides_local()[0])
        with self._env(WEBSEARCH_LOCAL="0"):
            self.assertFalse(lr.decides_local()[0])

    def test_hostname_that_names_this_machine_decides_local(self):
        # the jump host's real spelling: gethostname() -> `search-bot`,
        # SSH_HOST -> `searchbox` (the 2026-12-22 measurement).
        with self._env(), \
             mock.patch.object(socket, "gethostname", return_value="search-bot"), \
             mock.patch.object(socket, "getfqdn", return_value="search-bot"):
            local, reason = lr.decides_local()
        self.assertTrue(local, reason)
        self.assertIn("jump host", reason)

    def test_a_different_hostname_with_no_usable_address_keeps_ssh(self):
        # A workstation: its hostname is not the SSH_HOST and the alias does not
        # resolve locally here — the historical ssh route must stand so the
        # jump-host diagnostics keep firing.
        with self._env(), \
             mock.patch.object(socket, "gethostname", return_value="this host"), \
             mock.patch.object(socket, "getfqdn", return_value="this host"), \
             mock.patch.object(socket, "getaddrinfo", side_effect=socket.gaierror("no")):
            self.assertFalse(lr.decides_local()[0])

    def test_ssh_host_local_or_empty_declares_the_local_route(self):
        for spelling in ("local", "", "none", "off"):
            with self.subTest(spelling=spelling), self._env(SSH_HOST=spelling):
                self.assertTrue(lr.decides_local()[0])


class TestWebFetchPickRoute(unittest.TestCase):
    def test_private_target_stays_ssh_even_on_the_local_route(self):
        # the SSRF gate is FIRST and unchanged: a declaration never loosens it.
        with mock.patch.dict(os.environ, {"WEBSEARCH_LOCAL": "1", "SSH_HOST": "searchbox"}):
            for url in ("http://127.0.0.1:8080/x", "http://10.0.0.9/", "http://[::1]:9000/"):
                self.assertEqual(wf._pick_route(url), "ssh", url)

    def test_public_url_on_local_route_is_local_not_ssh(self):
        with mock.patch.dict(os.environ, {"WEBSEARCH_LOCAL": "1", "SSH_HOST": "searchbox"}):
            self.assertEqual(wf._pick_route("https://example.com/"), "local")

    def test_geo_whitelisted_host_stays_direct(self):
        with mock.patch.dict(os.environ, {"WEBSEARCH_LOCAL": "1", "SSH_HOST": "searchbox"}):
            self.assertEqual(wf._pick_route("https://bigmodel.cn/"), "direct")

    def test_ssh_route_kept_when_local_is_refused(self):
        with mock.patch.dict(os.environ, {"WEBSEARCH_LOCAL": "0", "SSH_HOST": "searchbox"}):
            self.assertEqual(wf._pick_route("https://example.com/"), "ssh")


class TestLocalArmSameContract(unittest.TestCase):
    """Each script's local arm answers the same verdict the ssh arm would."""

    def test_web_fetch_local_arm_ok(self):
        body = b"<html><body><p>hello world</p></body></html>"
        fake = _FakeProc(0, b"@@HTTP:200|text/html RC:0\n" + body, b"")
        with mock.patch.object(subprocess, "run", return_value=fake):
            status, out, ctype = wf._local_route_fetch("https://example.com/", 8)
        self.assertEqual(status, wf.STATUS_OK)
        self.assertEqual(out, body)
        self.assertEqual(ctype, "text/html")

    def test_web_fetch_local_arm_tls_rc_is_classified(self):
        fake = _FakeProc(0, b"@@HTTP:000| RC:60\n", b"curl: (60) SSL cert problem\n")
        with mock.patch.object(subprocess, "run", return_value=fake):
            status, _body, msg = wf._local_route_fetch("https://bad.example/", 8)
        self.assertEqual(status, wf.STATUS_TLS)
        self.assertIn("certificate", msg.lower())
        self.assertNotIn("ssh", msg.lower())

    def test_bing_local_arm_uses_the_same_marker(self):
        html = ('<li class="b_algo"><h2><a href="https://example.com/x">t</a></h2>'
                '<div class="b_caption"><p>snippet</p></div></li>')
        out = ("@@SRC:200 RC:0\n" + html).encode()
        fake = _FakeProc(0, out, b"")
        with mock.patch.object(subprocess, "run", return_value=fake), \
             mock.patch.dict(os.environ, {"WEBSEARCH_LOCAL": "1"}):
            got, forced, msg = bing.fetch_en("hermes agent", 5)
        self.assertEqual((forced, msg), ("", ""))
        self.assertEqual(got, html)

    def test_github_local_arm_uses_the_same_marker(self):
        body = '{"items":[{"full_name":"a/b","html_url":"https://github.com/a/b"}]}'
        fake = _FakeProc(0, ("@@HTTP:200 RC:0\n" + body).encode(), b"")
        with mock.patch.object(subprocess, "run", return_value=fake), \
             mock.patch.dict(os.environ, {"WEBSEARCH_LOCAL": "1"}):
            st, got, msg = gh._ssh_fetch("https://api.github.com/search/repositories?q=x")
        self.assertEqual(st, "ok")
        self.assertEqual(got, body)

    def test_wiki_local_arm_returns_the_body(self):
        body = '{"query":{"search":[]}}'
        fake = _FakeProc(0, ("@@HTTP:200 RC:0\n" + body).encode(), b"")
        with mock.patch.object(subprocess, "run", return_value=fake), \
             mock.patch.dict(os.environ, {"WEBSEARCH_LOCAL": "1"}):
            got = wiki.fetch_via_ssh("https://en.wikipedia.org/w/api.php?x=1")
        self.assertEqual(got, body)

    def test_google_local_arm_runs_the_same_remote_script(self):
        fake = _FakeProc(0, b"@@SRC=serp\n<html></html>", b"")
        with mock.patch.object(subprocess, "run", return_value=fake), \
             mock.patch.dict(os.environ, {"WEBSEARCH_LOCAL": "1"}):
            stdout, timed_out, rc, err = google._ssh_run("echo hi", "cQ==", 5)
        self.assertFalse(timed_out)
        self.assertEqual(rc, 0)
        self.assertIn("@@SRC=serp", stdout)


class TestAllFiveScriptsImportTheSharedRoute(unittest.TestCase):
    def test_each_script_imports_local_route(self):
        for name in ("web_fetch.py", "bing_search.py", "github_search.py",
                     "wiki_search.py", "google_search.py"):
            with self.subTest(script=name):
                with open(os.path.join(SCRIPTS, name), encoding="utf-8") as fh:
                    text = fh.read()
                self.assertIn("local_route", text,
                              f"{name} must import the shared local_route module (Rule 14)")


if __name__ == "__main__":
    unittest.main()
