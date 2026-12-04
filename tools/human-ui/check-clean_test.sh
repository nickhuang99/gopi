#!/usr/bin/env bash
# check-clean_test.sh — the minimal repro test for check E, the publication arm.
#
# THE DEFECT THIS MAKES NON-RECURRING. `check-clean.sh` used to check ONLY the
# mask twins in `docs/archive/demo/human` — a gitignored, regenerable build dir
# the published tree does not carry. So the images a reader actually downloads
# (`docs/hero.png`, `docs/images/*.png`) were covered by no check at all, and a
# text grep cannot cover them: the pixels are colour, not characters. The leak
# that proved it is `docs/hero-source.txt`, a stale sidecar that named the host
# twice and carried a session UUID while claiming a version the shipped image no
# longer showed.
#
# WHAT THIS FILE PINS. Four cases, one per verdict the new arm can return, each
# built in a THROWAWAY git repo so the assertion is about the checker and not
# about whatever the host happens to have on disk:
#
#   1. LEAK        a sidecar carrying `/home/<user>` → non-zero, names that image
#   2. STALE       a sidecar whose `image-sha256:` is not the image's → non-zero
#   3. UNCERTIFIED no sidecar at all → non-zero, names that image
#   4. CERTIFIED   a bound, shape-free pair → exit 0
#                  (+ the non-vacuity check: the SAME checker over an EMPTY
#                   publication surface must FAIL, never read green — a scan that
#                   judged 0 images is a broken scan, and its green is
#                   indistinguishable from a surface nothing covers)
#
# `bash tools/human-ui/check-clean_test.sh` prints 4/4 PASS and exits 0.
#
# Scratch lives OFF the `/` partition (GOPI.md Rule 22) through the shared helper.
set -u

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
# CHECK may be pointed at another copy of the checker. That is what makes the RED
# PROOF a real invocation rather than a story: run this same file against the
# PRE-CHANGE checker (or a deliberately broken copy) and the assertions below go
# red. A test whose only green is against its own author's version proves
# nothing.
CHECK="${CHECK:-$HERE/check-clean.sh}"

[ -f "$CHECK" ] || { echo "FATAL: $CHECK missing" >&2; exit 2; }

# shellcheck source=../../scripts/lib/tmp-ban.sh
. "$ROOT/scripts/lib/tmp-ban.sh" || { echo "tmp-ban: scripts/lib/tmp-ban.sh missing" >&2; exit 2; }
RIG="$(gopi_scratch_mkdir check-clean-images)" || { echo "FATAL: scratch root unavailable" >&2; exit 2; }
trap gopi_scratch_cleanup EXIT INT TERM

pass=0
failed=0
ok()   { printf '  PASS  %s\n' "$*"; pass=$((pass + 1)); }
bad()  { printf '  FAIL  %s\n' "$*"; failed=$((failed + 1)); }

# ── fixture helpers ───────────────────────────────────────────────────────
# A 1x1 PNG, from bytes: no PIL, no encoder, nothing to install. The checker
# never decodes a pixel for this arm — its verdict is sha256 — so the fixture
# only has to be a real file with a PNG name and a stable digest.
ONE_PX_PNG='iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=='

# new_repo NAME — a throwaway git repo with a docs/ dir, committed and clean.
new_repo() {
  local repo="$RIG/$1"
  mkdir -p "$repo/docs"
  git -C "$repo" init -q
  printf '%s' "$ONE_PX_PNG" | base64 -d >"$repo/docs/hero.png"
  printf '%s\n' "$repo"
}

commit_all() {
  local repo="$1" msg="$2"
  git -C "$repo" add -A >/dev/null 2>&1
  git -C "$repo" -c user.email=rig@invalid -c user.name=rig commit -qm "$msg" >/dev/null 2>&1
}

digest() { sha256sum "$1" | cut -d' ' -f1; }

# run_checker REPO [extra args...] — invoke the checker against REPO's docs/,
# printing its output on stdout and returning ITS exit status.
run_checker() {
  local repo="$1"; shift
  ( cd "$repo" && bash "$CHECK" --images docs "$@" 2>&1 )
}

