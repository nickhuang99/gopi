#!/usr/bin/env python3
"""local_route — WHERE the five jump-host legs (web_fetch / bing / github /
google / wiki) send their request: through `ssh $SSH_HOST`, or straight out of
THIS machine.

WHY THIS FILE EXISTS (the defect it ends, measured 2026-12-22 on searchbox)

Every one of the five scripts ran `ssh $SSH_HOST` (default `searchbox`) with the
URL base64-wrapped on the far side. That is right on a host that must go THROUGH
a jump box (the GFW'd workstation), and it is nonsense ON the jump box itself:
there the ssh alias does not even resolve — `ssh: Could not resolve hostname
searchbox: Temporary failure in name resolution`, rc=255 — so EVERY page came
back

    {"status": "unavailable", "message": "ssh to searchbox failed (rc=255)"}

while the machine doing the failing could reach example.com with one `curl`.

THE DECISION, one predicate: local_route.decides_local()

  1. `WEBSEARCH_LOCAL=1`            — an explicit operator declaration (beats
                                      everything below);
  2. `WEBSEARCH_LOCAL=0`            — an explicit refusal of the local route;
  3. `SSH_HOST` empty or `local`    — the operator removed the jump host;
  4. the machine IS the jump host   — the hostname this process resolves for
                                      itself (socket.gethostname / getfqdn) and
                                      the SSH_HOST it is about to ssh to resolve
                                      to the SAME local address set, computed
                                      the way the ssh client itself resolves it
                                      (getaddrinfo). On searchbox: gethostname
                                      = `search-bot` → 127.0.1.1, and a
                                      reachable `searchbox` alias resolving to
                                      the same address is not a jump, it is
                                      sshing to yourself.

Otherwise the historical `ssh $SSH_HOST` default stands, unchanged.

WHAT IT MUST NOT CHANGE

  * the STATUS vocabulary (curl_rc.py / internal/tools/websearch.go's
    WebSearchStatus*): this module only picks a route, it invents no status;
  * the SSRF hard gate in web_fetch.py (_direct_leg_permitted /
    _pick_route): a private/localhost target stays `ssh` on the ssh route, and
    the local-route arm refuses it outright — `_pick_route` keeps its own
    decision, this module only answers "would this host ssh out, or not";
  * the google CDP leg: the CDP gateway is a resident Chrome on the jump host,
    it does not exist here (no listener on 127.0.0.1:${CDP_GATEWAY_PORT}) —
    the CDP leg reports unavailable with that sentence instead of dialling a
    port nobody opened.

The ssh-side argv builders are mirrored here too (ssh_unwrap + the remote
payload parsers stay in each script): the local arm returns the SAME
(status, body, msg) shape the ssh arm returns, so a script's caller cannot tell
which route answered — which is the contract every one of these scripts already
has for `web_fetch.py`'s two legs.
"""
import os
import re
import socket
import subprocess

# ---------------------------------------------------------------------------
# The knobs, by name (Rule 1b/13 in the Python half: one spelling each).
# ---------------------------------------------------------------------------
LOCAL_ENV = "WEBSEARCH_LOCAL"
SSH_HOST_ENV = "SSH_HOST"
SSH_HOST_DEFAULT = "searchbox"
LOCAL_SSH_SPELLINGS = frozenset({"local", "none", "off", ""})
ON_VALUES = frozenset({"1", "true", "yes", "on", "enabled"})
OFF_VALUES = frozenset({"0", "false", "no", "off", "disabled"})

# The address family constant used for the hostname identity comparison — TCP
# stream (what `ssh` itself opens) and the two families getaddrinfo returns on
# a dual-stack host.
_AF_INET = socket.AF_INET
_AF_INET6 = socket.AF_INET6
_SOCK_STREAM = socket.SOCK_STREAM


def ssh_host_name():
    """The jump host THIS invocation names — the SSH_HOST env var, or the
    built-in default when it is unset. Read at CALL time (never at import), so
    a test can flip it with os.environ without re-importing the module — the
    same discipline web_fetch._ssh_fallback_enabled obeys."""
    return os.environ.get(SSH_HOST_ENV, SSH_HOST_DEFAULT).strip()


