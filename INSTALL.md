<!-- doc-class: normative -->

# Installing gopi

**Read this page before you run anything.** It takes about five minutes, and it is the
difference between "it works" and "it failed once and I gave up".

---

## 0. What you need, exactly

**The short path — prebuilt, no toolchain:**

```bash
curl -fsSL https://raw.githubusercontent.com/nickhuang99/gopi/master/install.sh | sh
```

The script detects your OS and architecture, downloads the release asset, verifies its
**sha256** against the sidecar published beside it, proves the binary **executes** before
it replaces anything, and installs to `~/.local/bin` (override with `GOPI_PREFIX`).
`GOPI_VERSION` pins a tag; `GOPI_MIRROR` substitutes a base URL when `github.com` is not
reachable from your network. What it does **not** do is verify a signature — there is no
signing key for this project, so treat the checksum as an integrity check against
transport corruption, not as provenance.

**After the install, to a model reply (this is the prebuilt path, §3 has the key details):**

```bash
gopi config setup                # creates ~/.gopi/settings.json (a template) + the ledger
$EDITOR ~/.gopi/settings.json    # put your DeepSeek API key in "api_key"
gopi chat                        # start talking
```

A prebuilt install has **no repository files on disk** — there is no `settings.example.json`;
the file `gopi config setup` writes is the one to edit. (Source users get the fuller
annotated `settings.example.json` in the clone.)

**The rest of this page is the from-source path**, which is what you want if you are
developing gopi rather than using it. Three things are required and nothing else:

| | requirement | why |
|---|---|---|
| **OS** | **Linux (amd64 or arm64)** | the only platform this code has been *run* on, and the only one releases are built for. macOS was **removed from the release matrix** — the source cross-compiles, but no asset is published and nobody has run it there. Windows does not compile; use WSL. See §6 for the honest list. |
| **Go** | **1.24.0 or newer** | `go.mod` declares `go 1.24.0`. An older toolchain refuses to build; there is no fallback. |
| **An LLM API key** | DeepSeek | see §3. Without one, gopi **starts** and its non-model commands work, but nothing can talk to a model. |

Nothing else. No Node, no Python, no C compiler, no CGO, no package manager step.
The `require` block of `go.mod` is the complete dependency list, and it is all Go modules
compiled into one static binary.

> **Clone with `--depth 1`.** The full history is 115 MB and buys you nothing to build
> against; `--depth 1` is 35 MB. Only omit it if you intend to read the history.

### Check your Go version first

```bash
go version          # must print go1.24.0 or higher
```

If it prints something older, install the toolchain from <https://go.dev/dl/>. Do not try
to work around it — a `go` line in `go.mod` newer than your toolchain is a hard build error.

---

## 1. Build it

```bash
git clone https://github.com/nickhuang99/gopi.git
cd gopi
make build          # → ./bin/gopi
./bin/gopi --version
```

You should see the version, the Go version it was built with, the platform, and the
**revision** — the git commit the binary came from. That last line is how you prove the
binary is the code you just cloned:

```bash
./bin/gopi --version | grep revision
git rev-parse HEAD
```

The two must match. If they do not, you are running a stale binary (this happens when a
build fails and an older `bin/gopi` is still sitting there).

### Put it on your PATH (optional)

```bash
make install                       # → $(go env GOPATH)/bin/gopi
make install PREFIX=/usr/local/bin # or somewhere already on PATH
```

---

### 1b. Prebuilt path: prove it runs

```bash
gopi --version      # ~/.local/bin/gopi; add ~/.local/bin to PATH if the script said so
```

The version line prints the release tag and the commit it was built from. There is no
`./bin/gopi` and no source tree in this path — everything else on this page after §1 is
identical for both paths, except that `gopi` stands for `~/.local/bin/gopi`.

---

## 2. First run, with no key yet

gopi is designed to start and answer for itself even before you have a key:

```bash
gopi config setup     # idempotent: creates what is missing, changes nothing that exists
gopi config show      # what is actually in force, and WHICH channel decided each value
```

(For a source build without `make install`, `gopi` is `./bin/gopi`; for the prebuilt path it
is `~/.local/bin/gopi`.)

