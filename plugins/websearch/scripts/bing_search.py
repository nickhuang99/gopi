#!/usr/bin/env python3
"""Bing web search — 0-token websearch plugin script (W2, U1 python 迁移).

curl 抓取 + 内嵌解析（原 bash 版迁移为纯 python3，全插件统一 python3 调用）。
Design: gopi-websearch-plugin-design.md — 脚本层 0 token：
抓取 + 剥离 HTML 标签全部在脚本内完成，只把精简 JSON 输出进 agent context。

Usage:
  python3 bing_search.py "<query>" [--count N]

Output (stdout, 单行 JSON):
  {"status":"ok|empty|filtered|timeout|unavailable|tls|unreachable-target",
   "method":"bing","elapsed_ms":N,"results":[{"title","url","snippet"}],
   "count":N,"upstream_count":N,"message":"…"}

status semantics (design doc gopi-websearch-plugin-design.md):
  ok          — >=1 条结果
  tls         — 有一条腿的 curl 报证书/TLS 拒绝（rc=51/58/59/60/83/90/91…）。
                判词来自 `curl_rc.classify`（共用单点映射，Rule 14），与
                web_fetch.py / github_search.py 逐字一致。它与「目标不可达」
                分开，因为可动的杠杆不同：换跳板机改不动一张证书。
  unreachable-target — 目标主机连不上（rc=6 DNS / rc=7 连接被拒）。工具跑了。
  empty       — 页面读到了，但没有任何有机结果块（真的没结果）
  filtered    — 页面读到了、有 N 条有机结果，但**没有一条命中查询词**，被本脚本
                的相关性门挡下。这不是 empty，也不是反爬墙：上游确实排了名，
                排的是与查询无关的页。`upstream_count` 是被档下的条数，
                `count` 是放行的条数（filtered 恒为 0）。
  timeout     — bing 在 TIMEOUT_SEC 内未应答
  unavailable — HTTP 错误 / 网络失败 / 页面不可解析

为什么 empty 与 filtered 必须分开（2026-11-30 实测，本文件改动的起因）：
  旧版把「门挡下了 N 条无关结果」写成 `status=empty` + `possible bot soft-block;
  try google/arxiv`。三件事都被那句话误导：（a）页面读到了、结构完整、查询回显
  正确，没有任何反爬证据，归因「soft-block」是编的；（b）N 条结果被吞掉，读的人
  不知道门到底挡了什么；（c）`try google/arxiv` 在本机实测只会更糟（境外出口
  返的是 Google 诱饵页）。现在：filtered 明说自己是被门挡的，附带前后条数，
  并且不再建议任何未经实测的替代源。
"""
import argparse
import base64
import html as html_mod
import json
import os
import re
import signal
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

# curl exit code -> (status, message) is SHARED, never re-written here (Rule 14):
# `curl_rc.py` beside this file owns it. A second `if rc == 60` in THIS file is
# exactly the defect this import removed — `%{http_code}` reports one literal
# `000` for a certificate refusal (60), a DNS failure (6), a refused connection
# (7) and a timeout (28), so the code cannot be recovered from it, and the old
# local side renamed every one of them "timed out".
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
try:
    import curl_rc
    import local_route
except ImportError as _curl_rc_err:  # deployed without its sibling -> say so
    json.dump({"status": "unavailable", "method": "bing", "elapsed_ms": 0,
               "results": [], "count": 0, "upstream_count": 0,
               "message": f"plugin install incomplete: curl_rc.py/local_route.py is not beside "
                          f"bing_search.py ({_curl_rc_err})"}, sys.stdout)
    sys.stdout.write("\n")
    sys.exit(0)

