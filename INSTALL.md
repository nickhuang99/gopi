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

### Why DeepSeek, and why cache-hit rate is the whole ballgame

A coding agent is not a chatbot: it re-sends a growing context on **every** request
of a long run. Measured on a real 61-request worker run, the per-request prompt ranged from
66,198 tokens to 108,579 — and across the whole run, 98.43% of everything sent was
already seen. So the price that decides what an agent costs is not the output
price. It is **the price of a cache-hit input token**.

Here is the rate card gopi ships (元 per 1M tokens; `internal/pricing/pricing.go`):

| | cache hit | input miss | output |
|---|---|---|---|
| **DeepSeek-V4.1-Flash** (off-peak) | **0.02** | 1 | 4 |
| DeepSeek-V4.1-Flash (peak, 2×) | 0.04 | 2 | 8 |
| GLM-5.3-flash (list) | 0.23 | 0.8 | 2.8 |
| GLM-5.3-flash (5折 window) | 0.115 | 0.4 | 1.4 |

A cache hit on DeepSeek is **0.02** against 0.115–0.23 elsewhere: 5.8× to 11.5× cheaper on
the one line item that dominates. That is the whole reason this project is built
around DeepSeek and only *understands* other models. It is not a compatibility
limitation we are proud of — it is a measurement.

The consequence is visible per session, priced against the official page:

```console
$ gopi session stats <session-id> --cost
cache          98.43% hit (5.28M) / 84K miss
total cost     0.3601 元 @ CNY
  cache hit    0.1057 元  (5.28M tokens)
  input miss   0.0842 元  (84K tokens)
  output       0.1703 元  (43K tokens)
money split    29.3% / 23.4% / 47.3%
```

Read that first pair: **62.8× more tokens, 1.26× the money.** 5.28M cached tokens cost
0.1057 元; the 84K that missed cost 0.0842 元. Had those 5.28M been billed as misses,
the same run would have cost **5.54 元 instead of 0.36 元** — a 15× swing, from nothing
but whether the provider's cache held. That is not a tuning detail; it is the
difference between an agent you can leave running and one you cannot.

