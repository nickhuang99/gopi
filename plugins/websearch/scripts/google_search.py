#!/usr/bin/env python3
"""Google web search — 0-token websearch plugin script (W5, U1 python 迁移).

走 search-bot VPS 跳板（GFW 本地直连 google.com 不通），三层来源：
  1) 浏览器-SERP（CDP 主路径）：ssh searchbox → 有头 Chrome CDP 网关 (:9232)
     GET /search?q=…&n=… ，网关自己判定挑战页并返回结构化 JSON。
  2) curl SERP    ：ssh searchbox 'curl https://www.google.com/search …'（udm=14 纯网页）。
  3) News RSS 兜底：ssh searchbox curl news.google.com/rss/search（免 JS 的真实结果）。

访问路径（2026-08 实证，重要！）：
  - search-bot（DigitalOcean 机房）对 google.com/search 返回 enablejs 空壳（curl，
    HTTP 200 但无结果），有头 Chrome 被 /sorry reCAPTCHA 拦（页面明示该 VPS 地址）。
    预热（先开首页再搜索）与 reCAPTCHA 复选框点击均无效。
  4) News-RSS 的 news.google.com 包装 URL 已实证无法解出真实文章 URL：
     重定向链止于 news.google.com 查看页（JS 渲染），CBMi 载荷为加密/签名数据，
     静态解码不可行。故兜底结果 URL 保持包装链接（可点击跳转真实文章）。

## 失败语义（本次修复的核心 —— 「被墙」与「无结果」是两件事）

旧版把两种完全不同的结局写成同一句 `status=empty`：
  - 真的没有命中；
  - 被反爬拦住，一个字节的 SERP 都没拿到。
下游 agent 读到 empty 会当作「网上没有资料」——**静默假阴性**，比报错更贵。
现在每条腿各自投票，结果由 `decide()` 按固定优先级裁决：

  ok        ≥1 条结果
  empty     拿到的是「真 SERP 但真的没命中」（或 News RSS 200 且 0 条 item）
  blocked   拿到了墙的证据（网关 302 /sorry、curl 命中 enablejs/sorry 标记、
            401/403/429、或 RSS 因墙缺条目）—— message 必须说出是哪一堵墙
  timeout   时间预算内没拿到任何证据（命令被杀）
  unavailable 没证据也没超时（ssh/网关/解析失败），message 带原始错误

`message` 恒为一句人类可读的结论；结构化的逐腿证据在 `legs` 字段里，
让 Go 侧与 merge 不必解析自由文本（旧版就是靠 `"challenge" in msg` 这种
子串匹配判墙，网关冷/热两种文本不一致时会漏判——实测导致 24.5s 且报 empty）。

## 时间预算

`DEFAULT_BUDGET_SEC` 是整个进程的墙钟上限；每个网络腿在启动前检查剩余预算
（`MIN_LEG_SEC` / `LEG_POLL_SEC`），因此总耗时被硬性收在 ~8s。两条网络腿**并发**
运行（墙钟 = 最慢的那条腿），而不是串行相加——串行正是修复前 24.5s 的结构性来源。

Usage:
  python3 google_search.py "<query>" [--count N] [--budget-sec S]

Output (stdout, 单行 JSON):
  {"status":"ok|empty|blocked|timeout|unavailable","method":"google",
   "elapsed_ms":N,"results":[{"title","url","snippet"}],"count":N,
   "message":"…", "legs":[{"leg":"cdp|serp|news-rss","state":"…","detail":"…"}]}
"""
import argparse
import base64
import html as html_mod
import json
import os
import re
import signal
import subprocess
import sys
import time
import urllib.parse
import queue
import threading
import xml.etree.ElementTree as ET

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import local_route  # noqa: E402 — the shared jump-host-vs-local route (Rule 14)

# ---------------------------------------------------------------------------
# Constants — single source of truth, no magic numbers inline (Rule 1)
# ---------------------------------------------------------------------------
SSH_HOST = os.environ.get("SSH_HOST", "searchbox")
SSH_OPTS = ["-o", "ConnectTimeout=8", "-o", "BatchMode=yes", "-T"]  # 快速失败 + 非交互
SSH_TIMEOUT_SEC = 30     # 整个 ssh 往返总超时（curl SERP/RSS，最坏 ~10s + 握手 2-6s）
CDP_SSH_TIMEOUT_SEC = 40 # CDP 网关往返超时（页面加载 ~3.5s + 轮询 ~15s + 握手 2-6s）
CDP_GATEWAY_PORT = int(os.environ.get("CDP_GATEWAY_PORT", "9232"))
DEFAULT_COUNT = 5        # 默认返回条数
MAX_COUNT = 20           # 硬上限，保证 JSON 精简（0-token）
SNIPPET_CHARS = 200      # snippet 截断长度
UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

