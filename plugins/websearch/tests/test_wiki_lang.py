#!/usr/bin/env python3
"""Regression guard for wiki_search.py's LANGUAGE DIMENSION — the defect it fixes.

Measured 2026-11-30: the script hardcoded https://en.wikipedia.org/w/api.php, so
every query was sent to the English edition. 「苏中战役」 against en returned
totalhits=8 with an irrelevant first hit; against zh the same text returned
totalhits=15533 with the actual 苏中战役 article — a 1900x gap, and for most
Chinese queries en answers "empty", which reads as "Wikipedia has no such
article".

The fix is a DIMENSION, not a different constant: the edition is derived from
the query (CJK -> zh, else en) and may be overridden with --lang, and BOTH the
API base and every result URL are rendered from the SAME resolved lang. So the
properties this file pins are:

  1. detect_lang: a CJK query -> zh, a non-CJK query -> en (the auto rule).
  2. resolve_lang: "auto"/"" -> detect_lang; a concrete code is used verbatim;
     a malformed code is REFUSED (a typo must not be sent to a guessed host,
     where it answers "no results" and looks like a real absence).
  3. api_base/article_url BUILD from that lang: no host is spelled anywhere
     outside the two templates, in either direction (en is not hardcoded as the
     fallback and zh is not hardcoded as the answer).
  4. parse_results takes the lang, so a result URL can never point at an edition
     that did not answer, and reports the edition's own totalhits.

Zero network: every case is pure function + one recorded API payload.
Run: python3 plugins/websearch/tests/test_wiki_lang.py -v
Env: WIKI_SCRIPT=<path> selects the script under test (the red-proof harness
     points it at a pre-fix revision; default ../scripts/wiki_search.py).
"""
import importlib.util
import json
import os
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
DEFAULT_SCRIPT = os.path.normpath(os.path.join(HERE, "..", "scripts", "wiki_search.py"))
SCRIPT = os.environ.get("WIKI_SCRIPT") or DEFAULT_SCRIPT


