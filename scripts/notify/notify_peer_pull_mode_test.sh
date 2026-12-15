#!/usr/bin/env bash
# notify_peer_pull_mode_test.sh — the SHELL half of task 01a2485a: the peer pull
# is a SCHEDULED leg, not an unconditional one.
#
# WHY A SHELL TEST. The two behaviours under test live entirely in the sink's
# control flow — whether it READS stdin at all, and whether it starts an ssh leg
# — and no Go test can observe either without re-implementing the script (the
# same drift notify_slot_contract_test.sh's header describes). So the shipped
# script is RUN here, with no `gopi` on PATH doing any real work, and every
# assertion is on the script's own stderr / the anchor file / the child's exit
# status.
#
# THE FIVE CASES:
#
#   1. --pull-peer with NO stdin  → exits 0, does not block, reports "no sync
#      peer declared", and writes NOTHING to the anchor (this machine produced
#      no event). The blocked-stdin half is the point: `payload="$(cat)"` on a
#      terminal would hang a manual pull forever, and the case feeds nothing at
#      all (</dev/null is a closed pipe, but case 2 uses a pipe that WOULD
#      deliver an event if the payload were read).
#   2. --pull-peer WITH an event on stdin → the event is NOT delivered and NOT
#      anchored: a manual pull is not a delivery run, so a producer that
#      happened to be attached must not be able to smuggle an event in.
#   3. GOPI_NOTIFY_PEER_PULL=0 on an ordinary run → the local event IS
#      delivered and anchored (the quieting must never cost the local
#      delivery), and the skip is REPORTED with the knob's name — the Rule-15
#      half: "off" and "nothing arrived" must not look identical.
#   4. the same run with the knob UNSET → the automatic pull runs (it reports
#      the missing sync_peers, which is how this rig observes "it tried").
#   5. an unknown argument → exit 2 with the usage shape, never a silent
#      fall-through into the automatic path (a typo in a manual pull must not
#      become a broadcast).
#
# Scratch lives OFF the `/` partition (GOPI.md Rule 22) through the shared
# helper — no /tmp, no hardcoded path.
set -u

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
SINK="$ROOT/scripts/notify/notify.sh"
# shellcheck source=../lib/tmp-ban.sh
. "$ROOT/scripts/lib/tmp-ban.sh" || { echo "tmp-ban: scripts/lib/tmp-ban.sh missing" >&2; exit 2; }
RIG="$(gopi_scratch_mkdir notify-peer-pull-mode)" || { echo "FATAL: scratch root unavailable" >&2; exit 2; }
RIG_HOME="$RIG/rig-home"
mkdir -p "$RIG_HOME"

PAYLOAD='{"event":"completed","task_id":"01a2485a","status":"completed","summary":"peer-pull mode case"}'

FAILS=0
pass() { printf '  ok   %s\n' "$1"; }
fail() { printf '  FAIL %s\n' "$1" >&2; FAILS=$((FAILS + 1)); }

# A rig home with a REAL profile (no .git, so the profile guard lets it through)
# and NO settings file: `peer_list` then reports "no readable settings file",
# which is the observable that says "the pull leg was entered".
#
# GOPI_SETTINGS IS PINNED PER CASE, and that is load-bearing rather than tidy
# (measured 2026-11-07 on this rig): a gopi-spawned shell INHERITS
# GOPI_SETTINGS=<operator profile>/settings.json, so a case that pinned only
# GOPI_HOME read the OPERATOR's real settings — peer_list found `peer1`, and the
# "no network" claim in this header became false: two cases opened real ssh legs
# to peer1 and one of them advanced the operator's cursor file. A test that
# reaches a peer is not measuring the script's control flow, it is measuring the
# network, so every case below names its own settings path and the harness's
# inherited one never reaches the script.
rig_home() {
	local name="$1"
	local home="$RIG/$name-home"
	mkdir -p "$home/.gopi/notify" "$home/.gopi/sessions"
	printf '%s' "$home"
}

assert_has() {
	if grep -qF -- "$2" "$1"; then pass "$3"; else fail "$3 — no line containing: $2"; fi
}
assert_lacks() {
	if grep -qF -- "$2" "$1"; then fail "$3 — it DID say: $2"; else pass "$3"; fi
}

printf '%s\n' "notify.sh peer-pull mode (rig: $RIG)"

# ---- 1. manual pull, nothing on stdin --------------------------------------
H1="$(rig_home manual-empty)"
ERR1="$RIG/c1.err"
GOPI_HOME="$H1" GOPI_SETTINGS="$H1/.gopi/settings.json" HOME="$RIG_HOME" \
	timeout 20 bash "$SINK" --pull-peer </dev/null >/dev/null 2>"$ERR1"
RC1=$?
if [ "$RC1" -ne 0 ]; then
	fail "case 1: manual pull exited $RC1 (want 0 — nothing to pull is not a failure)"
else
	pass "case 1: manual pull exits 0 with nothing on stdin"