# 墙的判定：SERP 正文出现这些标记即「拿到了墙的证据」，不是「没有结果」
WALL_MARKERS = ("enablejs", "sorry/index", "httpservice/retry", "SG_REL")
# HTTP 上是墙的状态码（401/403/429 是反爬三兄弟；302 由 curl -L 跟随后落到 /sorry）
WALL_HTTP_CODES = frozenset({401, 403, 429})
# 远端脚本的退出码（_ssh_run 原样回传 rc，是"墙"判定的第二通道）
WALL_EXIT_CODE = 10      # 两段都被墙且无条目
EMPTY_EXIT_CODE = 11     # News RSS 200 但 0 条 item
FETCH_FAIL_EXIT_CODE = 12  # 网络/HTTP 失败（不是墙，也不是空）

# ---- 失败状态（与 plugin 的统一 JSON 契约同名；Go 侧另有 WebSearchStatusBlocked）----
STATUS_OK = "ok"
STATUS_EMPTY = "empty"
STATUS_BLOCKED = "blocked"
STATUS_TIMEOUT = "timeout"
STATUS_UNAVAILABLE = "unavailable"

# ---- 时间预算（秒）----
# DEFAULT_BUDGET_SEC 是 epic 的硬指标：整次调用 ≤8s。
DEFAULT_BUDGET_SEC = 8.0
# MIN_LEG_SEC：剩余预算低于它就不值得发起一次网络往返（起不来也要握手 2-6s）。
MIN_LEG_SEC = 1.0

# ---- 类人通道开关（GOOGLE_HUMAN_SEARCH_ENV）----
# 默认关：开着时 main() 走 google_human_search.py（有头 Chrome + xdotool），
# 不跑 CDP/curl 腿。开关由 config 层三通道（flag/env/settings key
# google_human_search）解析后发布为这一个环境变量（Rule 2：一个读者）。
GOOGLE_HUMAN_SEARCH_ENV = "GOPI_GOOGLE_HUMAN_SEARCH"
HUMAN_ON_VALUES = frozenset({"1", "true", "yes", "on", "enabled"})


def human_switch_on():
    """类人通道开关：GOOGLE_HUMAN_SEARCH_ENV 是 truthy 词汇就开。"""
    return (os.environ.get(GOOGLE_HUMAN_SEARCH_ENV, "").strip().lower()
            in HUMAN_ON_VALUES)


def run_human(query, count):
    """跑类人通道（本地或跳板 ssh，由 local_route 决定）并返回 payload dict。

    脚本缺失/导入失败不抛异常：返回一个如实报 unavailable 的 payload（Rule 15
    —— 不静默、也不让进程崩成非 JSON 输出）。
    """
    try:
        import google_human_search as gh
    except (ImportError, OSError) as e:
        return {"status": STATUS_UNAVAILABLE, "method": "google",
                "elapsed_ms": 0, "results": [], "count": 0,
                "message": "google_human_search.py unavailable: %r" % (e,)}
    budget = gh.DEFAULT_BUDGET_SEC
    try:
        if local_route.decides_local()[0]:
            return gh.search(query, count, budget)
        return gh._remote_main(query, count, budget, "", budget + 20.0)
    except Exception as e:  # noqa: BLE001 — 一条腿崩不许拖垮整体
        return {"status": STATUS_UNAVAILABLE, "method": "google",
                "elapsed_ms": 0, "results": [], "count": 0,
                "message": "human leg raised %r" % (e,)}


# ---- 腿名（结构化证据的键）----
LEG_CDP = "cdp"
LEG_SERP = "serp"
LEG_NEWS_RSS = "news-rss"
LEG_POLL_SEC = 0.05      # 收票轮询粒度（只为及时响应 deadline，不影响墙钟）

