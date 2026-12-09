#!/bin/sh
# gopi source installer — installs every dependency and builds gopi FROM SOURCE.
#
#   curl -fsSL https://raw.githubusercontent.com/nickhuang99/gopi/master/install-from-source.sh | sh
#
# WHY THIS SCRIPT EXISTS
#   The other installer (install.sh) downloads a prebuilt binary. That is the
#   fastest path when you just want to RUN gopi. This script is for when you
#   want gopi compiled ON THIS MACHINE — no Go preinstalled, or an old Go, both
#   are handled here. It installs the one toolchain dependency (Go 1.24) if
#   needed, fetches the Go modules, builds, and verifies the binary.
#
# WHAT "ALL DEPENDENCIES" MEANS HERE (measured, not assumed)
#   go.mod says `go 1.24.0` and lists 30 public Go modules. Every one of them
#   is fetched by `go mod download`. The build is pure Go: the Makefile uses
#   CGO_ENABLED=0 and even the SQLite driver (modernc.org/sqlite) is pure Go,
#   so there is NO gcc / sqlite3-dev / libsqlite3 system package to install.
#   The only prerequisite this script can't install for you is `git` and
#   `curl` (present on essentially every developer machine); it checks for
#   them and says so clearly if missing.
#
# WHAT IT DOES, IN ORDER
#   1. check for curl + git, and a writable install prefix
#   2. ensure Go >= 1.24.0: use the one on PATH if new enough, else download
#      the official tarball from go.dev into a temp dir and unpack it there
#      (never touches /usr/local/go — no sudo, no risk to an existing Go)
#   3. clone gopi (shallow) into a temp dir
#   4. go mod download, then build with the repo's own Makefile
#   5. verify the built binary prints a version, then install it to GOPI_PREFIX
#   6. clean up the temp workspace
#
# ENVIRONMENT
#   GOPI_VERSION    release tag to build (default: latest release via GitHub API;
#                   falls back to the `master` branch if the API is unreachable)
#   GOPI_PREFIX     install directory (default: $HOME/.local/bin; if that is
#                   not writable and you are root, /usr/local/bin)
#   GOPI_REPO       owner/name (default: nickhuang99/gopi)
#   GOPI_GO_VERSION Go toolchain version to fetch if needed (default: 1.24.0)
#   GOPI_GO_MIRROR  base URL for the Go tarball (default: https://go.dev/dl)
#   GOPI_KEEP_SRC   set to 1 to keep the cloned source tree (printed at exit)
#   GOPI_OOM_SAFE   set to 1 on small machines (<=1 GB RAM): compiles with
#                   `go build -p=1`, trading speed for memory. Measured: on a
#                   957 MB box the default parallel build of modernc.org/sqlite
#                   gets OOM-killed; -p=1 avoids that.
#   GOPI_SRC_URL    git URL to clone from (default: https://github.com/<REPO>.git).
#                   Useful on networks where GitHub is slow/unreachable: point
#                   it at a local mirror. Must still carry the GOPI_VERSION tag
#                   (or a `master` branch when no version is set).
#   GOPI_SRC_DIR    build in-place from an EXISTING local checkout instead of
#                   cloning. Set this to the root of a checkout you already
#                   have (e.g. one cloned from your own live repo at the exact
#                   commit you want). When set, GOPI_SRC_URL / GOPI_VERSION /
#                   GOPI_REPO are all ignored: the current HEAD of this tree is
#                   built verbatim, so you compile YOUR version, not whatever
#                   tag GitHub currently publishes. The tree is never modified
#                   except by `make build` writing bin/gopi.
#
# POSIX sh on purpose: runs under dash/ash/busybox sh via `curl | sh`.

set -eu

REPO="${GOPI_REPO:-nickhuang99/gopi}"
PREFIX="${GOPI_PREFIX:-}"
GO_VER="${GOPI_GO_VERSION:-1.24.0}"
GO_MIRROR="${GOPI_GO_MIRROR:-https://go.dev/dl}"
KEEP_SRC="${GOPI_KEEP_SRC:-0}"
OOM_SAFE="${GOPI_OOM_SAFE:-0}"
SRC_URL="${GOPI_SRC_URL:-https://github.com/${REPO}.git}"
SRC_DIR="${GOPI_SRC_DIR:-}"

say() { printf '%s\n' "$*" >&2; }
die() { say "gopi source install: $*"; exit 1; }

