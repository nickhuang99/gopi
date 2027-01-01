#!/usr/bin/env python3
"""google_human_search.py — CLASS-HUMAN Google search (headed Chrome on a
private Xvfb display, driven by xdotool, read DOM-free via the clipboard).

WHY THIS FILE EXISTS (measured 2026-12-22, searchbox):
  Google blocks the automated / CDP-driven browser (--remote-debugging-port /
  --enable-automation → reCAPTCHA /sorry), while a PLAIN headed Chrome with NO
  automation switch on a virtual display returns real results (3/3 in the
  controlled experiment). So this leg drives a headed Chrome the way a person
  would — type the query in the address bar, press Enter, select-all/copy the
  rendered page, and CLICK a result to read the real URL from the address bar
  — without CDP, without automation flags, and without touching :0.

HOW IT READS (DOM-free):
  1. Xvfb on a PRIVATE display (allocated by probing /tmp/.X<n>-lock; never :0,
     never :99);
  2. google-chrome, headed, fresh temp profile, NO --enable-automation and NO
     --remote-debugging-port;
  3. xdotool: ctrl+l → type the search URL → Return; then the page text comes
     from ctrl+a / ctrl+c and `xclip -o -selection clipboard -target UTF8_STRING`
     (the rendered TEXT, not the DOM);
  4. for each of the top N results, ctrl+f its title → screenshot → find the
     orange match highlight (#FF9632) → click it → read the address bar with
     ctrl+l/ctrl+c → alt+Left back. The screenshot is ALSO kept as evidence;
  5. cleanup in finally: kill ONLY the pids this run started (chrome + Xvfb),
     remove the temp profile and the display lock it created.

FAILURE SEMANTICS (same contract as google_search.py):
  ok           ≥1 result
  empty        the page was read and had no results
  blocked      the page is Google's /sorry reCAPTCHA wall — named, never empty
  timeout      the budget ran out before any evidence
  unavailable  the browser/xdotool/xclip/import tooling is missing or failed

The knob: --human is passed by google_search.py when the three-channel config
knob `google_human_search` (settings key / GOPI_GOOGLE_HUMAN_SEARCH /
--google-human-search) is ON. Default OFF.

AI OVERVIEW (knob `google_human_ai_overview`, default ON):
  ON  requests the page WITHOUT udm=14 → Google serves the AI Overview block;
      parse_ai_overview() reads it out of the rendered text into the payload's
      OWN `ai_overview` field: {"status":"present|absent","text":...,"cited_sources":[...]}.
      It NEVER enters `results`, so merge_results.py's dedup / scoring /
      n_sources cannot see it.
  OFF requests the historical `udm=14` pure-web page (no AI Overview) and
      ai_overview is {"status":"absent","text":"","cited_sources":[]}.

Usage:
  python3 google_human_search.py "<query>" [--count N] [--budget-sec S] [--keep-shot DIR]

SSH ROUTE (host that is NOT the jump host): the script ssh's to $SSH_HOST
(default searchbox) and runs the google_human_search.py INSTALLED THERE
(WEBSEARCH_REMOTE_SCRIPTS_DIR, default ~/.gopi/plugins/websearch/scripts) —
one copy on the jump host decides every laptop's behaviour. The payload then
carries script_source="remote" + script_path + script_md5. When that remote
script is missing the historical base64 shipping of THIS host's copy is used
and the payload says script_source="local-base64-fallback".
"""
import argparse
import hashlib
import html as html_mod
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import local_route  # noqa: E402 — the shared jump-host-vs-local route (Rule 14)

# ---------------------------------------------------------------------------
# Constants — single source of truth, no magic numbers inline (Rule 1)
# ---------------------------------------------------------------------------
STATUS_OK = "ok"
STATUS_EMPTY = "empty"
STATUS_BLOCKED = "blocked"
STATUS_TIMEOUT = "timeout"
STATUS_UNAVAILABLE = "unavailable"

DEFAULT_COUNT = 5
MAX_COUNT = 20
SNIPPET_CHARS = 200

# Budget: the human path is visually paced, so it has its own ceiling.
DEFAULT_BUDGET_SEC = 60.0
MIN_BUDGET_SEC = 5.0

# The Xvfb display search. Starts above the ranges other tools use (99/93-97)
# and NEVER uses :0.
DISPLAY_ENV = "GOPI_GOOGLE_HUMAN_DISPLAY"
WAIT_SEC_ENV = "GOPI_GOOGLE_HUMAN_WAIT_SEC"
# AI Overview channel (knob, default ON): ON requests the page WITHOUT udm=14 so
# Google serves the AI Overview block, which is parsed into the payload's own
# ai_overview field; OFF restores the historical udm=14 pure-web page.
AI_OVERVIEW_ENV = "GOPI_GOOGLE_HUMAN_AI_OVERVIEW"
UDM_WEB_ONLY = "14"
AI_OVERVIEW_MARKERS = ("ai overview", "ai 概览")
AI_OVERVIEW_END_MARKERS = ("loading...", "show more", "展开", "people also ask", "相关问题")
AI_OVERVIEW_CITE_CHIP_RE = re.compile(r"^\+\d+$")
# A source line's leading bullet ("· Royale Eats", "·HuseyinCodes") is yt-dlp's
# layout for a YouTube citation; strip it so cited_sources are bare names.
AI_OVERVIEW_CITE_BULLET_RE = re.compile(r"^[·•]\s*")
AI_OVERVIEW_STATUS_PRESENT = "present"
AI_OVERVIEW_STATUS_ABSENT = "absent"
DISPLAY_SCAN_START = 100
DISPLAY_SCAN_END = 250
DISPLAY_MAX = 250
XVFB_SCREEN = "1280x1024x24"
XVFB_SETTLE_SEC = 0.4