# ---------------------------------------------------------------------------
# Constants — single source of truth, no magic numbers inline (Rule 1)
# ---------------------------------------------------------------------------
# 中国直连优先（cn.bing.com 直接 200）；www.bing.com 兜底（302 -> cn.bing.com）。
# U2：本地 cn.bing.com 对英文查询按中文语境解析（真实测试 0/5 全偏），
# 故纯英文查询改走 search-bot 境外跳板访问 www.bing.com（英文语义稳定）。
BING_HOSTS = ("cn.bing.com", "www.bing.com")
TIMEOUT_SEC = 8          # urlopen 超时；超过 -> status=timeout
DEFAULT_COUNT = 5        # 默认返回条数
MAX_COUNT = 20           # 硬上限，保证 JSON 精简（0-token）
SNIPPET_CHARS = 200      # snippet 截断长度（与 bash 版一致）
SSH_HOST = os.environ.get("SSH_HOST", "searchbox")  # 英文查询跳板（同 google_search.py）
SSH_OPTS = ["-o", "ConnectTimeout=8", "-o", "BatchMode=yes", "-T"]
SSH_TIMEOUT_SEC = 30     # 英文查询整次 ssh 往返总超时
# 拆分重试（2026-12-01 实测）：bing 的中文索引对空格分隔的多词查询只按**首个
# 词/首字**检索 —— "粟裕 苏中战役 国军" 回显正确、有机块 10 条，但 10 条全是
# 「粟」的字典/百科页；单个术语（粟裕 / 苏中战役 / 国军）各自检索全部命中正确
# 页面。所以整查询被相关性门挡下时，按 token 分别检索再合并，然后用**同一个门
# 和同一个完整 query** 判定合并结果：门一点没放宽，变的只是查询构造。
# 上限是成本的有界性，不是效果的取舍 —— 每多一个 token 就多一次 HTTP 往返。
MAX_SUBQUERIES = 4       # 拆分重试最多检索几个 token
SUBQUERY_TOKEN_MIN = 1   # 参与拆分的 token 最短长度（空段在切分时已丢弃）
UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

# status 取值（Rule 1 / Rule 14：同一个字符串两处拼写就会漂移）
STATUS_OK = "ok"
STATUS_EMPTY = "empty"
STATUS_FILTERED = "filtered"   # 读到了 N 条有机结果，全部被相关性门挡下
STATUS_TIMEOUT = "timeout"
STATUS_UNAVAILABLE = "unavailable"

# 传输层判词：由 curl 的退出码决定（`curl_rc.classify`），不是「读到了但没结果」。
# 它们能出现在 payload 的 status 上，因为一条腿都没读到有机结果时，读者需要的
# 是「哪种失败」——证书拒绝与 DNS 失败的可动杠杆完全不同。Vocabulary 是 Go 侧
# `internal/tools/websearch.go` 的 `WebSearchStatusTLS` / `WebSearchStatusUnreachableTarget`。
TRANSPORT_STATUSES = frozenset({
    curl_rc.STATUS_TLS, curl_rc.STATUS_UNREACHABLE_TARGET,
    STATUS_TIMEOUT, STATUS_UNAVAILABLE,
})

# NL 脚手架词：相关性门不计入（见 query_terms）。保留核心内容词参与判 junk，
# 避免 "find all paper links by X" 里的 find/all 巧合命中诱饵标题。
QUERY_STOPWORDS = frozenset(
    "find all paper papers links link for download by authors author including "
    "name of from to the a an and with on list show me my their his her whose "
    "who are is what how do does did get about related page pages search site "
    "please need want would like some any each every more most other".split())

# 远端抓取脚本（英文查询用）：境外 IP + setlang=en&mkt=en-US 强制英文市场语义。
# 输出约定：成功 stdout 为原始 HTML；任何失败输出首行 `@@SRC:<http_code> RC:<rc>`。
# `RC:` 半截是这个 marker 存在的全部理由：curl 的退出码才是把「证书拒绝(60)」与
# 「DNS 失败(6)」「连接被拒(7)」「超时(28)」分开的唯一信息，而 `%{http_code}` 把这
# 四种压成同一个字面量 `000`。旧脚本只发 http_code（还把 rc=28 改名成 `ERR:000`），
# 本地产出逐字节相同的输入，于是四种原因渲染成同一句「timed out」。
REMOTE_SCRIPT = r"""set -u
UA='Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36'
q=$(printf '%s' "$1" | base64 -d 2>/dev/null)          # $1 = 本地 base64 的 query
c=$(curl -sS -L --max-time 8 -A "$UA" -G 'https://www.bing.com/search' \
      --data-urlencode "q=$q" --data-urlencode 'setlang=en' \
      --data-urlencode 'mkt=en-US' --data-urlencode "count=$2")
rc=$?
if [ "$rc" != 0 ]; then
  echo "@@SRC:000 RC:$rc"
else
  echo "@@SRC:200 RC:0"
  printf '%s' "$c"
fi
"""


def strip_tags(s):
    """剥离 HTML 标签 + 反转义实体 + 折叠空白（snippet/title 蒸馏核心）。"""
    s = re.sub(r"<[^>]+>", "", s)
    return " ".join(html_mod.unescape(s).split())


def is_cjk(query):
    """是否含 CJK 字符——决定走本地中文语境还是境外英文语境。"""
    return bool(re.search(r"[\u4e00-\u9fff]", query))


def build_url(host, query, count):
    """构造本地 cn.bing /search URL（中文语境，含 setlang=zh-hans）。"""
    params = {"q": query, "count": count, "setlang": "zh-hans", "mkt": "zh-CN"}
    return "https://%s/search?%s" % (host, urllib.parse.urlencode(params))


