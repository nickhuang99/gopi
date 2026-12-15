#!/usr/bin/env python3
"""finalize()'s three outcomes must be three DIFFERENT statuses — 2026-11-30.

WHAT WAS WRONG (measured, evidence under
`~/.gopi/sessions/01a228e3-.../evidence/README.md`).

`gopi web search "李默庵 整编第八十三师"` printed

    {"status": "empty", ...,
     "message": "bing returned results unrelated to the query (possible bot
                 soft-block); treating as empty — try google/arxiv"}

while the page it had in hand was a perfectly readable SERP: HTTP 200,
101 kB, the query echoed correctly in the search box, **10 `li.b_algo`
organic blocks**, 5 of them parsed. Nothing was blocked and nothing was
empty. Three separate claims in that one message were wrong:

  a. "possible bot soft-block" — there is not one piece of wall evidence in
     the page (no challenge marker, no redirect, no empty body). The
     attribution was invented.
  b. the count — 5 real upstream results were swallowed and the reader was
     told `count: 0` with no way to learn that anything had been ranked.
  c. "try google/arxiv" — measured that day from this host, the overseas
     egress returns a *decoy* Google SERP for the same query ("Google",
     "Sign in - Google Accounts", "Google Search - A new kind of help"), so
     the advice pointed at something strictly worse.

The cause is bing's own ranking, not a transport failure: for a multi-term
Chinese query the upstream index matches the FIRST character only
(李默庵 整编第八十三师 → 李姓/汉典 pages; 苏中战役 → 苏/苏姓 pages; while
苏中 alone, and 淮海战役, rank correctly). That is upstream behaviour this
script cannot fix, and it is exactly why the script must not dress it up as
a wall.

WHAT THE FIX IS, AND WHAT IT IS NOT. The gate itself is NOT loosened: a
result that does not match the query is still never reported as `ok` (that
would be trading a false negative for a false positive, which is the
regression `test_bing_scenario.py` already guards in the other direction).
What changes is the REPORT:

  ok        — the gate let >=1 result through
  filtered  — the page was read, N organic results were ranked, none matched
              any query term ⇒ `status=filtered`, `upstream_count=N`,
              `count=0`, and a message that says what actually happened
  empty     — the page was read and carried no organic block at all

Run: python3 tests/test_bing_finalize_semantics.py -v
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
# Captured from cn.bing.com on 2026-11-30, trimmed to the `li.b_algo` blocks.
DEGENERATE_PAGE = os.path.join(TESTDATA, "bing_degenerate_suzhong.html")  # 苏中战役
REAL_CN_PAGE = os.path.join(TESTDATA, "bing_real_huaihai_cn.html")        # 淮海战役
HEALTHY_SUZHONG_PAGE = os.path.join(TESTDATA, "bing_real_suzhong_cn.html")  # 苏中战役, healthy sample

DEGENERATE_QUERY = "苏中战役"
REAL_CN_QUERY = "淮海战役"

# The two phrases the old message carried. Neither may come back: the first is
# an attribution with no evidence behind it, the second a recommendation that
# was measured to be worse than doing nothing.
BANNED_SOFT_BLOCK = "soft-block"
BANNED_TRY_GOOGLE = "try google"


def load(path):
    with open(path, "r", errors="replace") as fh:
        return fh.read()


def verdict(page_path, query, count=5):
    """Exactly what main() does for one source: parse then finalize."""
    res = bing.parse_results(load(page_path), count)
    return bing.finalize({"status": "unavailable", "method": "bing",
                          "results": [], "count": 0}, res, query, count)


def msg_of(payload):
    """`finalize` omits the message on a plain ok (nothing to report); an
    ABSENT message is as clean as an empty one, so read it that way instead of
    assuming the key is there."""
    return payload.get("message") or ""


class TestFilteredIsNotReportedAsEmpty(unittest.TestCase):
    """The B defect: a read-and-rejected page must not claim emptiness."""

    def setUp(self):
        self.page = load(DEGENERATE_PAGE)
        self.parsed = bing.parse_results(self.page, 5)

    def test_the_captured_page_really_does_parse(self):
        """Guard the premise: if this page stopped parsing, the test below
        would be asserting on an empty list and proving nothing."""
        self.assertGreaterEqual(
            len(self.parsed), 5,
            "the captured 苏中战役 page must still parse into >=5 organic "
            "results, else the filtered-vs-empty test is a vacuum")
        self.assertTrue(bing.junk_serp(DEGENERATE_QUERY, self.parsed),
                        "the captured page's results must all miss the query")

    def test_status_is_filtered_not_empty(self):
        p = verdict(DEGENERATE_PAGE, DEGENERATE_QUERY)
        self.assertEqual(p["status"], "filtered",
                         "a page with results that all miss the query is "
                         "FILTERED, never empty: %r" % (p,))


class TestBeforeAndAfterCountsAreReadable(unittest.TestCase):
    """The reader must be able to see HOW MANY results the gate dropped."""

    def test_filtered_reports_upstream_count_and_zero_released(self):
        p = verdict(DEGENERATE_PAGE, DEGENERATE_QUERY)
        self.assertEqual(p["count"], 0, "nothing was released")
        self.assertEqual(p["upstream_count"], 5,
                         "upstream_count must say how many results bing ranked")
        self.assertIn("upstream_count=5", p["message"],
                      "the message must carry the count in text as well, for a "
                      "reader who sees only prose")

    def test_ok_reports_upstream_count_equal_to_released(self):
        p = verdict(REAL_CN_PAGE, REAL_CN_QUERY)
        self.assertEqual(p["status"], "ok")
        self.assertEqual(p["count"], p["upstream_count"],
                         "when the gate lets everything through, the before and "
                         "after counts are the same number")

    def test_empty_reports_zero_upstream(self):
        p = verdict(__file__, "anything")   # a file with no b_algo at all
        self.assertEqual(p["status"], "empty")
        self.assertEqual(p["upstream_count"], 0)
        self.assertEqual(p["count"], 0)


class TestTheMisleadingAttributionIsGone(unittest.TestCase):
    """D: neither the invented wall nor the measured-worse advice may return,
    in ANY of the three outcomes."""

    def _messages(self):
        return [
            msg_of(verdict(DEGENERATE_PAGE, DEGENERATE_QUERY)),
            msg_of(verdict(REAL_CN_PAGE, REAL_CN_QUERY)),
            msg_of(verdict(DEGENERATE_PAGE, "no such page hits at all")),
        ]

    def test_no_soft_block_claim(self):
        for msg in self._messages():
            self.assertNotIn(BANNED_SOFT_BLOCK, msg.lower(),
                             "no anti-bot attribution is allowed: the evidence "
                             "is a full, correctly-echoed page. Got: %r" % msg)

    def test_no_try_google_or_arxiv(self):
        for msg in self._messages():
            self.assertNotIn(BANNED_TRY_GOOGLE, msg.lower(),
                             "the message must not recommend a source that was "
                             "measured to be worse. Got: %r" % msg)

    def test_filtered_message_states_what_actually_happened(self):
        p = verdict(DEGENERATE_PAGE, DEGENERATE_QUERY)
        self.assertIn("relevance gate", p["message"])
        self.assertIn("NOT an empty result set", p["message"])


class TestTheGateItselfIsNotLoosened(unittest.TestCase):
    """Anti-self-deception: the fix is the REPORT, not the judgement. A result
    that misses the query still never becomes `ok` — otherwise 'no more empty
    status' would have been bought by shipping junk."""

    def test_unrelated_results_are_still_never_ok(self):
        p = verdict(DEGENERATE_PAGE, DEGENERATE_QUERY)
        self.assertEqual(p["results"], [],
                         "unrelated results must never be handed out")
        self.assertNotEqual(p["status"], "ok")

    def test_a_narrower_junk_query_still_trips_the_gate(self):
        res = [{"title": "APPRECIATE - Cambridge Dictionary",
                "url": "https://dict.cambridge.org/x", "snippet": "to respect"}]
        self.assertTrue(bing.junk_serp("shunyu yao arxiv", res))


