#!/bin/sh
# gopi installer — downloads the prebuilt binary for this machine, verifies its
# checksum, and puts it on your PATH.
#
#   curl -fsSL https://raw.githubusercontent.com/nickhuang99/gopi/master/install.sh | sh
#
# Why this exists: until now the only documented way to get gopi was to clone a
# 270 MB repository and compile it with Go 1.24+. Both of those are avoidable —
# a release asset is 62 MB and already built. This script is the shortest path
# from "I read the README" to "the binary runs".
#
# WHAT IT VERIFIES, AND WHAT IT DOES NOT
#
#   verifies   the sha256 of the downloaded binary against the .sha256 published
#              beside it in the same release. A corrupted or partial download
#              fails here instead of producing a binary that segfaults later.
#   verifies   the binary executes and prints a version, before it is moved into
#              place. A build for the wrong architecture fails here, not after
#              it has replaced a working install.
#   does NOT   verify a signature or a provenance chain. There is no signing key
#              for this project — do not read the checksum as more than an
#              integrity check against transport corruption.
#
# ENVIRONMENT
#
#   GOPI_VERSION   install a specific tag (e.g. v0.5.3). Default: the latest
#                  release the GitHub API reports.
#   GOPI_PREFIX    install directory. Default: $HOME/.local/bin, falling back to
#                  /usr/local/bin when that is not writable and we are root.
#   GOPI_REPO      owner/name to fetch from. Default: nickhuang99/gopi.
#   GOPI_MIRROR    base URL that mimics the release layout — <mirror>/<version>/
#                  <asset>. For a network where github.com is unreachable. The
#                  checksum still decides whether the bytes are right.
#   GOPI_API       base URL for the "latest release" query, when GOPI_MIRROR is
#                  used together with an unset GOPI_VERSION.
#
# The script is POSIX sh on purpose: it runs under dash, ash and busybox sh, so
# `curl | sh` works on a minimal container as well as on a desktop.

set -eu

REPO="${GOPI_REPO:-nickhuang99/gopi}"
# GOPI_MIRROR exists because github.com is not reachable from every network. On
# such a network the default URL fails at the TLS layer and the user has no way
# to substitute a working host without editing this script. It takes a base URL
# that mimics the release layout — <mirror>/<version>/<asset> — so a corporate
# proxy, a CDN, or a local directory served by any static file server works. The
# checksum still decides whether the bytes are right; the mirror is not trusted
# for more than delivering them.
BASE="${GOPI_MIRROR:-https://github.com/${REPO}/releases/download}"
API="${GOPI_API:-https://api.github.com/repos/${REPO}/releases}"
DL="$BASE"

say() { printf '%s\n' "$*" >&2; }
die() { say "gopi install: $*"; exit 1; }

# --- 1. Which artifact applies to this machine -----------------------------
#
# The release publishes exactly the targets that were MEASURED to build
# (.github/workflows/release.yml states the reason). Anything else is not a
# supported target and this script says so rather than guessing — a wrong
# binary that happens to run is worse than a refusal, because the failure it
# produces later looks like a gopi bug.
os=$(uname -s 2>/dev/null || echo unknown)
arch=$(uname -m 2>/dev/null || echo unknown)

case "$os" in
    Linux)  goos=linux ;;
    Darwin)
        # No darwin asset is published. `.github/workflows/release.yml` builds
        # exactly linux/amd64 and linux/arm64 — saying "macOS compiles, CI just
        # has not run it" would be a lie in the other direction: the download
        # would 404, and the reader would be looking for a file that was never
        # built. The source does cross-compile, so the honest answer is the
        # source path, not a chimera asset.
        die "no prebuilt binary for macOS — this project's releases publish linux/amd64 and linux/arm64 only. The source does cross-compile for darwin: build it from source (Go 1.24+, see INSTALL.md §1) and report what you find, because no one has run it there yet." ;;
    *) die "unsupported OS '$os' — releases cover linux only. Windows is not a native target; use WSL, which is Linux." ;;
esac

case "$arch" in
    x86_64|amd64)  goarch=amd64 ;;
    aarch64|arm64) goarch=arm64 ;;
    *) die "unsupported architecture '$arch' — releases cover amd64 and arm64 only." ;;
esac

# --- 2. Which version ------------------------------------------------------
#
# The API answer is parsed with sed/grep rather than jq, because jq is a
# dependency and this script's whole point is to add none.
if [ -n "${GOPI_VERSION:-}" ]; then
    version="$GOPI_VERSION"
else
    say "resolving the latest release of ${REPO} ..."
    latest=$(curl -fsSL "$API/latest" 2>/dev/null \
        | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
        | head -n 1)
    [ -n "$latest" ] || die "could not read the latest release tag from ${API}/latest — set GOPI_VERSION to name one explicitly (e.g. GOPI_VERSION=v0.5.3)"
    version="$latest"
fi

asset="gopi_${version}_${goos}_${goarch}"
say "target ${goos}/${goarch}, version ${version}, asset ${asset}"

# --- 3. Download into a scratch directory ----------------------------------
#
# A temp directory under the user's own tree, not /tmp: the binary is moved out
# of here, and a download that lands on another filesystem would make that move
# a copy. TMPDIR honours a caller who has already decided where scratch goes.
workdir=$(mktemp -d "${TMPDIR:-/tmp}/gopi-install.XXXXXX") || die "cannot create a scratch directory"
# One cleanup owner for everything below, including the failure paths.
trap 'rm -rf "$workdir"' EXIT INT TERM