# The local Chrome binary THIS host would run. On the ssh route the JUMP
# HOST's own google_human_search.py is executed instead (its CHROME_BIN_DEFAULT
# is google-chrome-human there — the RLIMIT_AS wrapper), so this host's value
# stays google-chrome and only the local route uses it.
CHROME_BIN_DEFAULT = "google-chrome"
CHROME_WINDOW_SIZE = "1280,1000"

# SSH route (the jump host's OWN google_human_search.py is executed there).
# The script that runs is the one INSTALLED on the jump host, so one edit
# there changes every laptop. The directory is a knob:
# WEBSEARCH_REMOTE_SCRIPTS_DIR (default ~/.gopi/plugins/websearch/scripts),
# and a missing remote script falls back to shipping THIS host's copy by
# base64 (the historical behaviour), reported honestly in the payload.
REMOTE_SCRIPTS_DIR_ENV = "WEBSEARCH_REMOTE_SCRIPTS_DIR"
REMOTE_SCRIPTS_DIR_DEFAULT = "~/.gopi/plugins/websearch/scripts"
REMOTE_SCRIPT_NAME = "google_human_search.py"
REMOTE_SCRIPT_MISSING_RC = 44
SCRIPT_SOURCE_LOCAL = "local"
SCRIPT_SOURCE_REMOTE = "remote"
SCRIPT_SOURCE_FALLBACK = "local-base64-fallback"
CHROME_SETTLE_SEC = 0.3
CHROME_WINDOW_WAIT_SEC = 15.0
CHROME_WINDOW_POLL_SEC = 0.3
CHROME_JS_HEAP_MB = 128

# Human-paced key timing.
TYPE_DELAY_MS = 8
KEY_SETTLE_SEC = 0.15
SEARCH_LOAD_POLL_SEC = 0.4
SEARCH_LOAD_ROUNDS = 30
PAGE_TEXT_MIN_BYTES = 800
CLICK_NAV_WAIT_SEC = 1.2
BACK_WAIT_SEC = 1.0
ADDR_BAR_SETTLE_SEC = 0.15
# The per-step wait knob's default and accepted range (mirrors
# internal/config/google_human_wait.go's constants — 2 s default, 1..30).
WAIT_SEC_DEFAULT = 2
WAIT_SEC_FLOOR = 1
WAIT_SEC_CEILING = 30
# The click navigation and back navigation use a fraction of the step wait
# (measured 1.2 s / 1.0 s against a 2 s step).
CLICK_WAIT_RATIO = 0.6
BACK_WAIT_RATIO = 0.5

# The find-in-page highlight colour Chrome paints (measured in probe14/16).
FIND_HIGHLIGHT_HEX = "#FF9632"
SCREENSHOT_BIN = "import"
XCLIP_BIN = "xclip"
XDOTOOL_BIN = "xdotool"

# Wall markers seen on the /sorry interstitial.
WALL_URL_MARKERS = ("/sorry/", "/sorry/index", "google.com/sorry")
WALL_TEXT_MARKERS = (
    "unusual traffic from your computer network",
    "our systems have detected unusual traffic",
    "recaptcha",
    "before you continue to google",
)

# Visible-text line shapes of the rendered result page.
URL_LINE_RE = re.compile(r"^(https?://[^\s]+ ?› ?\S.*)$")
HTTPS_LINE_RE = re.compile(r"^(https?://\S+)\s*$")
BLANK_LINE = ""

# Noise lines Google renders around a cite on the AI Overview layout (measured
# 2026-12-27, searchbox): the cite URL line is followed by a bare "·", a
# "Translate this page" / "转为简体网页" link and only THEN the snippet. The
# old parser took the immediate next line as the snippet, so snippet was "·".
SNIPPET_NOISE_LINES = frozenset({
    "·", "•", "· ·", "translate this page", "转为简体网页", "rotate this page",
    "show more", "显示更多", "read more", "+",
})
SNIPPET_NOISE_RE = re.compile(r"^\+\d+$")

# The address-bar resolution: a click that lands nowhere leaves url EMPTY and
# a click_note — never a truncated cite smuggled into `url`.
CLICK_NOTE_BUDGET = "not attempted (budget exhausted)"
CLICK_NOTE_NO_HIGHLIGHT = "no find highlight in screenshot"
CLICK_NOTE_SCREENSHOT = "screenshot failed"
CLICK_NOTE_UNRESOLVED = "address bar still on google search"
FIND_NEEDLE_CHARS = 60
FIND_NEEDLE_FALLBACK_CHARS = 20


def _is_snippet_noise(line):
    low = (line or "").strip().lower()
    return (not low) or low in SNIPPET_NOISE_LINES or bool(SNIPPET_NOISE_RE.match(low))



def log_step(steps, name, t0):
    steps.append({"step": name, "ms": int((time.monotonic() - t0) * 1000)})


def pinned_display():
    """The display number the operator pinned through the knob (0 = auto)."""
    raw = (os.environ.get(DISPLAY_ENV) or "").strip()
    if not raw:
        return 0
    try:
        n = int(raw)
    except ValueError:
        return 0
    return n if 0 <= n <= DISPLAY_MAX else 0


def wait_sec():
    """The per-step wait in seconds (knob, default WAIT_SEC_DEFAULT)."""
    raw = (os.environ.get(WAIT_SEC_ENV) or "").strip()
    if not raw:
        return WAIT_SEC_DEFAULT
    try:
        n = int(raw)
    except ValueError:
        return WAIT_SEC_DEFAULT
    if n < WAIT_SEC_FLOOR or n > WAIT_SEC_CEILING:
        return WAIT_SEC_DEFAULT
    return n


