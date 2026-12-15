#!/usr/bin/env python3
"""merge_results.py 回归测试 —— 生成类方法不得为任何结果贡献 n_sources/一致性加分。

运行:
  python3 plugins/websearch/tests/test_merge_agreement.py -v
  MERGE_SCRIPT=/path/to/old/merge_results.py python3 ... -v   # 旧逻辑下应当变红

## 这个文件钉住的缺陷

`score_result` 的 `(n_sources-1)*AGREEMENT_BONUS` 一项，`n_sources` 原本是
`len(_sources)` —— 即"有几个方法报告了这条"，把**生成类方法**（deepseek：返回
的是模型写的一段答案，不是对网页索引的检索命中）与真检索方法同场计数。于是：

  一条真检索结果（bing） + 一个 deepseek 生成的、与它 URL 相同（或
  domain+title 相似）的答案  ⇒  n_sources 1→2，score +1.5

这个 +1.5 的含义是"两个独立来源互相印证"，但实际只有**一个**来源做过检索，另一个
是模型自己写的话。一条未经任何检索印证的断言，因此看起来被多源交叉验证过。它也可
以反过来咬人：deepseek 先到、bing 后到，幸存者以 deepseek 的身份（权重 0.6）计分，
一条真结果被从 16.0 拖到 13.5 —— 生成物的影响落在别人的分数上。

## 修复后的判据（本文件的断言）

1. 生成类方法**仍出现在输出里**，`source`/`sources` 如实标注为 deepseek（不是
   把它删掉、藏起来或改标成检索方法）；
2. 它**不贡献** n_sources：`bing + deepseek(同 URL)` 的 score 必须与 `只有 bing`
   **逐位相同**；
3. 它**不改变**别人的身份：`deepseek 先 + bing 后` 的 score 同样等于 `只有 bing`；
4. 真检索方法之间的一致性加分**行为不变**：`bing + google` 仍是 n_sources=2 /
   +1.5，加进第三个生成类方法后仍是 2 / +1.5（旧逻辑会给到 3 / +3.0）；
5. 生成类结果自身的分数不被惩罚成负数（n_sources=0 时 `max(...,0)` 兜底），它照
   常按自己的 method_weight 排序 —— 修复的是"给别人加分"，不是"让生成物消失"。

## 为什么用 MERGE_SCRIPT 而不是重新实现一份判分

判据必须是**被测脚本真实输出的 score**。本文件不重算公式，它跑真实的
`merge_results.py`，读它 stdout 的 JSON。`MERGE_SCRIPT` 让同一份断言可以对着修复前
的副本再跑一次 —— 那是 red proof（旧逻辑下断言 4/2/3 全部失败），不是一句声讨。
"""
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
REPO_SCRIPT = os.path.normpath(os.path.join(HERE, "..", "scripts", "merge_results.py"))
# 被测脚本：默认仓库副本；MERGE_SCRIPT 指向别的副本时测的就是那一份（red proof）。
MERGE_SCRIPT = os.environ.get("MERGE_SCRIPT") or REPO_SCRIPT

QUERY = "go 1.24 released"

# 一条真检索结果，与两个生成类 payload。生成类的"url"与 bing 完全相同，这是
# 最有利的攻击形态：判重必然命中，n_sources 必然被它抬起来。
BING = {"status": "ok", "method": "bing", "elapsed_ms": 1, "count": 1,
        "results": [{"title": "Go 1.24 released", "url": "https://go.dev/blog/go1.24",
                     "snippet": "The Go team released 1.24"}]}
GOOGLE = {"status": "ok", "method": "google", "elapsed_ms": 1, "count": 1,
          "results": [{"title": "Go 1.24 released", "url": "https://go.dev/blog/go1.24/",
                       "snippet": "go1.24"}]}
DEEPSEEK_SAME_URL = {"status": "ok", "method": "deepseek", "elapsed_ms": 1, "count": 1,
                     "results": [{"title": "Go 1.24 released",
                                  "url": "https://go.dev/blog/go1.24",
                                  "text": "Go 1.24 released, see go.dev"}]}
# 真实形态：deepseek_ask.py 只产出一段 text，没有 title 也没有 url。
DEEPSEEK_TEXT_ONLY = {"status": "ok", "method": "deepseek", "elapsed_ms": 1, "count": 1,
                      "results": [{"text": "Go 1.24 released, see go.dev"}]}


