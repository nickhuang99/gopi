# GoPi build configuration
# Static linking is required: CGO_ENABLED=0 produces a zero-dependency binary.

.PHONY: all build build-lean test help test-all test-budget test-heavy test-e2e flake-catch fmt vet clean install man man-check path-check

all: build

# THE ENTRY POINT A READER TYPES WHEN THEY DO NOT KNOW WHAT TO TYPE. `make test`
# is the cheap default (it tests what the diff touched, and skips the heavy set);
# the whole module and the heavy set are reachable ONLY through the two named
# targets below. Both facts are stated here, in one place, because a named door
# nobody is told about is not a door — and the rule that keeps this true is
# internal/standards/smoke_path_gate_test.go, whose Makefile arm reads THIS file
# (so this text and the gate cannot drift apart).
help:
	@echo 'make test        # DEFAULT: the packages your diff touched, heavy set skipped'
	@echo 'make test-budget PKGS=<pkgs>   # the same smoke run, narrowed to an explicit list'
	@echo 'make test-all    # OPT-IN: the WHOLE module (slow — not the default path)'
	@echo 'make test-heavy  # OPT-IN: the heavy set (Rule 27 — deliberate, off-peak)'
	@echo 'make flake-catch # OPT-IN: order/determinism flake hunt by repetition'
	@echo 'make build       # the one binary: bin/gopi'
	@echo 'make build-lean  # opt-in lean build (-tags lean): bin/gopi-lean, no cjkseg/gse, no tokenizer.json (chars/4 estimate)'

# ONE BINARY (Rule 35). `cmd/agent/` is the only main package in the tree: the
# two programs that used to be built beside it — ledger-window and
# text2img-verify — are `gopi ledger-window` and `gopi text2img-verify` since
# 2026-10-02 (two verb files under cmd/agent). `bin/gopi` is therefore not the
# DEFAULT artifact but the ONLY one; the sentence "one binary, a settings file,
# and nothing else" now has no exception to explain. A third program,
# `gopi-replay`, went the other way: it was abolished on 2026-10-03 — replay is
# `gopi chat --replay <session>` now, a FLAG on the chat verb (memory #7653: the
# comparison with log/raw/stats was about STATUS, never about SHAPE), so there
# is no replay target here either.
BIN_DIR := bin
# BIN_PATH is the build ARTIFACT's path — the repo-PRIVATE name for it. It must
# not be called GOPI_BIN: that name is internal/testutil's published CALLER pin
# (testutil.BinaryPinEnv, the first arm of resolveGopiBin), a name whose whole
# contract is "the caller names the binary under test". An unconditional
# assignment to it (make takes its own value over the inherited one, and keeps
# the variable's export bit) silently handed every recipe's child the RELATIVE
# `bin/gopi` instead of the caller's pin; `go test` gives each package its own
# directory as the CWD, the relative path does not resolve, and resolveGopiBin's
# fatal arm — deliberately no silent substitution — turned the caller's pin into
# a red suite. Measured: `GOPI_BIN=$PWD/bin/gopi make -p | grep '^GOPI_BIN'` →
# `GOPI_BIN := bin/gopi`, while the same query with `-f /dev/null` shows the
# caller's absolute path. The gate that keeps the two names apart:
# internal/standards/makefile_caller_env_gate_test.go; the full account is
# devdoc/makefile-caller-pin-clobber.md.
BIN_PATH := $(BIN_DIR)/gopi