# ── 1. LEAK: a sidecar carrying a home path must fail, and name the image ──
R1="$(new_repo leak)"
D1="$(digest "$R1/docs/hero.png")"
{
  printf 'image-sha256: %s\n' "$D1"
  printf 'the build ran from /home/nick/src/gopi and printed this\n'
} >"$R1/docs/hero-source.txt"
commit_all "$R1" "leaky sidecar"
out="$(run_checker "$R1")"; rc=$?
if [ "$rc" -ne 0 ] && printf '%s' "$out" | grep -q 'LEAK' \
   && printf '%s' "$out" | grep -q 'docs/hero.png'; then
  ok "1 LEAK: non-zero exit and the offending image is named"
else
  bad "1 LEAK: expected non-zero + 'LEAK' + 'docs/hero.png' (rc=$rc)"; printf '%s\n' "$out" | sed 's/^/        /'
fi

# The machine's own name is the OTHER carrier, and it is a flag rather than an
# auto-detection because the verdict must not change with who runs the check.
out="$(run_checker "$R1" --hostname rigbox)"; rc=$?
if [ "$rc" -ne 0 ] && printf '%s' "$out" | grep -q 'docs/hero.png'; then
  ok "1b HOSTNAME: a --hostname shape is honoured and the image is named"
else
  bad "1b HOSTNAME: expected non-zero naming docs/hero.png (rc=$rc)"; printf '%s\n' "$out" | sed 's/^/        /'
fi

# ── 2. STALE: a digest that is not the image's must fail, naming the image ──
R2="$(new_repo stale)"
{
  printf 'image-sha256: 0000000000000000000000000000000000000000000000000000000000000000\n'
  printf 'a sidecar describing a version this image no longer shows\n'
} >"$R2/docs/hero-source.txt"
commit_all "$R2" "stale sidecar"
out="$(run_checker "$R2")"; rc=$?
if [ "$rc" -ne 0 ] && printf '%s' "$out" | grep -q 'STALE' \
   && printf '%s' "$out" | grep -q 'docs/hero.png'; then
  ok "2 STALE: a digest that is not the image's fails and names it"
else
  bad "2 STALE: expected non-zero + 'STALE' + 'docs/hero.png' (rc=$rc)"; printf '%s\n' "$out" | sed 's/^/        /'
fi

# ── 3. UNCERTIFIED: no sidecar at all must fail, naming the image ──────────
R3="$(new_repo nocert)"
commit_all "$R3" "image with no sidecar"
out="$(run_checker "$R3")"; rc=$?
if [ "$rc" -ne 0 ] && printf '%s' "$out" | grep -q 'UNCERTIFIED' \
   && printf '%s' "$out" | grep -q 'docs/hero.png'; then
  ok "3 UNCERTIFIED: a published image with no sidecar fails and is named"
else
  bad "3 UNCERTIFIED: expected non-zero + 'UNCERTIFIED' + 'docs/hero.png' (rc=$rc)"; printf '%s\n' "$out" | sed 's/^/        /'
fi

# ── 4. CERTIFIED: a bound, shape-free pair is the one green ────────────────
R4="$(new_repo certified)"
D4="$(digest "$R4/docs/hero.png")"
{
  printf 'image-sha256: %s\n' "$D4"
  printf 'gopi chat — the first screen a reader meets\n'
} >"$R4/docs/hero-source.txt"
commit_all "$R4" "certified pair"
out="$(run_checker "$R4")"; rc=$?
if [ "$rc" -eq 0 ] && printf '%s' "$out" | grep -q 'OK .*docs/hero.png'; then
  ok "4 CERTIFIED: a bound shape-free pair exits 0"
else
  bad "4 CERTIFIED: expected exit 0 with the image certified (rc=$rc)"; printf '%s\n' "$out" | sed 's/^/        /'
fi

# NON-VACUITY, inside the same case: the surface the certified repo covers is
# one image. Point the same checker at an empty publication root and it must go
# RED — "I judged zero images" is the exact way a scan like this reads green
# without covering anything, and this assertion is what forbids it.
mkdir -p "$R4/empty"
out="$(run_checker "$R4" --images empty)"; rc=$?
if [ "$rc" -ne 0 ] && printf '%s' "$out" | grep -q 'judged NOTHING'; then
  ok "4b NON-VACUITY: an empty publication surface fails instead of reading green"
else
  bad "4b NON-VACUITY: expected non-zero + 'judged NOTHING' (rc=$rc)"; printf '%s\n' "$out" | sed 's/^/        /'
fi

printf '\ncheck-clean_test: %d/%d PASS\n' "$pass" "$((pass + failed))"
[ "$failed" -eq 0 ] || exit 1
exit 0