def ai_overview_on():
    """Whether the AI Overview channel is ON (default ON).

    ON  -> request the page WITHOUT udm=14 (AI Overview is served and parsed)
    OFF -> request the historical udm=14 pure-web page (no AI Overview)
    """
    raw = (os.environ.get(AI_OVERVIEW_ENV) or "").strip().lower()
    if raw in ("0", "off", "false", "no", "disabled"):
        return False
    if raw in ("1", "true", "yes", "on", "enabled"):
        return True
    return True


def pick_free_display():
    """Allocate a PRIVATE display number: the first one with no lock/socket."""
    pinned = pinned_display()
    if pinned:
        return pinned
    for n in range(DISPLAY_SCAN_START, DISPLAY_SCAN_END + 1):
        if n == 0:
            continue
        lock = "/tmp/.X%d-lock" % n
        sock = "/tmp/.X11-unix/X%d" % n
        if not os.path.exists(lock) and not os.path.exists(sock):
            return n
    return 0


def page_is_wall(url, text):
    """True when the page is Google's anti-bot wall (named, never 'empty')."""
    low_url = (url or "").lower()
    for m in WALL_URL_MARKERS:
        if m in low_url:
            return "google served the /sorry challenge page"
    low_text = (text or "").lower()
    for m in WALL_TEXT_MARKERS:
        if m in low_text:
            return "google served an anti-bot challenge page (%s)" % m
    return ""


def strip_ws(s):
    return " ".join(html_mod.unescape(s).split())


def parse_results_from_text(text, count):
    """Parse the rendered page TEXT (ctrl+a / ctrl+c) into results.

    Measured layout of the udm=14 page (probe13, 87 lines):
        <title>
        <blank>
        <source name>
        https://<site> › <path…>
        <snippet>
    Some entries carry a metadata line instead of an https line (Reddit /
    YouTube): those entries are kept with url="" and filled in later by the
    click-to-read step (or left empty if the click fails).
    """
    lines = [l.strip() for l in (text or "").splitlines()]
    results = []
    seen_titles = set()
    i = 0
    n = len(lines)
    while i < n and len(results) < count:
        line = lines[i]
        if not line or not URL_LINE_RE.match(line):
            i += 1
            continue
        url_text = strip_ws(line)
        # walk back to the non-empty source line and the title line
        j = i - 1
        while j >= 0 and not lines[j]:
            j -= 1
        source = lines[j] if j >= 0 else ""
        k = j - 1
        while k >= 0 and not lines[k]:
            k -= 1
        title = lines[k] if k >= 0 else ""
        if not title or title == source or len(title) < 2:
            i += 1
            continue
        # snippet = first non-noise line(s) until the next result boundary.
        # On the AI Overview layout the cite is followed by "·", "Translate
        # this page" (or "转为简体网页") and only then the real snippet — skip
        # those noise lines instead of taking the immediate next line.
        snip = ""
        m = i + 1
        while m < n and _is_snippet_noise(lines[m]):
            m += 1
        if m < n and not URL_LINE_RE.match(lines[m]):
            snip = lines[m]
        if title in seen_titles:
            i += 1
            continue
        seen_titles.add(title)
        # the cite line is Google's DISPLAY url: a domain and an often
        # truncated path ("https://www.sohu.com › ..."). It is never a real
        # URL — the click step in search() reads the address bar; a failed
        # click leaves url="" plus click_note (never the truncated cite).
        results.append({
            "title": strip_ws(title),
            "url": "",
            "cite": strip_ws(url_text),
            "source": strip_ws(source),
            "snippet": strip_ws(snip)[:SNIPPET_CHARS],
        })
        i = m
    return results


def parse_ai_overview(text):
    """Parse the AI Overview block out of the rendered page TEXT.

    Returns {"status": "present"|"absent", "text": "...", "cited_sources": [...]}.
    The block starts at the "AI Overview" (or Chinese "AI 概览") marker and runs
    until an end marker ("Loading...", "Show more", "展开", "People also ask",
    "相关问题") or the first URL line. A citation chip is a source name line
    followed by a "+N" line (the rendered citation counter); the name is kept in
    cited_sources and left out of the prose text.
    """
    absent = {"status": AI_OVERVIEW_STATUS_ABSENT, "text": "", "cited_sources": []}
    lines = [l.strip() for l in (text or "").splitlines()]
    start = -1
    for i, line in enumerate(lines):
        if line.lower() in AI_OVERVIEW_MARKERS:
            start = i + 1
            break
    if start < 0:
        return absent
    body = []
    cited = []
    i = start
    n = len(lines)
    while i < n:
        line = lines[i]
        low = line.lower()
        if low in AI_OVERVIEW_END_MARKERS:
            break
        if URL_LINE_RE.match(line) or HTTPS_LINE_RE.match(line):
            break
        if line and line != "+" and line != "·" and not AI_OVERVIEW_CITE_CHIP_RE.match(line):
            nxt = lines[i + 1] if i + 1 < n else ""
            nxt2 = lines[i + 2] if i + 2 < n else ""
            if AI_OVERVIEW_CITE_CHIP_RE.match(nxt2):
                name = AI_OVERVIEW_CITE_BULLET_RE.sub("", line).strip()
                if name and name not in cited:
                    cited.append(name)
                i += 3
                continue
            if AI_OVERVIEW_CITE_CHIP_RE.match(nxt):
                name = AI_OVERVIEW_CITE_BULLET_RE.sub("", line).strip()
                if name and name not in cited:
                    cited.append(name)
                i += 2
                continue
            body.append(line)
        i += 1
    while body and not body[-1]:
        body.pop()
    text_out = "\n".join(body).strip()
    if not text_out and not cited:
        return absent
    return {"status": AI_OVERVIEW_STATUS_PRESENT, "text": text_out,
            "cited_sources": cited}


