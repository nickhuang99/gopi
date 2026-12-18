<!-- doc-class: normative -->
# Public repo placeholders — the public-side websearch scripts and their local implementations

Measured 2026-12-19. The public export of gopi (`github.com/nickhuang99/gopi`)
cannot ship the private websearch scripts verbatim: the private scripts name a
personal SSH jump host (both the alias literal and its IPv6 prefix), which is
host identity that must not appear in a public tree. The rule table the export
tooling reads lives beside the export script —
`scripts/public-export-rules.tsv` — and both are PRIVATE-ONLY (they spell the
markers being scrubbed, so they are excluded from the export).

## What is replaced

| public path | public content | where the private implementation lives |
|---|---|---|
| `plugins/websearch/scripts/web_fetch.py` | the **placeholder** below | private `plugins/websearch/scripts/web_fetch.py` (untouched) |

The placeholder SOURCE is `plugins/websearch/placeholders/web_fetch.py` in the
private tree (also excluded from the export: the placeholder is written to the
public path `plugins/websearch/scripts/web_fetch.py`). The `placeholder` row
of the rule table is the mapping:

```
placeholder	plugins/websearch/scripts/web_fetch.py	plugins/websearch/placeholders/web_fetch.py
```

Other scripts in `plugins/websearch/scripts/` that also contain the jump-host
alias get the content scrub (`<alias>` -> `searchbox`, see the `scrub` rows);
the placeholder mechanism is the model for turning any further script into a
public stub — add one `placeholder` row per script.

## The placeholder contract

`plugins/websearch/scripts/web_fetch.py` (public) keeps the SAME CLI and the
SAME single-line JSON stdout contract the private script has:

```
python3 plugins/websearch/scripts/web_fetch.py "<url>" [--max-chars N] [--max-time N]
{"status":"…","url":"…","chars":N,"truncated":bool,"content":"…","elapsed_ms":N,"message":"…"}
```

When no local implementation is present it prints (exit 0):

```json
{"status": "unavailable", "url": "https://example.com", "chars": 0, "truncated": false,
 "content": "", "elapsed_ms": 0,
 "message": "web_fetch: no local implementation of web_fetch.py is present (this is the public placeholder). Provide your own script at $GOPI_WEBSEARCH_SCRIPTS_DIR/web_fetch.py (or pass --websearch-scripts-dir / settings key websearch_scripts_dir), or place it at plugins/websearch/local/web_fetch.py beside this directory (git-ignored). The placeholder will not fetch anything on its own."}
```

It never fetches anything on its own, and it never silently returns an empty
"ok" — `status=unavailable` is the same status the Go side reports when the
script cannot run (`internal/tools/websearch.go` `WebSearchStatusUnavailable`).

## How a user supplies a real implementation (NO new knob)

Two channels, both using what already exists:

1. **The existing scripts-dir knob** — `GOPI_WEBSEARCH_SCRIPTS_DIR` (env), or
   `--websearch-scripts-dir` (flag), or `websearch_scripts_dir` (settings.json
   key). `config.WebSearchScriptsDir` (`internal/config/plugins.go`) resolves
   `env > <module root>/plugins/websearch/scripts > <gopi dir>/plugins/websearch/scripts`.
   Point it at a directory that holds your own `web_fetch.py`; gopi runs that
   file directly and never reaches the placeholder.
2. **`plugins/websearch/local/`** — git-ignored (`.gitignore` row
   `/plugins/websearch/local/`, also appended by the export script so the
   public tree carries it). Put `plugins/websearch/local/web_fetch.py` beside
   the placeholder; the placeholder resolves that sibling file, forwards the
   same argv and stdout to it, and returns its exit code.

## What the placeholder does NOT do

- It does not implement scraping or HTML cleaning. If you want a real fetch,
  provide the script (option 1 or 2).
- It does not change the Go side: `internal/tools/websearch.go` still calls
  `python3 <scripts dir>/web_fetch.py <url> --max-chars N`, parses the JSON,
  and passes the `status` through. A placeholder's `unavailable` reaches the
  caller as `unavailable` with its `message` intact.
- It is not a new configuration key or a new tool (PROJECT.md Rule 3 / Rule 35).

## Self-proof

The export script's gates cover this mechanism:

- the marker scan over tracked paths and tracked content (rule table `gate`
  rows — `/home/user`, `peer1`, `this host`, `this host`, `10.0.0.`, `user@`,
  `github.com/nickhuang99/gopi`, `<alias>`, `2001:db8`) must find 0 hits;
- `python3 -m py_compile` on the placeholder;
- `go build ./...` and `go vet ./...` exit 0 in the export tree.

Verified in this run (2026-12-19): placeholder alone -> `status=unavailable`
with the message above; with a stub at `plugins/websearch/local/web_fetch.py`
-> the stub's own `{"status":"ok",...}` is printed and `git status --porcelain`
does NOT list the local file (the ignore rule matches:
`git check-ignore -v plugins/websearch/local/web_fetch.py` ->
`.gitignore:246:/plugins/websearch/local/`).
