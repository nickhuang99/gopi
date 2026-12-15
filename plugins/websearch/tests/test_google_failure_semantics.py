#!/usr/bin/env python3
"""google_search.py 失败语义 / 时间预算 / 判墙的回归测试（epic 01a228e3）。

运行:  python3 plugins/websearch/tests/test_google_failure_semantics.py -v

被锁住的三条实测事实（修复前 → 修复后）：

  1) **「被墙」与「无结果」被写成同一句 empty** —— 下游 agent 读到 empty 会当作
     「网上没有资料」并停止。这是静默假阴性，比报错更贵。
     现在有独立的 status=blocked，且 message 必须点名是哪一堵墙。
  2) **一次失败要 24.5s** —— CDP 串行失败(3.5s) + curl SERP(2.6s) + News RSS(3.9s)。
     现在两条腿并发，墙钟 = 最慢的那条腿，整进程由 budget_sec 兜住（epic 要求 ≤8s）。
  3) **CDP 主路径从来没把 query 传给网关** —— `bash -s <arg>` 把参数放进 $1，而
     `python3 -c` 的 sys.argv 里没有它（实测 sys.argv == ['-c']，q == ''），所以主
     路径即使没被墙也在搜空串。现在 query 经 ENVIRONMENT 传递。
"""
import os
import sys
import time
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, "..", "scripts"))

import google_search as g  # noqa: E402


def leg(name, state, detail="", results=None):
    return g._leg(name, state, detail, results)


R = [{"title": "t", "url": "http://example.com/1", "snippet": "s"}]


class TestDecideDistinguishesWallFromEmpty(unittest.TestCase):
    """① 被墙 ≠ 无结果。decide() 是 PURE 的，无需网络。"""

    def test_wall_is_not_reported_as_empty(self):
        status, message = g.decide([
            leg(g.LEG_CDP, g.STATUS_BLOCKED, "google served reCAPTCHA /sorry challenge"),
            leg(g.LEG_NEWS_RSS, g.STATUS_EMPTY, "news rss returned 0 items"),
        ])
        self.assertEqual(status, g.STATUS_BLOCKED)
        self.assertIn("blocked", message)
        self.assertIn("NOT an empty result set", message)
        # 具体是哪一堵墙必须说出来，不能只报一个状态码
        self.assertIn("reCAPTCHA /sorry", message)

    def test_genuine_empty_stays_empty(self):
        status, message = g.decide([
            leg(g.LEG_CDP, g.STATUS_EMPTY, "gateway returned no results"),
            leg(g.LEG_NEWS_RSS, g.STATUS_EMPTY, "news rss returned 0 items"),
        ])
        self.assertEqual(status, g.STATUS_EMPTY)
        self.assertNotIn("blocked", message)

    def test_empty_from_one_leg_never_masks_another_legs_wall(self):
        # 这是修复前的实际组合：CDP 说 empty、curl 说 js-walled。旧逻辑报 empty。
        status, _ = g.decide([
            leg(g.LEG_CDP, g.STATUS_EMPTY, "gateway returned no results"),
            leg(g.LEG_SERP, g.STATUS_BLOCKED, "enablejs/sorry wall to curl"),
        ])
        self.assertEqual(status, g.STATUS_BLOCKED)

    def test_results_win_over_a_walled_sibling_leg(self):
        status, message = g.decide([
            leg(g.LEG_CDP, g.STATUS_BLOCKED, "reCAPTCHA /sorry"),
            leg(g.LEG_NEWS_RSS, g.STATUS_OK, "source: google news rss", R),
        ])
        self.assertEqual(status, g.STATUS_OK)
        self.assertIn("news rss", message)

    def test_all_timeouts_report_timeout(self):
        status, _ = g.decide([
            leg(g.LEG_CDP, g.STATUS_TIMEOUT, "ssh timed out"),
            leg(g.LEG_SERP, g.STATUS_TIMEOUT, "ssh timed out"),
        ])
        self.assertEqual(status, g.STATUS_TIMEOUT)

    def test_no_leg_at_all_is_unavailable_not_empty(self):
        # 「请求根本没发出」既不是 empty 也不是 blocked（本 epic 的三态之一）
        status, message = g.decide([])
        self.assertEqual(status, g.STATUS_UNAVAILABLE)
        self.assertIn("unavailable", message)


