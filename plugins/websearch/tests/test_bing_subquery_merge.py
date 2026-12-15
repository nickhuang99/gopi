#!/usr/bin/env python3
"""Regression guard for the bing leg's SPACE-SEPARATED CHINESE QUERY defect —
2026-12-01.

THE DEFECT (measured on this host, evidence under
`~/.gopi/sessions/01a22eff-d06b-76c2-9aae-e42976051cf5/artifacts/`).

`gopi tool web search --method bing "粟裕 苏中战役 国军"` returned

    {"status":"filtered","count":0,"upstream_count":5,
     "message":"bing ranked 5 result(s), none of which matched any query term"}

and the 5 upstream rows were, in order: 粟（汉语汉字）_百度百科 / 粟（禾本科狗
尾草属植物）_百度百科 / 粟怎么读_新华字典 / 粟 sù - 汉典 / 稷、黍，粟，究竟指
什么？. The query echoed correctly in the page title ("粟裕 苏中战役 国军 - 搜索"),
the organic blocks parsed, and NOTHING was blocked — bing's Chinese index matched
the FIRST CHARACTER of the first token and ranked that hanzi's dictionary pages.

What this test exists to protect, in one sentence: **the gate was right and the
QUERY was wrong**, so the fix belongs on the query-construction side and the gate
must be left exactly as it is. If a future edit "fixes" a filtered result by
loosening `junk_serp` / `query_terms` / `finalize`, the real rows below start
coming back as `ok` with a dictionary page quoted as a source — the failure this
file's second class pins from the other direction.

WHY A SPLIT-AND-MERGE FIX IS THE ONE THAT KEEPS THE GATE HONEST: each term is
searched on its own (every single term was measured to return the correct page:
粟裕 → 粟裕_百度百科, 苏中战役 → 苏中七战七捷_百度百科, 国军 → 国民革命军_百度
百科), the union is deduped, and then **the SAME gate judges the union against
the FULL query**. Nothing in `junk_serp` learns that a fallback happened.

Run: python3 tests/test_bing_subquery_merge.py -v
"""
import importlib.util
import os
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
DEFAULT_SCRIPT = os.path.normpath(os.path.join(HERE, "..", "scripts", "bing_search.py"))
SCRIPT = os.environ.get("BING_SCRIPT") or DEFAULT_SCRIPT


def load_script(path):
    spec = importlib.util.spec_from_file_location("bing_search_under_test", path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


bing = load_script(SCRIPT)

TESTDATA = os.path.join(HERE, "testdata")
# Captured from cn.bing.com 2026-11-30 / 2026-12-01, trimmed to li.b_algo blocks.
DEGENERATE_PAGE = os.path.join(TESTDATA, "bing_degenerate_suzhong.html")  # 苏中战役 → 苏 dictionary pages
HEALTHY_PAGE = os.path.join(TESTDATA, "bing_real_suzhong_cn.html")        # 苏中战役 → correct pages

MULTI_QUERY = "粟裕 苏中战役 国军"
SINGLE_QUERY = "苏中战役"


def load(path):
    with open(path, "r", errors="replace") as fh:
        return fh.read()


def one(page):
    """A fetcher standing in for `fetch_cjk`, serving a CAPTURED page."""
    return lambda query, count: (load(page), "", "")


class TestSplitTokens(unittest.TestCase):
    """The splitter must produce terms that can each be searched on their own."""

    def test_space_separated_cjk_query_splits_into_its_terms(self):
        self.assertEqual(bing.split_tokens(MULTI_QUERY),
                         ["粟裕", "苏中战役", "国军"])

    def test_single_term_query_has_nothing_to_split(self):
        """<=1 token means the split-retry must NOT run: re-issuing the whole
        query verbatim would double every single-term lookup for nothing."""
        self.assertEqual(len(bing.split_tokens(SINGLE_QUERY)), 1)

    def test_stopwords_and_empties_are_dropped(self):
        """A scaffold word is not a terminable search term — searching it would
        contribute a page about the word itself to the merged set."""
        self.assertNotIn("paper", bing.split_tokens("shunyu yao paper"))

    def test_bounded_by_max_subqueries(self):
        """Each token costs an HTTP round trip, so the fan-out is capped."""
        many = " ".join("t%d" % i for i in range(bing.MAX_SUBQUERIES + 5))
        self.assertLessEqual(len(bing.split_tokens(many)), bing.MAX_SUBQUERIES)


class TestMergeKeepsTheGateAndTheCount(unittest.TestCase):
    """The merged set is judged by the SAME gate, and honours the caller's count."""

    def _merge(self, page, count):
        real = bing.fetch_cjk
        bing.fetch_cjk = one(page)
        try:
            return bing.subquery_merge(MULTI_QUERY, count)
        finally:
            bing.fetch_cjk = real

    def test_merged_results_satisfy_the_full_query_gate(self):
        """The union passes `junk_serp` against the FULL query — the fallback
        never asks the gate to accept something it would have rejected."""
        merged, _ = self._merge(HEALTHY_PAGE, 5)
        self.assertIsNotNone(merged, "a healthy per-term page must merge")
        self.assertFalse(bing.junk_serp(MULTI_QUERY, merged),
                         "the merged union must pass the SAME gate on the FULL query")

    def test_merged_results_honour_the_callers_count(self):
        """--count is the caller's bound on context; a fix must not widen it."""
        for count in (3, 5, 8, 20):
            merged, _ = self._merge(HEALTHY_PAGE, count)
            self.assertLessEqual(len(merged), count,
                                 "count=%d was exceeded: %d" % (count, len(merged)))

    def test_every_term_is_represented_not_just_the_first(self):
        """A first-come-first-served merge degenerates into a single-term search,
        which is the defect wearing a fix: each term gets a share."""
        merged, per_term = self._merge(HEALTHY_PAGE, 5)
        contributing = [t for t, status, n in per_term if status == bing.STATUS_OK and n > 0]
        self.assertEqual(len(contributing), len(bing.split_tokens(MULTI_QUERY)),
                         "every term must contribute at least one row: %r" % (per_term,))

    def test_single_term_query_does_not_merge(self):
        """>=1 term only: return None so the caller keeps its honest filtered
        verdict rather than re-running the identical query."""
        self.assertIsNone(bing.subquery_merge(SINGLE_QUERY, 5))


class TestGateIsNotLoosened(unittest.TestCase):
    """The other direction: the fallback must never launder a decoy page."""

    def test_a_term_that_itself_runs_off_contributes_nothing(self):
        """Every term served the DICTIONARY page ⇒ nothing merges ⇒ None, and
        the caller still reports filtered. This is the exact page the gate was
        built for; the fallback must not become a bypass for it."""
        real = bing.fetch_cjk
        bing.fetch_cjk = one(DEGENERATE_PAGE)
        try:
            self.assertIsNone(
                bing.subquery_merge(MULTI_QUERY, 5),
                "a decoy page served for every term must merge into NOTHING")
        finally:
            bing.fetch_cjk = real

    def test_gate_verdict_on_the_captured_decoy_is_unchanged(self):
        """Pin the gate's own answer: the captured degenerate page is still junk
        for a multi-term query. A loosened gate would flip this to False."""
        res = bing.parse_results(load(DEGENERATE_PAGE), 5)
        self.assertTrue(bing.junk_serp(MULTI_QUERY, res))
        self.assertTrue(bing.junk_serp(SINGLE_QUERY, res))


if __name__ == "__main__":
    print("script under test: %s" % SCRIPT)
    unittest.main()