# --- the version this binary reports (epic 01a20a34) --------------------------
#
# WHAT WAS WRONG, MEASURED on a fresh clone of this tree (READ ME before
# touching a line below). `make build` used to run a bare `go build`, so the only
# version a self-built binary could report was internal/version's compile-time
# default (DefaultVersion = v0.5.0):
#
#	$ make build && ./bin/gopi --version | head -1
#	v0.5.0                            ← the constant, and only the constant
#	$ git describe --tags --always --dirty
#	v0.5.0-23-g629241a2b-dirty        ← the tree it was built from
#
# They disagree on everything a reader consults a version line for: how far past
# the release the tree is, which commit it is, whether it was modified. A
# hand-kept constant is only as honest as the memory of whoever bumps it, in the
# commit that earns the bump — so the version is now DERIVED from the tree at
# build time and handed to the linker, and the artifact answers what the tree
# answers.
#
# ONE THING THIS COMMENT MUST NOT CLAIM, and the first draft of this change got
# it wrong. The bug report that opened this work described the tree as reading
# `v0.5.3`, with v0.5.1/v0.5.2/v0.5.3 "minted by CI". MEASURED FALSE on this
# host: `git tag --list 'v*'` answers `v0.5.0` and nothing else, and no remote
# carries those three names either — they exist in no object store reachable
# from here. The defect above does not need them: the constant and the tree
# already disagree by 23 commits, which is exactly the shape this fix removes.
# A narrative is not a measurement, and a comment that carriers either into the
# tree teaches the next reader a fact that cannot be checked.
#
# THE IMPORT PATHS BELOW ARE SPELLED AS LITERALS, ON PURPOSE — do not factor them
# into variables or compose them with `go list`. The Go linker validates NEITHER
# half of an `-X importpath.name` operand: a misspelt path or variable is dropped
# in silence, exit 0, empty stderr, and the binary keeps the old constant — which
# is the defect above, one typo away (measured twice; memory #16068/#16070).
# internal/buildidentity owns the Go-side spelling and
# internal/standards/version_ldflags_gate_test.go holds these literals against it,
# so the recipe and the package it stamps into cannot drift apart (Rules 1/13/14).
#
# THE VALUE IS `git describe --tags --always --dirty`, VERBATIM — the same string
# a reader compares the binary against, so the two cannot disagree by
# construction. `--always` covers a tagless tree (it answers the abbreviated
# commit instead of failing), `--dirty` marks a build made from uncommitted
# tracked changes, and the `<N>-g<sha>` tail of a non-release commit is a LEGAL
# version value: internal/version's versionShape admits `-[0-9A-Za-z.-]+` so the
# recipe's own derivation can be stamped without the binary printing a top line
# its own validator would reject.
#
# EACH OPERAND IS DROPPED WHEN ITS VALUE IS EMPTY. A tarball extract (no `.git`)
# or a host without `git` cannot name itself: `git describe` exits 128 and both
# values are empty. The build MUST still succeed there — that is the documented
# no-`.git` case — so no `-X` is composed at all and the binary keeps the version
# COMPILED INTO it plus no revision stamp, both legal, exactly the pre-change
# build. Writing a placeholder such as `unknown` into the version instead would
# put a string that FAILS versionShape into the top line: worse than the constant
# it replaces, and invisible to every check that validates a version.
#
# ONE `$(shell …)` EACH, WITH NO SHELL CONTROL FLOW INSIDE: a multi-line
# `$(shell` carrying `if`/`case` is parsed as a make function reference and its
# tail can be silently truncated (measured while writing this block: `make -n
# build` printed an `-ldflags` whose VERSION operand was EMPTY). The fallback is
# make's own `$(strip …)`, so what make expands is what the linker receives.
#
# THE TWO VARS ARE `?=`, not `:=`: a caller may pin either one
# (`make build VERSION=v1.2.3-repro`), and `?=` is how a makefile adopts a
# caller's value instead of clobbering it.
VERSION_TAG := $(shell git describe --tags --always --dirty 2>/dev/null)
VERSION_SHA := $(shell git rev-parse HEAD 2>/dev/null)

VERSION ?= $(VERSION_TAG)
REVISION ?= $(VERSION_SHA)

# Degradation is LOUD and non-fatal (Rule 15): one warning line states what the
# binary will therefore report, and the build goes on.
$(if $(strip $(VERSION_TAG)),,$(warning make: this directory is not a git checkout (or git is not installed) — no version can be derived from a tag, so this build carries no -X stamp: the binary keeps the version compiled into it and reports no revision))