class TestBudgetAndConcurrency(unittest.TestCase):
    """② 时间预算：串行叠加是 24.5s 的来源；并发后墙钟 ≈ 最慢的那条腿。"""

    def test_legs_run_concurrently_not_serially(self):
        delay = 0.30
        start = time.monotonic()

        def slow_cdp(query, count, timeout):
            time.sleep(delay)
            return leg(g.LEG_CDP, g.STATUS_BLOCKED, "reCAPTCHA /sorry")

        def slow_serp(query, count, timeout):
            time.sleep(delay)
            return leg(g.LEG_SERP, g.STATUS_BLOCKED, "enablejs wall")

        status, _, _, legs = g.search("q", 5, budget_sec=g.DEFAULT_BUDGET_SEC,
                                      runner_cdp=slow_cdp, runner_serp=slow_serp)
        elapsed = time.monotonic() - start
        self.assertEqual(status, g.STATUS_BLOCKED)
        self.assertEqual(len(legs), 2)
        # 串行会是 2*delay；并发必须明显更快（留足 CI 抖动余量）
        self.assertLess(elapsed, delay * 1.8, "legs ran serially: %.3fs" % elapsed)

    def test_whole_call_stays_inside_the_budget(self):
        # 一条腿挂死：整次调用仍必须落在 budget 附近，不许无限等
        def hanging_cdp(query, count, timeout):
            time.sleep(30)
            return leg(g.LEG_CDP, g.STATUS_OK, "late", R)

        def fast_serp(query, count, timeout):
            return leg(g.LEG_SERP, g.STATUS_BLOCKED, "enablejs wall")

        budget = 1.0
        start = time.monotonic()
        status, _, _, legs = g.search("q", 5, budget_sec=budget,
                                      runner_cdp=hanging_cdp, runner_serp=fast_serp)
        elapsed = time.monotonic() - start
        self.assertLess(elapsed, budget + 2 * g.MIN_LEG_SEC + 1.0,
                        "budget not enforced: %.2fs" % elapsed)
        states = {l["leg"]: l["state"] for l in legs}
        self.assertEqual(states[g.LEG_SERP], g.STATUS_BLOCKED)
        # 挂死的腿被裁决为 timeout（它没能在预算内交出证据）
        self.assertEqual(states[g.LEG_CDP], g.STATUS_TIMEOUT)

    def test_a_crashing_leg_does_not_take_the_other_down(self):
        def boom(query, count, timeout):
            raise RuntimeError("ssh exploded")

        def ok_serp(query, count, timeout):
            return leg(g.LEG_NEWS_RSS, g.STATUS_OK, "news rss", R)

        status, _, results, _ = g.search("q", 5, runner_cdp=boom, runner_serp=ok_serp)
        self.assertEqual(status, g.STATUS_OK)
        self.assertEqual(len(results), 1)

    def test_default_budget_matches_the_epic_ceiling(self):
        # epic 的硬指标：整次调用 ≤8s。常量被改动要在这里失败。
        self.assertLessEqual(g.DEFAULT_BUDGET_SEC, 8.0)


class TestSerpLegClassification(unittest.TestCase):
    """③ 远端退出码 / 标记 → 腿的投票。ssh 被注入掉，无需网络。"""

    def _with_ssh(self, stdout, rc):
        orig = g._ssh_run
        g._ssh_run = lambda script, qb, timeout: (stdout, False, rc, "")
        self.addCleanup(lambda: setattr(g, "_ssh_run", orig))

    def test_enablejs_marker_with_no_items_is_blocked(self):
        self._with_ssh("@@SRC=news-rss-empty\n<rss></rss>", g.WALL_EXIT_CODE)
        legout = g.serp_leg("q", 5, 5)
        self.assertEqual(legout["state"], g.STATUS_BLOCKED)

    def test_zero_items_without_a_wall_is_empty(self):
        # News RSS 200 且 0 条 item，且 SERP 也没被墙 → 真「没有」
        self._with_ssh("@@SRC=news-rss-empty\n<rss></rss>", g.EMPTY_EXIT_CODE)
        legout = g.serp_leg("q", 5, 5)
        self.assertEqual(legout["state"], g.STATUS_EMPTY)

    def test_anti_bot_http_status_is_blocked(self):
        self._with_ssh("@@SRC=ERR:429", g.WALL_EXIT_CODE)
        legout = g.serp_leg("q", 5, 5)
        self.assertEqual(legout["state"], g.STATUS_BLOCKED)
        self.assertIn("429", legout["detail"])

    def test_news_rss_items_are_a_real_success_path(self):
        rss = ("<rss><channel><item><title>Real headline</title>"
               "<description>&lt;a href=\"https://news.google.com/rss/articles/X\"&gt;"
               "Real headline&lt;/a&gt;&amp;nbsp;&amp;nbsp;- Source</description>"
               "<link>https://news.google.com/rss/articles/X</link></item>"
               "</channel></rss>")
        self._with_ssh("@@SRC=news-rss\n" + rss, 0)
        legout = g.serp_leg("q", 5, 5)
        self.assertEqual(legout["state"], g.STATUS_OK)
        self.assertEqual(len(legout["results"]), 1)
        self.assertEqual(legout["results"][0]["title"], "Real headline")


