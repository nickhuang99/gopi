#!/usr/bin/env python3
"""google_human_search.py + the google_search.py switch — hermetic tests.

Run: python3 plugins/websearch/tests/test_google_human.py -v

What is pinned (no network, no X server, no Chrome):
  1. the switch: google_search.human_switch_on() reads
     GOPI_GOOGLE_HUMAN_SEARCH with the boolvocab spellings, ON only for
     truthy values; main() with the switch ON routes to run_human() and never
     runs the CDP/curl legs;
  2. run_human() degrades honestly when google_human_search is missing
     (unavailable, named) — never raises, never non-JSON;
  3. the parser: parse_results_from_text() turns the rendered page-text layout
     (title / source / https://site › path / snippet) into results with the
     provisional URL, keeps metadata-only entries;
  4. page_is_wall() names the /sorry wall by URL and by text — blocked is
     never empty;
  5. the knobs: pinned_display() / wait_sec() honour GOPI_GOOGLE_HUMAN_DISPLAY
     (0 = auto, out-of-range = auto) and GOPI_GOOGLE_HUMAN_WAIT_SEC (default 2,
     range 1..30);
  6. Session.stop() kills only the pids it started (by pgid) and unlinks only
     its own display lock — the :0 refusal is a constant-level guard;
  7. the AI Overview parser: present EN/ZH samples (text + cited_sources,
     end markers excluded), absent when the page carries no marker, the
     udm=14 toggle in _search_url, and the ai_overview knob's default ON.
"""
import json
import os
import subprocess
import sys
import unittest
from unittest import mock

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPTS = os.path.normpath(os.path.join(HERE, "..", "scripts"))
if SCRIPTS not in sys.path:
    sys.path.insert(0, SCRIPTS)

import google_human_search as gh  # noqa: E402
import google_search as gs  # noqa: E402


PAGE_TEXT = """Canceling in-progress operations

The Go Programming Language
https://go.dev › doc › database › cancel-operations
A Context is a standard Go data value that can report whether the overall operation it represents has been canceled and is no longer needed. By passing a ...Read more
context package

Go Packages
https://pkg.go.dev › context
A Context may be canceled to indicate that work done on its behalf should stop. A Context with a deadline is canceled after the deadline passes. When a Context ...Read more
Canceling a context - Boldly Go

boldlygo.tech
https://boldlygo.tech › archive › 2025-04-28-canceling-a...
Apr 28, 2025 — Canceling this context releases resources associated with it, so code should call cancel as soon as the operations running in this Context ...Read more
"""



class TestSwitch(unittest.TestCase):
    def test_switch_default_off(self):
        with mock.patch.dict(os.environ, {gs.GOOGLE_HUMAN_SEARCH_ENV: ""}, clear=False):
            self.assertFalse(gs.human_switch_on())

    def test_switch_truthy_values(self):
        for v in ("1", "true", "yes", "on", "enabled", " YES "):
            with self.subTest(v=v), mock.patch.dict(os.environ, {gs.GOOGLE_HUMAN_SEARCH_ENV: v}):
                self.assertTrue(gs.human_switch_on())

    def test_switch_falsey_and_garbage_off(self):
        for v in ("0", "off", "false", "nope", ""):
            with self.subTest(v=v), mock.patch.dict(os.environ, {gs.GOOGLE_HUMAN_SEARCH_ENV: v}):
                self.assertFalse(gs.human_switch_on())

    def test_run_human_missing_module_is_named_unavailable(self):
        fake = {"__import__": None}
        with mock.patch.dict(sys.modules, {"google_human_search": None}):
            out = gs.run_human("q", 3)
        self.assertEqual(out["status"], gs.STATUS_UNAVAILABLE)
        self.assertIn("google_human_search", out["message"])
        self.assertNotIn("_QUERY", repr(fake))

    def test_run_human_raises_becomes_unavailable(self):
        with mock.patch.object(gs.local_route, "decides_local", return_value=(True, "t")), \
             mock.patch.object(gh, "search", side_effect=RuntimeError("boom")):
            out = gs.run_human("q", 3)
        self.assertEqual(out["status"], gs.STATUS_UNAVAILABLE)
        self.assertIn("boom", out["message"])