# --- the MODULE this tree is (the `-X` operand's first half) ------------------
#
# THE MODULE PATH IS ASKED FOR, NOT TYPED. It used to be spelled
# `github.com/nickhuang99/gopi` inside both `-X` operands, and that spelling is invisible
# at every surface that could catch it: the Go linker validates NEITHER half of an
# `-X importpath.name` operand, so in a tree whose go.mod says something else the
# operand names a package that does not exist, is DROPPED IN SILENCE, and the build
# exits 0 with empty stderr. Measured 2026-11-29 on the export repo
# (module github.com/nickhuang99/gopi) with this very file copied in verbatim:
#
#	$ make build                      # CGO_ENABLED=0 go build -trimpath -ldflags "-X github.com/nickhuang99/gopi/…" …
#	exit=0, zero error/warning lines
#	$ strings bin/gopi | grep -c "$HOME"        → 0      ← -trimpath worked
#	$ strings bin/gopi | grep -c v0.5.3-40-gfdfd7bc → 0  ← the stamp never landed
#	$ ./bin/gopi --version | head -1           → v0.5.0 ← the compile-time constant
#
# The binary was not unstamped in every line: `revision:` answered the real SHA
# because the TOOLCHAIN stamps vcs.revision from buildinfo. That is why a reader
# who checks the revision line alone is fooled, and why `version-check` below
# asserts the FIRST LINE.
#
# `go list -m` answers the module path from go.mod — the ONE source of truth for
# it (Rule 14: never mirror a shared value, never bare-write it). This is also
# what lets ONE Makefile serve every module name: the upstream tree, an export
# mirror that publishes under a different path, and a fork that renames itself
# all compose the SAME recipe, because none of them spells its own name here.
#
# AN UNKNOWN MODULE IS AN ERROR, NOT A QUIET ODDITY. If `go list -m` cannot
# answer (no go.mod, no Go toolchain, a half-read tree), the operands would point
# at nothing and the artifact would carry no identity while the build exits 0 —
# the silently-unstamped failure this derivation exists to remove. `error` makes
# make stop instead, naming the cause (Rule 15).
MOD := $(shell go list -m 2>/dev/null)
$(if $(MOD),,$(error make: cannot derive this tree's module path — `go list -m` answered nothing, so the -X import path is unknown and the build would produce a binary carrying no version or revision stamp. Run from the module root with a working Go toolchain.))

# The value standing for "this tree cannot name itself" — a tree with no `.git`
# and no tag. Named HERE (Rule 1b) because version-check compares against it and
# the recovery messages below spell it back.
version_unknown := unknown

# The operands, composed in ONE place, each built FROM $(MOD) — which is what
# makes ONE Makefile serve every module name. Each `-X` is suppressed when its
# value is empty: `-X path.Var=` with nothing after the `=` would BLANK the
# variable rather than leave it alone.
LDFLAGS := $(if $(strip $(VERSION)),-X $(MOD)/internal/version.Version=$(VERSION)) \
           $(if $(strip $(REVISION)),-X $(MOD)/internal/version.Revision=$(REVISION))

# --- the two things that must NOT be in the artifact (Rule 1/13/14) ----------
#
# `go build` without `-trimpath` burns the BUILD HOST's absolute paths into the
# binary: every source file's path (rooted at the build directory) and every
# dependency's path (rooted in the module cache). Measured on a clone of this
# tree, the same source built twice:
#
#   occurrences in bin/gopi          without -trimpath    with -trimpath
#   <build dir>/  ($(CURDIR)/)             1035                 0
#   go/pkg/mod/                             116                 0
#
# That is a real leak — a downloaded artifact names the machine it was built on —
# and it also poisons every "no host path in the tree" grep, which then fails on
# EVERY built tree and gets "fixed" by narrowing its scope until it checks
# nothing.
#
# EACH TOKEN IS DEFINED HERE, ONCE, AND REFERENCED INSIDE THE LOOP BELOW — a
# literal repeated in the recipe is a second definition that silently drifts from
# the first (Rules 1/13). `$(CURDIR)` is the directory `go build` runs in, so it
# is exactly the prefix `-trimpath` strips from the recorded source paths.
#
# `-trimpath` STRIPS PATHS, IT DOES NOT REWRITE SOURCE STRINGS, so the third
# token is the one that catches what the flag structurally cannot: a HELP PAGE
# or a runtime message that SPELLS the builder's home directory as a literal
# survives every build, whoever builds it. That is the whole reason `$(HOME)/` is
# a token here — it is the one measurement that keeps the two halves honest, and
# task 01a219fe removed the last seven spellings it found so that this assertion
# can be made at all (a token added while the defect was live would have been red
# on every correct tree, which is how an assertion gets narrowed until it says
# nothing).
BUILDER_PATH_TOKEN := $(CURDIR)/
MODULE_CACHE_TOKEN := go/pkg/mod/
BUILDER_HOME_TOKEN := $(HOME)/

# --- build: produce the artifact, and refuse to compose a stamp that can miss --
#
# The composition itself is checked here, STATICALLY: the operands just composed
# must name $(MOD)/internal/version. That is the one thing a caller can break
# from outside (a pinned `LDFLAGS=`, a stale copy of this file in a mirror), it is
# cheap, and it does NOT run the artifact — `build` stays usable on a host that
# only CROSS-compiles. Whether the stamp actually LANDED in the bytes is
# `version-check`'s job, because that question needs the binary to run.
build:
	CGO_ENABLED=0 go build -trimpath $(if $(strip $(LDFLAGS)),-ldflags "$(strip $(LDFLAGS))") -o $(BIN_PATH) ./cmd/agent/
	@case "$(strip $(LDFLAGS))" in \
	  *"-X $(MOD)/internal/version."*) ;; \
	  *) echo "build: FAILED — the composed -X does not name $(MOD)/internal/version.{Version,Revision}." >&2; \
	     echo "build: composed: $(strip $(LDFLAGS))" >&2; \
	     echo "build: the linker drops an -X operand whose path names no package SILENTLY (exit 0, empty stderr), so this build would produce a binary carrying no identity while looking successful. A caller-supplied LDFLAGS= and a Makefile copied from a tree with a different module path are the two ways to get here." >&2; \
	     exit 1 ;; \
	esac

