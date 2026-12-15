---
title: GOPI-SCREEN-REPLAY
section: 1
header: GoPi Manual
---

# NAME

gopi-screen-replay - write a recorded screen's render bytes back out, unchanged

# SYNOPSIS

<!-- BEGIN SYNOPSIS (copied verbatim from `gopi <verb> -h` by internal/standards/mancensus) -->

```
  gopi screen-replay <SESSION-ID|FILE>
        Write the recorded render bytes to stdout, unchanged.
  gopi screen-replay <SESSION-ID|FILE> --from N --pace MS
        Write them FROM frame N (0-based), MS milliseconds apart.
  gopi screen-replay <SESSION-ID|FILE> --step
        Write ONE frame per line read from stdin (ENTER next, `q` to stop).
  gopi screen-replay <SESSION-ID|FILE> --verify A B
        Compare two recordings frame by frame, and print where they first differ.
  gopi screen-replay <SESSION-ID|FILE> -h
        This page.
```

<!-- END SYNOPSIS -->

# DESCRIPTION

`gopi screen-replay` reads ONE recording and writes it back out — the render
bytes as they were captured, without re-rendering, without clipping and without
interpreting them. It is the same reader the `gopi screen replay` subcommand
exposes; this spelling is the TOP-LEVEL verb, for the case where the
RECORDINGS are the subject rather than a session.

The operand is a SESSION ID (resolved through the same directory `gopi session
log` reads) or the PATH of a recording. Both file-name spellings a recording
carries are accepted, so a path copied out of `ls` works as it stands.

Everything it prints comes from the recording. Nothing is read from the
directory you are standing in, and no session has to be live: a recorded stream
outlives the process that wrote it.

# OPTIONS

The `--verify` flag takes TWO further operands and compares the two recordings
frame by frame instead of writing them out. It reports the frame number where
they first differ, the byte offset of that frame in each file, and both payloads
as context; when the frame sets are identical it prints
`identical: %d frames, %d bytes`.

`-h` prints this page. It is answered from the binary and never opens a
recording, so it works with no operand at all.

# THE OPERAND

A SESSION ID is resolved through the same directory `gopi session log` reads —
the session's own recorded stream. A PATH is used as given. The two are told
apart by what the operand resolves to, not by a flag: pass the recording's path
when you have one, and the session id when the session is what you mean.

# EXIT STATUS

`0` when the bytes were written out, or when `--verify` found the two
recordings identical. Non-zero when the two recordings diverge, and non-zero
when the comparison could not run at all — the message says which, so a
divergence is never confused with a recording that could not be opened.

# SEE ALSO

`gopi screen -h` (the session-shaped reader, including
`gopi screen replay --verify OTHER`), `gopi session -h`,
`gopi screen-replay -h`.

Recordings are produced by setting `GOPI_SCREEN_STREAM=PATH` (or `=1`).