def _hit_bbox(png_path):
    """Find the centre (x, y) of the orange Ctrl+F match highlight in a PNG.

    `convert png -depth 8 rgb:-` emits the raw pixel stream: scanning bytes in
    Python is ~100x faster than parsing `txt:-` (measured: 13s -> 0.2s on a
    1280x1024 shot). Returns None when there is no highlight on screen.
    """
    conv = shutil.which("convert")
    if not conv:
        return None
    try:
        probe = subprocess.run([conv, png_path, "-format", "%w %h", "info:"],
                               capture_output=True, text=True, timeout=10)
        dims = probe.stdout.split()
        if len(dims) != 2:
            return None
        width, height = int(dims[0]), int(dims[1])
        raw = subprocess.run([conv, png_path, "-depth", "8", "rgb:-"],
                             capture_output=True, timeout=30).stdout
    except (OSError, subprocess.TimeoutExpired, ValueError):
        return None
    target = bytes((0xFF, 0x96, 0x32))
    minx = miny = None
    maxx = maxy = None
    stride = width * 3
    hit = raw.find(target)
    while hit >= 0:
        pos = hit // 3
        y, x = divmod(pos, width)
        if minx is None or x < minx:
            minx = x
        if maxx is None or x > maxx:
            maxx = x
        if miny is None or y < miny:
            miny = y
        if maxy is None or y > maxy:
            maxy = y
        hit = raw.find(target, hit + 1)
    if minx is None:
        return None
    return int((minx + maxx) / 2), int((miny + maxy) / 2)


class Session:
    """Owns the Xvfb + Chrome processes THIS run started; cleans them by pid."""

    def __init__(self, display_n, profile_dir):
        self.display_n = display_n
        self.display = ":%d" % display_n
        self.profile_dir = profile_dir
        self.xvfb_pid = None
        self.chrome_pid = None
        self.steps = []
        self.screenshot = None

    def env(self):
        e = dict(os.environ)
        e["DISPLAY"] = self.display
        return e

    def start(self):
        t0 = time.monotonic()
        self.xvfb_pid = subprocess.Popen(
            ["Xvfb", self.display, "-screen", "0", XVFB_SCREEN, "-nolisten", "tcp"],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            start_new_session=True).pid
        time.sleep(XVFB_SETTLE_SEC)
        log_step(self.steps, "xvfb_start", t0)
        t0 = time.monotonic()
        env = self.env()
        self.chrome_pid = subprocess.Popen(
            [os.environ.get("GOOGLE_HUMAN_CHROME_BIN", CHROME_BIN_DEFAULT),
             "--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage",
             "--user-data-dir=" + self.profile_dir,
             "--renderer-process-limit=1",
             "--js-flags=--max-old-space-size=%d" % CHROME_JS_HEAP_MB,
             "--no-first-run", "--disable-default-apps",
             "--window-size=" + CHROME_WINDOW_SIZE,
             "about:blank"],
            env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            start_new_session=True).pid
        deadline = time.monotonic() + CHROME_WINDOW_WAIT_SEC
        win = ""
        while time.monotonic() < deadline:
            r = self.xdo(["search", "--onlyvisible", "--class", "google-chrome"])
            if r.returncode == 0 and r.stdout.strip():
                win = r.stdout.strip().splitlines()[0]
                break
            time.sleep(CHROME_WINDOW_POLL_SEC)
        if not win:
            raise RuntimeError("chrome window never appeared on %s" % self.display)
        log_step(self.steps, "chrome_start", t0)
        self.win = win

    def focus(self):
        self.xdo(["windowactivate", "--sync", self.win])
        time.sleep(KEY_SETTLE_SEC)

    def xdo(self, args, timeout=10):
        return subprocess.run([XDOTOOL_BIN] + args, env=self.env(),
                              capture_output=True, text=True, timeout=timeout)

    def clipboard(self, timeout=5):
        for target in ("UTF8_STRING", "STRING"):
            try:
                r = subprocess.run(
                    [XCLIP_BIN, "-o", "-selection", "clipboard", "-target", target],
                    env=self.env(), capture_output=True, timeout=timeout)
            except (OSError, subprocess.TimeoutExpired):
                continue
            if r.returncode == 0:
                return r.stdout.decode("utf-8", errors="replace")
        return ""

    def set_clipboard(self, value):
        subprocess.run([XCLIP_BIN, "-i", "-selection", "clipboard"],
                       input=value.encode(), env=self.env(), timeout=5)

    def addr_bar_url(self):
        self.xdo(["key", "--clearmodifiers", "ctrl+l"])
        time.sleep(ADDR_BAR_SETTLE_SEC)
        self.xdo(["key", "--clearmodifiers", "ctrl+c"])
        time.sleep(KEY_SETTLE_SEC)
        url = self.clipboard().strip().splitlines()[0] if self.clipboard().strip() else ""
        self.xdo(["key", "Escape"])
        return url.strip()

    def select_all_copy(self):
        # focus the page content first (a click inside the viewport), then
        # ctrl+a / ctrl+c copies the rendered TEXT (the DOM-free read).
        self.xdo(["mousemove", "600", "500", "click", "1"])
        time.sleep(KEY_SETTLE_SEC)
        self.xdo(["key", "--clearmodifiers", "ctrl+a"])
        time.sleep(KEY_SETTLE_SEC)
        self.xdo(["key", "--clearmodifiers", "ctrl+c"])
        time.sleep(KEY_SETTLE_SEC)

    def screenshot_root(self, path):
        r = subprocess.run([SCREENSHOT_BIN, "-display", self.display, "-window",
                            "root", path], env=self.env(), capture_output=True,
                           timeout=20)
        return r.returncode == 0

    def stop(self):
        for pid in (self.chrome_pid, self.xvfb_pid):
            if not pid:
                continue
            for sig in (signal.SIGTERM, signal.SIGKILL):
                try:
                    os.killpg(pid, sig)
                except (ProcessLookupError, PermissionError, OSError):
                    try:
                        os.kill(pid, sig)
                    except (ProcessLookupError, PermissionError, OSError):
                        pass
                time.sleep(0.25)
        shutil.rmtree(self.profile_dir, ignore_errors=True)
        for p in ("/tmp/.X%d-lock" % self.display_n,
                  "/tmp/.X11-unix/X%d" % self.display_n):
            try:
                os.unlink(p)
            except OSError:
                pass