# build-lean — the OPT-IN lean build (-tags lean): bin/gopi-lean.
#
# What changes: internal/cjkseg links NO go-ego/gse dictionary (no ~160 MB
# first-call load, no ~32 MB of embedded dictionary) and internal/tokenizer
# embeds NO tokenizer.json (no ~35 MB parse, ~6.4 MB smaller) — token counts
# become chars/4 estimates and Chinese segmentation is the character/bigram
# fallback. Everything else — tools, UI (lineedit/bubbletea), the CLI surface —
# is identical to `build`. Default `make build` is untouched (no tag = full).
# The lean binary states the degradation itself: `gopi -h`, `gopi tool tokens`
# and the first cjkseg/tokenizer call each print what is missing (Rule 15).
BIN_PATH_LEAN := $(BIN_DIR)/gopi-lean
build-lean:
	CGO_ENABLED=0 go build -trimpath -tags lean $(if $(strip $(LDFLAGS)),-ldflags "$(strip $(LDFLAGS))") -o $(BIN_PATH_LEAN) ./cmd/agent/
	@case "$(strip $(LDFLAGS))" in \
	  *"-X $(MOD)/internal/version."*) ;; \
	  *) echo "build-lean: FAILED — the composed -X does not name $(MOD)/internal/version.{Version,Revision}." >&2; exit 1 ;; \
	esac