def _addresses(host):
    """The local address set `host` resolves to, as the ssh client would see
    it (getaddrinfo on TCP/22). Empty set = it did not resolve — which is not
    an error here, just "no evidence this name is us"."""
    try:
        infos = socket.getaddrinfo(host, 22, 0, _SOCK_STREAM)
    except (socket.gaierror, UnicodeError, OSError, ValueError):
        return frozenset()
    out = set()
    for fam, _type, _proto, _canon, sockaddr in infos:
        if fam in (_AF_INET, _AF_INET6) and sockaddr:
            out.add(sockaddr[0])
    return frozenset(out)


def _normalize_host(name):
    """A hostname reduced to its one discriminator: first label, lowercase,
    separators removed — so `search-bot`, `searchbox` and `SearchBot.local`
    are the same host while `search-bot-2` is not."""
    first = (name or "").strip().lower().split(".", 1)[0]
    return re.sub(r"[-_]", "", first)


def _self_names():
    """Every name this machine answers to locally: gethostname and getfqdn.

    socket.gethostname() on the jump host returns `search-bot` (the /etc/hosts
    entry at 127.0.1.1) while the ssh alias the scripts use is `searchbox`.
    They are the same machine; the name comparison below says so, and the
    address comparison is the independent second witness when both resolve."""
    names = []
    for fn in (socket.gethostname, socket.getfqdn):
        try:
            n = fn()
        except OSError:
            n = ""
        if n and n not in names:
            names.append(n)
    return names


def is_the_jump_host():
    """True when SSH_HOST names THIS machine.

    Two witnesses, either is enough:
      (a) NAME — the normalized SSH_HOST equals a normalized self name
          (`searchbox` == `search-bot`; this is the one that fires on the
          jump host, where the alias itself does not even resolve);
      (b) ADDRESS — both resolve, and the SSH_HOST's address set is contained
          in this machine's own hostname address set (a different alias that
          still points at us).
    A name that matches neither is NOT "us": that is the ordinary
    workstation/jump-host case, and the historical ssh route must stand so the
    existing diagnostics (jump-host-down, set SSH_HOST) keep firing unchanged."""
    host = ssh_host_name()
    if host.lower() in LOCAL_SSH_SPELLINGS:
        return True
    want = _normalize_host(host)
    if want and any(_normalize_host(n) == want for n in _self_names()):
        return True
    host_addrs = _addresses(host)
    if not host_addrs:
        return False
    self_addrs = set()
    for n in _self_names():
        self_addrs |= _addresses(n)
    return bool(self_addrs) and host_addrs <= self_addrs


def decides_local():
    """THE ONE predicate: should this script skip ssh and go direct?

    Returns (is_local, reason) where reason is a ONE-LINE sentence naming which
    branch decided — the callers put it in their `message` (Rule 15: a route
    change that leaves no trace is a silent one)."""
    raw = os.environ.get(LOCAL_ENV, "").strip().lower()
    if raw in ON_VALUES:
        return True, "%s=%s (explicit local route)" % (LOCAL_ENV, raw)
    if raw in OFF_VALUES:
        return False, "%s=%s (ssh route forced)" % (LOCAL_ENV, raw)
    host = ssh_host_name()
    if host.lower() in LOCAL_SSH_SPELLINGS:
        return True, "%s is empty/local (no jump host configured)" % SSH_HOST_ENV
    if is_the_jump_host():
        return True, "this host IS the jump host (ssh %s would ssh to itself)" % host
    return False, "ssh %s" % host


def local_fetch_binary(argv, timeout):
    """Run a local curl argv (list) with the same contract the ssh legs give:
    returns (returncode, stdout_bytes, stderr_bytes). A timeout becomes
    (None, b"", b"timeout …") — callers map None onto their timeout status.
    Never raises: a missing curl is an OSError turned into rc=-1 + its text."""
    try:
        proc = subprocess.run(argv, capture_output=True, timeout=timeout)
    except subprocess.TimeoutExpired:
        return None, b"", ("local %s timed out after %ss" % (argv[0], timeout)).encode()
    except OSError as e:
        return -1, b"", ("could not run %s: %r" % (argv[0], e)).encode()
    return proc.returncode, proc.stdout, proc.stderr
