<!-- doc-class: normative -->

# Contributing to gopi

Thanks for looking at gopi. This project is a single Go binary agent harness built for
one-person software companies; the fastest way to help is to **run a real task and tell us
what broke**.

## One-hour good-first contribution

You do not need to know the whole codebase to make a useful first contribution. Pick any
of these and you can finish in under an hour:

1. **Run the 3-command quick start in the README** on your OS and open an issue with your
   `gopi --version`, what you ran, what happened, and what you expected. A clean
   "it worked on Debian 12" is useful too.
2. **Claim an issue labelled `good first issue`** — comment "I'll take #N" so nobody
   duplicates the work. Current candidates: #3 `add "Hello World" examples`,
   #4 `Release notes workflow`.
3. **Fix a doc gap** — a command flag missing from [`COMMANDS.md`](COMMANDS.md), a config
   knob missing from [`CONFIG.md`](CONFIG.md), or a broken link in the README. Docs PRs
   are reviewed first.
4. **Add an example** under [`examples/`](examples/) that you actually ran end to end,
   with the exact command and output.

## Before you open a PR

- **Build and check**: `make build` and `make test` (on this public tree `make test` runs
  `go build ./...` and `go vet ./...` — the test files live in the private tree; see
  [Boundaries](README.md#boundaries)).
- **Keep the zero-dependency property**: no new runtime dependency, no cron line, no
  helper script that gopi should own in Go (see `PROJECT.md` Rule 35).
- **Constants, not literals**: named constants for timeouts/sizes/thresholds and
  meaningful string keywords (Rule 1); shared values live in a small exported-constant
  package (Rule 14).
- **Surgical edits**: a targeted change, not a whole-file rewrite for a one-line fix.
- **Every bug fix ships with a way to reproduce it** — a minimal test in the private tree,
  or for this public tree a reproducible command.
- **No secrets, no credentials, no real names in public docs or logs** — use generic
  terms.
- **One file at a time with `git add`** — never `git add -A` or `git add .`.
- **A doc under `devdoc/` declares its class on line 1** (`<!-- doc-class: normative -->`
  and friends — see any existing file).

## Reporting bugs and feedback

- Open a GitHub **Issue** using the bug / feature / question template, or start a
  **GitHub Discussion** for open-ended questions and "what's missing for my workflow?".
- Prefer **GitHub Discussions for feedback** — that is where the roadmap is calibrated.
  Stars are nice; a concrete failure report is worth much more.
- Private or security-sensitive reports: see `## Reporting a problem` in the README. Do
  not post unpatched vulnerability details publicly.
- **Response expectations**: best effort, no SLA. Every issue and Discussion is read.

## Code of conduct

Be respectful and technical. Critique the code and the behaviour, not the person. Do not
post other people's private data, credentials, or real names.

## License

By contributing you agree that your contribution is licensed under the project's MIT
License ([`LICENSE`](LICENSE)).