# version-check asserts the stamp LANDED, which is the half no compiler checks:
# the linker silently ignores a misspelled -X operand, so "the build succeeded"
# says nothing at all about whether the artifact carries an identity. This runs
# the binary it just produced and compares its FIRST LINE against the version
# the recipe derived, then the `revision:` line against HEAD.
#
# It is a separate target (not a line inside `build`) because a caller may build
# on a host where running the artifact is wrong (a cross-compile for another
# OS/arch); `make build version-check` is the pair a README or a release check
# runs. Degradation is respected: when VERSION is the unknown marker the tag
# comparison is SKIPPED by name — but that skip is gated on the CAUSE, not on the
# string alone. A tree WITH `.git` must never reach it: `go list -m` answers on
# any checkout, so a `.git`-bearing tree whose version came back `$(version_unknown)`
# is exactly the degraded build this target exists to make loud. (Before this
# gate, `version_unknown` was written by nothing, so the skip could not fire —
# but a variable nobody assigns is a trap for the next editor, and a skip keyed
# on its value would then quietly cover a missing stamp. It is now assigned above
# and checked against the reason here.)
.PHONY: version-check
version-check: build
	@first=$$(./$(BIN_PATH) --version | head -1); \
	if [ "$(VERSION)" = "$(version_unknown)" ]; then \
	  if [ -d .git ]; then \
	    echo "version-check: FAILED — this tree HAS .git (so a tag can be derived) but the recipe derived VERSION=$(version_unknown)." >&2; \
	    echo "version-check: that is the degraded build, not the documented no-.git case; the binary answered $$first." >&2; \
	    exit 1; \
	  fi; \
	  echo "version-check: SKIPPED the tag comparison — this tree has no .git, so it cannot name itself (VERSION=$(version_unknown)); the binary answered $$first"; \
	  exit 0; \
	fi; \
	if [ "$$first" != "$(VERSION)" ]; then \
	  echo "version-check: FAILED — the binary's first line is '$$first' but the recipe derived '$(VERSION)'." >&2; \
	  echo "version-check: a mismatch here means the -ldflags operand named nothing (the linker does not check its spelling):" >&2; \
	  echo "version-check:   $(LDFLAGS)" >&2; \
	  exit 1; \
	fi; \
	rev=$$(./$(BIN_PATH) --version | sed -n 's/^revision: //p' | head -1); \
	if [ -n "$(REVISION)" ] && [ "$(REVISION)" != "$(version_unknown)" ] && [ "$$rev" != "$(REVISION)" ]; then \
	  echo "version-check: FAILED — revision line is '$$rev' but the recipe derived '$(REVISION)'." >&2; \
	  exit 1; \
	fi; \
	echo "version-check: OK — the binary reports $$first (revision: $${rev:-<none>}), which is what this checkout derives"

# The per-package test BUDGET lives in exactly one place: the test_budget
# constant at the top of scripts/test-budget.sh (Rule 1a/2). Go's default (10m)
# is a wall-clock cap that a loaded host trips before the suite finishes, which
# is how `internal/tools` came to report a 600s FAIL that read like a broken
# test — see devdoc/test-budget-single-source.md. The script also stamps wall
# time + load average and reports a budget trip AS a timeout (exit 3), never as
# a bare FAIL.
#
# THE DEFAULT SCOPE is "what THIS checkout changed" — never the whole module,
# because a caller who types the bare entry point does not know what it costs.
# The rule lives in scripts/test-budget.sh, not here: with no PKGS the recipe
# below passes no argument at all, and the script's
# `if [ "${#args[@]}" -eq 0 ]` block derives the package list from
# `gopi_changed_packages` — the UNION of what the branch committed since
# `origin/master` (`HEAD~1` when that ref is absent) and what the working tree
# still holds uncommitted. The e2e tree is dropped from a DERIVED scope and the
# omission is NAMED in the run's own output (`gopi_e2e_scope_drop`). THREE
# outcomes, and the empty one is not a silent green: packages found -> exactly
# those run; nothing changed -> exit 0 with a stated verdict; git cannot answer
# -> the whole module, loudly (that fallback is `default_package` in the script,
# and it exists ONLY for a diff that could not be taken). `make test-all` is the
# NAMED whole-tree opt-in.
#
# HEAVY TESTS STAY OFF on this target, and they stay off by CLASSIFICATION, not
# by scope: a test needing minutes of real device work, wide parallelism or a
# host condition declares it with heavytest.Require, which SKIPS unless
# GOPI_HEAVY_TESTS is truthy — so no invocation of this target runs one, however
# wide its scope. The inventory is testdata/heavy-tests.tsv, kept in step with
# the code by TestHeavyTestInventoryMatchesItsCallSites, and the skipped set is
# written to .heavy-skipped.tsv here so a run leaves the list behind. Heavy runs
# are deliberate and off-peak: `make test-heavy`. Rationale + inventory:
# devdoc/heavy-tests-rule27-gate.md (GOPI.md Rule 27).
test:
	GOPI_HEAVY_SKIP_LEDGER=$(CURDIR)/.heavy-skipped.tsv scripts/test-budget.sh $(PKGS)