`gopi config setup` writes `~/.gopi/settings.json` as a small template when the file is absent —
it does **not** overwrite an existing file. Right after setup it will print
`provisioned, but NOT run-ready` and point at the `"api_key"` field; that is expected until §3.

`gopi config show` is the single most useful command on this page. It does not print the
file's contents — it prints the **parsed result**, and beside each value it names the
channel that won (`--flag`, an env var, `settings.json`, or a built-in default). When
something behaves differently from what you wrote in the file, run this first.

---

## 3. Give it an API key (bring your own key)

**gopi ships no credentials, and it never will.** Every key is yours.

### DeepSeek — the only model family this release is tested against

**1. Get the key.** Open <https://platform.deepseek.com/>, sign in (or register), then in
the left menu open **API keys** → **Create API key**, give it a name, and **copy it
immediately** — the full key is shown only once; if you lose it, revoke it and create a
new one. Calls also need a positive account balance (top-up is on the same platform). The
exact button labels can change — follow what the site shows.

**2. Put the key in a file, or in your environment.**

```bash
gopi config setup                  # writes ~/.gopi/settings.json from a template (idempotent)
$EDITOR ~/.gopi/settings.json      # set "api_key" to your key
gopi config show                   # prints api_key <set: N chars> or <unset> — never the value
```

Or skip the file and use environment variables (they win over the file):

```bash
export ANTHROPIC_AUTH_TOKEN='sk-your-own-deepseek-key'
export ANTHROPIC_BASE_URL='https://api.deepseek.com/anthropic'
```

**Prebuilt vs source.** A prebuilt install (`install.sh`, §0) has **no repository files on
disk**, so there is no `settings.example.json` to copy — the template `gopi config setup`
wrote IS the settings file to edit. If you cloned the repository, `settings.example.json`
is a fuller annotated template: copy it **over** the file `config setup` created and replace
the `PUT-YOUR-OWN-DEEPSEEK-KEY-HERE` placeholder.

The three knobs that matter:

| setting.json key | env var | default |
|---|---|---|
| `api_key` | `ANTHROPIC_AUTH_TOKEN` (fallback `DEEPSEEK_API_KEY`) | *(none — required for any model call)* |
| `base_url` | `ANTHROPIC_BASE_URL` | `https://api.deepseek.com` |
| `model` | `ANTHROPIC_MODEL` | `deepseek-v4-flash` (the code fallback; `deepseek-flash` is the name the README recommends) |

`settings.example.json` in this repo is a **template with placeholder text**. It contains
no real key. Copy it, then replace the placeholder.

**`gopi config setup` reports whether the profile is run-ready.** With no usable key it
still exits 0 (provisioning succeeded) but prints `provisioned, but NOT run-ready`,
naming the settings file and the `"api_key"` field to fill; a documented placeholder value
is refused before any request is sent.

**Precedence: flag > environment variable > `settings.json` > built-in default.** All of
it, for every knob, is in [`CONFIG.md`](CONFIG.md); `gopi --help-env` prints the same
catalog from the binary.

### Voice input — a second, separate account (optional)

Speech-to-text is **not** DeepSeek. It runs against **Volcengine (ByteDance)**, which is a
separate service with a separate account — billed separately. Voice input is **optional in
the sense that nothing else depends on it**: no other command reads this configuration, and
every command that does not transcribe works with none of it set.

**But a missing or empty `audio_engine` is NOT "off".** It resolves to the **default**
engine `recording` — the cloud **batch** engine (`volc.seedasr.auc`) — which **uploads**
your audio. Its credential is one API key, resolved on three rungs:
`audio_engine_param.recording.api_key`, then a key file named by `$GOPI_AUDIO_KEY_FILE` /
`audio_engine_param.recording.key_file`, then the **legacy** file `~/.doubao/apikey.txt`.
That last rung is why "nothing configured" is not "nothing sent": a machine that ever ran
another doubao tool still has that file and will upload. The run refuses **before**
capturing audio only when no rung yields a key (measured 2026-11-30 with an empty `$HOME`:
`doubao engine needs an API key: <path>`).