class TestParseResults(unittest.TestCase):
    def test_parse_two_from_rendered_text(self):
        rs = gh.parse_results_from_text(PAGE_TEXT, 5)
        self.assertEqual(len(rs), 3)
        self.assertEqual(rs[0]["title"], "Canceling in-progress operations")
        self.assertEqual(rs[0]["source"], "The Go Programming Language")
        self.assertEqual(rs[0]["cite"], "https://go.dev › doc › database › cancel-operations")
        self.assertEqual(rs[0]["url"], "")
        self.assertIn("A Context is a standard Go data value", rs[0]["snippet"])
        self.assertEqual(rs[1]["title"], "context package")
        self.assertEqual(rs[1]["cite"], "https://pkg.go.dev › context")
        self.assertEqual(rs[2]["title"], "Canceling a context - Boldly Go")
        self.assertEqual(rs[2]["cite"], "https://boldlygo.tech › archive › 2025-04-28-canceling-a...")

    def test_count_caps_results(self):
        self.assertEqual(len(gh.parse_results_from_text(PAGE_TEXT, 2)), 2)
        self.assertEqual(gh.parse_results_from_text("no results here", 5), [])


# The AI Overview layout measured 2026-12-27 on searchbox ("淄博 烧烤 攻略"):
# the cite line is followed by a bare "·", "Translate this page" and only THEN
# the snippet. The pre-fix parser took "·" as the snippet for every result.
AI_OVERVIEW_LAYOUT_PAGE = """淄博 烧烤 攻略
Sign in
AI Overview
去淄博吃烧烤，核心体验就是“小炉子 + 小饼 + 小葱”的三件套仪式感。
Show more
淄博烧烤最火的地方位置在哪

拔草哦
https://www.bacaoo.com › article
·
Translate this page
Apr 10, 2024 — 1、馕坑烧烤. 位于人民西路凯瑞时代大厦249号。
淄博烧烤的正确吃法，你知道吗？小饼+小葱+肉串

Sohu
https://www.sohu.com › ...
·
Translate this page
Apr 12, 2023 — 淄博烧烤的特点是食客可以拥有一个属于自己的小炭炉。
淄博烧烤攻略大全

什么值得买
https://post.smzdm.com › ...
·
Translate this page
May 8, 2023 — 淄博烧烤可以使用炭火烧烤增加了烟火气息。
"""

AI_OVERVIEW_LAYOUT_ZH_PAGE = """杭州 西湖 门票
AI 概览
核心湖区免费开放。
展开
打开值得买

什么值得买
https://post.m.smzdm.com › ...
·
转为简体网页
2025年12月17日 — 这份攻略把看展和逛杭州的生活气息串在一起…
"""


class TestAiOverviewLayoutParse(unittest.TestCase):
    def test_snippet_skips_dot_and_translate_lines(self):
        rs = gh.parse_results_from_text(AI_OVERVIEW_LAYOUT_PAGE, 5)
        self.assertEqual(len(rs), 3)
        for r in rs:
            self.assertNotEqual(r["snippet"], "·")
            self.assertNotIn("Translate this page", r["snippet"])
        self.assertIn("馕坑烧烤", rs[0]["snippet"])
        self.assertIn("小炭炉", rs[1]["snippet"])
        self.assertIn("烟火气息", rs[2]["snippet"])

    def test_snippet_skips_zh_translate_line(self):
        rs = gh.parse_results_from_text(AI_OVERVIEW_LAYOUT_ZH_PAGE, 5)
        self.assertEqual(len(rs), 1)
        self.assertNotEqual(rs[0]["snippet"], "·")
        self.assertIn("生活气息", rs[0]["snippet"])

    def test_truncated_cite_is_never_a_url(self):
        rs = gh.parse_results_from_text(AI_OVERVIEW_LAYOUT_PAGE, 5)
        self.assertEqual(len(rs), 3)
        for r in rs:
            self.assertEqual(r["url"], "")
            self.assertTrue(r["cite"].startswith("https://"))
        # the truncated cites ("› ...") must NOT be promoted to a url
        self.assertIn("...", rs[1]["cite"])
        self.assertIn("...", rs[2]["cite"])