# The NAMED whole-tree opt-in. The bare `make test` above means "test what I
# touched" (the operator's 2026-11-06 ruling): the whole module costs 688 s on
# cmd/agent alone against a 2-minute foreground budget, so a caller who did not
# ASK for it must never get it. This target is how you ask.
test-all:
	GOPI_HEAVY_SKIP_LEDGER=$(CURDIR)/.heavy-skipped.tsv scripts/test-budget.sh ./...

# The ONE named opt-in for the heavy set (the operator's convention: heavy cases
# run deliberately, off-peak, never on the merge path). Same budget, same
# script — only the classification switch differs, so a heavy run reports load
# and wall time exactly like a smoke one.
#
# PKGS narrows the scope, exactly as it does on test-budget below. An empty
# PKGS passes no argument, and the SAME default-scope rule applies here as on
# `test`: scripts/test-budget.sh then derives the packages this checkout changed
# (`origin/master`, else `HEAD~1`) and runs with GOPI_HEAVY_TESTS on — so the
# first use of this target is `make test-heavy PKGS=./testsuite/` or an explicit
# `./...`; `make test-heavy PKGS='-run <Test> ./<pkg>/'` runs ONE heavy case
# under the same budget and stamping instead of the whole tree.
test-heavy:
	GOPI_HEAVY_TESTS=1 GOPI_HUMAN_TERMINAL=1 scripts/test-budget.sh $(PKGS)

# Same budget, narrower scope: make test-budget PKGS=./internal/tools/
# (extra flags pass through: make test-budget PKGS='-run TestTask ./internal/tools/')
test-budget:
	scripts/test-budget.sh $(PKGS)

# The NAMED opt-in for the END-TO-END tree. The no-argument `make test` derives
# its scope from the checkout's diff, and a package-granularity derivation would
# hand a one-line e2e fix the WHOLE e2e suite — measured 860s wall / 169 tests /
# 133 arms on this host (task 01a1e602), against the 3 tests in that tree that
# are classified heavy. So the derivation DEFERS that one package and names the
# deferral in the run's own output; this target is how a caller asks for it.
#
# It is a TARGET and not an env var on purpose: an inheritable switch is a value
# a worker can pick up without meaning to (heavytest's boundary work exists for
# exactly that reason), while naming a make target IS the request.
#
# PKGS narrows it further (`make test-e2e PKGS='-run TestChat ./testsuite/'`).
test-e2e:
	GOPI_HEAVY_SKIP_LEDGER=$(CURDIR)/.heavy-skipped.tsv scripts/test-budget.sh ./testsuite/ $(PKGS)

# The ONE named opt-in for the ORDER/DETERMINISM flake class (GOPI.md Rule 27:
# measure the test, never the host — repetition, never device load). It re-runs a
# scope with `go test -count=N` and NAMES every test whose verdict moves across
# repetitions; the known rows live in testdata/flakes.tsv. Like test-heavy it is
# deliberately NOT on the smoke/merge path — `make test` above never runs it.
#   make flake-catch                              # default scope, 10 repetitions
#   make flake-catch PKGS='./internal/tools/'      # a suspect package
#   make flake-catch PKGS='-reps 20 ./cmd/agent/'  # raise the repetitions
flake-catch:
	scripts/flake-catch.sh $(PKGS)

fmt:
	gofmt -l -w .

vet:
	go vet ./...

# THE REPLAY TARGET IS GONE (2026-10-03), and there is deliberately nothing in
# its place. `scripts/replay/replay.sh` was a SHELL pipeline that drove a SECOND
# RENDERER (`internal/replay`, the self-drawn band/editor/status) and then
# photographed it. Both halves were abolished: replay is
# `gopi chat --replay <session>` — the REAL chat surface re-running a recording —
# and the film pipeline that wraps it (Xvfb + a real terminal + GIF assembly) is
# being ported into Go. A `make replay` recipe here would be a SECOND entry point
# to the same run, with its own defaults for "where artifacts land" and "which
# terminal" — the drift Rule 14 exists to prevent. The ONE route is the flag.