class TestCDPLegQueryIsActuallyPassed(unittest.TestCase):
    """③ 主路径曾经永远搜空串：query 必须真的到达远端 python。"""

    def test_remote_cdp_script_reads_query_from_environment(self):
        # 修复的是「argv 里没有 -c 之后的参数」这个机制本身：脚本必须从
        # Q_B64 读，而不是 sys.argv。
        self.assertIn("Q_B64", g.REMOTE_CDP)
        self.assertIn("os.environ", g.REMOTE_CDP)
        self.assertNotIn("sys.argv[1]", g.REMOTE_CDP)

    def test_settings_timeout_is_handed_to_the_gateway(self):
        self.assertIn(str(g.CDP_GATEWAY_PORT), g.REMOTE_CDP)

    def test_cdp_blocked_field_is_authoritative_regardless_of_message_text(self):
        # 旧版靠 `"challenge" in message` 这种子串匹配判墙，网关冷/热两种
        # 文本不一致时漏判（实测导致 24.5s 且报 empty）。现在看结构化字段。
        orig = g._ssh_run
        g._ssh_run = lambda script, qb, timeout: (
            '{"status":"empty","blocked":true,"results":[],'
            '"message":"some entirely new wording"}', False, 0, "")
        self.addCleanup(lambda: setattr(g, "_ssh_run", orig))
        legout = g.cdp_leg("q", 5, 5)
        self.assertEqual(legout["state"], g.STATUS_BLOCKED)

    def test_cdp_plain_empty_without_a_wall_marker_stays_empty(self):
        orig = g._ssh_run
        g._ssh_run = lambda script, qb, timeout: (
            '{"status":"empty","results":[],"message":"no hits for that query"}',
            False, 0, "")
        self.addCleanup(lambda: setattr(g, "_ssh_run", orig))
        legout = g.cdp_leg("q", 5, 5)
        self.assertEqual(legout["state"], g.STATUS_EMPTY)



class TestMergeKeepsBlockedApartFromEmpty(unittest.TestCase):
    """④ 合并层：全部空手而归时，「被墙」不许被写成 empty。

    实测缺陷：google 是 merged 三腿之一，被墙后 merge 报 status=empty /
    "no usable results"，下游把「被墙」读成「没有资料」。现在只有当没有任何
    ok 来源时状态才由是否被墙决定。
    """

    def _merge(self, payloads):
        import json as _json
        import tempfile
        import merge_results as m
        return m.merge(payloads, "q", dict(m.DEFAULT_WEIGHTS),
                       m.DEFAULT_THRESHOLD, 5)

    def test_all_walled_is_blocked_not_empty(self):
        out = self._merge([
            {"status": "blocked", "method": "google", "results": []},
            {"status": "empty", "method": "arxiv", "results": []},
        ])
        self.assertEqual(out["status"], "blocked")
        self.assertIn("NOT an empty result set", out["message"])
        self.assertIn("google", out["message"])

    def test_genuine_empty_stays_empty(self):
        out = self._merge([{"status": "empty", "method": "arxiv", "results": []}])
        self.assertEqual(out["status"], "empty")
        self.assertNotIn("blocked", out["message"])

    def test_a_surviving_source_wins_over_a_walled_one(self):
        out = self._merge([
            {"status": "ok", "method": "bing",
             "results": [{"title": "t", "url": "http://a/1", "snippet": "s"}]},
            {"status": "blocked", "method": "google", "results": []},
        ])
        self.assertEqual(out["status"], "ok")
        self.assertEqual(out["count"], 1)
        # 每腿结局仍如实记录在 inputs 里（不把 google 算成参与融合的来源）
        by_method = {i["method"]: i["status"] for i in out["inputs"]}
        self.assertEqual(by_method["google"], "blocked")


if __name__ == "__main__":
    unittest.main()