# 远端脚本 1（curl SERP → News RSS，base64 打包传参避免注入；随 ssh 单次往返执行）
# 输出约定：首行 @@SRC=serp|news-rss|ERR:<code>，随后为原始 HTML/XML。
# 退出码（ssh 原样回传，是门禁的第二通道）：
#   0 = 有真 payload（serp 或 news-rss）；10 = 两段都被墙且无条目；
#   11 = News RSS 200 但 0 条 item（真「没有」）；12 = 网络/HTTP 失败
# ★ 墙**不会**提前 exit：同一出口 IP 下 Google Web 被墙时 News RSS 仍可能给出
#   真实结果 —— 那是本 epic 保留的「真取到结果」路径（实测 deepseek 得 5 条），
#   所以第一段拿到墙的证据后必须继续跑第二段，由退出码如实汇总。
REMOTE_SCRIPT = r"""set -u
UA='Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36'
q=$(printf '%s' "$1" | base64 -d 2>/dev/null)          # $1 = 本地 base64 的 query
t=$(mktemp -d) || exit 1
trap 'rm -rf "$t"' EXIT
walled=0
# 1) google.com SERP（udm=14 纯网页，无 AI overview）
c=$(curl -sS -L --max-time 5 -A "$UA" -G 'https://www.google.com/search' \
      --data-urlencode "q=$q" --data-urlencode 'udm=14' \
      --data-urlencode 'hl=en' --data-urlencode 'gl=us' --data-urlencode 'num=20' \
      -o "$t/serp" -w '%{http_code}')
if [ "$c" = 200 ] && ! grep -qE 'enablejs|httpservice/retry|SG_REL|sorry/index' "$t/serp"; then
    echo '@@SRC=serp'; cat "$t/serp"; exit 0                # 真 SERP
fi
case "$c" in
  401|403|429) walled=1 ;;                               # 反爬三兄弟 = 墙
esac
if grep -qE 'enablejs|httpservice/retry|SG_REL|sorry/index' "$t/serp" 2>/dev/null; then
    walled=1                                              # 200 但只是墙的空壳
fi
# 2) Google News RSS 兜底（免 JS 的真实 Google 结果；Web 被墙时它照样可能命中）
c2=$(curl -sS -L --max-time 5 -A "$UA" -G 'https://news.google.com/rss/search' \
       --data-urlencode "q=$q" --data-urlencode 'hl=en-US' \
       --data-urlencode 'gl=US' --data-urlencode 'ceid=US:en' \
       -o "$t/rss" -w '%{http_code}')
if [ "$c2" = 200 ]; then
    if grep -q '<item>' "$t/rss"; then
        echo '@@SRC=news-rss'; cat "$t/rss"; exit 0
    fi
    echo '@@SRC=news-rss-empty'; cat "$t/rss"
    if [ "$walled" = 1 ]; then exit __WALL_EXIT__; else exit __EMPTY_EXIT__; fi
fi
case "$c2" in
  401|403|429)
    if [ "$walled" = 1 ]; then echo '@@SRC=ERR:wall'; exit __WALL_EXIT__; fi
    echo "@@SRC=ERR:$c2"; exit __WALL_EXIT__ ;;
esac
if [ "$walled" = 1 ]; then echo '@@SRC=ERR:wall'; exit __WALL_EXIT__; fi
echo "@@SRC=ERR:$c2"; exit __FETCH_FAIL_EXIT__
"""

# 退出码由常量注入脚本（Rule 1/13：同一含义的魔数只在一处定义）
REMOTE_SCRIPT = (REMOTE_SCRIPT
                 .replace("__WALL_EXIT__", str(WALL_EXIT_CODE))
                 .replace("__EMPTY_EXIT__", str(EMPTY_EXIT_CODE))
                 .replace("__FETCH_FAIL_EXIT__", str(FETCH_FAIL_EXIT_CODE)))

# 远端脚本 2（CDP 主路径）：远端 python3 GET 本机 CDP 网关，取 JSON 结果。
# ★ query 经 ENVIRONMENT 传进去（不是 argv）：`bash -s <arg>` 把参数放进 $1，
#   python3 -c 的 sys.argv 里根本没有它 —— 旧版就是这样让主路径永远搜空串
#   （实测 sys.argv == ['-c']，q == ''）。环境变量与远端 python 的引号层数无关。
# 输出约定：单行 JSON（网关原样 JSON，补齐 leg 字段）。
REMOTE_CDP = r"""Q_B64="$1" python3 -c 'import base64,json,os,sys,urllib.parse,urllib.request
q=base64.b64decode(os.environ.get("Q_B64","")).decode("utf-8","replace")
try:
 d=json.load(urllib.request.urlopen("http://127.0.0.1:__PORT__/search?q="+urllib.parse.quote(q)+"&n=__COUNT__",timeout=__GW_TIMEOUT__))
 d["leg"]="cdp"
 print(json.dumps(d,ensure_ascii=False))
except Exception as e:
 print(json.dumps({"leg":"cdp","state":"unavailable","results":[],"message":repr(e)},ensure_ascii=False))
'
"""