clean:
	rm -f $(BIN_PATH) $(BIN_PATH_LEAN)

# install — the ONE named command that takes a reader from a checkout to a
# `gopi` on their PATH (README's "安装" section, the gap a 17-dimension
# competitor comparison ranked first by ROI). It is the same artifact `build`
# produces, only placed where the shell will find it: there is no second build
# path, no wrapper script, no download. PREFIX is the ONE knob, and the default
# is `go env GOPATH`/bin because that directory is already on PATH for anyone
# who builds Go projects — so the common case needs no argument at all.
#
# `go env GOPATH` rather than $GOPATH: the variable is usually UNSET and the
# default lives in the tool's own config, so reading the variable would install
# to `/bin`, which a non-root user cannot write (Rule 15: fail loudly at a path
# the user did not choose is worse than one they did).
PREFIX ?= $(shell go env GOPATH)/bin

.PHONY: install
install: build
	@mkdir -p $(PREFIX)
	install -m 0755 $(BIN_PATH) $(PREFIX)/gopi
	@echo "installed $(PREFIX)/gopi"
	@case ":$$PATH:" in \
	  *":$(PREFIX):"*) ;; \
	  *) echo "warning: $(PREFIX) is not on PATH — add it, or re-run: make install PREFIX=/somewhere/on/path" >&2 ;; \
	esac

# --- man pages: markdown SINGLE SOURCE -> roff (.1) ---------------------------------
#
# ONE source, ONE command. man/*.md is the source a human edits; the generated
# regions inside it are rewritten from the `-h` pages the built binary prints,
# so the man page and the help text are tied to the SAME artifact rather than to
# two hand-kept copies (epic "man page 方案 A", operator decision 2026-10-11).
# The pipeline is `markdown --pandoc--> roff`. `man` is the read half of it; the
# RENDER half needs `pandoc`, which is an OPTIONAL dependency of this target —
# the render leg is guarded by `command -v` and SKIPS LOUDLY, naming what it
# skipped and pointing at `make man-check`, when the renderer is missing
# (Rule 15: a missing renderer must not read as "the whole man pipeline is
# broken"). Measured 2026-10-14 (peer1): `make man` used to die with exit 127 at
# the render leg — `/bin/sh: 1: pandoc: not found` — after the source step above
# it had already succeeded, printed no hint at all, and this comment asserted the
# opposite: that pandoc was "already on the host". Only the .1 artifacts under
# bin/ (untracked, regenerable — Rule 39) go missing when pandoc is absent; the
# man/*.md sources are regenerated either way. The recipe adds no dependency of
# its own (Rule 35: no new script, service, state file or daemon; `manifest`
# step 1 of the epic is the FOURTH answer to "who owns its lifecycle" — the
# recipe is invoked, it does not schedule itself).
#
# The rendered .1 files land beside the built binary under bin/ and are NOT
# tracked: a clone rebuilds them with this one target, exactly as it rebuilds
# the binary (GOPI.md Rule 39 — a regenerable artifact's recipe is the
# deliverable, not the artifact). The gate that refuses drift between the source
# and the help pages is cmd/agent/man_source_gate_test.go; the generator that
# rewrites the generated regions is internal/standards/testdata/mancensus.go
# (Rule 38: the figure/product names the program that re-derives it).
MAN_SRC_DIR := man
MAN_OUT_DIR := bin/man/man1
MAN_PAGE_NAMES := gopi gopi-chat gopi-config gopi-memory gopi-merge gopi-notify \
	gopi-screen gopi-session gopi-task gopi-tool gopi-ui_state gopi-version \
	gopi-web gopi-worker

.PHONY: man man-check