def run_merge(payloads, query=QUERY):
    """跑真实脚本，返回解析后的输出 JSON。"""
    tmp = tempfile.mkdtemp(prefix="merge-agreement-")
    paths = []
    for i, p in enumerate(payloads):
        path = os.path.join(tmp, "%02d-%s.json" % (i, p.get("method", "?")))
        with open(path, "w", encoding="utf-8") as f:
            json.dump(p, f, ensure_ascii=False)
        paths.append(path)
    cmd = [sys.executable, MERGE_SCRIPT] + paths + ["--query", query]
    out = subprocess.run(cmd, capture_output=True, text=True)
    if out.returncode != 0:
        raise AssertionError("merge_results.py failed (%s): %s\n%s"
                             % (out.returncode, out.stdout[-2000:], out.stderr[-2000:]))
    return json.loads(out.stdout)


def by_url_or_text(payload, needle):
    """从输出里挑出含 needle 的那条（生成类没有 url，按 text/snippet 找）。"""
    for r in payload["results"]:
        blob = " ".join(str(r.get(k, "")) for k in ("url", "title", "snippet", "text"))
        if needle in blob:
            return r
    raise AssertionError("no result matched %r in %s" % (needle, json.dumps(payload, ensure_ascii=False)))


class TestGenerativeMethodDoesNotAddAgreement(unittest.TestCase):
    """生成类方法：出现在输出里、标注清楚，但不为任何结果贡献 n_sources。"""

    def test_mergescript_is_the_expected_file(self):
        # 自证非空转：测的必须是一个真实存在的脚本，否则下面每条断言都会
        # 以"脚本跑不起来"的形式通过/失败得毫无意义。
        self.assertTrue(os.path.isfile(MERGE_SCRIPT), MERGE_SCRIPT)
        with open(MERGE_SCRIPT, encoding="utf-8") as f:
            self.assertGreater(len(f.read()), 1000, "merge script looks empty")

    def test_generative_does_not_raise_the_retrieval_score(self):
        """核心断言：bing + deepseek(同 URL) 的 score 与"只有 bing"完全相同。"""
        only_bing = run_merge([BING])
        with_generative = run_merge([BING, DEEPSEEK_SAME_URL])

        bing_alone = by_url_or_text(only_bing, "go.dev/blog/go1.24")
        survivor = by_url_or_text(with_generative, "go.dev/blog/go1.24")

        self.assertEqual(len(only_bing["results"]), 1)
        self.assertEqual(len(with_generative["results"]), 1,
                         "同 URL 的两条应当仍被判重合并成一条（不是拆成两条）")
        self.assertEqual(
            survivor["score"], bing_alone["score"],
            "生成类方法不得给真检索结果加分：%s vs %s" % (survivor["score"], bing_alone["score"]))
        self.assertEqual(survivor["n_sources"], 1,
                         "n_sources 必须只数真检索方法（实际 %r）" % survivor.get("n_sources"))

    def test_generative_first_does_not_demote_the_retrieval_result(self):
        """顺序攻击：deepseek 先到，真结果不能被它的身份/权重代表。"""
        only_bing = run_merge([BING])
        generative_first = run_merge([DEEPSEEK_SAME_URL, BING])

        bing_alone = by_url_or_text(only_bing, "go.dev/blog/go1.24")
        survivor = by_url_or_text(generative_first, "go.dev/blog/go1.24")

        self.assertEqual(
            survivor["score"], bing_alone["score"],
            "生成类先到时，真结果的分数必须仍是 %s（实际 %s）" % (bing_alone["score"], survivor["score"]))
        self.assertEqual(survivor["n_sources"], 1)
        self.assertEqual(survivor["source"], "bing",
                         "真结果应当由检索方法代表，实际被 %r 代表" % survivor["source"])

    def test_generative_result_is_still_present_and_labelled(self):
        """它仍在输出里，source/sources 如实标注，n_sources=0。"""
        merged = run_merge([BING, DEEPSEEK_TEXT_ONLY])
        self.assertEqual(merged["count"], 2, "生成类结果必须仍出现在融合输出里")

        gen = by_url_or_text(merged, "Go 1.24 released, see go.dev")
        self.assertEqual(gen["source"], "deepseek")
        self.assertEqual(gen["sources"], ["deepseek"])
        self.assertEqual(gen["n_sources"], 0,
                         "没有任何检索印证的生成结果，n_sources 必须是 0（实际 %r）" % gen.get("n_sources"))

        ret = by_url_or_text(merged, "go.dev/blog/go1.24")
        self.assertEqual(ret["source"], "bing")
        self.assertEqual(ret["n_sources"], 1)

    def test_generative_alone_is_not_penalised(self):
        """修复的是"给别人加分"，不是"惩罚生成物"：它自己的分照常。"""
        alone = run_merge([DEEPSEEK_SAME_URL])
        self.assertEqual(alone["count"], 1)
        r = alone["results"][0]
        self.assertEqual(r["source"], "deepseek")
        self.assertEqual(r["n_sources"], 0)
        # deepseek 权重 0.6 * 10 + 命中 3 词 * 2.0 - rank 0 = 12.0，与修复前一致
        # （旧逻辑这里 n_sources=1，(1-1)*1.5=0，所以两边都是 12.0）。
        self.assertEqual(r["score"], 12.0, "生成结果自身的分数不该被改动（实际 %s）" % r["score"])

    def test_two_generatives_do_not_corroborate_each_other(self):
        """两个生成物说同一件事，仍然没有任何检索印证 —— n_sources 是 0，不是 1。"""
        merged = run_merge([DEEPSEEK_SAME_URL, dict(DEEPSEEK_SAME_URL)])
        self.assertEqual(merged["count"], 1, "两个同 URL 的生成物应被判重合并")
        r = merged["results"][0]
        self.assertEqual(r["n_sources"], 0,
                         "两个生成物不能互相凑成 n_sources（实际 %r）" % r.get("n_sources"))
        self.assertEqual(r["score"], 12.0,
                         "两个生成物互不印证，分数与单个生成物相同（实际 %s）" % r["score"])