def _is_real_url(u):
    """True only for an address-bar reading that is an actual web URL.

    A truncated Google cite ("https://www.sohu.com/...") or a stray page-text
    reading is never a URL — a real address-bar reading is http(s) with no
    ellipsis truncation.
    """
    low = (u or "").strip().lower()
    if not (low.startswith("http://") or low.startswith("https://")):
        return False
    return not (low.endswith("...") or low.endswith("…") or "…" in low or "/..." in low)


def _search_url(query, ai_overview=True):
    """The search URL. ai_overview=True omits udm=14 so the AI Overview is served;
    False requests the historical udm=14 pure-web page. The WHOLE query is
    percent-encoded (xdotool 3.20160805 cannot type non-ASCII reliably and a
    raw UTF-8 / special-character query can land on Google's blank homepage or
    a doodle instead of a results page)."""
    from urllib.parse import quote
    q = quote(query, safe="")
    base = "https://www.google.com/search?q=%s%s&hl=en&num=10"
    udm = "" if ai_overview else "&udm=" + UDM_WEB_ONLY
    return base % (q, udm)


DOODLE_URL_MARKERS = ("ddlx=na", "oi=ddle", "google.com/?")
# Any Google page that is NOT a results page means the typed query never became
# a search: the Chrome landing page (google.com/chrome/, measured 2026-12-27 on
# searchbox), the classic home (google.com/webhp, google.com/), regional homes
# (google.co.jp/) and consent pages. The old predicate checked only the doodle
# markers, so google.com/chrome/ read False and wait_for_results broke out of
# its retry with the landing page still on screen.
GOOGLE_HOST_SUFFIX = "google.com"
GOOGLE_HOST_INFIX = ".google."
GOOGLE_SEARCH_PATH = "/search"


def _google_host_path(url):
    """(host, path) of an http(s) URL — ("", "") for anything that is not one."""
    low = (url or "").strip().lower()
    if not (low.startswith("http://") or low.startswith("https://")):
        return "", ""
    rest = low.split("://", 1)[1]
    host, _, path = rest.partition("/")
    host = host.split(":", 1)[0]
    return host, "/" + path


def _is_google_host(host):
    return (host == GOOGLE_HOST_SUFFIX
            or host.endswith("." + GOOGLE_HOST_SUFFIX)
            or host.startswith("google.")
            or GOOGLE_HOST_INFIX in host)


def _doodle_or_home_url(url):
    """True when `url` is NOT Google's results page: a doodle, the homepage, a
    Chrome landing page or any other non-google.com/search host path — the
    address-bar reading that means the typed query never became a search."""
    u = (url or "").strip().lower()
    if not u or "google.com/search" in u:
        return False
    if any(m in u for m in DOODLE_URL_MARKERS):
        return True
    host, path = _google_host_path(u)
    if not host or not _is_google_host(host):
        return False
    return not path.startswith(GOOGLE_SEARCH_PATH)


def _guarded_url(url):
    """The payload's reported page URL, only when it is a real http(s) URL.

    The address-bar read can come back as page text ("Skip to main
    contentAccessibility help") when ctrl+l/ctrl+c misses; that reading is not
    a URL and must never be reported as payload["url"]."""
    return url if _is_real_url(url) else ""


def wait_for_results(sess, steps, budget_deadline, query):
    """Type the search URL into the address bar and read the rendered text."""
    t0 = time.monotonic()
    sess.focus()
    for _attempt in range(2):  # retry once if the address bar ate the typing
        sess.xdo(["key", "--clearmodifiers", "ctrl+l"])
        time.sleep(KEY_SETTLE_SEC)
        sess.xdo(["type", "--delay", str(TYPE_DELAY_MS), _search_url(query, ai_overview_on())])
        sess.xdo(["key", "Return"])
        time.sleep(KEY_SETTLE_SEC)
        if not _doodle_or_home_url(sess.addr_bar_url()):
            break
        sess.focus()
    log_step(steps, "address_bar_search", t0)

    text = ""
    url = ""
    wait = wait_sec()
    for _ in range(SEARCH_LOAD_ROUNDS):
        time.sleep(SEARCH_LOAD_POLL_SEC)
        sess.select_all_copy()
        text = sess.clipboard()
        if text and ("unusual traffic" in text.lower() or len(text) > PAGE_TEXT_MIN_BYTES):
            break
        if time.monotonic() > budget_deadline:
            break
    t0 = time.monotonic()
    url = sess.addr_bar_url()
    log_step(steps, "page_text_read", t0)
    return url, text



def _find_highlight_bbox(sess, needle, shot_path):
    """Ctrl+F `needle` via the CLIPBOARD and return the highlight bbox.

    xdotool `type` cannot enter non-ASCII (Chinese titles come out empty — the
    find box stays unset and no highlight is painted, measured 2026-12-27 on
    searchbox: 0/3 resolved on an AI Overview page), so the needle is put on
    the clipboard and pasted with ctrl+v after selecting the find box's old text.
    """
    sess.xdo(["key", "--clearmodifiers", "ctrl+Home"])
    time.sleep(KEY_SETTLE_SEC)
    sess.xdo(["key", "--clearmodifiers", "ctrl+f"])
    time.sleep(KEY_SETTLE_SEC)
    sess.xdo(["key", "--clearmodifiers", "ctrl+a"])
    sess.set_clipboard(needle)
    time.sleep(KEY_SETTLE_SEC)
    sess.xdo(["key", "--clearmodifiers", "ctrl+v"])
    time.sleep(0.4)
    if not sess.screenshot_root(shot_path):
        return None, "screenshot failed"
    return _hit_bbox(shot_path), ""