def fetch_local(host, query, count):
    """GET 本地 bing /search（中文语境）；成功返回 HTML 文本，失败抛异常。"""
    req = urllib.request.Request(build_url(host, query, count),
                                 headers={"User-Agent": UA})
    with urllib.request.urlopen(req, timeout=TIMEOUT_SEC) as resp:
        return resp.read().decode("utf-8", errors="replace")


def _local_en_host(host, query, count):
    """GET 本地 <host> /search（英文语境 setlang=en&mkt=en-US&cc=US）。"""
    params = {"q": query, "count": count, "setlang": "en", "mkt": "en-US", "cc": "US"}
    req = urllib.request.Request("https://%s/search?" % host + urllib.parse.urlencode(params),
                                 headers={"User-Agent": UA})
    with urllib.request.urlopen(req, timeout=TIMEOUT_SEC) as resp:
        return resp.read().decode("utf-8", errors="replace")


def fetch_local_en(query, count):
    """GET 本地 www.bing.com /search（英文语境 setlang=en&mkt=en-US&cc=US）。

    2026-09 实证：本网络（住宅出口）直连 www.bing.com 对"稀有名+主题词"
    查询返回真实结果（~0.6s，ReAct 论文在首条），而 search-bot VPS 对同一
    查询被 bing 软屏蔽喂诱饵 SERP（回显查询、内容随机无关页）。故英文查询
    改为本地直连优先，search-bot 仅作兜底。失败抛异常（同 fetch_local）。"""
    params = {"q": query, "count": count, "setlang": "en", "mkt": "en-US", "cc": "US"}
    req = urllib.request.Request("https://www.bing.com/search?" + urllib.parse.urlencode(params),
                                 headers={"User-Agent": UA})
    with urllib.request.urlopen(req, timeout=TIMEOUT_SEC) as resp:
        return resp.read().decode("utf-8", errors="replace")


def _local_en_fetch(query, count):
    """本机直连路由的英文查询（`local_route.decides_local()` 为真时替代 ssh）：
    在本机用同一个 REMOTE_SCRIPT 的 curl 命令（同一个偏移到 search-bot 视角的
    setlang=en&mkt=en-US 市场参数），输出同一个 `@@SRC:<code> RC:<rc>` marker，
    所以下面的解析与 curl_rc.classify 判定逐字不变 —— 变的只是 WHO 跑了 curl。"""
    q_b64 = base64.b64encode(query.encode("utf-8")).decode()
    rc_out, out, err = local_route.local_fetch_binary(
        ["bash", "-c", REMOTE_SCRIPT, "bash", q_b64, str(count)],
        SSH_TIMEOUT_SEC)
    if rc_out is None:
        return "", "timeout", f"bing(en) local curl timed out after {SSH_TIMEOUT_SEC}s"
    return out.decode("utf-8", errors="replace"), "", ""


def fetch_en(query, count):
    """英文查询兜底：走 search-bot 境外跳板抓 www.bing.com（setlang=en&mkt=en-US）。

    返回 (html_text, forced_status, forced_msg)；forced_status 非空表示失败，
    并且它的取值来自 `curl_rc.classify`（共用单点映射），不是在这里猜。

    本机就是跳板本身时（local_route.decides_local）不 ssh —— 自己 ssh 自己是
    rc=255（2026-12-22 实测：ssh: Could not resolve hostname searchbox）。"""
    if local_route.decides_local()[0]:
        raw, forced, forced_msg = _local_en_fetch(query, count)
        if forced:
            return "", forced, forced_msg
        stdout = raw
        # fall through to the same marker parsing below: the marker shape is
        # identical whether the local bash or the ssh round-trip produced it.
    else:
        remote_b64 = base64.b64encode(REMOTE_SCRIPT.encode("utf-8")).decode()
        q_b64 = base64.b64encode(query.encode("utf-8")).decode()
        cmd = ["ssh"] + SSH_OPTS + [SSH_HOST,
               "echo %s | base64 -d | bash -s %s %s" % (remote_b64, q_b64, count)]
        try:
            proc = subprocess.run(cmd, capture_output=True, text=True,
                                  timeout=SSH_TIMEOUT_SEC)
        except subprocess.TimeoutExpired:
            return "", "timeout", f"bing(en) ssh to search-bot timed out after {SSH_TIMEOUT_SEC}s"
        if proc.returncode != 0:
            return "", "unavailable", f"bing(en) ssh to search-bot failed (rc={proc.returncode})"
        stdout = proc.stdout
    head, _, body = stdout.partition("\n")
    marker = head.strip()
    if not marker.startswith("@@SRC:"):
        return "", "unavailable", (
            f"bing(en) unexpected payload from search-bot: {marker[:80]!r} "
            f"(no @@SRC marker — cannot tell what curl hit)")
    meta = marker[len("@@SRC:"):]
    if " RC:" not in meta:
        # 部署上的脚本比这次修复旧，或 marker 被截断。rc 是唯一能把一种传输失败
        # 与另一种分开的信息，缺了就点名报错，绝不猜（Rule 15）—— 旧代码把每个
        # `000` 都改名 "timed out"，那个猜测本身就是缺陷。
        return "", "unavailable", (
            f"bing(en) unexpected payload from search-bot: {marker} "
            f"(no RC: from the remote script — cannot tell what curl hit)")
    code, _, rc = meta.rpartition(" RC:")
    code, rc = code.strip(), rc.strip()
    if rc == str(curl_rc.CURL_RC_OK) and code != "000":
        return body, "", ""
    # curl 的退出码就是原因本身；`http_code` 只是它的症状（没有响应时为 000）。
    # 喂给共用映射，并把 curl 自己写的那句原话带上。
    status, msg = curl_rc.classify(rc, curl_rc.stderr_excerpt(proc.stderr))
    return "", status, f"bing(en) remote curl (http {code}): {msg}"