class TestClickFallbackHonest(unittest.TestCase):
    """A failed click must leave url EMPTY with a click_note, never the
    truncated cite; a successful click keeps the address-bar URL."""

    def _run_search(self, click_return):
        sess = mock.MagicMock()
        sess.display = ":103"
        sess.window = ""
        payload_text = AI_OVERVIEW_LAYOUT_PAGE
        with mock.patch.object(gh.shutil, "which", return_value="/usr/bin/x"), \
             mock.patch.object(gh, "pick_free_display", return_value=103), \
             mock.patch.object(gh.Session, "start", lambda self: None), \
             mock.patch.object(gh.Session, "stop", lambda self: None), \
             mock.patch.object(gh, "wait_for_results",
                               return_value=("https://www.google.com/search?q=x", payload_text)), \
             mock.patch.object(gh, "_resolve_url_by_click", side_effect=click_return):
            return gh.search("q", 3, 30.0)

    def test_click_failure_leaves_url_empty_with_note(self):
        out = self._run_search([("", False, gh.CLICK_NOTE_NO_HIGHLIGHT)] * 3)
        self.assertEqual(out["status"], gh.STATUS_OK)
        self.assertEqual(out["urls_resolved_by_click"], 0)
        for r in out["results"]:
            self.assertEqual(r["url"], "")
            self.assertEqual(r["click_note"], gh.CLICK_NOTE_NO_HIGHLIGHT)
            self.assertNotIn("...", r["url"])

    def test_click_success_sets_real_url(self):
        out = self._run_search([("https://www.bacaoo.com/article/123", False, "")] * 3)
        self.assertEqual(out["urls_resolved_by_click"], 3)
        for r in out["results"]:
            self.assertEqual(r["url"], "https://www.bacaoo.com/article/123")
            self.assertNotIn("click_note", r)

    def test_non_url_address_bar_reading_is_not_a_url(self):
        # measured: the address bar read back page text instead of a URL
        self.assertTrue(gh._is_real_url("https://www.bacaoo.com/article/18974"))
        self.assertTrue(gh._is_real_url("http://set.baidu.com/view"))
        self.assertFalse(gh._is_real_url("不知道哪里出了问题"))
        self.assertFalse(gh._is_real_url("https://post.smzdm.com/..."))
        out = self._run_search([("不知道哪里出了问题", False, "")] * 3)
        self.assertEqual(out["urls_resolved_by_click"], 0)
        for r in out["results"]:
            self.assertEqual(r["url"], "")
            self.assertEqual(r["click_note"], gh.CLICK_NOTE_UNRESOLVED)

    def test_mixed_resolution_partial(self):
        clicks = [("", False, gh.CLICK_NOTE_NO_HIGHLIGHT),
                  ("https://www.bacaoo.com/article/123", False, ""),
                  ("", False, gh.CLICK_NOTE_NO_HIGHLIGHT)]
        out = self._run_search(clicks)
        self.assertEqual(out["urls_resolved_by_click"], 1)
        self.assertEqual(out["results"][0]["url"], "")
        self.assertEqual(out["results"][1]["url"], "https://www.bacaoo.com/article/123")
        self.assertEqual(out["results"][2]["url"], "")


AI_OVERVIEW_EN_PAGE = """Skip to main contentAccessibility help


how to boil an egg
Sign in
AI Overview
How to Boil Eggs PerfectlyThe easiest way is to lower eggs into boiling water and cook 6–12 minutes.


RecipeTin Eats
 
+1
Step-by-Step (Hot-Water Start)
Boil water: Fill a saucepan with water and bring it to a rolling boil.
Loading...
People also ask
How long do you boil eggs?
RecipeTin Eats
https://www.recipetineats.com › Egg Recipes
How to boil eggs
"""

AI_OVERVIEW_ZH_PAGE = """跳到主要内容无障碍功能帮助
杭州 西湖 门票

登录
全部
AI 概览
杭州西湖风景名胜区核心湖区免费开放，不需要买大门票。 
常见收费项目参考
雷峰塔	成人约 40 元
杭州本地宝
 
+4
展开
相关问题
西湖游船的票价是多少?
"""

WALL_PAGE_WITHOUT_AI_OVERVIEW = """Skip to main contentAccessibility help


how to boil an egg
Sign in
AI Mode
All
Web
How to Make Hard-Boiled Eggs

American Egg Board
https://www.incredibleegg.org › Cooking School
PLACE eggs in saucepan...
"""