REMOTE_CDP = (REMOTE_CDP
              .replace("__PORT__", str(CDP_GATEWAY_PORT))
              .replace("__COUNT__", str(MAX_COUNT))
              .replace("__GW_TIMEOUT__", str(CDP_SSH_TIMEOUT_SEC)))


def strip_tags(s):
    """剥离 HTML 标签 + 反转义实体 + 折叠空白（snippet/title 蒸馏核心）。"""
    s = re.sub(r"<[^>]+>", "", s)
    return " ".join(html_mod.unescape(s).split())


def unwrap_google_url(u):
    """Google SERP 外链形如 /url?q=<real>&sa=...；解出真实 URL。"""
    if u.startswith("/url?q=") or u.startswith("https://www.google.com/url?q="):
        m = re.search(r"[?&]q=([^&]+)", u)
        if m:
            return urllib.parse.unquote(m.group(1))
    return u


def parse_serp(body, count):
    """现代 SERP（MjjYud 块：<a href><h3>标题</h3></a> + VwiC3b 摘要）+ 旧版 gbv 块。"""
    results = []
    seen = set()
    for m in re.finditer(r'<div class="MjjYud".*?</div>', body, re.S):
        a = re.search(r'<a[^>]*href="([^"]+)"[^>]*>\s*<h3[^>]*>(.*?)</h3>', m.group(0), re.S)
        if not a:
            continue
        url = unwrap_google_url(a.group(1))
        if url.startswith("https://www.google.com/") and not url.startswith("https://www.google.com/url?q="):
            continue
        if url in seen:
            continue
        title = strip_tags(a.group(2))
        if not title:
            continue
        snip_m = re.search(r'<div class="VwiC3b[^"]*"[^>]*>(.*?)</div>', m.group(0), re.S)
        snip = strip_tags(snip_m.group(1))[:SNIPPET_CHARS] if snip_m else ""
        seen.add(url)
        results.append({"title": title, "url": url, "snippet": snip})
        if len(results) >= count:
            break
    return results


def parse_news_rss(body, count):
    """Google News RSS：title 直接用；url 取 description 锚点（news.google.com 包装 ——
    已实证无法解出真实 URL：重定向链止于 news.google.com 查看页，CBMi 载荷已加密）；
    snippet 取锚点之后的 "- Source - 摘要" 文本。"""
    root = ET.fromstring(body)
    results = []
    seen = set()
    for it in root.findall(".//item"):
        title = strip_tags(it.findtext("title") or "")
        d = it.findtext("description") or ""
        am = re.search(r'<a href="([^"]+)"[^>]*>(.*?)</a>', d, re.S)
        if am:
            url = html_mod.unescape(am.group(1))
            desc_body = d[am.end():]           # 锚点之后 = "- Source - 摘要"
        else:
            url = ""
            desc_body = d
        url = url or (it.findtext("link") or "").strip()
        snip = strip_tags(desc_body)
        snip = re.sub(r"^-\s*", "", snip).strip()
        if not snip:
            snip = strip_tags(it.findtext("source") or "")
        snip = snip[:SNIPPET_CHARS]
        if not title or not url or url in seen:
            continue
        seen.add(url)
        results.append({"title": title, "url": url, "snippet": snip})
        if len(results) >= count:
            break
    return results