`settings.example.json` selects **`sauc`** — the v3 **streaming** engine
(`volc.seedasr.sauc.duration`), whose credential is the **legacy console pair** (app id +
access token), not the single API key. Fill in the pair below, or point
`$GOPI_AUDIO_KEY_FILE` at your own pair file; with neither, a `sauc` run is refused before
anything is sent (measured 2026-11-30:
`the sauc engine needs a credential (<path>): ... no such file or directory`). Set
`"audio_engine": "recording"` for the batch engine, or use `--engine local` to keep audio
on this machine.

```jsonc
"audio_engine": "sauc",
"audio_engine_param": {
  "sauc": {
    "endpoint": "wss://openspeech.bytedance.com/api/v3/sauc/bigmodel_async",
    "resource_id": "volc.seedasr.sauc.duration",
    "app_id": "your-volcengine-app-id",
    "token":  "your-volcengine-access-token"
  },
  "streaming": {
    "app_id": "your-volcengine-app-id",
    "token":  "your-volcengine-access-token"
  }
}
```

---

## 4. Make it work

```bash
gopi config setup                    # idempotent provisioning; says run-ready or NOT run-ready
gopi config show                     # the config IN FORCE, and which channel decided each value
gopi chat                            # interactive REPL
gopi chat --once -p "reply hello"    # one shot — the first model reply
```

If `gopi chat` starts but every turn fails, the cause is almost always one of:

| symptom | cause | fix |
|---|---|---|
| `401` / auth error on the first turn | key missing, wrong, or expired | `gopi config show | grep api_key` — it prints `<set: N chars>` or `<unset>`, never the key |
| connection error / timeout | `base_url` wrong, or no route to api.deepseek.com | `curl -sS $ANTHROPIC_BASE_URL/models` by hand |
| `model not found` | `model` names something your account does not have | leave `model` out and take the default |
| `deepseek: ANTHROPIC_AUTH_TOKEN not set` | no key on any rung (env, `DEEPSEEK_API_KEY`, `settings.json` `api_key`) | §3 — set `"api_key"` in `~/.gopi/settings.json`, or export `ANTHROPIC_AUTH_TOKEN` |

---

## 5. A disposable, fully local sandbox (no global state touched)

This is how you test gopi without letting it write anywhere near your real profile.
**It needs no code changes — ONE environment variable does it:**

```bash
SB="$HOME/gopi-sandbox"       # NOT /tmp — see the note below
mkdir -p "$SB/.gopi"

# A private profile: sessions, the ledger, logs, scratch AND the settings
# document all land under $SB. This one variable is sufficient.
export GOPI_HOME="$SB"
# Optional, and only when you want the settings file somewhere OTHER than
# $GOPI_HOME/.gopi/settings.json (an explicit value wins over that default):
# export GOPI_SETTINGS="$SB/.gopi/settings.json"
```

**Do not put the sandbox on `/tmp`** — on most installs `/tmp` is a RAM-backed filesystem
sized a fraction of the disk, and gopi's ledger plus its build cache grow into hundreds of
megabytes. `$HOME` is the safe default. Any path works as long as it is a real directory on
a partition with room; gopi checks the free space and says so rather than filling it.

**`GOPI_HOME` alone IS enough — measured on a fresh clone, three ways.** Set both if you
want to be explicit, but do not expect `GOPI_HOME` to leave the global settings in force:

```bash
$ cd <fresh clone>
$ env -u GOPI_HOME -u GOPI_SETTINGS ./bin/gopi config show | grep 'settings file'
  settings file          /home/you/.gopi/settings.json  (1231 bytes)          ← global
$ GOPI_HOME=/tmp/sb ./bin/gopi config show | grep 'settings file'
  settings file          /tmp/sb/.gopi/settings.json  (absent — built-in defaults in force)
$ GOPI_HOME=/tmp/sb GOPI_SETTINGS=/tmp/sb/.gopi/settings.json ./bin/gopi config show | grep 'settings file'
  settings file          /tmp/sb/.gopi/settings.json  (3 bytes)
```