def unwrap_bing_url(u):
    """境外 www.bing.com 外链是 ck/a 追踪包装（?…&u=<base64url> 携带真实 URL），
    解出真实 URL；非 ck/a 链接原样返回；解不出的 ck/a 丢弃（返回空串）。"""
    if "bing.com/ck/a" not in u:
        return html_mod.unescape(u)   # 普通外链也反转义（scholar ...&amp;hl=）
    u = html_mod.unescape(u)          # 原始 HTML 里 & 是 &amp;
    m = re.search(r"[?&]u=([^&]+)", u)
    if not m:
        return ""
    try:
        enc = m.group(1)
        if enc.startswith("a1"):          # bing ck/a 的 u 参数格式：a1 + base64url(URL)
            enc = enc[2:]
        enc = enc.replace("-", "+").replace("_", "/")   # base64url -> base64
        enc += "=" * (-len(enc) % 4)
        dec = base64.b64decode(enc).decode("utf-8", errors="replace")
        if dec.startswith(("http://", "https://")):
            return dec
    except Exception:  # noqa: BLE001 — 解不出就当追踪链接丢弃
        pass
    return ""


def parse_results(raw, count):
    """bing 结果块：<li class="b_algo">…<h2 class=""><a href="URL">标题</a></h2>
    …<div class="b_caption"><p class="b_lineclamp2">摘要</p></div>…</li>"""
    results = []
    seen = set()
    for m in re.finditer(r'<li class="b_algo".*?</li>', raw, re.S):
        block = m.group(0)
        a = re.search(r'<h2[^>]*>\s*<a[^>]*href="([^"]+)"[^>]*>(.*?)</a>', block, re.S)
        if not a:
            continue
        url = unwrap_bing_url(a.group(1))
        if not url or url.startswith(("https://www.bing.com/", "http://www.bing.com/", "javascript:")):
            continue                      # 丢弃 bing 内部链接 / 解不出的追踪链接
        if url in seen:
            continue                      # 按 URL 去重
        title = strip_tags(a.group(2))
        if not title:
            continue
        p = re.search(r"<p[^>]*>(.*?)</p>", block, re.S)
        snip = strip_tags(p.group(1))[:SNIPPET_CHARS] if p else ""
        seen.add(url)
        results.append({"title": title, "url": url, "snippet": snip})
        if len(results) >= count:
            break
    return results