def _ssh_run(remote_script, query_b64, timeout):
    """执行远端脚本（参数为 query 的 base64）。返回 (stdout, timed_out, rc, err_text)。

    ★ 脚本本身也走 base64：直接把它嵌进 ssh 命令串会让远端 shell 解析引号
    （实测 rc=2 / syntax error near unexpected token `|`）。编码只在这一个函数里做
    —— 调用方传明文脚本，任何调用方都不可能漏掉这一步（旧版 CDP 腿就漏了）。

    本机就是跳板本身时（local_route.decides_local()）不 ssh —— 自己 ssh 自己
    是 rc=255（2026-12-22 实测）。本机跑同一个 bash -s 脚本：同 stdout、同 rc、
    同 stderr，调用方（cdp_leg / serp_leg）一个字都不用改。
    """
    if local_route.decides_local()[0]:
        rc_out, out_b, err_b = local_route.local_fetch_binary(
            ["bash", "-c", remote_script, "bash", query_b64], timeout)
        if rc_out is None:
            return "", True, -1, "local script timed out after %ss" % timeout
        return (out_b.decode("utf-8", errors="replace"), False, rc_out,
                err_b.decode("utf-8", errors="replace").strip())
    script_b64 = base64.b64encode(remote_script.encode("utf-8")).decode()
    cmd = ["ssh"] + SSH_OPTS + [SSH_HOST,
           "echo %s | base64 -d | bash -s %s" % (script_b64, query_b64)]
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
    except subprocess.TimeoutExpired:
        return "", True, -1, "ssh to search-bot timed out after %ss" % timeout
    except OSError as e:
        return "", False, -1, "ssh failed to start: %r" % (e,)
    return proc.stdout, False, proc.returncode, (proc.stderr or "").strip()


def _leg(leg, state, detail="", results=None):
    """一条腿的投票（结构化，供 decide() 裁决，也原样进 payload["legs"]）。"""
    return {"leg": leg, "state": state, "detail": detail, "results": results or []}


def cdp_leg(query, count, timeout):
    """CDP 主路径投票。query 经环境变量传给远端 python（见 REMOTE_CDP 的注释）。"""
    qb = base64.b64encode(query.encode("utf-8")).decode()
    stdout, timed_out, rc, err = _ssh_run(REMOTE_CDP, qb, timeout)
    if timed_out:
        return _leg(LEG_CDP, STATUS_TIMEOUT, "ssh to search-bot timed out after %ss" % timeout)
    if rc != 0 and not stdout.strip():
        return _leg(LEG_CDP, STATUS_UNAVAILABLE, "ssh rc=%d: %s" % (rc, err or "no output"))
    raw = stdout.strip().split("\n")[-1] if stdout.strip() else ""
    try:
        data = json.loads(raw)
    except ValueError:
        return _leg(LEG_CDP, STATUS_UNAVAILABLE, "gateway produced unparseable output")
    results = data.get("results") or []
    message = data.get("message") or ""
    # ★ 结构化判墙：网关的 blocked 字段是权威；message 里的 /sorry 只是它的人类
    #   可读复述（冷/热两种文本不一致，不能当判据 —— 旧版就漏判过）。
    if data.get("blocked"):
        return _leg(LEG_CDP, STATUS_BLOCKED, message or "google served a challenge page")
    if not results and "sorry" in message.lower():
        # 兼容老网关（未回 blocked 字段）：message 明确提到 sorry 才算墙。
        return _leg(LEG_CDP, STATUS_BLOCKED, message)
    if results:
        return _leg(LEG_CDP, STATUS_OK, message or "source: google cdp", results)
    if message:
        return _leg(LEG_CDP, STATUS_EMPTY, message)
    return _leg(LEG_CDP, STATUS_EMPTY, "gateway returned no results")