def _resolve_url_by_click(sess, title, shot_path):
    """Ctrl+F the title, click its orange highlight, read the address bar.

    Returns (url, walled, reason) — reason explains an unresolved click.
    """
    needle = title[:FIND_NEEDLE_CHARS]
    # ctrl+f searches from the current scroll position: bringing the page back
    # to the TOP keeps the match on screen and its highlight screenshot-able.
    bbox, why = _find_highlight_bbox(sess, needle, shot_path)
    if not bbox and not why and len(needle) > FIND_NEEDLE_FALLBACK_CHARS:
        # a long title may be broken across lines in the page; retry with the
        # title's opening fragment.
        bbox, why = _find_highlight_bbox(sess, needle[:FIND_NEEDLE_FALLBACK_CHARS], shot_path)
    sess.xdo(["key", "Escape"])
    time.sleep(KEY_SETTLE_SEC)
    if why:
        return "", False, why
    if not bbox:
        return "", False, CLICK_NOTE_NO_HIGHLIGHT
    x, y = bbox
    sess.xdo(["mousemove", str(x), str(y)])
    time.sleep(KEY_SETTLE_SEC)
    sess.xdo(["click", "1"])
    click_wait = max(0.4, wait_sec() * CLICK_WAIT_RATIO)
    time.sleep(click_wait)
    url = sess.addr_bar_url()
    # poll a little longer if the navigation is still landing: the click on
    # the find highlight can take a moment on a freshly-loaded page.
    deadline = time.monotonic() + click_wait
    while time.monotonic() < deadline and (not url or "google.com/search" in url):
        time.sleep(0.3)
        url = sess.addr_bar_url()
    walled = "/sorry" in url.lower()
    sess.xdo(["key", "--clearmodifiers", "alt+Left"])
    time.sleep(max(0.3, wait_sec() * BACK_WAIT_RATIO))
    return url, walled, ""


def search(query, count, budget_sec, keep_shot_dir=""):
    """Run the human-paced search. Returns the unified payload dict."""
    start = time.monotonic()
    deadline = start + max(MIN_BUDGET_SEC, budget_sec)
    payload = {
        "status": STATUS_UNAVAILABLE, "method": "google", "query": query,
        "elapsed_ms": 0, "results": [], "count": 0, "message": "", "steps": [],
        "ai_overview": {"status": AI_OVERVIEW_STATUS_ABSENT, "text": "", "cited_sources": []},
    }
    steps = payload["steps"]
    t0 = time.monotonic()
    for tool in (XDOTOOL_BIN, XCLIP_BIN, SCREENSHOT_BIN, "Xvfb"):
        if not shutil.which(tool):
            payload["message"] = "human path tooling missing: %s" % tool
            payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
            return payload
    log_step(steps, "tool_check", t0)

    disp = pick_free_display()
    if not disp:
        payload["message"] = "no free private Xvfb display in %d..%d" % (
            DISPLAY_SCAN_START, DISPLAY_SCAN_END)
        payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
        return payload
    if disp == 0:
        payload["message"] = "refusing to use :0 (the operator's display)"
        payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
        return payload
    payload["display"] = ":%d" % disp

    profile = tempfile.mkdtemp(prefix="gopi-human-prof-")
    sess = Session(disp, profile)
    try:
        sess.start()
        url, text = wait_for_results(sess, steps, deadline, query)
        wall = page_is_wall(url, text)
        if wall:
            payload["status"] = STATUS_BLOCKED
            payload["message"] = wall
            payload["url"] = _guarded_url(url)
            payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
            return payload
        payload["ai_overview"] = parse_ai_overview(text)
        results = parse_results_from_text(text, count)
        if not results:
            payload["status"] = STATUS_EMPTY
            payload["message"] = "google page was read and had no results"
            payload["url"] = _guarded_url(url)
            payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
            return payload

        t0 = time.monotonic()
        if keep_shot_dir:
            os.makedirs(keep_shot_dir, exist_ok=True)
        shot = os.path.join(keep_shot_dir or profile, "result-%d.png" % os.getpid())
        resolved = 0
        for idx, r in enumerate(results):
            if time.monotonic() > deadline:
                # honest: the click for this row was never attempted
                r["url"] = ""
                r["click_note"] = CLICK_NOTE_BUDGET
                continue
            try:
                real_url, walled, why = _resolve_url_by_click(sess, r["title"], shot)
            except (OSError, subprocess.TimeoutExpired) as e:
                real_url, walled, why = "", False, repr(e)
            r.pop("click_note", None)
            if why:
                r["click_note"] = why
            if walled:
                payload["status"] = STATUS_BLOCKED
                payload["message"] = "google served the /sorry challenge page on a result click"
                payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
                return payload
            if real_url and not real_url.startswith("view-source:") and _is_real_url(real_url):
                r["url"] = real_url
                resolved += 1
            else:
                # a click that landed nowhere leaves url EMPTY with a click_note;
                # the truncated cite stays in `cite` only and is never a url.
                r["url"] = ""
                if not r.get("click_note"):
                    r["click_note"] = CLICK_NOTE_UNRESOLVED
            if keep_shot_dir:
                payload["screenshot"] = shot
        log_step(steps, "click_resolve_urls", t0)
        payload["status"] = STATUS_OK
        payload["results"] = results[:count]
        payload["count"] = len(payload["results"])
        payload["url"] = _guarded_url(url)
        payload["urls_resolved_by_click"] = resolved
        payload["message"] = ("source: google (human-click headed chrome on %s; "
                              "%d/%d real urls read from the address bar)"
                              % (sess.display, resolved, len(results)))
    except Exception as e:  # noqa: BLE001 — never crash; always a named status
        payload["status"] = STATUS_UNAVAILABLE
        payload["message"] = "human search failed: %r" % (e,)
    finally:
        t0 = time.monotonic()
        sess.stop()
        log_step(steps, "cleanup", t0)
        payload["elapsed_ms"] = int((time.monotonic() - start) * 1000)
    return payload