# ---------------------------------------------------------------------------
# 相关性门（junk-SERP 检测）
#
# 2026-09 实证：bing 对"稀有名字 + 主题词"的多词查询（如 "shunyu yao arxiv"）
# 会返回与查询完全无关的缓存 SERP（Cambridge "appreciate" 词典页、知乎杂帖、
# Reddit 灌水、Google Maps 帮助页……每次请求内容还随机变化）——这是 bing 的
# bot 软屏蔽：页面正确回显查询、结构上是 b_algo 有机块，但内容是对其它缓存
# 查询的诱饵结果。脚本解析器无法从结构区分，只能做相关性门：
#   结果 title/snippet 必须至少命中一个查询关键词；全部 miss => 判为诱饵 SERP，
#   报 status=empty + message 说明（agent 转而换方法），绝不把垃圾当 ok 结果。
# CJK 查询按字符子串匹配（"姚顺雨" vs 标题含 "姚顺雨"），拉丁按词匹配。
# ---------------------------------------------------------------------------
# 查询词切分：拉丁按空白/标点；CJK 段做 2 字重叠 bigram（4+ 字查询对部分命中
# 的容忍，如 舜宇光学 vs 结果标题 舜宇集团）。
def query_terms(query):
    """切分查询为相关性匹配用 term 列表（拉丁词 >=2 字符 / CJK 2字重叠 bigram），
    丢弃 NL 脚手架词（find/all/for/download/by/of...）——这些词会巧合命中
    诱饵 SERP 标题（如 "Find your phone"），让垃圾逃过相关性门。"""
    terms = []
    for seg in re.split(r"[\s,;:!?。，；：！？]+", (query or "").strip()):
        if not seg:
            continue
        low = seg.lower()
        if low in QUERY_STOPWORDS:
            continue
        if re.search(r"[\u4e00-\u9fff]", seg):
            for c in re.findall(r"[\u4e00-\u9fff]+", seg):
                if len(c) == 2:
                    terms.append(c)
                elif len(c) > 2:
                    terms.extend(c[i:i + 2] for i in range(len(c) - 1))
        elif len(seg) >= 2:
            terms.append(low)
    return terms


def term_hit(term, text):
    """term 是否命中 text：CJK term 子串匹配，拉丁 term 子串匹配。"""
    low = text.lower()
    if re.search(r"[\u4e00-\u9fff]", term):
        return term in text
    return term in low


def junk_serp(query, results):
    """诱饵 SERP 检测：有结果、含至少一个"特征词"（>=4 拉丁字符或 CJK——
    脚手架词过滤后），但无一条结果命中任何查询词 => True。
    无特征词（如缩写查询 "llm"）无法可靠判定 => False（同义词风险），宁可不
    判也不误杀真实结果。

    命中判定看 title+snippet+URL：结果 URL 携带查询 token（如
    golang.google.cn）本身就是相关性证据 —— 2026-10 实测 SERP 首条
    (golang.google.cn) 标题/摘要都无字面 "golang"，只有 URL 有。特征词
    （>=4 拉丁字符或 CJK）的要求不变，URL 只做补充信号，不放松门。"""
    terms = query_terms(query)
    if not terms or not results:
        return False
    distinctive = [t for t in terms
                   if re.search(r"[\u4e00-\u9fff]", t) or len(t) >= 4]
    if not distinctive:
        return False
    for r in results:
        hay = " ".join((r.get("title") or "", r.get("snippet") or "",
                        r.get("url") or ""))
        if any(term_hit(t, hay) for t in terms):
            return False            # >=1 条命中 => 真实结果
    return True                     # 全部 miss => 诱饵 SERP


def finalize(payload, results, query, count, ok_message=""):
    """统一收尾：相关性门 + status/结果填充。results 是 parse_results 输出
    （可能为 []）。

    三种结局必须三者可区分，因为它们是不同的事实：
      ok        — 门放行了 >=1 条；
      filtered  — 有有机结果，但**没有一条**命中查询词，被门挡下；带
                  upstream_count（门看到几条）与 count=0（放出几条）；
      empty     — 页面里根本没有有机结果块。

    旧版把 filtered 写成 `empty` + `possible bot soft-block; try google/arxiv`：
    一句没证据的归因，加上一个本机实测更糟的建议（境外出口返 Google 诱饵页）。
    这就是本次改动的核心 —— 判据不是"让空返回变成非空"，而是让读的人知道
    **到底发生了什么、被挡了几条**。

    门判定的样本 == 报告出去的样本（parse_results 已按 count 截断）：
    判"这页是不是诱饵"必须只依据"将要展示给 agent 的这几条"，否则出现
    「前几条件是垃圾、后几条碰巧相关」时会把垃圾当 ok 报出去
    （716 审计的核心指责）。"""
    payload["upstream_count"] = len(results)
    if junk_serp(query, results):
        payload["status"] = STATUS_FILTERED
        payload["results"] = []
        payload["count"] = 0
        payload["message"] = (
            "bing ranked %d result(s), none of which matched any query term — "
            "dropped by the relevance gate. This is NOT an empty result set, and "
            "no wall was recorded: the page was read in full (the query "
            "echoed correctly and the organic blocks parsed). What bing ranked "
            "is a property of the upstream index, so this script reports it "
            "instead of rewriting it. (upstream_count=%d, count=0)"
            % (len(results), len(results)))
    else:
        payload["status"] = STATUS_OK if results else STATUS_EMPTY
        payload["results"] = results
        payload["count"] = len(results)
        if results and ok_message:
            payload["message"] = ok_message
        elif not results:
            payload["message"] = (
                "the page was read but carried no organic result blocks "
                "(upstream_count=0)")
    return payload