fi
assert_has "$ERR1" "peer pull skipped" "case 1: the pull leg is entered and reports why it read nobody"
ANCHOR1="$H1/.gopi/notify/task-events.jsonl"
if [ -s "$ANCHOR1" ]; then
	fail "case 1: the manual pull appended to the anchor ($(wc -c <"$ANCHOR1") bytes) — it produced no event"
else
	pass "case 1: the manual pull writes NO anchor row"
fi

# ---- 2. manual pull with an event attached on stdin -----------------------
H2="$(rig_home manual-with-payload)"
ERR2="$RIG/c2.err"
printf '%s' "$PAYLOAD" | GOPI_HOME="$H2" GOPI_SETTINGS="$H2/.gopi/settings.json" HOME="$RIG_HOME" \
	timeout 20 bash "$SINK" --pull-peer >/dev/null 2>"$ERR2"
RC2=$?
if [ "$RC2" -ne 0 ]; then
	fail "case 2: manual pull exited $RC2"
else
	pass "case 2: manual pull exits 0 even with bytes on stdin"
fi
ANCHOR2="$H2/.gopi/notify/task-events.jsonl"
if [ -s "$ANCHOR2" ]; then
	fail "case 2: the manual pull anchored the attached payload — a pull is not a delivery run"
else
	pass "case 2: an attached payload is NOT anchored by a manual pull"
fi
assert_lacks "$ERR2" "delivered=1" "case 2: an attached payload is NOT delivered by a manual pull"

# ---- 3. automatic run with the pull switched OFF --------------------------
H3="$(rig_home auto-off)"
ERR3="$RIG/c3.err"
printf '%s' "$PAYLOAD" | GOPI_HOME="$H3" GOPI_SETTINGS="$H3/.gopi/settings.json" HOME="$RIG_HOME" GOPI_NOTIFY_PEER_PULL=0 \
	timeout 20 bash "$SINK" >/dev/null 2>"$ERR3"
RC3=$?
if [ "$RC3" -ne 0 ]; then
	fail "case 3: sink exited $RC3 with the pull off"
else
	pass "case 3: the pull being off does not fail the run"
fi
assert_has "$ERR3" "peer pull OFF for this run" "case 3: the skip is REPORTED, not silent"
assert_has "$ERR3" "GOPI_NOTIFY_PEER_PULL" "case 3: the report names the knob to change"
assert_lacks "$ERR3" "no readable settings file" "case 3: the pull leg was NOT entered"
ANCHOR3="$H3/.gopi/notify/task-events.jsonl"
if grep -qF "$PAYLOAD" "$ANCHOR3" 2>/dev/null; then
	pass "case 3: the LOCAL event is still anchored with the pull off"
else
	fail "case 3: the local event was NOT anchored — quieting the peer leg must not cost the local one"
fi

# ---- 4. the control arm: knob unset, the pull runs -------------------------
H4="$(rig_home auto-on)"
ERR4="$RIG/c4.err"
printf '%s' "$PAYLOAD" | GOPI_HOME="$H4" GOPI_SETTINGS="$H4/.gopi/settings.json" HOME="$RIG_HOME" \
	timeout 20 bash "$SINK" >/dev/null 2>"$ERR4"
RC4=$?
if [ "$RC4" -ne 0 ]; then
	fail "case 4: control arm exited $RC4"
else
	pass "case 4: control arm exits 0"
fi
assert_has "$ERR4" "no readable settings file" "case 4: with the knob unset the pull leg IS entered (the historic default)"
assert_lacks "$ERR4" "peer pull OFF for this run" "case 4: nothing claims the pull was off"

# ---- 5. an unknown argument is refused, not ignored -----------------------
H5="$(rig_home bad-arg)"
ERR5="$RIG/c5.err"
printf '%s' "$PAYLOAD" | GOPI_HOME="$H5" GOPI_SETTINGS="$H5/.gopi/settings.json" HOME="$RIG_HOME" \
	timeout 20 bash "$SINK" --pull-peers >/dev/null 2>"$ERR5"
RC5=$?
if [ "$RC5" -ne 2 ]; then
	fail "case 5: a typo'd flag exited $RC5 (want 2) — a typo must never fall through to a broadcast"
else
	pass "case 5: a typo'd flag exits 2"
fi
assert_has "$ERR5" "unknown argument" "case 5: the refusal says what it could not parse"
ANCHOR5="$H5/.gopi/notify/task-events.jsonl"
if [ -s "$ANCHOR5" ]; then
	fail "case 5: a refused invocation still anchored the payload"
else
	pass "case 5: a refused invocation anchors nothing"
fi

printf '\n'
if [ "$FAILS" -ne 0 ]; then
	printf 'notify_peer_pull_mode_test: %d assertion(s) FAILED\n' "$FAILS" >&2
	exit 1
fi
printf 'notify_peer_pull_mode_test: all assertions passed\n'