# --- 0. basic prerequisites ------------------------------------------------
command -v curl >/dev/null 2>&1 || die "curl is required but not found. Install it (apt install curl / dnf install curl) and retry."
command -v git  >/dev/null 2>&1 || die "git is required but not found. Install it (apt install git / dnf install git) and retry."

if [ -z "$PREFIX" ]; then
  PREFIX="$HOME/.local/bin"
  if [ ! -w "$HOME" ] && [ "$(id -u)" = "0" ]; then
    PREFIX="/usr/local/bin"
  fi
fi

# --- 1. a scratch dir OFF the root partition when we can -------------------
# gopi's own rule: temp work should not fill /. Prefer TMPDIR, then a workspace
# dir, then /tmp. All are cleaned on exit unless GOPI_KEEP_SRC=1.
SCRATCH_BASE="${TMPDIR:-}"
if [ -z "$SCRATCH_BASE" ] || [ ! -d "$SCRATCH_BASE" ] || [ ! -w "$SCRATCH_BASE" ]; then
  if [ -d "$HOME/workspace" ] && [ -w "$HOME/workspace" ]; then
    SCRATCH_BASE="$HOME/workspace"
  else
    SCRATCH_BASE="/tmp"
  fi
fi
WORK="$(mktemp -d "$SCRATCH_BASE/gopi-src-install.XXXXXX")"
[ -n "$WORK" ] && [ -d "$WORK" ] || die "could not create a temp dir under $SCRATCH_BASE"
cleanup() {
  if [ "$KEEP_SRC" = "1" ]; then
    say "kept source tree: $WORK/gopi"
  else
    # go mod download marks module-cache files read-only (0444); plain rm -rf
    # then fails with Permission denied and (because this runs in an EXIT trap)
    # flips the script's exit status to non-zero. Make them writable first, and
    # swallow cleanup errors: delivering a working binary matters more than
    # removing the scratch dir.
    chmod -R u+w "$WORK" 2>/dev/null || true
    rm -rf "$WORK" 2>/dev/null || true
  fi
}
trap cleanup EXIT INT TERM

# --- 2. ensure Go >= 1.24.0 -------------------------------------------------
# Compare dotted versions without `sort -V` (not on busybox). Print "ok" if
# the found version >= required.
go_version_ge() {
  # $1 = have, $2 = want, e.g. 1.24.0 1.24.0
  awk -v have="$1" -v want="$2" 'BEGIN {
    split(have, h, "."); split(want, w, ".");
    for (i = 1; i <= 3; i++) {
      a = h[i] + 0; b = w[i] + 0;
      if (a > b) exit 0; if (a < b) exit 1;
    }
    exit 0
  }'
}

GO_BIN=""
if command -v go >/dev/null 2>&1; then
  HAVE="$(go env GOVERSION 2>/dev/null | sed 's/^go//')"
  if [ -n "$HAVE" ] && go_version_ge "$HAVE" "$GO_VER"; then
    GO_BIN="$(command -v go)"
    say "using system Go $HAVE at $GO_BIN"
  else
    say "system Go is ${HAVE:-unknown}, need >= $GO_VER — fetching a private toolchain"
  fi
else
  say "no Go on PATH — fetching a private toolchain"
fi

if [ -z "$GO_BIN" ]; then
  UNAME_S="$(uname -s | tr '[:upper:]' '[:lower:]')"
  UNAME_M="$(uname -m)"
  case "$UNAME_M" in
    x86_64|amd64) GO_ARCH=amd64 ;;
    aarch64|arm64) GO_ARCH=arm64 ;;
    *) die "unsupported architecture: $UNAME_M (only amd64/arm64 have Go tarballs wired here)" ;;
  esac
  case "$UNAME_S" in
    linux|darwin) ;;
    *) die "unsupported OS: $UNAME_S (only linux/darwin supported)" ;;
  esac
  TARBALL="go${GO_VER}.${UNAME_S}-${GO_ARCH}.tar.gz"
  URL="${GO_MIRROR}/${TARBALL}"
  say "downloading $URL"
  curl -fsSL --retry 3 "$URL" -o "$WORK/$TARBALL" || die "failed to download Go toolchain from $URL"
  mkdir -p "$WORK/go-root"
  tar -C "$WORK/go-root" -xzf "$WORK/$TARBALL" || die "failed to unpack Go toolchain"
  GO_BIN="$WORK/go-root/go/bin/go"
  [ -x "$GO_BIN" ] || die "Go binary not found after unpack at $GO_BIN"
  say "private Go ready: $("$GO_BIN" env GOVERSION)"