def split_tokens(query):
    """把查询切成"可以单独检索的整词"，供 filtered 时的拆分重试使用。

    切分规则与 query_terms 同源（同一个分隔符集合、同一张脚手架词表），因为
    拆出来的每一段都必须是一个能独立检索的**完整术语** —— 用另一套切法会让
    "合并结果用完整 query 过门"这件事失去意义。

    返回顺序即原查询顺序（bing 的相关性排序偏好首个词），去重后截到
    MAX_SUBQUERIES 个：上限是成本的有界性（每个 token 一次 HTTP 往返），
    不是效果的取舍。单 token 查询返回长度 <=1 的列表 —— 调用方据此判定
    "没有可拆的东西"，绝不把整条查询再检索一遍。"""
    out = []
    for seg in re.split(r"[\s,;:!?。，；：！？]+", (query or "").strip()):
        seg = seg.strip()
        if len(seg) < SUBQUERY_TOKEN_MIN:
            continue
        if seg.lower() in QUERY_STOPWORDS:
            continue
        if seg not in out:
            out.append(seg)
        if len(out) >= MAX_SUBQUERIES:
            break
    return out


def fetch_cjk(query, count):
    """中文查询走本地 cn.bing.com 直连，host 逐个兜底。
    返回 (raw, forced_status, forced_msg)：forced_status 非空表示失败。

    抽成函数是因为拆分重试要对每个 token 走**同一条**取数路径 —— 复制一份
    host 循环就会让两条路径的失败归因逐渐漂移（Rule 14 的精神）。"""
    forced = ""          # "" | "timeout" | "unavailable"
    forced_msg = ""
    for host in BING_HOSTS:
        try:
            return fetch_local(host, query, count), "", ""
        except (socket.timeout, TimeoutError) as e:
            # 超时：网络级问题，换 host 大概率一样，快速失败（与 bash 版 rc=28 一致）
            return "", "timeout", f"bing timeout after {TIMEOUT_SEC}s: {e}"
        except urllib.error.HTTPError as e:
            forced = "unavailable"     # 非 200：记下后试下一个 host
            forced_msg = f"bing HTTP {e.code}"
        except urllib.error.URLError as e:
            forced = "unavailable"
            forced_msg = f"bing unreachable: {e.reason}"
        except Exception as e:  # noqa: BLE001 — plugin must always emit JSON
            forced = "unavailable"
            forced_msg = f"bing fetch failed: {e!r}"
    return "", forced or "unavailable", forced_msg