def _script_md5(path):
    with open(path, "rb") as f:
        return hashlib.md5(f.read()).hexdigest()


def local_script_path():
    return os.path.abspath(__file__)


def remote_scripts_dir():
    """The jump-host directory holding google_human_search.py: env knob
    WEBSEARCH_REMOTE_SCRIPTS_DIR, else ~/.gopi/plugins/websearch/scripts."""
    raw = os.environ.get(REMOTE_SCRIPTS_DIR_ENV, "").strip()
    return raw or REMOTE_SCRIPTS_DIR_DEFAULT


def _mark_script_source(payload, source, path, md5_hex, note=""):
    payload["script_source"] = source
    payload["script_path"] = path
    payload["script_md5"] = md5_hex
    if note:
        payload["fallback_note"] = note
    return payload


def _remote_main(query, count, budget_sec, keep_shot_dir, timeout):
    """Run the JUMP HOST's OWN google_human_search.py via one ssh call.

    The remote script is executed in place (so one edit on the jump host
    changes every laptop). A missing remote script (exit REMOTE_SCRIPT_MISSING_RC)
    falls back to the historical base64 shipping of this host's copy, reported
    honestly via script_source.
    """
    host = local_route.ssh_host_name()
    rdir = remote_scripts_dir()
    payload = _remote_exec_installed(
        host, rdir, query, count, budget_sec, keep_shot_dir, timeout)
    if payload is not None:
        return payload
    legacy = _remote_main_base64_fallback(
        query, count, budget_sec, keep_shot_dir, timeout)
    local_md5 = _script_md5(local_script_path())
    _mark_script_source(
        legacy, SCRIPT_SOURCE_FALLBACK, local_script_path(), local_md5,
        note="remote script missing on %s at %s/%s; shipped local copy by base64 "
             "(local md5 %s)" % (host, rdir, REMOTE_SCRIPT_NAME, local_md5))
    return legacy


def _remote_exec_installed(host, rdir, query, count, budget_sec, keep_shot_dir,
                           timeout):
    """ssh to host and run <rdir>/google_human_search.py directly.

    Returns the payload dict, or None when the remote script is missing (the
    caller then falls back to the base64 legacy route).
    """
    import base64
    q_b64 = base64.b64encode(query.encode("utf-8")).decode()
    ai_overview_val = os.environ.get(AI_OVERVIEW_ENV, "")
    keep_val = keep_shot_dir or ""
    env_prefix = ""
    if ai_overview_val:
        env_prefix = "GOPI_GOOGLE_HUMAN_AI_OVERVIEW=%s " % _shell_quote(ai_overview_val)
    remote = (
        "D=%s; "
        "case \"$D\" in '~') D=\"$HOME\";; '~/'*) D=\"$HOME/${D:2}\";; esac; "
        "S=\"$D/%s\"; "
        "[ -f \"$S\" ] || exit %d; "
        "M=$(md5sum \"$S\" | cut -d' ' -f1); "
        "printf 'GOPI_SCRIPT_PATH=%%s\\n' \"$S\"; "
        "printf 'GOPI_SCRIPT_MD5=%%s\\n' \"$M\"; "
        "Q=$(printf '%%s' %s | base64 -d); "
        "%spython3 \"$S\" --local --count %d --budget-sec %s --keep-shot %s \"$Q\""
        % (_shell_quote(rdir), REMOTE_SCRIPT_NAME, REMOTE_SCRIPT_MISSING_RC,
           _shell_quote(q_b64), env_prefix, count, budget_sec,
           _shell_quote(keep_val))
    )
    cmd = ["ssh", "-o", "ConnectTimeout=8", "-o", "BatchMode=yes", "-T",
           host, remote]
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True,
                              timeout=timeout)
    except subprocess.TimeoutExpired:
        return _mark_script_source(
            {"status": STATUS_TIMEOUT, "method": "google",
             "message": "human leg ssh timed out after %ss" % timeout},
            SCRIPT_SOURCE_REMOTE, "%s/%s" % (rdir, REMOTE_SCRIPT_NAME), "")
    except OSError as e:
        return _mark_script_source(
            {"status": STATUS_UNAVAILABLE, "method": "google",
             "message": "human leg ssh failed to start: %r" % (e,)},
            SCRIPT_SOURCE_REMOTE, "%s/%s" % (rdir, REMOTE_SCRIPT_NAME), "")
    if proc.returncode == REMOTE_SCRIPT_MISSING_RC:
        return None
    lines = [ln for ln in (proc.stdout or "").splitlines() if ln.strip()]
    script_path = ""
    script_md5 = ""
    json_line = ""
    for ln in lines:
        if ln.startswith("GOPI_SCRIPT_PATH="):
            script_path = ln.split("=", 1)[1]
            continue
        if ln.startswith("GOPI_SCRIPT_MD5="):
            script_md5 = ln.split("=", 1)[1]
            continue
        json_line = ln
    try:
        payload = json.loads(json_line)
    except (ValueError, IndexError):
        payload = {"status": STATUS_UNAVAILABLE, "method": "google",
                   "message": "human leg remote rc=%d: %s" % (
                       proc.returncode,
                       (proc.stderr or proc.stdout or "no output")[:300])}
    return _mark_script_source(
        payload, SCRIPT_SOURCE_REMOTE,
        script_path or "%s/%s" % (rdir, REMOTE_SCRIPT_NAME), script_md5)


