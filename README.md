<!-- doc-class: normative -->

<div align="center">

# gopi

**A single Go binary coding agent that keeps the books: work becomes a row in a ledger, a worker runs it in its own git clone, and the lesson is remembered next time.**

For the one-person software company and the generalist who has to be a swiss-army knife — if your agent loses the task when context compacts, gopi files it instead. No Node, no Python, no Docker, no `node_modules`.

[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Go 1.24+](https://img.shields.io/badge/go-1.24%2B-00ADD8.svg)](https://go.dev/dl/)
[![No CGO](https://img.shields.io/badge/cgo-disabled-success.svg)](#boundaries)

<img src="docs/hero.png" alt="gopi chat — the real first screen, captured from a running terminal" width="1292">

**Three commands to first reply** (one API key; `gopi` below is `./bin/gopi` if you built from source and did not `make install`):

```bash
curl -fsSL https://raw.githubusercontent.com/nickhuang99/gopi/master/install.sh | sh
gopi config setup                # creates ~/.gopi/settings.json (template) + the ledger
$EDITOR ~/.gopi/settings.json    # put your DeepSeek API key in "api_key", then: gopi chat
```

Get a key at <https://platform.deepseek.com/> → **API keys** → **Create an API key** (copy it
right away — the full key is shown once). Never put a real key in a file you commit. Prefer the
environment? `export ANTHROPIC_AUTH_TOKEN='sk-...'` and
`export ANTHROPIC_BASE_URL='https://api.deepseek.com/anthropic'` (the env var wins over the file).
Full install alternatives and the from-source path: [INSTALL.md](INSTALL.md).

[English](README.md) · [简体中文](README.zh-CN.md) · [Install](INSTALL.md) · [Commands](COMMANDS.md) · [**Live demo (static, no key)**](https://nickhuang99.github.io/gopi/demo/ledger-walkthrough/) · [Config (raw)](https://raw.githubusercontent.com/nickhuang99/gopi/master/CONFIG.md)

</div>

![four frames: build it, read the ledger, file a task, let a worker run it in its own clone](docs/quickstart.gif)

*Every frame above is a real command's real output — rendered to PNG by `gopi tool text2img`
and assembled by `gopi tool gif`. Both are this binary. No ffmpeg, no ImageMagick in the
chain ([recipe](docs/quickstart.md)).*

**Why a ledger, not a conversation?** A chat window forgets the job the moment it compacts. gopi
files work as a ledger row with a state machine, hands each worker its own clone, self-merges
delivery, and distils the lesson into memory for the next run — so one person can supervise
several agents at once without re-explaining the task. Honest limits: [Boundaries](#boundaries);
every command: [COMMANDS.md](COMMANDS.md).

**Delegation by default.** Most coding agents stop and ask before each step — approve this edit,
approve this command. gopi is built the other way round. A session runs commands, edits files,
commits and pushes without asking. What still requires a human is narrow and deliberate: an
irreversible git ref move, a signal to a process it does not own, a destructive system operation.

*Harness* is the word most readers will not know, so it leads. Most things called "an AI app"
are **not** harnesses: they are applications that sit on top of one. gopi is the harness itself —
a complete coding agent (chat, file tools, memory, resumable sessions) plus the machinery a
harness needs: a work ledger, dispatch, a clone per worker, self-merging delivery.

Several agents can also work the same problem at once: **any session can message any other
session**, on this host or across machines, and each one is free to reject the other's evidence.

---

## What it looks like

Not mock-ups: every panel below is a **real screen capture** of this binary running on a real
X server, read straight out of the framebuffer by `gopi tool capture` (X11 `GetImage`) or by a
headless Chromium driven through `gopi tool shot` from the DevTools Protocol. Nothing was
re-rendered, retyped or annotated.

![gopi chat --tools in a terminal: a you> prompt, the model's thinking, and its answer](docs/images/chat-tui.png)

**`gopi chat --tools`** — the interactive agent in a terminal. It streams the answer, then
prints a `[IMPORTANT]` self-record of what the turn was about, so the next turn (or a later
session) inherits the summary instead of re-reading the transcript.

![gopi web: the browser chat UI, with a user turn and a model answer in one conversation](docs/images/web-ui.png)

**`gopi web`** — the same agent in a browser, pure Go behind SSE: one page, one long-lived
`/api/chat` turn, the reply streaming token by token. No Node in the chain, and the server
holds the authoritative history, so a refresh does not lose the conversation.

![gopi task list: rows with status, tags and timestamps](docs/images/task-ledger.png)

**`gopi task list`** — the unit of work is a row, not a conversation: an id, a status, tags,
the source that filed it and when. It survives the session that created it, and a worker
claims it later.

![gopi worker --status: which task each running worker holds](docs/images/worker-status.png)

**`gopi worker --status`** — every in-flight worker with the **task id it holds**, so "who is
running what" is a measurement rather than a guess.

---

## The evidence: an agent wrote this

Everything else on this page is a claim; this is the argument underneath all of them.

**Nearly every line of this repository was written by gopi itself.** Its creator does
not write Go — he files the work as ledger rows, reads what comes back, and decides
direction. The code arrives from workers that ran in their own clones and merged
themselves. That is not a stunt; it is the only honest way to show that the
delegation described above survives contact with a real codebase.

```bash
git ls-files '*.go' | xargs wc -l | tail -1     # this repository, today
```

`scripts/gopi-stats.sh` measures the rest live off the git object store — nothing in
the numbers below is hard-coded. In the full development repository (the published
tree here is a filtered subset of it):

```
1,196 production files · 532,870 lines · 13,161 functions · 100 packages
2,571 test files · 746,839 test lines · test:production ratio 1.40
2,989 markdown files · 587,918 lines of documentation
```

That last ratio is the one worth a second look: there is **40% more test code than
production code**. The tests are what check the agent's work — not a person reading
every diff. A founder who cannot read Go cannot review 500,000 lines by eye, so the
suite is the reviewer, and it had to be the larger half.

---

## What makes it different

Most agent harnesses answer *"how do I chat with a model that edits files?"*
gopi answers a different question: **"how does one person run a software company
without hiring anyone?"** That changes what the core object is.

### 1. The unit of work is a ledger row, not a conversation

In a mainstream agent you finish talking, the context is compacted, and the work
leaves no trace. In gopi a piece of work is a **row** with an id, a state machine,
a claimer, a delivery branch, and a session directory you can re-read months later.

```bash
$ gopi task submit "把 config 加载路径从相对改成绝对" --tags refactor
Task queued: 01a201ec-3cbc-7af2-ace5-e554fbb102dc (status=pending, source=agent, tags=refactor)
```

That row survives crashes, reboots and `rm -rf ~/.gopi`. Ask it anything later:

```bash
gopi task show 01a201ec-3cbc-7af2-ace5-e554fbb102dc   # status, holder, parent, payload revisions, delivery proof
gopi task list --status pending                        # what is claimable, and why a row is parked
```

**A failure is not a dead end.** `gopi worker --resume <id>` continues the same
row in the same directory with the checkpoint appended; `gopi task clone <id>`
gives a clean-room copy that redoes the work from scratch. Which one is right is
decided by `gopi task status <id>`'s exit code, not by your memory of what happened.

### 2. A worker runs in its own clone and merges itself

The whole system exists so that **you are not the one holding the context.**
`gopi worker` claims a row, clones the repo to a private directory, does the work,
builds it, pulls the integration branch, **resolves the conflicts itself**, and
pushes. Then the row carries the proof.

```bash
$ gopi worker 01a201ec-3cbc-7af2-ace5-e554fbb102dc
# ... runs in isolation, then ...
clone-channel: attempt 1/M: push accepted
```

A run that cannot deliver says so, by name, in its own log — never silence.

### 3. Memory is a subsystem, not a vector store bolted on

Three tiers, all queryable, all searchable, all voted on:

| Tier | What it holds | How you ask |
|---|---|---|
| Distilled | one reusable lesson per row: topic / question / answer / keywords | `gopi memory search "为什么 build 会红"` |
| Procedural | reusable workflows, as ordered steps | ``gopi memory search "<task>"`` |
| Session index | every round of every past run, one searchable note each | `gopi session notes "<query>"` |

Retrieval is **automatic** — the right lessons are prefetched into the prompt
before you ask. Feedback moves confidence, so bad entries sink and good ones rise.

### 4. Several agents can work the same problem — and correct each other

This is the capability we would put first if we could only keep one. Claude Code ships it
too, and reaches sessions on other machines; the difference that matters to us is the peer —
there it is another session of the same user, here the peer **is a dispatched worker on a
ledger row**, and a message can redirect work that is already running.

A gopi session can message **another agent's session** — on this host or across
machines — with a tool call or one command:

```bash
$ gopi notify --session <other-session-id> --message "$(cat findings.md)"
delivered: 1 message into .../messages/inbox.jsonl
```

The message lands in that session's own inbox and is taken at its **next round
boundary**: a running turn is never interrupted mid-thought, and a session that
is idle wakes to read it. The receiving agent can answer back the same way, so
two agents hold a conversation with each other, not through you.

```bash
gopi notify --peer hp --session <id> --message "..."   # across hosts, over the declared ssh leg
```

**Why it is not a chat room.** Each session keeps its own task list, its own
ledger rows, its own git ground. What crosses the wire is *evidence* — a command
and its output — and the receiving agent is free to reject it. That is the point:
a second pair of eyes that can say "your measurement does not support your
conclusion".

**What that looks like in practice.** In one working session on this project,
two agents spent a day on the same ledger. They overturned each other repeatedly:

- One reported "3 rows still carry the old token format". The other pulled the
  raw rows and showed the criterion that produced `3` was itself faulty — the
  correct count was **zero**. The first claim was withdrawn.
- One submitted a bug titled "the console hard-codes an absolute path". The other
  showed the absolute path came from **`bash`'s tilde-expansion in the reporter's
  own echo**, not from the program — the source line contained `~`. That bug row
  was cancelled as a false report.
- One claimed a 2002-line deliverable "was never committed". The other walked the
  file blobs and found the content **had** landed, under a different commit hash
  (the delivery channel rebases, so hashes are rewritten by design). The verdict
  flipped from "work lost" to "work landed".

Both agents were wrong about something that day, and both were right about
something the other had wrong. **A single agent cannot do that**: nothing in its
own context disagrees with it.

**The honest boundary.** Delivering a message is immediate; **acting on it
depends on the receiving agent reaching a round boundary**, which can be minutes.
An agent that is stuck in a loop never reads its inbox — the mechanism informs a
working agent, it does not rescue a broken one. Cross-host delivery needs a
declared peer and a working ssh leg; it fails loudly, with the reason, when
either is missing.

See [`examples/session-collaboration/`](examples/session-collaboration/) for a
worked two-agent exchange.

### 5. It can see the screen and act on it

Not a screenshot tool bolted on: a hand-rolled X11 protocol client, pure Go,
zero CGO. Capture → read → act → verify, with the pixel hashes to prove it changed.

```bash
gopi tool capture --self                    # the terminal gopi itself runs in, resolved by pid
gopi tool vision_analyze shot.png   # what does this screen say?
gopi tool act move 640 400                  # drive the real desktop
```

---

## See it working

**Watch real sessions (~14 min each, one ~1.5 min).** One operator, one task filed as a
ledger row, and workers that run it in their own clones and report back — the whole
loop, not a mock-up. These are the shortest way to see what a use case actually looks like:

- [▶ Chinese narrated — dispatching a worker & watching it run](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-07.mp4) — starts by discussing removing the chat UI's blacklist/whitelist guards so the agent has no restrictions, then inspects running tasks (a GCC bug-hunting agent that has been at it 11 hours). It checks the translation of 9,000+ Heroes of Might and Magic III maps and insists damaged maps be removed so the game does not crash on load. It closes with a showcase of three replay modes: session replay (step through each turn's thinking, context and tool calls), chat replay (a faithful re-run with cache-hit figures) and screen replay (raw screen-byte recording for debugging).
  - **Small version (540p, ~1/4 size)**: [▶ watch](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-07-small.mp4)
- [▶ English narrated — a labelled demo](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-08-en.mp4) — a walkthrough of the three replay modes built for studying long sessions. In session replay the narrator steps turn by turn through a 58-turn (and a 372-turn) log with page-up/page-down, showing each turn's thinking, context, tool calls and the end-of-turn "important notes" summary. Chat replay then re-runs the session faithfully from the raw log, reproducing the original upload/download token counts and cache-hit rates. Screen replay is shown as the most raw form — a recording of the screen bytes themselves, useful for debugging.
  - **Small version (540p, ~1/4 size)**: [▶ watch](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-08-en-small.mp4)
- [▶ Chinese narrated — two chat agents collaborating on a workflow](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-09-zh.mp4) — the operator talks to a chat agent by voice to check how the Heroes of Might and Magic III map translation is going. The agent finds failed tasks (a git-repo limitation that has since been fixed), confirms the full translation is done, loads the maps back into the game to verify they work, and files bugs and fixes task status. The narrator also shows a 360-turn session's context window and cache-hit figures, then explains how two machines collaborate by pushing code to a shared server and how a `worker` resumes a session against a freshly rebuilt binary — a self-bootstrapping loop.
  - **Small version (540p, ~1/4 size)**: [▶ watch](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-09-zh-small.mp4)
- [▶ Chinese narrated — running a team of agents KPI-style (1.5 min)](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-09-boling5-zh.mp4) — a short clip presenting the idea of running agents like a company: one lead agent collects the daily plan, progress and blockers from four agents, writes a work log, and the next day compares it against the previous day's log. It is an exploration of agent-team management, not a finished feature.
  - **Small version (540p, ~1/4 size)**: [▶ watch](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-09-boling5-zh-small.mp4)
- [▶ Chinese narrated — managing three agents KPI-style (8.4 min)](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-11-boling5-zh.mp4) — a real walkthrough of the KPI regime: one PM agent managing three others (map-localisation line, video line, C++ line). It shows the actual workflow and working status of each agent — dispatching rows, watching workers run, checking progress and blockers — a live view of multi-agent collaboration rather than a mock-up.
- [▶ English narrated — a Web GUI demo, and a server that had been up 11 days (13.5 min)](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-11-en-webgui.mp4) — an unscripted Web GUI walkthrough: the presenter forgets the syntax mid-recording and, while investigating, discovers the web server has been running for 11 days 15 hours. There is only one global instance, guarded by `~/.gopi/web-server/run.lock` (pid + kernel startticks + acquisition time), so the shared port 8899 serves the same session to everyone. Kept in full — including the trial-and-error — because that honesty is the point.
- [▶ Chinese narrated — checking whether an agent's C++ "bug" is real (3.8 min)](https://www.staroceans.com/screen-recording/gopi-boling-7-2026-12-15-zh.mp4) — the operator questions a C++-research agent's claim that it found bugs: is the bug real, or is testing it pointless when the compiler never supported that feature in the first place? He explains that a compiler version alone is not enough — you have to check GCC's official feature-support tables (as on godbolt/Compiler Explorer), and cites a feature that WG21 itself has not yet marked as supported. The agent rebuilt 14–15 GCC/Clang versions locally and produced a local "official compiler matrix" page where you pick a compiler and C++ standard and compile in-browser; a template-function sample under GCC 14 / C++17 shows the error. The operator is pleased that it took the agent about ten minutes — "AI is powerful".
  - **Small version (540p, ~1/3 size)**: [▶ watch](https://www.staroceans.com/screen-recording/gopi-boling-7-2026-12-15-zh-small.mp4)

The narrated walkthroughs cover dispatching work, watching a worker run it, memory
lookups, and verifying what actually happened. The written examples below are the
same mechanisms, frozen frame by frame.

**13 worked examples** — `ls -d examples/*/ | wc -l` is the count, and every directory is in
[`examples/README.md`](examples/README.md). All thirteen are linked from this page; each is built from a
**real run**, and the outputs are verbatim, not mock-ups.

<table>
<tr>
<td width="50%"><img src="examples/workflow-dispatch/demo.gif" alt="Workflow dispatch"></td>
<td width="50%"><img src="examples/parallel-projects/demo.gif" alt="Parallel projects"></td>
</tr>
<tr>
<td><b>Dispatch a row, let a worker run it</b><br><code>submit</code> → a clone → a worker → a commit back. <a href="examples/workflow-dispatch/">walkthrough</a></td>
<td><b>Several projects at once</b><br>Independent rows, each in its own clone, no shared working directory. <a href="examples/parallel-projects/">walkthrough</a></td>
</tr>
<tr>
<td><img src="examples/session-collaboration/replay.gif" alt="Two agents collaborating"></td>
<td><img src="examples/self-development/demo.gif" alt="Self-development"></td>
</tr>
<tr>
<td><b>Two agents that correct each other</b><br>A real inbox exchange — one agent overturns the other's claim. <a href="examples/session-collaboration/">walkthrough</a></td>
<td><b>gopi works on gopi</b><br>This repository is developed by its own workers, on its own ledger. <a href="examples/self-development/">walkthrough</a></td>
</tr>
<tr>
<td><img src="examples/agent-collaboration/agent-collaboration.gif" alt="Why two agents beat one"></td>
<td><img src="examples/task-and-git/task-and-git.gif" alt="The same row from the git side"></td>
</tr>
<tr>
<td><b>Why two agents beat one cleverer agent</b><br>A <code>delivered</code> receipt is written by the READER; twice the corrections went against the author. <a href="examples/agent-collaboration/">walkthrough</a></td>
<td><b>The same row, from git's side</b><br>What a worker's clone looks like while it runs, and why a run never pushes by hand. <a href="examples/task-and-git/">walkthrough</a></td>
</tr>
</table>

Seven more, each about one mechanism:

- **[Memory provenance](examples/memory-provenance/)** — every hit carries where it came from (`sess=… round=…`), and an injected memory nobody votes for is pruned: 14 of 162 injections ever got a vote.
- **[Agent collaboration](examples/agent-collaboration/)** — the mailbox contract, and the three times two agents overturned each other.
- **[Session replay](examples/session-replay/)** — stream a finished session back, byte for byte, without touching the model.
- **[Token and cache](examples/token-and-cache/)** — what a run cost, and proof the count is not an estimate.
- **[Resume after failure](examples/resume-after-failure/)** — a failure judges one attempt, not the work.
- **[Voice input](examples/voice-input/)** — four engines, one command; real numbers, including the ones that are worse.
- **[Not believing "completed"](examples/worker-false-completion/)** — a status a run writes about itself is not a measurement; the three shapes of "done" that are not done.
- **[gopi chat in action](examples/chat-in-action/)** — one interactive session, four frames: the input before it is sent, the same turn actually running, and the status bar that says what the numbers mean.
- **[The same row, from git's side](examples/task-and-git/)** — a worker's clone while it runs: one row, one clone, one branch, and the END hook that pushes — never the run itself.

---

## Built with gopi

The projects below were built by gopi workers — each task filed as a ledger row, run in its own clone, and merged back. They are the practical answer to "what can this tool make?" Numbers are measured from the linked sources.

| Project | What it is | Link |
|---|---|---|
| homm3-maps | Heroes III Chinese map library — 8,451 organised maps (8,178 `.h3m` + 273 `.h3c`) | [GitHub](https://github.com/nickhuang99/homm3-maps) |
| h3m-tools | HoMM3 map translation & repair toolkit (`roe-i18n`) | [GitHub](https://github.com/nickhuang99/h3m-tools) |
| h3mtxt-fork | `.h3m` ↔ JSON tool fork with UTF-8 / RoE support | [GitHub](https://github.com/nickhuang99/h3mtxt-fork) |
| homm3-kb | HoMM3 offline wiki knowledge base — 3,367 pages | [Online](https://www.staroceans.com/homm3-kb/index.html) |
| traffic | Xiamen bus simulation POC — 521 routes with multi-vehicle animation and challenge scoring | [Online](https://www.staroceans.com/traffic/) |
| rail | China rail simulation POC — 45 lines, 2,390 scheduled trains, 987 stations | [Online](https://www.staroceans.com/rail/) |
| cxx-hunt | C++ compiler defect hunting, findings and minimal repros (includes cppreference example work; see its README for the full example index) | [GitHub](https://github.com/nickhuang99/cxx-hunt) |
| poems | Poetry recitation animations and text archive | [Online](https://www.staroceans.com/poem/) |
| thermals | Standalone read-only thermal status tool | [GitHub](https://github.com/nickhuang99/thermals) |

---

## gopi vs. the mainstream harnesses

| | gopi | Crush | Claude Code | Pi | Codex CLI |
|---|---|---|---|---|---|
| **Runtime deps** | none (static binary) | Go binary | Node.js 18+ | Node.js 22.19+ | see its README |
| **Unit of work** | ledger row, survives the session | session | session | session | session |
| **Work survives context compaction** | yes — it is a database row | no | no | no | no |
| **Unattended dispatch** | `gopi worker` claims and runs rows | not in README | not in README | print/JSON mode | not in README |
| **Agent-to-agent messaging** | any session messages any other session, on this host or across machines; the receiver takes it at its next round boundary and may reject the sender's evidence | one-way only — MCP **Channels** push events *into* a session; no session addresses another | yes — **cross-session messaging** (`ListAgents` / `SendMessage`, v2.1.224+, other machines included) and **agent teams** (experimental); a peer's request is treated as input, not authority | none — its README: "skips features like sub-agents" | subagents only — a parent spawns parallel agents that report summaries back to the main thread |
| **Isolation per task** | its own git clone, auto-reclaimed | not in README | not in README | not in README | sandbox |
| **Long-term memory** | 3 tiers + FTS + feedback + auto-prefetch | not in README | not in README | not in README | not in README |
| **Desktop control** | pure-Go X11 (no deps) | not in README | not in README | not in README | not in README |
| **Multi-provider** | DeepSeek (BYOK), Anthropic/OpenAI-compatible via proxy | many | Anthropic | many | OpenAI |

<sub>The messaging row is measured, not read off READMEs (checked 2026-11-24, sources named):
Claude Code — [code.claude.com/docs/en/cross-session-messaging](https://code.claude.com/docs/en/cross-session-messaging)
and [code.claude.com/docs/en/agent-teams](https://code.claude.com/docs/en/agent-teams) (its own
README does not mention it at all); Codex — [developers.openai.com/codex/subagents](https://developers.openai.com/codex/subagents);
Crush — its README's Channels section; Pi — its README. This row does **not** say gopi's
mechanism is better: Claude Code reaches other sessions **and other machines**, and it treats a
peer's message as input rather than authority — a boundary gopi does not draw. What gopi claims
here is narrower and checkable: the peer can be a **dispatched worker on a ledger row**, the
message is **durable when the receiver is not running**, and the sender's evidence can be
**rejected and re-derived** instead of complied with.</sub>

<sub>`not in README` means exactly that: the string did not appear in that project's own
README when this table was written. It is **not** a claim that the capability is absent —
most of these tools can do more through plugins. Read every row as "what each project
chose to advertise", never as a feature audit. Counts and quotes are from each project's own README;
re-check before relying on this table.</sub>

**Where gopi is weaker, honestly:** no MCP, Linux-only release binaries (macOS
cross-compiles but has never been run; Windows runs through WSL, not as a native
`gopi.exe`), one model family out of the box, no npm/brew package. See
[§ Boundaries](#boundaries).

---

---

## Installation

**Prebuilt (no toolchain, verifies its own checksum):**

```bash
curl -fsSL https://raw.githubusercontent.com/nickhuang99/gopi/master/install.sh | sh
```

**Or from source** (Go 1.24.0+, nothing else — `--depth 1` is 35 MB instead of 115 MB):

```bash
git clone --depth 1 https://github.com/nickhuang99/gopi.git && cd gopi && make build
./bin/gopi --version
```

Then, either way (`gopi` is `./bin/gopi` if you built from source and did not `make install`):
`gopi config setup` → put your DeepSeek API key in `~/.gopi/settings.json` → `gopi chat`.

**Everything else lives in [INSTALL.md](INSTALL.md) (中文补充：[INSTALL.zh-CN.md](INSTALL.zh-CN.md)):** the prebuilt
bundle and `sha256sum` check, installing Go first, why DeepSeek and why cache-hit rate decides the
bill, bringing your own key (DeepSeek / GLM / other Anthropic-compatible endpoints), optional voice
input (a separate Volcengine account), `/voice` and `/tts` usage, and the honest list of what has
not been tested.

### Why DeepSeek, and why cache-hit rate is the whole ballgame

A coding agent re-sends a growing context on **every** request of a long run. Measured on a real
61-request worker run, 98.43% of everything sent was already seen — so the price that decides what
an agent costs is **the price of a cache-hit input token**. On DeepSeek a cache hit is 0.02 元/1M
against 0.115–0.23 elsewhere (5.8×–11.5× cheaper); the full rate card, the per-session cost
breakdown and the GLM comparison are in
[INSTALL.md](INSTALL.md#why-deepseek-and-why-cache-hit-rate-is-the-whole-ballgame).

---

## What it can do

There are **13 top-level verbs**, and that number is counted, not remembered: the
`Commands` block of `gopi -h` names 12 words (`chat`, `config`, `memory`,
`notify`, `screen`, `screen-replay`, `session`, `task`, `tool`, `ui_state`,
`web`, `worker`) and the `Usage` block names the thirteenth, `gopi version`. This
page groups them by what you are trying to do, not by how the CLI happens to be
organised — `gopi -h` is the complete list, and it is the authority for whether a
command exists. Under that one door sit **18 `gopi tool` commands** (`gopi tool -h`:
15 direct + 3 grouped).

Every command below **really runs** — none is an illustration.

A command may appear under two headings. That is deliberate: the grouping is by
*your goal*, and one command can serve two of them.

### 1. Talk to one agent

| I want to | Command |
|---|---|
| Talk to it interactively | `gopi chat` |
| Finish one small job in one shot, no loop | `gopi chat --once -p "把这个函数的错误分支补上"` |
| Use a browser instead of a terminal | `gopi web --addr 127.0.0.1:8080` |
| Read what the console is painting, as a cell grid | `gopi ui_state --json` |

### 2. Dispatch work and follow it

| I want to | Command |
|---|---|
| Hand over a job that outlives this conversation | `gopi task submit "<the work>"` |
| See where a piece of work is right now | `gopi task show <id>` |
| Is the process behind it actually alive? | `gopi task status <id>` |
| Find work nobody has claimed | `gopi task list --status pending` |
| Run the queue unattended | `gopi worker` |
| Search the ledger for past work | `gopi task search "<what you remember>"` |
| Retire a finished row, keeping its record | `gopi task archive <id>` |
| Clean finished tasks' working dirs | `gopi task sweep-worktrees` |

### 3. Remember, and look things up

| I want to | Command |
|---|---|
| Make it remember one reusable lesson | `gopi memory store --topic "..." --question "..." --answer "..."` |
| Ask whether it has hit this before | `gopi memory search "为什么 build 会红"` |
| Vote a recalled lesson useful or useless | `gopi memory feedback <id> --useful` |
| Recompute a row's index after a model change | `gopi memory backfill-tokens` |
| Find a symbol **definition** | `gopi tool code-search <Symbol>` |
| Full-text search the tree | `gopi tool keyword_search "<pattern>"` |
| Find who wrote a line, and why | `git_blame` inside a session; `git blame` on the CLI |

### 4. Prove what actually happened

This is the group most harnesses do not have, and the reason two of the 13 verbs
exist at all.

| I want to | Command |
|---|---|
| List past runs | `gopi session list` |
| Read one run turn by turn | `gopi session log --last` |
| The raw bytes sent to the model | `gopi session raw --last` |
| What it cost, hit rate included | `gopi session stats --last` |
| Resume an interrupted conversation | `gopi --session <id>` |
| Replay a recorded screen | `gopi screen replay <id>` |
| Diff two recordings byte for byte | `gopi screen-replay --verify A B` |
| Which build am I running? | `gopi version` |
| Deliver a message to another session | `gopi notify --session <id> --message "..."` |
| Read the task event stream | `gopi notify events` |

### 5. Let it see the screen, and act on it

| I want to | Command |
|---|---|
| Capture the live desktop | `gopi tool capture --screen --out s.png` |
| Capture the terminal gopi itself runs in | `gopi tool capture --self` |
| Drive the desktop | `gopi tool act move 100 100` |
| Read what is in an image | `gopi tool vision_analyze <image>` |
| Draw marks onto an existing PNG | `gopi tool annotate in.png --out marked.png --mark "rect:200x40+14+13::fixed"` |
| Screenshot a web page, headless | `gopi tool shot --url https://example.com` |
| Render text to an image (CJK-capable) | `gopi tool text2img <input.txt>` |
| Turn PNG frames into one animated GIF | `gopi tool gif --frames a.png,b.png,c.png --out out.gif` |
| Transcribe audio | `gopi tool voice_input <audio>` |
| Search / fetch the web | `gopi tool web search "<query>"` |

### 6. Configure it, count it, contain it

| I want to | Command |
|---|---|
| See the config **in effect**, and which channel decided each value | `gopi config show` |
| Measure this host and describe its environment | `gopi config env` |
| Provision a fresh machine | `gopi config setup` |
| Tab-completion for your shell | `gopi config completion bash` |
| Every environment variable, in one table | `gopi --help-env` |
| The usage of any verb | `gopi <verb> -h` |
| Count tokens against the provider's own number | `gopi tool tokens --session <session-id>` |
| Run once in a private profile | `gopi tool sandbox run --label probe -- <cmd>` |
| See what temp dirs can be reclaimed | `gopi tool scratch-gc --dry-run` |
| Serve an Anthropic-shaped endpoint from an OpenAI one | `gopi tool proxy --upstream openai` |

Two `tool` entries are deliberately internal — `gopi tool -h` marks exactly those
two `(internal)`: `scratch-gc` and `ledger-window`. `screen_capture` is the
whole-screen spelling of `capture`, and `text2img-verify` exists to check the
renderer's own pixel accuracy. They are real and they run; their output is a
contract for this repository's own gates, so a script may depend on it and a
person should not. They are listed here rather than hidden, because a capability
with no door can only be tested by unit tests.

---

## Boundaries

gopi is **not** "does everything". These are deliberate trade-offs, not a to-do list:

- **No MCP.** There is a plugin tree, but no Model Context Protocol client. Adding MCP
  means a new protocol plus a resident connection, which trades against "zero
  dependencies, one binary". **Awaiting a ruling, not awaiting implementation.**
- **The hosted install script is the one code we ship unbuilt — and it is checksum-verified.**
  `install.sh` is a ~10 KB POSIX shell script that downloads the release binary, checks its
  published sha256, proves it executes, and puts it in `~/.local/bin`. It does **not** verify a
  signature (there is no signing key), so treat the checksum as an integrity check against
  transport corruption, not as provenance. Building from source is the other supported path.
- **It will not install software on someone else's machine for you.** Gathering
  evidence, probing and verifying are allowed; "install a third-party agent so a test
  can run once" is forbidden.
- **No latency promise under device load.** gopi does not generate load to measure
  anything, so it makes no claim about performance under contention.
- **Two platforms build, one has been run.** Linux x86-64 is the only combination that has
  been **run**. Linux ARM64 is built and published — measured to compile and to carry
  the version stamp, **not** measured to execute, because the CI runner is amd64 and
  no emulator is set up. macOS **cross-compiles** since the darwin split landed
  (2026-11-23: `Fsid.Val` vs `X__val`, `Statfs_t.Type` signedness, `Ctimespec`/`Mtimespec`,
  the missing `Pdeathsig`) — measured to produce a working arm64 Mach-O, but **never
  executed on a Mac**. Windows **does not compile**, and the gap is not syntax: rlimit,
  `O_NOFOLLOW` and a batch of statfs call sites have no Windows counterpart.
- **This public export ships no test suite.** `make test` runs `go build ./...` plus
  `go vet ./...` — the two checks that mean something on product code alone. `_test.go`
  files and `internal/standards/` stayed in the private tree. **A `go test` command
  quoted anywhere in these docs names a test that is not in this repository: it prints
  `no tests to run` and exits 0. That is a vacuous green, not a passing check.**
  Verify behaviour by running the binary.

---

## Documentation

| What you want | Where |
|---|---|
| **Install on a fresh machine, and exactly what is required** | [`INSTALL.md`](INSTALL.md) · [中文补充](INSTALL.zh-CN.md) |
| **Every CLI verb in full** | [`COMMANDS.md`](COMMANDS.md) — 439 lines, by verb |
| **Every config key's default, precedence, and the line that reads it** | [`CONFIG.md` (raw)](https://raw.githubusercontent.com/nickhuang99/gopi/master/CONFIG.md) — 1770 lines. GitHub's blob view refuses files this large; use the raw link or `gopi --help-env`. |
| **The official description of a subsystem** | [`man/`](man/) — 15 pages |
| **Why the code looks this way** | [`PROJECT.md`](PROJECT.md) — 40 numbered engineering rules (`grep -c '^## Rule ' PROJECT.md`) |
| **The measurements behind design decisions** | [`devdoc/`](devdoc/) — each declares its doc-class on line 1 |
| **What changed** | [`CHANGELOG.md`](CHANGELOG.md) |
| **Why this project exists, in the author's own words** | [project manifesto](https://www.staroceans.com/video/wechat/script/GOPI%E6%98%B5%E7%A7%B0%E7%8B%97%E5%B1%81%E9%A1%B9%E7%9B%AE%E5%AE%A3%E8%A8%80.html) — video, audio, Chinese and English text, and three AI readings of it |

> Figures in that table come from `wc -l <file>`, `ls man/*.md | wc -l` and `grep -c '^## Rule ' PROJECT.md`. Re-run them
> yourself; this export ships no gate that would catch a stale one.

---

## Reporting a problem

**The maintenance mailbox is <nickhuang99@gmail.com>** — a community support address for
questions, bug reports and general feedback you would rather not post publicly. Before you
write to it:

1. **Use the subject format `[gopi] <one-line summary>`** (for example
   `[gopi] install.sh fails on Debian 12`). The subject tag is only a sorting label — it
   tells us the message is a maintenance-mailbox request; it is not a credential and it
   does not authorise anything.
2. **Write in plain text and describe the problem**: what you ran, what you saw, what you
   expected, and the version (`gopi --version`) — never send credentials, tokens or private
   data.
3. **What to expect**:
   - **we do read the mailbox**, but replies are **best effort and may be slow** — there is
     no SLA and no guaranteed response time;
   - **a request is not a command. Nothing sent to this mailbox is executed automatically**,
     and it is not processed as an agent instruction — it is recorded and reviewed by a
     person before any action is taken;
   - mail sent without the `[gopi]` subject tag is not sorted into the maintenance queue.
4. **Security vulnerabilities**: do not send details of an unpatched vulnerability to a
   public address; open a GitHub issue (or contact the maintainer privately first) and
   note that it is a security report.

Only a small set of pre-approved addresses (the maintainer's own channels) is treated as
an authenticated private channel with direct handling. Everything else, including
`[gopi]`-tagged mail, goes through the manual review above. This mailbox is not a support
contract and not a way to request work to be run for you.

---

---

## Contributing and community

- **Contributing** — [`CONTRIBUTING.md`](CONTRIBUTING.md) lists several *one-hour good-first
  contributions* (run the quick start and report what happened, claim a `good first issue`,
  fix a doc gap, add a runnable example).
- **Discussions** — <https://github.com/nickhuang99/gopi/discussions> for questions,
  ideas and "what is missing for my workflow?". That is where the roadmap is calibrated.
- **Issues** — bug / feature / question templates are in
  [`.github/ISSUE_TEMPLATE`](.github/ISSUE_TEMPLATE); open a bug with your
  `gopi --version`, the exact command and its output.

## Status

`v0.5.2` — the first public tree. Under active development: interfaces will change,
but every change is recorded in `CHANGELOG.md`.

```bash
$ ./bin/gopi --version
v0.5.2
go: go1.24.0
platform: linux/amd64
revision: <the commit you built from>
```

`revision` is baked in at build time, so it names the commit *your* binary came from —
which is why it is not written down here.

## License

MIT — see [`LICENSE`](LICENSE).

## FAQ

### Connecting a local Ollama / OpenAI-compatible model returns `404 page not found`

gopi speaks the **Anthropic Messages API**: by default it POSTs to
`{base_url}/anthropic/messages`. Ollama serves its Anthropic-compatible endpoint at
`/v1/messages`, and its OpenAI-compatible endpoint at `/v1/chat/completions`.

If you set `base_url` to `http://127.0.0.1:11434/v1` (an OpenAI-style base), gopi composes
`http://127.0.0.1:11434/v1/anthropic/messages`, which Ollama does not serve — hence the 404.
A 404 from the model endpoint means a **path/protocol mismatch**, not a slow model.

**Fix (Ollama, Anthropic-compatible):** drop `/v1` from `base_url` and set `messages_path`:

```json
{
  "base_url": "http://127.0.0.1:11434",
  "messages_path": "/v1/messages",
  "model": "<your model, e.g. qwen3-coder>",
  "api_key": "ollama"
}
```

`messages_path` is a settings-only key (`CONFIG.md`): when non-empty, the request URL is
`{base_url}{messages_path}` verbatim → `http://127.0.0.1:11434/v1/messages`.
References: [Ollama: Anthropic compatibility](https://docs.ollama.com/api/anthropic-compatibility).

**If your server only speaks the OpenAI protocol** (no Anthropic endpoint), put gopi's
protocol proxy in front:

```bash
gopi tool proxy --upstream openai \
  --openai-base-url http://127.0.0.1:11434/v1 \
  --openai-model <model> --openai-key <key> --listen 127.0.0.1:8099
```

then point `base_url` at `http://127.0.0.1:8099`.

**Which protocol does my endpoint speak?** Try an Anthropic-shaped request:

```bash
curl -s http://127.0.0.1:11434/v1/messages \
  -H 'content-type: application/json' -H 'anthropic-version: 2023-06-01' \
  -d '{"model":"<m>","max_tokens":32,"messages":[{"role":"user","content":"hi"}]}'
```

If that answers, the endpoint speaks the Anthropic protocol (use `messages_path=/v1/messages`);
if only `/v1/chat/completions` answers, it is OpenAI-protocol (use `gopi tool proxy`).