man: build
	@mkdir -p $(MAN_OUT_DIR)
	go run internal/standards/testdata/mancensus.go . $(BIN_PATH)
	@set -e; if command -v pandoc >/dev/null 2>&1; then \
	  for p in $(MAN_PAGE_NAMES); do \
	    pandoc -s -t man $(MAN_SRC_DIR)/$$p.md -o $(MAN_OUT_DIR)/$$p.1; \
	  done; \
	  echo "man: rendered $(MAN_OUT_DIR)/ for: $(MAN_PAGE_NAMES)"; \
	  echo "man: read them with  MANPATH=$(CURDIR)/bin/man man gopi"; \
	else \
	  echo "man: SKIPPED the render leg - no pandoc on this host, so no .1 pages were written to $(MAN_OUT_DIR)/."; \
	  echo "man: what DID happen: the source step above regenerated $(MAN_SRC_DIR)/*.md from the built binary's -h pages."; \
	  echo "man: pandoc is an OPTIONAL dependency of this target, not a broken pipeline; the render leg is the only part it feeds."; \
	  echo "man: verify the sources you just regenerated with  make man-check"; \
	  echo "man: install pandoc (e.g. apt-get install pandoc) and re-run make man to get the .1 pages."; \
	fi

# man-check proves the sources are NOT stale against the built binary — the same
# predicate the Go gate asserts, available to a shell (exit 1 = regenerate).
man-check:
	go run internal/standards/testdata/mancensus.go . $(BIN_PATH) --check

# path-check asserts the artifact carries NO build-host path, which is the half
# `-trimpath` fixes and the half nothing else checks: `git status` sees no
# change, `go vet` sees no change, and the binary looks identical from the
# outside. It DEPENDS ON `build` on purpose — the question is "is the artifact
# THIS recipe produces clean", not "was some earlier artifact clean": a stale
# pre-trimpath binary cannot pass it, and neither can a recipe someone edited to
# drop the flag (both measured; the red proof is in this run's report).
#
# THE ARTIFACT IS CHECKED FOR READABILITY FIRST. `grep` on a missing or
# unreadable file exits non-zero with no output, so a naive `n=$(grep -c …)`
# counts "" as 0 and the target prints OK having measured NOTHING — the vacuum
# shape Rule 15 names, and the one a "green means clean" reader can never tell
# apart from a real pass. The floor is one `-r` test, not a second mechanism.
#
# EACH TOKEN IS NAMED ON ITS OWN LINE when it fails, so a red says WHICH half
# broke: a build-dir/module-cache hit means the flag went missing, a `$(HOME)/`
# hit means a SOURCE LITERAL spells the builder's home (the help-page class
# `-trimpath` cannot reach).
#
# It is a separate target (not a line inside `build`) for version-check's reason
# and one of its own: `build` runs on hosts that may only CROSS-compile, and a
# check that reads the artifact is not always right there; `make build
# path-check` is the pair a release check runs.
.PHONY: path-check
path-check: build
	@if [ ! -r $(BIN_PATH) ]; then \
	  echo "path-check: FAILED — $(BIN_PATH) is missing or unreadable, so this check measured NOTHING (Rule 15: an unmeasured pass is worse than a red)." >&2; \
	  exit 1; \
	fi; \
	fail=0; \
	for tok in "$(BUILDER_PATH_TOKEN)" "$(MODULE_CACHE_TOKEN)" "$(BUILDER_HOME_TOKEN)"; do \
	  n=$$(grep -ac -- "$$tok" $(BIN_PATH) 2>/dev/null); \
	  if [ "$${n:-0}" -ne 0 ]; then \
	    echo "path-check: FAILED — $(BIN_PATH) carries '$$tok' ($$n matching line(s))." >&2; \
	    echo "path-check: a build-host path here means either the recipe built without -trimpath, or a SOURCE LITERAL spells it (which -trimpath cannot reach)." >&2; \
	    fail=1; \
	  fi; \
	done; \
	if [ "$$fail" -ne 0 ]; then exit 1; fi; \
	echo "path-check: OK — $(BIN_PATH) carries none of '$(BUILDER_PATH_TOKEN)', '$(MODULE_CACHE_TOKEN)', '$(BUILDER_HOME_TOKEN)'"