That middle line is the case where `$SB/.gopi/settings.json` does not exist yet — gopi says
`(absent — built-in defaults in force)` rather than falling back to your global file. Once
the file is there (the third command, or after `gopi config setup` created one) the same
command reports its byte count instead. **Neither line ever names `~/.gopi/settings.json`.**

`~/.gopi/settings.json` (a symlink on the author's host) is **not** read when `GOPI_HOME`
is set: `config.ResolveSettingsPath` falls through to `DefaultSettingsPath()`, which is
`config.GopiDir() + "/settings.json"`, and `GopiDir()` returns `$GOPI_HOME/.gopi` before
it ever consults `os.UserHomeDir()`. An earlier draft of this page claimed otherwise and
was wrong; the three commands above are the correction.

Two more facts worth knowing before you build a test harness on this:

- **The caller's `TMPDIR` beats the `tmpdir` key** in your settings file. gopi prints which
  channel decided it (`from the caller's TMPDIR`), so read that line rather than assuming.
- **Nothing is deleted for you.** The sandbox is an ordinary directory; `rm -rf` it when you
  are done, or use `gopi tool sandbox create` which produces the same shape at a
  configured, reclaimable location (`gopi tool sandbox show` prints where).

To confirm the isolation actually holds — **this is the measurement, not a description of
it** (run on a fresh clone 2026-11-15; the real ledger was 691642368 bytes before AND after,
mtime 02:58:48 both times):

```bash
ls -l ~/.gopi/memory.db              # BEFORE: 691642368 bytes, mtime 02:58:48
GOPI_HOME="$SB" gopi task list       # exit 0, prints "No tasks found."
ls -l "$SB/.gopi/memory.db"          # CREATED: 131072 bytes (a fresh, empty ledger)
ls -l ~/.gopi/memory.db              # AFTER:  691642368 bytes, mtime 02:58:48 — UNCHANGED
```

---

## 6. What has NOT been tested (read this before filing a bug)

Honesty is cheaper than a retraction later:

- **No macOS, no Windows, no ARM, no other Linux distribution has been RUN.** Only Ubuntu
  22.04 x86-64 has actually been executed. macOS **cross-compiles** (the darwin platform
  split landed 2026-11-23; a working arm64 Mach-O is produced) but has **never been run**
  on a Mac — treat it as "it builds", not "it works". Windows **does not compile**, and the
  gap is not syntax: rlimit (`RLIMIT_AS`/`Rlimit`/`Getrlimit`), `O_NOFOLLOW` and a batch of
  statfs call sites have no Windows counterpart, so each needs a real mechanism.
- **No Go version other than 1.24.x** has been exercised.
- **One LLM provider family**: DeepSeek's Anthropic-compatible endpoint. gopi speaks the
  Anthropic wire protocol, so another compatible endpoint *may* work — but only DeepSeek has
  been run, and any other choice is untested.
- **No hosted install path.** You build from source or you get the release binary with `install.sh` (the prebuilt path in §0). There is no apt/brew/npm package and no hosted service.
- **No test suite.** This export ships product code only: `make test` runs `go build ./...` and
  `go vet ./...`, and any `go test` command quoted in `PROJECT.md`, `CONFIG.md` or `COMMANDS.md`
  names a test that is **not in this repository** — it prints `no tests to run` and exits 0, which
  looks like a pass and is not one. Do not treat a quoted gate as evidence about this tree; run the
  binary. What this buys you is an honest install path: nothing here can go green over code nobody
  exercised.

If you hit a failure on an untested platform, that is a genuine gap and worth an issue —
please include the output of `gopi --version` and `gopi config show`.

---

## 7. Where to go next

| | |
|---|---|
| What gopi is, and why it is shaped this way | [`README.md`](README.md) |
| Every CLI verb, by name | [`COMMANDS.md`](COMMANDS.md) |
| Every configuration key, its default and who reads it | [`CONFIG.md`](CONFIG.md) |
| The engineering rules the code obeys | [`PROJECT.md`](PROJECT.md) |
| The measurements behind design decisions | [`devdoc/`](devdoc/) |
