# `gopi session tail` — follow a running session live (new feature, v0.5.13)

`gopi session tail <session-id>` follows a RUNNING session read-only, appending new
output below what was already printed (one clear at open, never a repaint).

There are two levels, with different fidelity:

| leg | what it follows | what you see |
|---|---|---|
| `--from raw`  (default when the session has a raw log) | the session's raw HTTP log, drawn through the same renderer `gopi session replay` uses | round header, PROMPT / THINKING / TEXT rows, ⚙ tool rows |
| `--from chat` | `session.jsonl`, in the chat surface's own rendering language | turn header, ▸ / · / ⚙ / ▌ / ↳ gutters (append-only) |
| `--from replay` | re-runs each turn on the REAL chat surface (`gopi chat --replay` draw path) | the surface's own turn header and tool rows (needs a terminal) |
| `--from stream` | the renderer's screen bytes (`<id>.screen.stream`) verbatim | the recorded screen stream |
| `--from log` | each new turn through the `gopi session log` renderer | plain turn text |
| `--from auto` | raw when a raw log exists, else stream when the stream has frames, else log | |

## Usage

```bash
gopi session tail <session-id>                 # auto leg, starts at the LAST request record
gopi session tail <session-id> --all           # raw leg: from the file's FIRST record
gopi session tail <session-id> --last 3        # start 3 rounds back
gopi session tail <session-id> --from chat     # chat-leg follow (session.jsonl)
gopi session tail <session-id> --from raw --pace 200
gopi session tail <session-id> --from replay   # real chat surface (terminal required)
gopi session tail <session-id> --wait          # keep following until stopped
```

## What it is for

Watch another terminal's live output — e.g. a worker run or a long-lived chat —
without attaching to it and without writing to it (read-only).

## Real output (captured 2027-01-01, sager)

```
$ gopi session tail 55d2a500-0a79-4686-af17-4dc4b0489aaa --from chat --last 1
gopi session tail: chat leg: /home/nick/.gopi/sessions/55d2a500-.../session.jsonl — following session.jsonl, append-only
──── turn 2060 ────────────────────────────────
▸ [system] An external process sent this session a message: ...
  11:5x CST）：第四批 8 页已提交（revid 193691–193698，submit 200，回读 + parse
  ...
⚙ bash ...
↳ [t+33s] [tool_use id: ...]
↳ exit=0
```

A longer capture (chat leg + raw leg + help excerpt) is published at
https://www.staroceans.com/host/2027-01-01/session-tail-demo-20270101.txt

## Get it

Release **v0.5.13** (2027-01-01) ships the binaries that include this feature:

- `gopi_v0.5.13_linux_amd64` (+ `.sha256`)
- `gopi_v0.5.13_linux_arm64` (+ `.sha256`)

Download from https://github.com/nickhuang99/gopi/releases/tag/v0.5.13 and
verify with the matching `.sha256`.