say "downloading ${asset} ..."
url="$DL/${version}/${asset}"
# -w writes the HTTP status on its own line so the two failure classes stay
# distinguishable afterwards: a 404 means the release has no asset for this
# target (the user named a version that does not ship it), while a non-404 or no
# status at all means the download never completed (network, proxy, TLS).
# Reporting the first when the cause is the second sends the reader to look for
# a missing file that is right there — so the diagnosis is made from the number,
# never from the fact that curl failed.
status=$(curl -fSL --progress-bar -w '%{http_code}' "$url" -o "${workdir}/${asset}" 2>/dev/null) || status="${status:-000}"
case "$status" in
    200) ;;
    404)
        die "version '${version}' publishes no ${goos}/${goarch} asset: ${url} (HTTP 404). Run 'uname -sm' and check the release's asset list, or set GOPI_VERSION to a version that ships this target." ;;
    000|"")
        die "could not reach ${url} — the download did not complete (no HTTP status: network, proxy or TLS failure). Nothing was installed. Re-run when the network is available, or build from source." ;;
    *)
        die "download failed with HTTP ${status}: ${url}. Nothing was installed." ;;
esac
[ -s "${workdir}/${asset}" ] || die "download returned HTTP ${status} but wrote an empty file — nothing was installed"

# --- 4. Verify the checksum ------------------------------------------------
#
# The .sha256 sidecar is published by the same workflow that built the binary,
# in the same job, from the same file. It catches transport corruption. It does
# not establish who built it.
if curl -fsSL "$DL/${version}/${asset}.sha256" -o "${workdir}/${asset}.sha256" 2>/dev/null; then
    say "verifying sha256 ..."
    expected=$(sed -n 's/^\([0-9a-f]\{64\}\).*/\1/p' "${workdir}/${asset}.sha256" | head -n 1)
    [ -n "$expected" ] || die "the published .sha256 did not contain a 64-hex digest — refusing to install an unverified binary"

    if command -v sha256sum >/dev/null 2>&1; then
        actual=$(sha256sum "${workdir}/${asset}" | sed -n 's/^\([0-9a-f]\{64\}\).*/\1/p')
    elif command -v shasum >/dev/null 2>&1; then
        actual=$(shasum -a 256 "${workdir}/${asset}" | sed -n 's/^\([0-9a-f]\{64\}\).*/\1/p')
    else
        die "no sha256sum and no shasum on this machine — cannot verify the download. Install coreutils (sha256sum) and retry."
    fi

    [ "$expected" = "$actual" ] || die "checksum MISMATCH — expected ${expected}, got ${actual}. The download is corrupt or was tampered with. Nothing was installed."
    say "checksum ok"
else
    # A missing sidecar is not fatal — older releases have none — but it must
    # never be silent, because the user is about to run an unverified binary.
    say "WARNING: no .sha256 published beside ${asset}; installing an UNVERIFIED download"
fi

# --- 5. Prove it runs before it replaces anything --------------------------
#
# An artifact that does not execute is not an install. This catches the
# wrong-architecture case here, where the message is still readable, instead of
# after it has overwritten a working gopi.
chmod +x "${workdir}/${asset}"
"${workdir}/${asset}" --version >/dev/null 2>&1 \
    || die "the downloaded binary does not run on this machine (exit $?). Nothing was installed."

# --- 6. Choose a destination ----------------------------------------------
if [ -n "${GOPI_PREFIX:-}" ]; then
    bindir="${GOPI_PREFIX}/bin"
elif [ -d "${HOME}/.local/bin" ] || mkdir -p "${HOME}/.local/bin" 2>/dev/null; then
    bindir="${HOME}/.local/bin"
elif [ "$(id -u)" = "0" ]; then
    bindir="/usr/local/bin"
else
    die "no writable install directory — set GOPI_PREFIX to one you own"
fi
mkdir -p "$bindir" || die "cannot create $bindir"

target="${bindir}/gopi"
# Move, not copy: same filesystem after the mktemp above only when TMPDIR points
# into the user's tree, so fall back to cp+rm which is always correct.
if ! mv -f "${workdir}/${asset}" "$target" 2>/dev/null; then
    cp -f "${workdir}/${asset}" "$target" || die "cannot write $target"
    chmod +x "$target"
fi

say ""
say "installed: $target"
"$target" --version >&2 || true

say ""
say "=== next steps ==="
say "  $target config setup      # 1. create ~/.gopi/settings.json (a template) + the ledger"
say "  \$EDITOR ~/.gopi/settings.json  # 2. put your DeepSeek API key in \"api_key\" (get one at https://platform.deepseek.com/ -> API keys)"
say "  $target chat              # 3. talk"
say "  (or export ANTHROPIC_AUTH_TOKEN='sk-...' instead of editing the file)"
say "  no settings.example.json is shipped here: the prebuilt install has no repository files;"
say "  the file 'config setup' writes is the template to edit. Details: INSTALL.md §3."

# --- 7. Tell the truth about PATH -----------------------------------------
case ":${PATH}:" in
    *":${bindir}:"*) ;;
    *)
        say ""
        say "$bindir is not on your PATH. Add it:"
        say "  export PATH=\"${bindir}:\$PATH\""
        say "then re-open your shell, or run it by absolute path for now."
        ;;
esac