class TestRetrievalAgreementIsUnchanged(unittest.TestCase):
    """真检索方法之间的一致性加分：行为必须与修复前逐位相同。"""

    def test_bing_plus_google_still_gets_the_agreement_bonus(self):
        merged = run_merge([BING, GOOGLE])
        self.assertEqual(merged["count"], 1, "两个检索源报同一 URL 应合并为一条")
        r = merged["results"][0]
        self.assertEqual(r["n_sources"], 2)
        # bing 权重 1.0*10 + 3 词*2.0 + (2-1)*1.5 = 17.5
        self.assertEqual(r["score"], 17.5,
                         "检索↔检索的一致性加分必须不变（实际 %s）" % r["score"])

    def test_adding_a_generative_does_not_change_the_retrieval_pair(self):
        """第三个"来源"如果是生成类，n_sources 仍是 2、score 仍是 17.5。"""
        pair = run_merge([BING, GOOGLE])
        plus_generative = run_merge([BING, GOOGLE, DEEPSEEK_SAME_URL])

        pair_r = pair["results"][0]
        plus_r = plus_generative["results"][0]
        self.assertEqual(plus_r["n_sources"], 2)
        self.assertEqual(plus_r["score"], pair_r["score"],
                         "生成类不得再给两条真结果加第三份分（实际 %s vs %s）"
                         % (plus_r["score"], pair_r["score"]))
        # 生成物仍然被记录下来：sources 是"谁报告了它"的完整事实。
        self.assertEqual(plus_r["sources"], ["bing", "google", "deepseek"])
        self.assertEqual(plus_r["source"], "bing")

    def test_arxiv_counts_as_retrieval(self):
        """arxiv 是真检索方法，它的印证照加。"""
        arxiv = {"status": "ok", "method": "arxiv", "elapsed_ms": 1, "count": 1,
                 "results": [{"title": "Go 1.24 released", "url": "https://go.dev/blog/go1.24",
                              "abstract_snippet": "x", "published": "2026-01-01"}]}
        merged = run_merge([BING, arxiv])
        r = merged["results"][0]
        self.assertEqual(r["n_sources"], 2)
        self.assertEqual(r["score"], 17.5)


if __name__ == "__main__":
    unittest.main(verbosity=2)