def _remote_main_base64_fallback(query, count, budget_sec, keep_shot_dir, timeout):
    """Run this script + local_route.py on the jump host via one ssh call.

    Both modules are shipped as base64 env values (they carry no quoting
    hazards) and materialised into a private temp dir on the far side, so the
    remote run is self-contained: a piped `python3 -` alone could not import
    the sibling `local_route.py`.
    """
    import base64

    def b64_file(path):
        with open(path, "rb") as f:
            return base64.b64encode(f.read()).decode()

    here = os.path.dirname(os.path.abspath(__file__))
    lr_b64 = b64_file(os.path.join(here, "local_route.py"))
    gh_b64 = b64_file(os.path.abspath(__file__))
    q_b64 = base64.b64encode(query.encode("utf-8")).decode()
    boot = (
        "import base64, json, os, sys, tempfile\n"
        "d = tempfile.mkdtemp(prefix='gopi-gh-')\n"
        "for name, key in (('local_route.py', 'GH_LR_B64'), "
        "('google_human_search.py', 'GH_GH_B64')):\n"
        "    open(os.path.join(d, name), 'wb').write(base64.b64decode(os.environ[key]))\n"
        "os.chdir(d)\n"
        "sys.path.insert(0, d)\n"
        "import google_human_search as gh\n"
        # the AI Overview knob is read by the REMOTE copy from its own env;
        # on this ssh route the local env is not and cannot be inherited.
        "if os.environ.get('GH_AI_OVERVIEW'):\n"
        "    os.environ[gh.AI_OVERVIEW_ENV] = os.environ['GH_AI_OVERVIEW']\n"
        "q = base64.b64decode(os.environ['GH_QUERY_B64']).decode('utf-8')\n"
        "p = gh.search(q, int(os.environ['GH_COUNT']), float(os.environ['GH_BUDGET']), "
        "os.environ.get('GH_KEEP', ''))\n"
        "print(json.dumps(p, ensure_ascii=False))\n"
    )
    boot_b64 = base64.b64encode(boot.encode("utf-8")).decode()
    ai_overview_val = os.environ.get(AI_OVERVIEW_ENV, "")
    remote = (
        "echo %s | base64 -d | "
        "GH_LR_B64=%s GH_GH_B64=%s GH_QUERY_B64=%s GH_COUNT=%d GH_BUDGET=%s GH_KEEP=%s GH_AI_OVERVIEW=%s python3 -"
        % (boot_b64, lr_b64, gh_b64, q_b64, count, budget_sec,
           _shell_quote(keep_shot_dir or "") if keep_shot_dir else "", _shell_quote(ai_overview_val) if ai_overview_val else "")
    )
    cmd = ["ssh", "-o", "ConnectTimeout=8", "-o", "BatchMode=yes", "-T",
           local_route.ssh_host_name(), remote]
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True,
                              timeout=timeout)
    except subprocess.TimeoutExpired:
        return {"status": STATUS_TIMEOUT, "method": "google",
                "message": "human leg ssh timed out after %ss" % timeout}
    except OSError as e:
        return {"status": STATUS_UNAVAILABLE, "method": "google",
                "message": "human leg ssh failed to start: %r" % (e,)}
    out = (proc.stdout or "").strip()
    try:
        return json.loads(out.splitlines()[-1])
    except (ValueError, IndexError):
        return {"status": STATUS_UNAVAILABLE, "method": "google",
                "message": "human leg remote rc=%d: %s" % (
                    proc.returncode, (proc.stderr or out or "no output")[:300])}


def _shell_quote(s):
    return "'" + s.replace("'", "'\\''") + "'"


def main():
    signal.signal(signal.SIGPIPE, signal.SIG_DFL)
    ap = argparse.ArgumentParser(description="Class-human Google search via headed Chrome + xdotool.")
    ap.add_argument("query", nargs="?", default="", help="search query")
    ap.add_argument("--count", type=int, default=DEFAULT_COUNT)
    ap.add_argument("--budget-sec", type=float, default=DEFAULT_BUDGET_SEC)
    ap.add_argument("--keep-shot", default="", help="directory to keep the result screenshot")
    ap.add_argument("--local", action="store_true", help="force local execution (no ssh)")
    ap.add_argument("--ssh", action="store_true", help="force execution on the jump host via ssh")
    args = ap.parse_args()
    if not args.query.strip() and not sys.stdin.isatty():
        # when piped: first line is the query JSON/string
        line = sys.stdin.readline().strip()
        if line:
            try:
                args.query = json.loads(line)
            except ValueError:
                args.query = line
    query = (args.query or "").strip()
    count = max(1, min(args.count, MAX_COUNT))
    budget = max(MIN_BUDGET_SEC, args.budget_sec)
    if not query:
        print(json.dumps({"status": STATUS_EMPTY, "method": "google",
                          "elapsed_ms": 0, "results": [], "count": 0,
                          "message": "empty query"}, ensure_ascii=False))
        return
    is_local = args.local or (not args.ssh and local_route.decides_local()[0])
    if is_local:
        payload = search(query, count, budget, args.keep_shot or "")
        _mark_script_source(payload, SCRIPT_SOURCE_LOCAL, local_script_path(),
                            _script_md5(local_script_path()), "")
    else:
        payload = _remote_main(query, count, budget, args.keep_shot or "",
                               budget + 20.0)
    json.dump(payload, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