def serp_leg(query, count, timeout):
    """curl SERP → News RSS 兜底：一次 ssh 往返，两段远端 curl，退出码带判定。"""
    q_b64 = base64.b64encode(query.encode("utf-8")).decode()
    stdout, timed_out, rc, err = _ssh_run(REMOTE_SCRIPT, q_b64, timeout)
    if timed_out:
        return _leg(LEG_SERP, STATUS_TIMEOUT, "ssh to search-bot timed out after %ss" % timeout)
    lines = stdout.split("\n", 1)
    marker = lines[0].strip() if lines else ""
    body = lines[1] if len(lines) > 1 else ""
    if marker == "@@SRC=serp":
        results = parse_serp(body, count)
        if results:
            return _leg(LEG_SERP, STATUS_OK, "source: google serp", results)
        return _leg(LEG_SERP, STATUS_EMPTY, "google serp returned no organic results")
    if marker == "@@SRC=news-rss" or marker == "@@SRC=news-rss-empty":
        try:
            results = parse_news_rss(body, count)
        except ET.ParseError:
            return _leg(LEG_NEWS_RSS, STATUS_UNAVAILABLE, "news rss unparseable")
        if results:
            return _leg(LEG_NEWS_RSS, STATUS_OK,
                        "source: google news rss (SERP js-walled for this IP)", results)
        # RSS 200 但 0 条 item：Google 真回答了，只是这个 query 没有新闻。但第一段
        # 已确认被墙时，本次调用整体仍是 blocked（rc 携带该事实）—— 「被墙」比
        # 「没结果」更接近真相，也是下游唯一能据以换路的信号。
        if rc == WALL_EXIT_CODE:
            return _leg(LEG_NEWS_RSS, STATUS_BLOCKED,
                        "google web SERP js-walled for this IP and news rss returned "
                        "0 items for this query")
        return _leg(LEG_NEWS_RSS, STATUS_EMPTY,
                    "google news rss returned 0 items for this query "
                    "(it indexes news, not the web index)")
    if marker.startswith("@@SRC=ERR:"):
        code = marker.split(":", 1)[1]
        if code == "wall":
            return _leg(LEG_SERP, STATUS_BLOCKED,
                        "google served the enablejs/sorry wall to curl (react=1 page, no results)")
        if code == "000":
            return _leg(LEG_SERP, STATUS_TIMEOUT, "google fetch timed out (curl code 000)")
        if code.isdigit() and int(code) in WALL_HTTP_CODES:
            return _leg(LEG_SERP, STATUS_BLOCKED, "google answered HTTP %s (anti-bot status)" % code)
        return _leg(LEG_SERP, STATUS_UNAVAILABLE, "google HTTP %s" % code)
    return _leg(LEG_SERP, STATUS_UNAVAILABLE,
                "ssh rc=%d unexpected payload: %s" % (rc, (marker or err)[:160]))


def decide(legs):
    """按固定优先级把逐腿投票裁决成 (status, message)。PURE —— 无需网络即可单测。

    优先级：有结果 -> ok；任何一腿拿到墙的证据 -> blocked（即使别的腿空手而归，
    "被墙"也比"没结果"更接近真相，且这是下游 agent 唯一能据以换路的信号）；
    有人明确报了「真 SERP 但没有命中」-> empty；全部超时 -> timeout；
    其余 -> unavailable。message 永远说出结论与原因，绝不只是 "empty"。
    """
    for leg in legs:
        if leg["state"] == STATUS_OK and leg["results"]:
            return STATUS_OK, leg["detail"] or "ok"
    walled = [l for l in legs if l["state"] == STATUS_BLOCKED]
    if walled:
        detail = "; ".join("%s: %s" % (l["leg"], l["detail"]) for l in walled)
        return STATUS_BLOCKED, (
            "google blocked this egress IP — anti-bot wall, NOT an empty result set "
            "(%s). Needs a residential exit IP / different route; "
            "bing and arxiv are unaffected." % detail)
    empties = [l for l in legs if l["state"] == STATUS_EMPTY]
    if empties:
        detail = "; ".join("%s: %s" % (l["leg"], l["detail"]) for l in empties)
        return STATUS_EMPTY, "google answered, no matching results (%s)" % detail
    if legs and all(l["state"] == STATUS_TIMEOUT for l in legs):
        return STATUS_TIMEOUT, "google timed out: " + "; ".join(
            "%s: %s" % (l["leg"], l["detail"]) for l in legs)
    return STATUS_UNAVAILABLE, "google unavailable: " + "; ".join(
        "%s: %s" % (l["leg"], l["detail"]) for l in legs)


def _collect_legs(query, count, budget_sec, runners):
    """并发跑腿，按 deadline 收口。返回逐腿投票列表。

    ## 为什么不是 ThreadPoolExecutor

    用 `with ThreadPoolExecutor(...)` 时，退出 with 块会 shutdown(wait=True)：
    一条挂死的腿会把整次调用拖到它自己醒来为止 —— 实测 30000ms，正是本 epic
    要消灭的那类延迟（修「慢」却引入新的「慢」）。所以每条腿跑在 daemon 线程上，
    主线程只按 queue 的 deadline 收；到点还没交票的腿按 timeout 投票，daemon
    线程随进程退出被回收，绝不 join。
    """
    box = queue.Queue()
    for name, fn, leg_timeout in runners:
        def run(n=name, f=fn, t=leg_timeout):
            try:
                box.put((n, f(query, count, t)))
            except Exception as e:      # noqa: BLE001 — 一条腿崩不许拖垮整体
                box.put((n, _leg(n, STATUS_UNAVAILABLE, "leg raised %r" % (e,))))
        threading.Thread(target=run, name="leg-" + name, daemon=True).start()

    deadline = time.monotonic() + budget_sec + MIN_LEG_SEC
    legs = []
    outstanding = [name for name, _fn, _t in runners]
    while outstanding:
        left = deadline - time.monotonic()
        if left <= 0:
            break
        try:
            name, leg = box.get(timeout=min(left, LEG_POLL_SEC))
        except queue.Empty:
            continue
        outstanding.remove(name)
        legs.append(leg)
    for name in outstanding:
        legs.append(_leg(name, STATUS_TIMEOUT,
                         "leg exceeded the %gs budget" % budget_sec))
    return legs