def load_script(path):
    spec = importlib.util.spec_from_file_location("wiki_under_test", path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


wiki = load_script(SCRIPT)

# The zh API's real answer shape for srsearch=苏中战役 (trimmed): the first hit
# IS the article, and searchinfo carries the 15533-scale match count.
ZH_PAYLOAD = json.dumps({
    "batchcomplete": "",
    "query": {
        "searchinfo": {"totalhits": 15533},
        "search": [
            {"ns": 0, "title": "苏中战役",
             "snippet": "苏中战役是第二次国共内战时期……"},
            {"ns": 0, "title": "盐阜苏中战役", "snippet": "盐阜苏中战役……"},
        ],
    },
}).encode("utf-8")

CJK_QUERY = "苏中战役"
EN_QUERY = "retrieval augmented generation"


class TestDetectLang(unittest.TestCase):
    """The auto rule — one function decides, and it answers a CODE."""

    def test_cjk_query_goes_to_zh(self):
        self.assertEqual(wiki.detect_lang(CJK_QUERY), "zh")

    def test_english_query_goes_to_en(self):
        self.assertEqual(wiki.detect_lang(EN_QUERY), "en")

    def test_mixed_query_with_any_han_follows_the_han(self):
        # "Subei 战役 1946": a Chinese subject spelled with Latin words is still a
        # Chinese-language query, and zh is the edition that indexes the subject.
        self.assertEqual(wiki.detect_lang("Subei 战役 1946"), "zh")

    def test_empty_and_none_do_not_crash(self):
        self.assertEqual(wiki.detect_lang(""), "en")
        self.assertEqual(wiki.detect_lang(None), "en")


class TestResolveLang(unittest.TestCase):
    """--lang: auto derives, a code is honoured, a typo is REFUSED."""

    def test_auto_derives_from_query(self):
        self.assertEqual(wiki.resolve_lang(CJK_QUERY, "auto"), ("zh", None))
        self.assertEqual(wiki.resolve_lang(EN_QUERY, "auto"), ("en", None))

    def test_default_is_auto(self):
        self.assertEqual(wiki.resolve_lang(CJK_QUERY, ""), ("zh", None))

    def test_explicit_code_overrides_the_query_script(self):
        # An English-worded question about a Chinese subject: the caller knows
        # better than the text does.
        self.assertEqual(wiki.resolve_lang(EN_QUERY, "zh"), ("zh", None))
        self.assertEqual(wiki.resolve_lang(CJK_QUERY, "en"), ("en", None))

    def test_code_is_normalised(self):
        self.assertEqual(wiki.resolve_lang(EN_QUERY, " ZH "), ("zh", None))
        self.assertEqual(wiki.resolve_lang(EN_QUERY, "zh-yue"), ("zh-yue", None))

    def test_malformed_code_is_refused_not_guessed(self):
        # A host spelled from a typo would answer "no results", which is
        # indistinguishable from "Wikipedia has no article on this".
        for bad in ("zh wiki!", "https://zh.wikipedia.org", "z h", "-zh", "zh/../en", "a" * 20):
            lang, err = wiki.resolve_lang(EN_QUERY, bad)
            self.assertEqual(lang, "", f"{bad!r} must not resolve to a language")
            self.assertIn("invalid --lang", err or "", f"{bad!r} must be refused by name")


class TestUrlsComeFromTheLang(unittest.TestCase):
    """Both halves — the endpoint AND every result link — render from ONE lang."""

    def test_api_base_is_language_dimensioned(self):
        self.assertEqual(wiki.api_base("zh"), "https://zh.wikipedia.org/w/api.php")
        self.assertEqual(wiki.api_base("en"), "https://en.wikipedia.org/w/api.php")
        self.assertEqual(wiki.api_base("ja"), "https://ja.wikipedia.org/w/api.php")

    def test_build_url_uses_that_language(self):
        url = wiki.build_url(CJK_QUERY, 3, "zh")
        self.assertTrue(url.startswith("https://zh.wikipedia.org/w/api.php?"), url)
        self.assertIn("srsearch=", url)

    def test_build_url_encodes_the_query(self):
        url = wiki.build_url(CJK_QUERY, 3, "zh")
        self.assertNotIn(CJK_QUERY, url, "the query must be percent-encoded")
        self.assertIn("%E8%8B%8F", url)

    def test_article_url_is_on_the_answering_edition(self):
        self.assertEqual(wiki.article_url("zh", "苏中战役"),
                         "https://zh.wikipedia.org/wiki/%E8%8B%8F%E4%B8%AD%E6%88%98%E5%BD%B9")
        self.assertEqual(wiki.article_url("en", "Su Yu"),
                         "https://en.wikipedia.org/wiki/Su_Yu")

    def test_site_reported_matches_the_template(self):
        # A payload that names the site it queried must not be able to drift from
        # the host the request actually went to.
        self.assertTrue(wiki.api_base("zh").startswith("https://zh" + wiki.WIKI_HOST_SUFFIX))


class TestParseResults(unittest.TestCase):
    """Parsing takes the lang, so no link can point at an edition that did not answer."""

    def test_zh_payload_yields_zh_urls_and_totalhits(self):
        results, totalhits = wiki.parse_results(ZH_PAYLOAD, "zh")
        self.assertEqual(totalhits, 15533)
        self.assertEqual(results[0]["title"], CJK_QUERY)
        self.assertTrue(results[0]["url"].startswith("https://zh.wikipedia.org/wiki/"),
                        results[0]["url"])
        for r in results:
            self.assertNotIn("en.wikipedia.org", r["url"])

    def test_same_payload_read_as_en_is_possible_but_links_follow_the_lang(self):
        # The parser echoes the lang it was asked about — it does not assume one.
        results, _ = wiki.parse_results(ZH_PAYLOAD, "en")
        self.assertTrue(results[0]["url"].startswith("https://en.wikipedia.org/wiki/"))

    def test_empty_search_is_totalhits_zero(self):
        empty = json.dumps({"query": {"searchinfo": {"totalhits": 0}, "search": []}}).encode()
        results, totalhits = wiki.parse_results(empty, "zh")
        self.assertEqual((results, totalhits), ([], 0))


class TestNoHardcodedEdition(unittest.TestCase):
    """The defect itself: no host spelled outside the two templates."""

    def test_source_spells_no_edition_host(self):
        # Docstrings and comments explain the old defect and MAY name the old
        # hosts — prose cannot open a socket. What must not exist is an
        # EXECUTABLE spelling outside the templates, so this reads the module's
        # own AST and judges only the strings that are NOT docstrings.
        import ast
        with open(SCRIPT, encoding="utf-8") as fh:
            tree = ast.parse(fh.read())

        docstrings = set()
        for node in ast.walk(tree):
            if isinstance(node, (ast.Module, ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef)):
                body = getattr(node, "body", [])
                if body and isinstance(body[0], ast.Expr) and isinstance(body[0].value, ast.Constant) \
                        and isinstance(body[0].value.value, str):
                    docstrings.add(id(body[0].value))

        offenders = []
        for node in ast.walk(tree):
            if isinstance(node, ast.Constant) and isinstance(node.value, str) and id(node) not in docstrings:
                for site in ("en.wikipedia.org", "zh.wikipedia.org"):
                    if site in node.value and "%(lang)s" not in node.value:
                        offenders.append((node.lineno, node.value))
        self.assertEqual(offenders, [],
                         f"an edition host is spelled in a live string: {offenders}")


if __name__ == "__main__":
    unittest.main(verbosity=2)