class TestSuzhongNonRegression(unittest.TestCase):
    """C — 苏中战役 must still come back with five RELEVANT results.

    CORRECTION, and it is the reason this class carries two fixtures:
    when this run first sampled it (2026-11-30 05:03) bing ranked 苏/苏姓
    dictionary pages for it, and the earlier draft of this file concluded the
    query was "upstream-degenerate like 李默庵". That conclusion was WRONG —
    a re-sample minutes later returned the real article 18 times in a row
    (first result 苏中七战七捷（1946年7月13日—8月27日）_百度百科), and a fresh
    capture confirmed 10 organic blocks, all about the battle. The
    degeneration is INTERMITTENT, not a stable property of the query, so the
    original report asserted a fiction on 8 samples of a flapping upstream.

    Both captures are therefore pinned, because both outcomes really happen:
      healthy   → status=ok, 5/5 relevant            (the acceptance criterion)
      degenerate→ status=filtered, nothing leaked    (never garbage as ok)
    A test asserting only one of them would either bless the junk or deny the
    query its real answer.
    """

    def test_healthy_capture_is_ok_with_five_relevant(self):
        res = bing.parse_results(load(HEALTHY_SUZHONG_PAGE), 5)
        self.assertEqual(len(res), 5)
        self.assertFalse(bing.junk_serp(DEGENERATE_QUERY, res),
                         "the healthy 苏中战役 page must pass the gate")
        for r in res:
            self.assertIn("苏中", r["title"] + r["snippet"],
                          "each kept result must actually be about 苏中战役: %r"
                          % r["title"])
        p = verdict(HEALTHY_SUZHONG_PAGE, DEGENERATE_QUERY)
        self.assertEqual(p["status"], "ok")
        self.assertEqual(p["count"], 5)
        self.assertEqual(p["upstream_count"], 5)

    def test_degenerate_capture_stays_filtered_and_leaks_nothing(self):
        """The intermittent bad page must never be served as results."""
        p = verdict(DEGENERATE_PAGE, DEGENERATE_QUERY)
        self.assertEqual(p["status"], "filtered")
        self.assertEqual(p["count"], 0)
        self.assertGreaterEqual(p["upstream_count"], 5)

    def test_degenerate_capture_matches_only_the_first_character(self):
        """Why the gate exists: on the bad page every result matches the query
        ONLY on 苏 — an OR-style gate would report these as relevant."""
        res = bing.parse_results(load(DEGENERATE_PAGE), 5)
        first_char_hits = [r for r in res if "苏" in (r["title"] + r["snippet"])]
        self.assertEqual(len(first_char_hits), len(res),
                         "every dropped result matches only 苏, the query's "
                         "first character — proof of a first-char-only ranking")

    def test_a_bad_sample_does_not_poison_the_next_good_one(self):
        """The two captures are independent pages: judging one must not change
        the verdict on the other (the state that made the earlier conclusion
        look stable was the upstream flapping, not our code)."""
        bad = verdict(DEGENERATE_PAGE, DEGENERATE_QUERY)
        good = verdict(HEALTHY_SUZHONG_PAGE, DEGENERATE_QUERY)
        self.assertEqual((bad["status"], good["status"]), ("filtered", "ok"))


if __name__ == "__main__":
    print("script under test: %s" % SCRIPT)
    unittest.main()