fi

GOROOT_DIR="$("$GO_BIN" env GOROOT)"
GOPATH_DIR="$WORK/gopath"
mkdir -p "$GOPATH_DIR"
export GOROOT="$GOROOT_DIR"
export GOPATH="$GOPATH_DIR"
export PATH="$(dirname "$GO_BIN"):$PATH"
# Go build cache in the scratch dir too, so we never fill /.
export GOCACHE="$WORK/gocache"
export GOMODCACHE="$GOPATH/pkg/mod"

# --- 3. obtain the source ---------------------------------------------------
# GOPI_SRC_DIR builds an existing checkout in place (your own version, exact
# HEAD) — no clone, no tag lookup. Otherwise clone the tag/ref as before.
if [ -n "$SRC_DIR" ]; then
  [ -d "$SRC_DIR/.git" ] || [ -f "$SRC_DIR/.git" ] \
    || die "GOPI_SRC_DIR=$SRC_DIR is not a git checkout (no .git found)"
  [ -f "$SRC_DIR/Makefile" ] || die "GOPI_SRC_DIR=$SRC_DIR has no Makefile"
  say "building in place from $SRC_DIR (HEAD: $(git -C "$SRC_DIR" rev-parse --short HEAD 2>/dev/null || echo unknown))"
  cd "$SRC_DIR"
else
  # Prefer the tag named by GOPI_VERSION; if unset, ask the API for the latest
  # release tag; if that fails, just build master.
  if [ -n "${GOPI_VERSION:-}" ]; then
    REF="$GOPI_VERSION"
  else
    REF="$(curl -fsSL --retry 2 --max-time 15 \
      "https://api.github.com/repos/${REPO}/releases/latest" 2>/dev/null \
      | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -1)" || REF=""
    [ -n "$REF" ] || REF="master"
    say "building ref: $REF"
  fi

  say "cloning $SRC_URL (ref $REF)"
  git clone --depth 1 --branch "$REF" "$SRC_URL" "$WORK/gopi" \
    || die "git clone failed (ref $REF). Check network access to $SRC_URL, or set GOPI_VERSION to a known tag."

  cd "$WORK/gopi"
fi

# --- 4. download modules + build -------------------------------------------
say "downloading Go modules"
GOTOOLCHAIN=local "$GO_BIN" mod download || die "go mod download failed (network or checksum problem)"

say "building gopi"
if [ "$OOM_SAFE" = "1" ]; then
  say "low-memory mode: limiting Go to 1 parallel compile (-p=1)"
  export GOFLAGS="-p=1"
fi
GOTOOLCHAIN=local make build || die "make build failed (on a small machine, retry with GOPI_OOM_SAFE=1)"

BIN_PATH=""
if [ -x ./bin/gopi ]; then
  BIN_PATH="./bin/gopi"
elif [ -n "${GOPI_BIN_PATH:-}" ] && [ -x "$GOPI_BIN_PATH" ]; then
  BIN_PATH="$GOPI_BIN_PATH"
else
  BIN_PATH="$(find . -type f -name gopi -perm -u+x -not -path './.git/*' | head -1)"
fi
[ -n "$BIN_PATH" ] && [ -x "$BIN_PATH" ] || die "build produced no executable gopi binary"

# --- 5. verify + install ----------------------------------------------------
# Run it BEFORE replacing anything: a wrong-arch or broken build fails here.
say "verifying the built binary"
"$BIN_PATH" --version >/dev/null 2>&1 || "$BIN_PATH" --version || die "built binary does not run"

mkdir -p "$GOPI_PREFIX" || die "cannot create install prefix $GOPI_PREFIX"
TARGET="$GOPI_PREFIX/gopi"
cp "$BIN_PATH" "$TARGET.tmp" || die "cannot write to $GOPI_PREFIX (try GOPI_PREFIX=\$HOME/.local/bin)"
chmod 755 "$TARGET.tmp"
mv "$TARGET.tmp" "$TARGET"

say ""
say "gopi installed to $TARGET"
"$TARGET" --version 2>&1 | head -3 >&2 || true
case ":$PATH:" in
  *":$GOPI_PREFIX:"*) say "$GOPI_PREFIX is already on your PATH" ;;
  *) say "add this to your shell profile: export PATH=\"$GOPI_PREFIX:\$PATH\"" ;;
esac