def search(query, count, budget_sec=DEFAULT_BUDGET_SEC, runner_cdp=cdp_leg, runner_serp=serp_leg):
    """并发跑两条网络腿，再按 decide() 裁决。runner_* 可注入（单测不需要 ssh）。

    ## 为什么并行（这是 24.5s 的结构性来源）

    旧版是串行：CDP 先失败（3.5s），再串行跑 curl SERP（2.6s）→ News RSS（3.9s），
    最坏 24.5s；而且两种结局被合并成一句 empty。两条腿打同一个出口 IP，串行不换来
    任何额外信息，只是把延迟相加。

    并行后墙钟 = 最慢的那条腿（实测 ~4s），且两条腿各自完整投票：Google Web 索引
    被墙时 News RSS 仍可能给出真实结果，这条**真能取到结果的路径**因此保住了，而不是
    被"见到墙就跳过"牺牲掉。整个进程的上限由 budget_sec 兜住。
    """
    start = time.monotonic()

    def remaining():
        return max(0.0, budget_sec - (time.monotonic() - start))

    runners = [
        (LEG_CDP, runner_cdp, min(CDP_SSH_TIMEOUT_SEC, remaining())),
        (LEG_SERP, runner_serp, min(SSH_TIMEOUT_SEC, remaining())),
    ]
    legs = _collect_legs(query, count, budget_sec, runners)

    status, message = decide(legs)
    results = []
    if status == STATUS_OK:
        for leg in legs:
            if leg["state"] == STATUS_OK and leg["results"]:
                results = leg["results"][:count]
                break
    return status, message, results, legs


def main():
    # 下游提前关闭管道（如 | head）时按默认行为退出，不打 BrokenPipeError
    signal.signal(signal.SIGPIPE, signal.SIG_DFL)
    ap = argparse.ArgumentParser(
        description="Google web search via search-bot VPS: CDP/browser-SERP first, RSS fallback."
    )
    ap.add_argument("query", help='search query, e.g. "deepseek"')
    ap.add_argument("--count", type=int, default=DEFAULT_COUNT,
                    help=f"max results (default {DEFAULT_COUNT}, capped at {MAX_COUNT})")
    ap.add_argument("--budget-sec", type=float, default=DEFAULT_BUDGET_SEC,
                    help=f"wall-clock ceiling for the whole call (default {DEFAULT_BUDGET_SEC:g}s)")
    args = ap.parse_args()

    count = max(1, min(args.count, MAX_COUNT))
    start = time.monotonic()
    payload = {"status": STATUS_UNAVAILABLE, "method": "google",
               "elapsed_ms": 0, "results": [], "count": 0, "legs": []}

    if not args.query.strip():
        payload["status"] = STATUS_EMPTY
        payload["message"] = "empty query"
        payload["legs"] = [_leg(LEG_CDP, STATUS_EMPTY, "no query was sent (empty query)")]
    elif human_switch_on():
        # 类人通道（开关 ON）：整个 google 腿交给 google_human_search.py，
        # 不跑 CDP/curl。失败语义由它自己报（blocked/empty/timeout/unavailable）。
        payload = run_human(args.query, count)
        payload.setdefault("status", STATUS_UNAVAILABLE)
        payload.setdefault("method", "google")
        payload.setdefault("results", [])
        payload.setdefault("count", len(payload["results"]))
    else:
        status, message, results, legs = search(args.query, count,
                                                budget_sec=max(MIN_LEG_SEC, args.budget_sec))
        payload["status"] = status
        payload["message"] = message
        payload["results"] = results
        payload["count"] = len(results)
        payload["legs"] = [{"leg": l["leg"], "state": l["state"], "detail": l["detail"]}
                           for l in legs]

    payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
    json.dump(payload, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