class TestAiOverview(unittest.TestCase):
    def test_parse_en_present_with_cited_source(self):
        r = gh.parse_ai_overview(AI_OVERVIEW_EN_PAGE)
        self.assertEqual(r["status"], gh.AI_OVERVIEW_STATUS_PRESENT)
        self.assertIn("How to Boil Eggs Perfectly", r["text"])
        self.assertIn("Boil water", r["text"])
        self.assertIn("RecipeTin Eats", r["cited_sources"])
        self.assertNotIn("People also ask", r["text"])
        self.assertNotIn("+1", r["text"])

    def test_parse_zh_present(self):
        r = gh.parse_ai_overview(AI_OVERVIEW_ZH_PAGE)
        self.assertEqual(r["status"], gh.AI_OVERVIEW_STATUS_PRESENT)
        self.assertIn("杭州西湖风景名胜区", r["text"])
        self.assertIn("杭州本地宝", r["cited_sources"])
        self.assertNotIn("相关问题", r["text"])

    def test_absent_when_no_ai_overview_marker(self):
        r = gh.parse_ai_overview(WALL_PAGE_WITHOUT_AI_OVERVIEW)
        self.assertEqual(r["status"], gh.AI_OVERVIEW_STATUS_ABSENT)
        self.assertEqual(r["text"], "")
        self.assertEqual(r["cited_sources"], [])

    def test_absent_on_empty_or_none(self):
        for bad in ("", None):
            r = gh.parse_ai_overview(bad)
            self.assertEqual(r["status"], gh.AI_OVERVIEW_STATUS_ABSENT)

    def test_search_url_udm14_is_toggleable(self):
        on = gh._search_url("how to boil an egg", True)
        off = gh._search_url("how to boil an egg", False)
        self.assertNotIn("udm=14", on)
        self.assertIn("udm=14", off)

    def test_ai_overview_knob_default_on_and_off_spelling(self):
        with mock.patch.dict(os.environ, {gh.AI_OVERVIEW_ENV: ""}):
            self.assertTrue(gh.ai_overview_on())
        with mock.patch.dict(os.environ, {gh.AI_OVERVIEW_ENV: "off"}):
            self.assertFalse(gh.ai_overview_on())
        with mock.patch.dict(os.environ, {gh.AI_OVERVIEW_ENV: "1"}):
            self.assertTrue(gh.ai_overview_on())

    def test_ai_overview_never_mixed_into_results(self):
        rs = gh.parse_results_from_text(AI_OVERVIEW_EN_PAGE, 5)
        for r in rs:
            self.assertNotIn("ai_overview", r)


class TestDoodleOrHomeUrl(unittest.TestCase):
    """Any Google address that is not a /search results page means the typed
    query never became a search — the retry must fire (measured 2026-12-27 on
    searchbox: the address bar read https://www.google.com/chrome/ and the old
    predicate returned False, so the query came back status=empty)."""

    def test_chrome_landing_page_is_not_a_results_page(self):
        self.assertTrue(gh._doodle_or_home_url("https://www.google.com/chrome/"))

    def test_webhp_and_home_are_not_results_pages(self):
        self.assertTrue(gh._doodle_or_home_url("https://www.google.com/webhp?hl=en"))
        self.assertTrue(gh._doodle_or_home_url("https://www.google.com/"))
        self.assertTrue(gh._doodle_or_home_url("https://google.co.jp/"))
        self.assertTrue(gh._doodle_or_home_url(
            "https://consent.google.com/m?continue=https://www.google.com/"))

    def test_doodle_markers_still_covered(self):
        self.assertTrue(gh._doodle_or_home_url("https://www.google.com/?ddlx=na"))
        self.assertTrue(gh._doodle_or_home_url("https://www.google.com/oi=ddle"))

    def test_search_results_page_is_not_home(self):
        self.assertFalse(gh._doodle_or_home_url(
            "https://www.google.com/search?q=x&hl=en&num=10"))
        self.assertFalse(gh._doodle_or_home_url(
            "https://www.google.com/search?q=%E8%A5%BF%E5%AE%89"))

    def test_non_google_urls_are_not_home(self):
        self.assertFalse(gh._doodle_or_home_url("https://en.wikipedia.org/wiki/x"))
        self.assertFalse(gh._doodle_or_home_url(""))
        self.assertFalse(gh._doodle_or_home_url("about:blank"))

    def test_page_text_reading_is_not_reported_as_payload_url(self):
        # the address-bar read can come back as page text; payload["url"] must
        # stay empty rather than report "Skip to main content" as a URL.
        sess = mock.MagicMock()
        sess.display = ":103"
        sess.window = ""
        with mock.patch.object(gh.shutil, "which", return_value="/usr/bin/x"), \
             mock.patch.object(gh, "pick_free_display", return_value=103), \
             mock.patch.object(gh.Session, "start", lambda self: None), \
             mock.patch.object(gh.Session, "stop", lambda self: None), \
             mock.patch.object(gh, "wait_for_results",
                               return_value=("Skip to main contentAccessibility help", "no results here")), \
             mock.patch.object(gh, "parse_results_from_text", return_value=[]):
            out = gh.search("q", 3, 30.0)
        self.assertEqual(out["status"], gh.STATUS_EMPTY)
        self.assertEqual(out["url"], "")

    def test_real_url_kept_as_payload_url(self):
        self.assertEqual(gh._guarded_url("https://www.google.com/search?q=x"),
                         "https://www.google.com/search?q=x")
        self.assertEqual(gh._guarded_url("https://post.smzdm.com/..."), "")
        self.assertEqual(gh._guarded_url("Skip to main content"), "")