Two honest qualifications. **The 98.43% is DeepSeek's server-side prompt cache**, read
from the API's own usage fields — not something gopi implements. gopi's contribution is
to measure it, price it, and refuse to report a number it did not observe (see
[`examples/token-and-cache/`](examples/token-and-cache/), where our own tokenizer
matches the server's billed count on 61 of 61 requests, diff `+0`). And **gopi does
speak GLM** — `glm-*` model names route to the Anthropic-compatible endpoint
(`internal/deepseek/claude_client.go`), and the card above is in the binary so a session
billed during a promotion is priced at that promotion, not at today's list price. Use
GLM if you want; we just do not pretend the two cost the same.

### Which model provider to point it at

The three rows below are the providers with a real story here; anything else you may have
read is either a compatible re-skin (last row) or something gopi has no evidence for.

| Provider | How it is wired | What you need | Status |
|---|---|---|---|
| **DeepSeek** (recommended — gopi is built around it) | first-class, priced per the card above | a key from <https://platform.deepseek.com/> (**the registration line is the section above** — there is nothing else to install) | **supported** |
| **GLM** (Zhipu) | `glm-*` names route to the Anthropic-compatible endpoint | a key from <https://bigmodel.cn/>, `"model": "glm-5.3-flash"` | **supported** |
| **Tencent hy4** (`hy4-preview`) | Anthropic-compatible endpoint | your own endpoint and key | **connects, not priced** — it has no rate card entry, so gopi reports the session but does not compute its cost |
| anything Anthropic- or OpenAI-shaped | `gopi tool proxy` (see [README.md](README.md) § What it can do) | — | your own arrangement, not a gopi claim |

**The one model name you have to remember is `deepseek-flash`.** It *is*
DeepSeek-V4.1-Flash. Older guides name `deepseek-v4-flash` and `deepseek-v4-pro`; both
are **historical names** that now route to that same model at the same price, so a
settings file carrying them needs no change — they are one route, not three options to
choose between.

The whole file is three lines:

```json
{ "api_key": "sk-...", "base_url": "https://api.deepseek.com/anthropic", "model": "deepseek-flash" }
```

### Voice input (optional, and it is NOT DeepSeek)

Dictation is a **separate subsystem with its own account and its own bill**. Two
engines, and neither is the LLM provider:

| Engine | Weights on disk | Audio leaves the machine | What you need |
|---|---|---|---|
| `--engine recording` (**default**; legacy alias `doubao`) | **0 B** — nothing to download | **yes**, uploaded | a Volcengine (ByteDance) **API key** (录音文件识别, `volc.seedasr.auc`) |
| `--engine sauc` (what `settings.example.json` selects) | **0 B** | **yes**, uploaded | the **legacy console pair** — app id + access token (`volc.seedasr.sauc.duration`) |
| `--engine local` | **1.7 GB on disk** (910 MB loaded per run) | **no** | those files, plus a ~6 MB runtime you build |

**Cloud engine.** Speech-to-text is Volcengine (the 豆包 / Doubao ASR service), not
DeepSeek. Different vendor, different console, different invoice.

**Where to get the credential, and which engine to pick.** Open
<https://console.volcengine.com/speech/new/overview?projectName=default> — the Doubao
speech console overview, which is where the service is activated. That single link is the
one we have a source for — the vendor's own billing page states it in words: 免费试用及服务开通等操作均需手动前往豆包语音控制台开启 — and we deliberately do not
print a deeper URL with a resource id baked into it. **Take the engine you see in the
console menu as the authority** — we are not going to invent a menu path for you.

**Use `recording`.** It is the default, it needs **one** API key, it downloads nothing,
and it is the path we actually ran. Only pick `sauc` if you already have the legacy
console pair (app id + token) and specifically want the v3 streaming product — a
different product line with a different credential shape. A settings fragment that
works:

```json
{ "audio_engine": "recording", "audio_engine_param": { "recording": { "api_key": "..." } } }
```

One note on that fragment. `settings.example.json` selects `sauc`, and that is **not a
mistake**: its own `_voice_optional` comment explains both product lines and both
credential shapes in full — what is missing is an INSTALL-level pointer, which is what
you are reading.

**An empty `audio_engine` is not "off" — it is the default.** A missing or blank
`audio_engine` resolves to `recording`, the cloud **batch** engine, which uploads to
`https://openspeech.bytedance.com/api/v3/auc/bigmodel/submit`. Its credential is one
API key, looked up on three rungs: `audio_engine_param.recording.api_key`, then a key
file named by `$GOPI_AUDIO_KEY_FILE` / `audio_engine_param.recording.key_file`, then
the **legacy** file `~/.doubao/apikey.txt` — so a machine that ever ran another doubao
tool will upload without any voice configuration of its own. The run refuses *before*
capturing audio only when **no** rung yields a key (measured 2026-11-30 with an empty
`$HOME`: `doubao engine needs an API key: <path>`). Nothing else in gopi is affected
either way: every command that does not transcribe never touches this subsystem.

**`settings.example.json` selects `sauc`**, so the endpoint and resource id it carries
*are* read. `sauc` is the v3 **streaming** engine and takes a different credential
shape — the legacy console **pair** (`audio_engine_param.sauc.app_id` + `.token`, or
the legacy file `~/.doubao/v2_voice.env`). That endpoint does not take the single API
key above: the vendor answers it with HTTP 403 `requested resource not granted` (recorded
in `internal/config/audio_engine_param.go` from a 2026-10-13 measurement — **not** re-measured
on 2026-11-30, because a run with no pair refuses pre-flight and cannot reach the wire; what
*was* measured that day is the pair channel itself: with a dummy app id + token filled in, the
credential check passed, 32000 bytes were captured, and the endpoint refused the WebSocket
upgrade with `401 Unauthorized: {"error":"load grant: requested grant not found in SaaS
storage"}` — i.e. the pair is the credential it reads, and a wrong pair fails at the wire,
not at the pre-flight check). With no pair configured, a
`sauc` run is refused before anything is sent (measured 2026-11-30, empty `$HOME`:
`the sauc engine needs a credential (<path>): … no such file or directory`, naming the
file it looked for). Set `"audio_engine": "recording"` to get the batch engine back.

**Local engine.** Fun-ASR-Nano (SAN-M encoder + Qwen3-0.6B) running on your own CPU
through the official FunASR **llama.cpp** runtime — 1.7 GB of weights on disk
(910 MB loaded per run) that never leave disk, and no audio leaves the machine. Same clip, same scorer, measured:

```
Fun-ASR-Nano (local)   CER 1.58%   at 0.32x realtime
whisper-small          CER 5.14%   at 0.95x realtime
whisper-medium         CER 2.77%   at 3.4x  realtime
```

That is better accuracy than whisper-medium at a tenth of its compute cost. The
catch is honest and it is deployment, not quality: **you have to obtain the
weights — 1.7 GB on disk — and compile a C++ runtime.** gopi does not ship either, and does not download
them for you.

Where gopi looks for a local deployment, in order:

```
<gopi profile>/voice           i.e. ~/.gopi/voice   ← what it prefers
$HOME/work/funasr-models                            ← legacy, read-only
```

When neither is there it loads nothing, names the missing file, and prints the
directory to put it in — plus the way to need none of it (`--engine doubao`).
close to 2 GB of weights plus a foreign runtime is a normal thing *not* to have installed,
and gopi treats it that way rather than as a broken install.

**If you do not want dictation at all, ignore this section entirely.** Nothing else
in gopi touches it. Background: `devdoc/doubao-audio-endpoint-credential-config.md`
and `devdoc/audio-engine-config-surface.md`.

---

### Using voice: talk to it, and hear its reply (1/2/3)

`gopi chat` already runs with its tools on. Two voice features sit on top, and both
work with **one key** — the DeepSeek key you already set — when the model endpoint is
DeepSeek:

**Dictation (speech → text).** Inside `gopi chat`:

1. Type `/voice` and press Enter — voice mode starts (the status line turns to `rec`).
2. Talk. Each transcript is appended to the editing line as it is recognised; the
   screen shows `rec` while recording and `stt` while transcribing.
3. Press **Esc** to stop, then **Enter** to send the line. (`/voice stop` also stops.
   Typing `/v` opens a completion menu with two entries, `/voice` and `/version` —
   write `/voice` or pick it and press Enter.)

**Spoken replies (text → speech).** `/tts` is **ON by default for a DeepSeek model**
(the model's final reply is read aloud after each turn):

- `/tts` — toggle on/off for this session
- `/tts off` — stop speaking (use this in an open-plan office)
- `/tts on` — speak again
- `/tts status` — the current state

Turn it off for good in one of three channels: `--no-tts` on the command line,
`GOPI_CHAT_TTS=0` in the environment, or `"chat_tts": false` in `settings.json`
(the row in [CONFIG.md](CONFIG.md)). A non-DeepSeek model starts with `/tts` OFF and
says nothing; `/tts` never speaks the reasoning stream, only the final reply, and it
skips speaking while `/voice` is recording.

**Where the settings file lives, per OS.** Linux (and macOS *if* you build from
source; untested) — `~/.gopi/settings.json`. On Windows use WSL and the Linux path
applies; a native Windows build does not exist. Setting `GOPI_HOME=/some/dir` moves
the whole profile to `/some/dir/.gopi/` (settings, ledger and sessions together);
`GOPI_SETTINGS` points at one specific settings file. `gopi config show` prints
which file is actually in force.

---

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