def subquery_merge(query, count):
    """整查询被相关性门挡下时，按 token 分别检索再合并（2026-12-01）。

    为什么这是"修查询构造"而不是"放宽门"：合并后的结果仍要过**同一个
    junk_serp、用同一条完整 query**；门的判据、阈值、特征词规则一个字节都没动。
    变的是**送进上游的查询** —— 实测 bing 对空格分隔的中文多词查询只按首个
    词/首字检索（"苏中战役 国军" → 「苏」字字典页），而每个独立术语都能命中
    正确页面（粟裕 → 粟裕_百度百科，苏中战役 → 苏中七战七捷_百度百科，
    国军 → 国民革命军_百度百科）。所以整查询是被上游的检索词选择毁掉的，
    不是被门毁掉的。

    每个 token 自己先过一遍门（挡掉"某个 token 也跑偏"的情形），再按 URL
    去重合并、按 token 顺序保序（先出现的 token 的命中排前面，与 bing 对
    首个词的偏好一致）。整条查询只有 <=1 个 token 时直接返回 None：没有可拆
    的东西，调用方保留原来的 filtered 结论。

    合并集按**调用方要的 count** 封顶：先给每个术语一份均分配额
    （count / 术语数，至少 1 条），再按 URL 去重压实，最终仍不超过 count。
    直接"每个术语各取 count 条再拼接"会返回 count*N 条，把 --count 这个上界
    悄悄换掉 —— agent 正是按 count 预算上下文的；而"先到先得"又会让第一个
    术语独占全部配额，合并退化成单术语检索。均分配额是唯一同时满足两条的
    分法，代价是每个术语在结果里的代表数受限（见报告的"语义代价"一节）。"""
    tokens = split_tokens(query)
    if len(tokens) <= 1:
        return None
    quota = max(1, -(-count // len(tokens)))   # ceil(count / len(tokens))
    merged = []
    seen = set()
    per_term = []
    for tok in tokens:
        raw, forced, _ = fetch_cjk(tok, count)
        if forced or not raw:
            per_term.append((tok, forced or "empty", 0))
            continue
        res = parse_results(raw, count)
        if junk_serp(tok, res):
            # 这个术语自己也被上游跑偏了 —— 它的结果不进合并集（门没放宽）。
            per_term.append((tok, STATUS_FILTERED, len(res)))
            continue
        added = 0
        for r in res:
            if added >= quota:
                break
            if r["url"] in seen:
                continue
            seen.add(r["url"])
            merged.append(r)
            added += 1
        per_term.append((tok, STATUS_OK if added else STATUS_EMPTY, added))
    if not merged:
        return None
    return merged[:count], per_term


def worst_transport_verdict(fails):
    """从失败源列表里挑出**最能指导行动**的那一条判词，返回 (status, msg) 或 None。

    `fails` 里每一项是 (label, status, msg)。判词有两个来源：本地直连的
    urllib 异常（status 只有 unavailable/timeout，且不含 curl 的原话），和
    search-bot 那条腿 —— 它的 status/message 来自 `curl_rc.classify`，把 curl
    的退出码翻成了「证书 / 目标主机不可达 / 超时」这类**可区分**的事实。

    取舍顺序就是「读者能动的杠杆」：证书 → 目标不可达 → 超时 → 其它失败。
    同一档里优先带 curl 原话的那条（`curl: (60) …` 就是整份诊断）。
    全是解析类失败（empty/filtered）时返回 None —— 那不是传输判词，
    调用方保留原来那句 «transport/parse outcome» 的说法。
    """
    transport = [f for f in fails if f[1] in TRANSPORT_STATUSES]
    if not transport:
        return None
    order = {curl_rc.STATUS_TLS: 0,
             curl_rc.STATUS_UNREACHABLE_TARGET: 1,
             STATUS_TIMEOUT: 2,
             STATUS_UNAVAILABLE: 3}

    def rank(item):
        label, status, msg = item
        quotes_curl = "curl: (" in (msg or "")
        # Within one verdict class, prefer the leg whose message carries curl's
        # own sentence; failing that, prefer the JUMP HOST's leg — its failure is
        # a diagnosis of the far side ("curl rc=60", "ssh rc=255"), while a local
        # direct-route exception is a one-line urllib reason. A reader choosing
        # what to change needs the former.
        return (order.get(status, 9), 0 if quotes_curl else 1,
                0 if label == "search-bot" else 1)

    _label, status, msg = min(transport, key=rank)
    return status, msg


def main():
    # 下游提前关闭管道（如 | head）时按默认行为退出，不打 BrokenPipeError
    signal.signal(signal.SIGPIPE, signal.SIG_DFL)
    ap = argparse.ArgumentParser(
        description="Bing web search, return slim JSON (0-token plugin)."
    )
    ap.add_argument("query", help='search query, e.g. "hermes agent"')
    ap.add_argument("--count", type=int, default=DEFAULT_COUNT,
                    help=f"max results (default {DEFAULT_COUNT}, capped at {MAX_COUNT})")
    args = ap.parse_args()

    count = max(1, min(args.count, MAX_COUNT))
    start = time.monotonic()
    # upstream_count 从一开始就存在：读的人不该在 timeout/unavailable 时
    # 因为字段缺失而分不清「没有上游计数」和「上游 0 条」。
    payload = {"status": "unavailable", "method": "bing", "elapsed_ms": 0,
               "results": [], "count": 0, "upstream_count": 0}

    if not args.query.strip():
        payload["message"] = "empty query"
    elif is_cjk(args.query):
        # 中文查询：本地 cn.bing.com 直连（中文语境，最快）
        raw, forced, forced_msg = fetch_cjk(args.query, count)
        if not forced:
            results = parse_results(raw, count)
            finalize(payload, results, args.query, count)
            if payload["status"] == STATUS_FILTERED:
                # 整查询被门挡下 ⇒ 先试"按术语拆分再合并"（改查询构造，不改门）。
                # 只有真的合并出东西才改写 payload；否则保留原来的 filtered
                # 结论与 upstream_count —— 一个诚实的分母比一个更好看的空集值钱。
                retry = subquery_merge(args.query, count)
                if retry:
                    merged, per_term = retry
                    finalize(payload, merged, args.query, count)
                    if payload["status"] == STATUS_OK:
                        payload["message"] = (
                            "the whole query was re-issued as %d terms and merged "
                            "(%s): bing's Chinese index matched only the first "
                            "character of the multi-term query, so each term was "
                            "searched on its own and the union was judged by the "
                            "SAME relevance gate against the FULL query"
                            % (len(per_term),
                               ", ".join("%s=%s" % (t, s) for t, s, _ in per_term)))
        else:
            payload["status"] = forced
            payload["message"] = forced_msg
    else:
        # 英文查询：本地 www.bing.com 直连（英文语境）优先 —— 2026-09 实证本
        # 网络直连对"稀有名+主题词"查询返回真实结果，search-bot VPS 反被 bing
        # 软屏蔽喂诱饵。本地失败（墙/超时/诱饵门）才走 search-bot 兜底。
        # bing 直连有偶发 200-空体/超时（每请求抖动，非稳定墙），host 失败重试
        # 一次再换下一个源（www.bing.com -> cn.bing.com -> search-bot 兜底）。
        hosts = ("www.bing.com", "cn.bing.com")
        # Every source answers with the SAME triple (raw, forced_status,
        # forced_msg). The search-bot leg computes its verdict from curl's exit
        # code inside `fetch_en`, so the table must carry it: the old entry read
        # `fetch_en(q, count)[0]`, i.e. the body only, and threw the verdict away
        # — a repaired remote script could not reach the payload through it.
        sources = [("direct " + h,
                    lambda q, h=h: (_local_en_host(h, q, count), "", ""))
                   for h in hosts]
        sources.append(("search-bot", lambda q: fetch_en(q, count)))
        last_filtered = []       # 最好的一次「读到了但被门挡下」的解析结果
        fails = []               # 每个失败源的 (label, status, msg)，供最终归因
        for label, fetch_fn in sources:
            forced = ""
            forced_msg = ""
            raw = ""
            for attempt in (1, 2):
                if raw:
                    break
                try:
                    raw, forced, forced_msg = fetch_fn(args.query)
                except (socket.timeout, TimeoutError) as e:
                    forced, forced_msg = STATUS_TIMEOUT, f"bing({label}) timeout after {TIMEOUT_SEC}s: {e}"
                except urllib.error.HTTPError as e:
                    forced, forced_msg = STATUS_UNAVAILABLE, f"bing({label}) HTTP {e.code}"
                except urllib.error.URLError as e:
                    forced, forced_msg = STATUS_UNAVAILABLE, f"bing({label}) unreachable: {e.reason}"
                except Exception as e:  # noqa: BLE001 — plugin must always emit JSON
                    forced, forced_msg = STATUS_UNAVAILABLE, f"bing({label}) fetch failed: {e!r}"
            if forced or not raw:
                fails.append((label, forced or STATUS_UNAVAILABLE,
                              forced_msg or "empty body"))
                continue                # 该源失败 -> 下一源
            results = parse_results(raw, count)
            if not results:
                fails.append((label, STATUS_EMPTY, "bing(%s) had no organic block" % label))
                continue                # 空解析 -> 下一源
            if junk_serp(args.query, results):
                # 读到了、排了名、但没有一条命中查询词：记住它（按条数取最好的
                # 一页），继续试下一个源 —— 不能因为一个源被门挡就放弃其它源，
                # 但也绝不能把「被门挡」写成「空」。
                if len(results) >= len(last_filtered):
                    last_filtered = results
                fails.append((label, STATUS_FILTERED,
                              "bing(%s) ranked %d unrelated result(s)"
                              % (label, len(results))))
                continue
            finalize(payload, results, args.query, count,
                     ok_message="source: " + label)
            break
        else:
            if last_filtered:
                # 至少一个源真的读到了有机结果，全部没命中查询词。
                finalize(payload, last_filtered, args.query, count)
                payload["status"] = STATUS_FILTERED
                payload["message"] += (" [sources: %s]"
                                       % ", ".join("%s=%s" % (l, s) for l, s, _ in fails))
            else:
                # 没有任何源读到有机结果。旧代码在这里一律写 `empty` + 一句
                # 「transport/parse outcome」，把每个源真正的原因（现在就在
                # `fails` 里，逐条来自 curl_rc.classify）全压掉 —— 于是证书拒绝
                # 与 DNS 失败渲染成同一句与证书无关的话。有传输判词时，就把它
                # 抬到 payload 上：读的人要的是「哪种失败」，不是「都失败了」。
                verdict = worst_transport_verdict(fails)
                if verdict is None:
                    payload["status"] = STATUS_EMPTY
                    payload["upstream_count"] = 0
                    payload["message"] = (
                        "no bing source produced any organic result block "
                        "(%s) — this is a transport/parse outcome, NOT a relevance "
                        "judgement" % ", ".join("%s=%s" % (l, s) for l, s, _ in fails))
                else:
                    status, msg = verdict
                    payload["status"] = status
                    payload["upstream_count"] = 0
                    payload["message"] = (
                        "%s [sources: %s]"
                        % (msg, ", ".join("%s=%s" % (l, s) for l, s, _ in fails)))

    payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
    json.dump(payload, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