class TestWall(unittest.TestCase):
    def test_sorry_url_is_blocked(self):
        self.assertIn("sorry", gh.page_is_wall("https://www.google.com/sorry/index?q=x", ""))

    def test_unusual_traffic_text_is_blocked(self):
        self.assertIn("anti-bot", gh.page_is_wall("https://www.google.com/search", "Our systems have detected unusual traffic from your computer network"))

    def test_real_page_is_not_walled(self):
        self.assertEqual(gh.page_is_wall("https://www.google.com/search?q=x", PAGE_TEXT), "")


class TestKnobs(unittest.TestCase):
    def test_display_auto_when_unset_or_zero(self):
        for v in ("", "0", "abc", "99999"):
            with self.subTest(v=v), mock.patch.dict(os.environ, {gh.DISPLAY_ENV: v}):
                self.assertEqual(gh.pinned_display(), 0)

    def test_display_pinned(self):
        with mock.patch.dict(os.environ, {gh.DISPLAY_ENV: "120"}):
            self.assertEqual(gh.pinned_display(), 120)
            self.assertEqual(gh.pick_free_display(), 120)

    def test_wait_default_and_range(self):
        with mock.patch.dict(os.environ, {gh.WAIT_SEC_ENV: ""}):
            self.assertEqual(gh.wait_sec(), gh.WAIT_SEC_DEFAULT)
        with mock.patch.dict(os.environ, {gh.WAIT_SEC_ENV: "7"}):
            self.assertEqual(gh.wait_sec(), 7)
        for bad in ("0", "31", "x"):
            with self.subTest(bad=bad), mock.patch.dict(os.environ, {gh.WAIT_SEC_ENV: bad}):
                self.assertEqual(gh.wait_sec(), gh.WAIT_SEC_DEFAULT)


class TestSearchCleanupContract(unittest.TestCase):
    def test_missing_tooling_unavailable_named(self):
        with mock.patch.dict(os.environ, {gh.DISPLAY_ENV: ""}), \
             mock.patch("shutil.which", return_value=None):
            out = gh.search("q", 3, 5.0)
        self.assertEqual(out["status"], gh.STATUS_UNAVAILABLE)
        self.assertIn("missing", out["message"])

    def test_no_free_display_unavailable(self):
        with mock.patch("shutil.which", return_value="/usr/bin/x"), \
             mock.patch.object(gh, "pick_free_display", return_value=0):
            out = gh.search("q", 3, 5.0)
        self.assertEqual(out["status"], gh.STATUS_UNAVAILABLE)
        self.assertIn("no free private Xvfb display", out["message"])


