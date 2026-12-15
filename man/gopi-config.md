---
title: GOPI-CONFIG
section: 1
header: GoPi Manual
---

# NAME

gopi-config - inspect the configuration actually in force, and provision a host

# SYNOPSIS

<!-- BEGIN SYNOPSIS (copied verbatim from `gopi <verb> -h` by internal/standards/mancensus) -->

```
  gopi config show [--settings PATH]
      Print the effective configuration and, for each value, the CHANNEL that
      decided it (flag / env var / settings.json / built-in default).
  gopi config env [--write] [--path P]
      Measure THIS host and render its environment description: hostname, OS,
      interface addresses, default gateway, and the ssh alias table as written.
  gopi config setup [flags]
      Provision a FRESH host (idempotent), then report whether it is
      RUN-READY — two facts, printed as two lines.
  gopi config completion <shell>
      Emit a shell tab-completion script. <shell> is one of bash, zsh or fish
      — a bare word the command word accepts, never a bash|zsh|fish
      shorthand (that spelling is a syntax summary, not an invocation: the
      shell is a single POSITIONAL, so exactly one of the three is typed).
  gopi config profile [<name>]
      With no argument: report the settings PROFILE in force — its name, the
      link that carries it, and the channel that decided the path read here.
      With a name: make that profile the one in force, by atomically
      re-pointing the default settings path at profiles/<name>.json.
      Idempotent (re-selecting the active profile writes nothing) and it
      refuses to replace a regular settings file.
  gopi config -h
      This text.
```

<!-- END SYNOPSIS -->

# DESCRIPTION

**gopi config** is the configuration dimension's door, and it has two
directions. `gopi config show` **inspects**: it prints the effective
configuration and, for every value, the CHANNEL that decided it — flag,
environment variable, `settings.json`, or built-in default. `gopi config setup`
**provisions**: it creates what a fresh host is missing, idempotently, so
running it twice is not a second install. It then reports a SEPARATE fact —
whether the profile is **run-ready**, meaning a usable API key resolves. A path
count is not evidence of readiness (a profile with no key is provisioned and
still cannot call a model), so the report prints what provisioning did and the
credential verdict on their own lines.

The two point at the same dimension, which is why they share one verb: read what
is in force first, then establish what is missing.

Both act on ONE settings document, and `gopi config profile` decides which one
that is: it reports the profile in force or switches it, since a host may hold
several (`profiles/<name>.json`) and the default settings path names exactly one.

# SUBCOMMANDS

`show`
: the effective configuration, each value with the channel that decided it.

`env`
: measure THIS host and render its environment description — hostname, OS,
interface addresses, default gateway, and the ssh alias table as written.

`setup`
: provision a fresh host, then report whether it is run-ready. Idempotent. A
placeholder key (`PUT-YOUR-OWN-...-KEY-HERE`, `<your-api-key>`) is reported as a
placeholder and refused by the model client, never sent to the API.

`completion <shell>`
: emit a shell tab-completion script. `<shell>` is one of `bash`, `zsh` or
`fish`. The shell is a single POSITIONAL, so exactly one of the three is typed:
the `bash|zsh|fish` shorthand is a syntax summary, not a spelling the parser
accepts. This sub-verb is also the authoritative list of the CLI's published
verbs — the block it emits is what the man pages' verb index is checked against.

`profile [<name>]`
: report the settings PROFILE in force, or make a named one the profile in
force. A profile is a document `<gopi-dir>/profiles/<name>.json`, and the one in
force is the document the DEFAULT settings path links to.

  With no argument it prints three facts: the profile's name, the link that
  carries it, and the CHANNEL that decided the path being read here. With a name
  the switch is ONE atomic symlink replacement of the default settings path onto
  `profiles/<name>.json` — staged beside the link, then renamed onto it — so
  there is no moment in which the path is missing, and a failure leaves the
  previous link intact. It is IDEMPOTENT: selecting the profile already in force
  writes nothing and says so.

  It REFUSES, with a distinct sentence each, an unknown profile name, a missing
  profiles directory, and a REGULAR file where the link should be (replacing that
  would destroy the document; the refusal prints the `mv` that migrates it).

  The switch writes the DEFAULT settings path only. When this process reads a
  different document (`--settings`, `GOPI_SETTINGS`), the report says so: that
  path is one process's choice, never the host's.

# SEE ALSO

`gopi config show -h`, `gopi config setup -h`, `gopi config profile -h` (each
sub-verb answers its own page), `gopi -h`, `man gopi`, and this repository's
`CONFIG.md` — the catalog of every knob with its env var, `settings.json` key,
CLI flag and source line.