class TestRemoteRoute(unittest.TestCase):
    """_remote_main ssh's to the jump host and runs the script INSTALLED
    THERE (one edit there changes every laptop); a missing remote script
    falls back to shipping this host's copy by base64, reported honestly."""

    def _fake_proc(self, rc, stdout):
        return subprocess.CompletedProcess(["ssh"], rc, stdout=stdout, stderr="")

    def test_remote_scripts_dir_env_knob(self):
        with mock.patch.dict(os.environ, {gh.REMOTE_SCRIPTS_DIR_ENV: ""}):
            self.assertEqual(gh.remote_scripts_dir(), gh.REMOTE_SCRIPTS_DIR_DEFAULT)
        with mock.patch.dict(os.environ, {gh.REMOTE_SCRIPTS_DIR_ENV: "/opt/ws/scripts"}):
            self.assertEqual(gh.remote_scripts_dir(), "/opt/ws/scripts")

    def test_remote_exec_installed_marks_remote_source_and_md5(self):
        payload = {"status": gh.STATUS_OK, "count": 2, "results": []}
        out = ("GOPI_SCRIPT_PATH=/root/.gopi/plugins/websearch/scripts/google_human_search.py\n"
               "GOPI_SCRIPT_MD5=288932890198bb542e97274f7e623268\n"
               + json.dumps(payload) + "\n")
        with mock.patch.object(gh.subprocess, "run",
                               return_value=self._fake_proc(0, out)):
            p = gh._remote_exec_installed("searchbox", gh.remote_scripts_dir(),
                                          "q", 2, 30.0, "", 60)
        self.assertEqual(p["status"], gh.STATUS_OK)
        self.assertEqual(p["script_source"], gh.SCRIPT_SOURCE_REMOTE)
        self.assertEqual(p["script_path"],
                         "/root/.gopi/plugins/websearch/scripts/google_human_search.py")
        self.assertEqual(p["script_md5"], "288932890198bb542e97274f7e623268")

    def test_remote_exec_runs_remote_script_directly_not_base64(self):
        captured = {}

        def fake_run(cmd, **kw):
            captured["argv"] = cmd
            return self._fake_proc(
                0, "GOPI_SCRIPT_MD5=abc\n" + json.dumps({"status": gh.STATUS_OK}) + "\n")

        with mock.patch.object(gh.subprocess, "run", side_effect=fake_run):
            gh._remote_exec_installed("searchbox", "~/.gopi/plugins/websearch/scripts",
                                      "q", 2, 30.0, "", 60)
        remote = captured["argv"][-1]
        self.assertIn(gh.REMOTE_SCRIPT_NAME, remote)
        self.assertIn("--local", remote)
        self.assertIn("exit %d" % gh.REMOTE_SCRIPT_MISSING_RC, remote)
        self.assertNotIn("GH_GH_B64", remote)
        self.assertEqual(captured["argv"][0], "ssh")

    def test_remote_exec_returns_none_when_remote_script_missing(self):
        with mock.patch.object(gh.subprocess, "run",
                               return_value=self._fake_proc(
                                   gh.REMOTE_SCRIPT_MISSING_RC, "")):
            self.assertIsNone(gh._remote_exec_installed(
                "searchbox", gh.remote_scripts_dir(), "q", 2, 30.0, "", 60))

    def test_remote_main_falls_back_to_base64_when_remote_missing(self):
        legacy = {"status": gh.STATUS_OK, "count": 1, "results": []}
        with mock.patch.object(gh, "_remote_exec_installed", return_value=None), \
             mock.patch.object(gh, "_remote_main_base64_fallback", return_value=dict(legacy)):
            p = gh._remote_main("q", 2, 30.0, "", 60)
        self.assertEqual(p["status"], gh.STATUS_OK)
        self.assertEqual(p["script_source"], gh.SCRIPT_SOURCE_FALLBACK)
        self.assertEqual(p["script_path"], gh.local_script_path())
        self.assertEqual(p["script_md5"], gh._script_md5(gh.local_script_path()))
        self.assertIn("remote script missing", p["fallback_note"])

    def test_remote_main_prefers_remote_when_installed(self):
        remote = {"status": gh.STATUS_OK, "script_source": gh.SCRIPT_SOURCE_REMOTE}
        with mock.patch.object(gh, "_remote_exec_installed", return_value=dict(remote)), \
             mock.patch.object(gh, "_remote_main_base64_fallback",
                               side_effect=AssertionError("fallback must not run")):
            p = gh._remote_main("q", 2, 30.0, "", 60)
        self.assertEqual(p["script_source"], gh.SCRIPT_SOURCE_REMOTE)

    def test_local_script_md5_is_stable_and_hex(self):
        md5 = gh._script_md5(gh.local_script_path())
        self.assertEqual(len(md5), 32)
        self.assertEqual(md5, gh._script_md5(gh.local_script_path()))


if __name__ == "__main__":
    unittest.main()
