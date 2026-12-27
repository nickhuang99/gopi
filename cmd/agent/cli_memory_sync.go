package main

// gopi memory sync — the MANUAL cross-node knowledge-sync entry point.
//
//	gopi memory sync --peer peer1            one bidirectional session
//	gopi memory sync --peer hp --push        one-way OUTWARD
//	gopi memory sync --peer hp --pull        one-way INWARD
//	gopi memory sync --peer hp --dry-run     size the outbound patch, no ssh
//	gopi memory sync --serve-assets          the PEER side (ssh'd by an
//	                                         initiator): stdin = its export,
//	                                         stdout = this node's reply.
//
// WHAT CAME BACK, AND WHY IT IS ONLY THIS. The verb and its `--peer` /
// `--push` / `--pull` directions were deleted with the whole cross-node sync
// CLI family (5677cc6e, 2026-11-05), which took the TASK-sync family with it.
// The tools layer underneath was never removed — SyncExport, WriteSyncPatch,
// SyncImport, MemoryAssetsPeerSessionMode and the memory_peers whitelist all
// stayed — so restoring the manual door is a matter of wiring argv to them
// (Rule 2: nothing here re-implements a leg).
//
// WHAT DID NOT COME BACK, and must not be re-added by a later reader:
//   - the `--every <dur>` periodic loop (it dispatched a resident round per
//     cadence on an operator's terminal; the verb is MANUAL now — one
//     invocation, one session, exit);
//   - `memory_sync_on_store` (a store must never spawn a peer session);
//   - the resident worker/merger tick that drove a round (it held a worker
//     round for 315-534s, devdoc/memory-sync-tick-retired.md).
// Those three were separate decisions with their own evidence, and every one
// of them is still retired. See devdoc/memory-sync-manual-door-restored.md.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/signalrec"
	"github.com/nickhuang99/gopi/internal/tools"
)

// memorySyncUsage is the help page for `gopi memory sync` (Rule: every
// subcommand documents itself, and the page and the parser are the same
// decision — the flags below are the flags runMemorySync admits).
var memorySyncUsage = `GoPi memory sync — MANUAL cross-node knowledge sync (unique-only).

Moves the distilled knowledge rows (the memory store/search assets) between
THIS node and one declared peer, so both sides end up with the superset.
Identity is the exact QUESTION: a row one side lacks is copied over, a row
present on BOTH sides is never touched (the divergence zone is deliberately
out of scope — no newer-wins, no merge). Insert-only and idempotent: a
re-run after convergence imports ~0.

Usage:
  gopi memory sync --peer <alias> [--db PATH] [--dry-run]
                   [--push | --pull] [--timeout SECONDS] [--max-rows N]
                   [--source TAG]
  gopi memory sync --serve-assets [--db PATH]

  --peer ALIAS  the peer (an ssh alias) to run ONE session with. It must be
                declared in settings.json "memory_peers" / GOPI_MEMORY_PEERS
                — a key decoupled from the task ledger's "sync_peers", so
                single-node task mode keeps knowledge sync available. An
                undeclared peer is REFUSED, and the refusal lists the peers
                this node declares.
  --push        one-way OUTWARD: send our unique rows, apply nothing back.
  --pull        one-way INWARD: apply the peer's rows here and send it
                nothing (the outbound patch is EMPTY, so the peer's ledger is
                not written by this run).
  (neither)     BIDIRECTIONAL: push our unique rows and apply the peer's
                reply — one invocation converges both stores.
  --push and --pull are mutually exclusive; naming both is refused rather
  than silently resolved to one of them.
  --dry-run     report the size of the outbound patch and stop. It contacts
                the peer ONCE (a read-only identity probe) so it can report
                the INCREMENT — without that question it could only ever
                report the full store, which is the number it exists to
                explain. No patch is sent and nothing is written.
  --timeout N   absolute bound on the ssh leg, in SECONDS. Default 900.
                Also settable as ` + tools.MemorySyncTimeoutEnv + ` (the flag wins).
  --max-rows N  how many knowledge rows THIS invocation may ship. Default
                ` + memorySyncMaxRowsDefaultText + `; also settable as ` + config.MemorySyncMaxRowsEnv + `
                (the flag wins) or settings.json "` + config.MemorySyncMaxRowsSettingsKey + `".

                A corpus larger than one session converges by REPEATING this
                command: a capped run says how many rows it left behind and
                prints the command that continues, and the import side is
                insert-only / unique-only with one COMMIT per batch, so a
                re-run picks up exactly those rows — it never restarts, and a
                kill mid-session keeps every batch already committed. There is
                no "unbounded" spelling: N must be at least 1.
  --db PATH     knowledge base override (default: ~/.gopi/memory.db).
  --source TAG  narrow the export to local rows carrying this ONE source tag
                (e.g. ` + "`brew`" + `) instead of every local non-node row. Bare
                token: a comma list is refused (it would be matched as one
                literal tag and ship nothing). Also settable as ` + config.MemorySyncSourceEnv + `
                or settings.json "` + config.MemorySyncSourceSettingsKey + `" (the flag wins).

  Incremental transfer: before exporting, the initiator asks the peer which
  row IDENTITIES it already holds (--dump-asset-identities) and sends only
  the difference. The filter is by identity, NOT by time: a peer stamps
  distilled_at with its own import instant and writes rows of its own, so its
  newest timestamp sits ABOVE rows it does not have — filtering by it was
  measured to drop 72 of 94 genuinely-missing rows. An identity the peer does
  not hold can never be filtered out, so unique-only semantics are preserved.
  A peer that cannot answer (older gopi, ssh failure) DEGRADES the run to a
  full export and says so in one line — never a silent full transfer.

  --serve-assets is the PEER side of the leg — an initiator ssh's it and
  speaks the protocol over stdin/stdout. Never run by a human; it prints
  nothing on stdout but this node's reply export.

  --dump-asset-identities is the PEER side of the INCREMENT — an initiator
  ssh's it and reads this node's question-identity digest on stdout, one
  entry per line. Never run by a human: it imports nothing, writes nothing,
  and opens no leg of its own. It answers in the LEGACY key generation
  (question[:200] alone) so an OLD initiator's lookup still matches.

  --dump-asset-identities-v2 is the same probe in the CURRENT key generation
  (question[:200] + topic). A current initiator asks this first and falls back
  to the plain probe when the peer's binary refuses the flag as unknown.

Exit status:
  0  the session succeeded (including full convergence: 0 imported)
  1  any failure — an undeclared or unreachable peer, a refused row, a
     failed import. The error names its own cause; it is never silent.

This verb is MANUAL BY DESIGN: no timer, no daemon, no loop, and no store
triggers it. One invocation runs one session and exits.`

// memorySyncProg is this verb's spelling, used by every message the file
// prints (Rule 1b: one definition, referenced at every site).
const memorySyncProg = "gopi memory " + tools.MemorySyncVerb

// The flag KEYS this verb admits (the flag parser keys on the name WITHOUT
// its dashes) — Rule 1: a value compared/stored at more than one site is a
// named constant, never a literal typed at each site.
const (
	memorySyncPeerFlagKey       = "peer"
	memorySyncDBFlagKey         = "db"
	memorySyncDryRunFlagKey     = "dry-run"
	memorySyncTimeoutFlagKey    = "timeout"
	memorySyncMaxRowsFlagKey    = "max-rows"
	memorySyncSourceFlagKey     = config.MemorySyncSourceFlagName
	memorySyncServeAssetsFlagKe = tools.MemorySyncServeAssetsFlag
	// memorySyncProbeFlagKey is the PEER-SIDE identity probe (the increment's
	// read-only leg). It prints this node's identity digest on stdout and
	// imports nothing, so an initiator can size its patch to the difference.
	memorySyncProbeFlagKey = tools.AssetPeerIdentityProbeFlag
	// memorySyncProbeV2FlagKey is the CURRENT-generation identity probe (v2:
	// question+topic). The plain probe key above answers in the LEGACY
	// generation (question-only) so an OLD binary's initiator keeps matching;
	// a current initiator asks for this one first.
	memorySyncProbeV2FlagKey = tools.AssetPeerIdentityProbeV2Flag
	// The two DIRECTION keys are the tools layer's own mode spellings
	// (Rule 14: the flag word, the whitelist-independent mode value and the
	// usage text are one decision — AssetSyncModePush is what `--push`
	// selects, so the flag cannot drift from the mode it names).
	memorySyncPushFlagKey = tools.AssetSyncModePush
	memorySyncPullFlagKey = tools.AssetSyncModePull
)

// The DASHED spellings, derived from the keys (Rule 13: the two halves of one
// capability cannot drift apart) — used where a MESSAGE names a flag.
const (
	memorySyncPushFlagWord = argvFlagPrefix + memorySyncPushFlagKey
	memorySyncPullFlagWord = argvFlagPrefix + memorySyncPullFlagKey
	memorySyncPeerFlagWord = argvFlagPrefix + memorySyncPeerFlagKey
)

// runMemorySync parses this verb's flags and runs the session (or the peer's
// serve handler). It owns its own -h/--help so the group page is never
// printed in place of this one.
func runMemorySync(args []string) {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Print(memorySyncUsage)
			os.Exit(0)
		}
	}
	fs := newMemoryFlagSet()
	// STRICT admission: the flags the page documents are exactly the flags
	// this verb accepts, so `--pus` is refused instead of silently running a
	// BIDIRECTIONAL session — this verb's whole point is that the operator
	// picks a direction.
	for _, name := range []string{
		memorySyncPeerFlagKey, memorySyncDBFlagKey, memorySyncDryRunFlagKey,
		memorySyncPushFlagKey, memorySyncPullFlagKey, memorySyncTimeoutFlagKey,
		memorySyncMaxRowsFlagKey, memorySyncSourceFlagKey,
		memorySyncServeAssetsFlagKe, memorySyncProbeFlagKey, memorySyncProbeV2FlagKey,
	} {
		fs.expect(name)
	}
	for _, name := range []string{
		memorySyncDryRunFlagKey, memorySyncPushFlagKey,
		memorySyncPullFlagKey, memorySyncServeAssetsFlagKe, memorySyncProbeFlagKey,
		memorySyncProbeV2FlagKey,
	} {
		fs.boolean(name)
	}
	positional, err := fs.parse(args)
	if err != nil {
		memorySyncDie("%v", err)
	}
	if len(positional) > 0 {
		memorySyncDie("unexpected argument %q", positional[0])
	}
	dbPath := fs.get(memorySyncDBFlagKey)
	if err := tools.SetMemoryDBPath(dbPath); err != nil {
		fmt.Fprintf(os.Stderr, "%s: --%s: %v\n", memorySyncProg, memorySyncDBFlagKey, err)
		os.Exit(1)
	}
	if fs.has(memorySyncServeAssetsFlagKe) {
		runMemoryAssetsServe(dbPath)
		return
	}
	if fs.has(memorySyncProbeV2FlagKey) {
		runMemoryAssetsIdentityProbeVersion(dbPath, tools.AssetIdentityKeyVersion)
		return
	}
	if fs.has(memorySyncProbeFlagKey) {
		runMemoryAssetsIdentityProbe(dbPath)
		return
	}
	peer := strings.TrimSpace(fs.get(memorySyncPeerFlagKey))
	if peer == "" {
		memorySyncDie("--%s <alias> is required (or --%s for the peer side)",
			memorySyncPeerFlagKey, memorySyncServeAssetsFlagKe)
	}
	// The whitelist gate, BEFORE any leg exists, and with the LEGAL VALUES
	// spelled out: the tools layer refuses an undeclared peer on its own (it
	// is the enforcement point, `RequireDeclaredAssetPeer`), but a refusal
	// that names what is wrong and not what would have worked sends the
	// operator to the settings file blind (Rule 15).
	if err := memorySyncRequireDeclaredPeer(peer); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", memorySyncProg, err)
		os.Exit(1)
	}
	// EVERY flag is VALIDATED before any branch runs, and that order is
	// deliberate: `--dry-run` returns early, so a validation placed after it
	// silently SKIPS the flags a dry run does not itself use. Measured
	// 2026-11-06 on this very branch: `--dry-run --timeout 0` exited 0 and
	// printed a normal report, while the same value without `--dry-run` exited
	// 1 — one flag set, two verdicts, and the lenient one is the run that looks
	// like a rehearsal. (Rule 15: a malformed value is an error, and a
	// rehearsal that hides a refusal is worse than no rehearsal.)
	mode, err := memorySyncDirection(fs)
	if err != nil {
		memorySyncDie("%v", err)
	}
	if err := applyMemorySyncTimeout(fs); err != nil {
		memorySyncDie("%v", err)
	}
	if err := applyMemorySyncMaxRows(fs); err != nil {
		memorySyncDie("%v", err)
	}
	if err := applyMemorySyncSource(fs); err != nil {
		memorySyncDie("%v", err)
	}
	if fs.has(memorySyncDryRunFlagKey) {
		runMemoryAssetsDryRun(peer, dbPath)
		return
	}
	stats, err := tools.MemoryAssetsPeerSessionMode(peer, nil, dbPath, mode)
	// A mid-corpus import failure returns BOTH a partial tally and the error:
	// report what landed, then fail loudly (Rule 15 — an operator must be able
	// to tell a 0-row failure from a 99%-applied one).
	if stats != nil {
		printMemoryAssetSession(stats)
		printMemorySyncCapped(stats, mode)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", memorySyncProg, err)
		os.Exit(1)
	}
}

// memorySyncDie reports a usage error with the page and exits 1 (the shape
// every refusal here uses: the cause, then the flags that would have worked).
func memorySyncDie(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "%s: %s\n\n%s", memorySyncProg, fmt.Sprintf(format, args...), memorySyncUsage)
	os.Exit(1)
}

// memorySyncRequireDeclaredPeer is the CLI's own whitelist gate: the phrase
// the tools layer refuses with is authoritative, and this one adds the half a
// refusal needs to be actionable — the peers this node DOES declare. A
// resolution ERROR is carried through verbatim (an unreadable topology must
// never be rendered as "no peers declared": that is a different fact).
func memorySyncRequireDeclaredPeer(peer string) error {
	peers, err := config.ResolveMemoryPeers()
	if err != nil {
		return fmt.Errorf("reading %s: %w", config.MemoryPeersSettingsKey, err)
	}
	for _, p := range peers {
		if p == peer {
			return nil
		}
	}
	if len(peers) == 0 {
		return fmt.Errorf("peer %q is not declared, and this node declares NO memory peers at all — set settings.json %q (or %s) to the ssh alias(es) this node may sync knowledge with",
			peer, config.MemoryPeersSettingsKey, config.MemoryPeersEnv)
	}
	return fmt.Errorf("peer %q is not declared — %q is this node's whole whitelist (%q, or %s for one run); topology is declared, never discovered",
		peer, strings.Join(peers, "|"), config.MemoryPeersSettingsKey, config.MemoryPeersEnv)
}

// memorySyncDirection resolves --push / --pull into the asset channel's
// direction mode. Declaring BOTH is refused (Rule 15 — an ambiguous request
// is an error, not a silent preference for one of them).
func memorySyncDirection(fs *memoryFlagSet) (string, error) {
	push, pull := fs.has(memorySyncPushFlagKey), fs.has(memorySyncPullFlagKey)
	if push && pull {
		return "", fmt.Errorf("%s and %s are mutually exclusive (omit both for one bidirectional session)",
			memorySyncPushFlagWord, memorySyncPullFlagWord)
	}
	if push {
		return tools.AssetSyncModePush, nil
	}
	if pull {
		return tools.AssetSyncModePull, nil
	}
	return tools.AssetSyncModeBoth, nil
}

// applyMemorySyncTimeout exports --timeout (seconds) into the ONE channel the
// tools layer reads (Rule 2: the CLI and the env knob share a single reader,
// so the tools layer keeps its existing signature). Absent flag → nothing is
// exported, so an operator's own exported value still decides.
func applyMemorySyncTimeout(fs *memoryFlagSet) error {
	if !fs.has(memorySyncTimeoutFlagKey) {
		return nil
	}
	raw := strings.TrimSpace(fs.get(memorySyncTimeoutFlagKey))
	secs, err := strconv.Atoi(raw)
	if err != nil || secs <= 0 {
		return fmt.Errorf("--%s %q is not a positive number of seconds", memorySyncTimeoutFlagKey, raw)
	}
	if err := os.Setenv(config.MemorySyncTimeoutEnv, strconv.Itoa(secs)); err != nil {
		return fmt.Errorf("--%s: %w", memorySyncTimeoutFlagKey, err)
	}
	return nil
}

// memorySyncMaxRowsDefaultText renders the cap's default for the help page —
// derived from the constant, never typed (Rule 13: the page and the resolver
// cannot drift).
var memorySyncMaxRowsDefaultText = strconv.Itoa(config.MemorySyncMaxRowsDefault)

// applyMemorySyncMaxRows exports --max-rows into the ONE channel the tools
// layer reads (the --timeout precedent, Rule 2: one reader,
// config.ResolveMemorySyncMaxRows). Absent flag → nothing is exported, so an
// operator's own GOPI_MEMORY_SYNC_MAX_ROWS or settings key still decides.
//
// It parses with config.ParseMemorySyncMaxRowsFlag, the SAME predicate the env
// channel uses, so `--max-rows 0` and `GOPI_MEMORY_SYNC_MAX_ROWS=0` are ONE
// refusal rather than two.
func applyMemorySyncMaxRows(fs *memoryFlagSet) error {
	if !fs.has(memorySyncMaxRowsFlagKey) {
		return nil
	}
	n, err := config.ParseMemorySyncMaxRowsFlag(fs.get(memorySyncMaxRowsFlagKey))
	if err != nil {
		return err
	}
	if err := os.Setenv(config.MemorySyncMaxRowsEnv, strconv.Itoa(n)); err != nil {
		return fmt.Errorf("--%s: %w", memorySyncMaxRowsFlagKey, err)
	}
	return nil
}

// applyMemorySyncSource exports --source into the ONE channel the tools layer
// reads (config.ResolveMemorySyncSource — the --max-rows precedent, Rule 2).
// Absent flag → nothing is exported, so an operator's own GOPI_MEMORY_SYNC_SOURCE
// or settings key still decides.
//
// It parses with config.ParseMemorySyncSourceFlag, the SAME predicate the env
// channel uses, so `--source a,b` and `GOPI_MEMORY_SYNC_SOURCE=a,b` are ONE
// refusal rather than two.
func applyMemorySyncSource(fs *memoryFlagSet) error {
	if !fs.has(memorySyncSourceFlagKey) {
		return nil
	}
	tag, err := config.ParseMemorySyncSourceFlag(fs.get(memorySyncSourceFlagKey))
	if err != nil {
		return err
	}
	if err := os.Setenv(config.MemorySyncSourceEnv, tag); err != nil {
		return fmt.Errorf("--%s: %w", memorySyncSourceFlagKey, err)
	}
	return nil
}

// memorySyncContinueArgs renders the command that continues a CAPPED session,
// with the SAME direction and peer it was run with. It is derived from the
// arguments actually in force (mode + peer), so the line an operator copies
// cannot name a different session from the one that stopped early.
//
// The cap itself is left OUT on purpose: the next run inherits the same
// channel that set it this time (the flag-published env, an exported env, or
// the settings key), so repeating the printed command continues with the same
// budget instead of silently reverting to the default.
func memorySyncContinueArgs(peer, mode string) string {
	args := memorySyncProg + " " + argvFlagPrefix + memorySyncPeerFlagKey + " " + peer
	switch mode {
	case tools.AssetSyncModePush:
		args += " " + memorySyncPushFlagWord
	case tools.AssetSyncModePull:
		args += " " + memorySyncPullFlagWord
	}
	return args
}

// printMemorySyncCapped prints the honest "stopped early" line: how many rows
// this session shipped, how many eligible rows remain, and the command that
// continues. A capped session that printed only its success would be
// indistinguishable from a converged one — the silent-shortfall shape Rule 15
// forbids, and the whole reason an operator could not tell 55% from 100% in
// the measured failure.
//
// It goes to STDOUT (not stderr): this is the session's OUTCOME, not a
// warning, and it is the line a wrapper script wants to read.
func printMemorySyncCapped(s *tools.MemoryAssetSyncStats, mode string) {
	if s == nil || !s.Capped {
		return
	}
	fmt.Printf("sync %s: CAPPED at %d row(s) — this session did NOT converge; %d eligible row(s) remain\n",
		s.Peer, s.MaxRows, s.RemainingRows)
	fmt.Printf("sync %s: continue with `%s` (raise the budget with %s N or %s=N)\n",
		s.Peer, memorySyncContinueArgs(s.Peer, mode), argvFlagPrefix+memorySyncMaxRowsFlagKey, config.MemorySyncMaxRowsEnv)
}

// memoryServeAssetsOrphanPollInterval is how often the peer side re-reads its
// own parent. 2s is the granularity at which an abandoned import notices it
// was abandoned — small enough to be a handful of rows of wasted work, large
// enough to be free (one getppid per tick).
const memoryServeAssetsOrphanPollInterval = 2 * time.Second

// memoryServeAssetsContext returns the cancellation channel the peer-side
// import runs under, and the func that releases it.
//
// WHY IT EXISTS — measured, not anticipated (row 01a1df33, 2026-11-15): an
// initiator's leg was killed at 120s; on the peer, `--serve-assets` kept
// running 12m33s / 8m24s CPU with PPid=1, holding the ledger's WAL WRITE lock
// and producing ZERO rows. Two facts made that possible, and this closes both:
//
//  1. `io.ReadAll(os.Stdin)` has already returned by the time the import
//     starts (the whole patch arrives up front), so nothing watches the
//     connection during the expensive part — reading stdin again would see EOF
//     immediately, not death.
//  2. The import loop never consulted the context it was given.
//
// So the death signal has to come from somewhere that still exists at that
// moment:
//   - a terminating SIGNAL on THIS process (sshd's channel close normally
//     delivers SIGHUP) — the ordinary path;
//   - and the ORPHAN condition: the parent that would have signalled us is
//     already GONE, so no signal will ever arrive. That is exactly the measured
//     shape (PPid=1), and it is why the poll below is not redundant.
//
// An orphan is noticed by OUR OWN pid's parent changing. Nothing is signalled,
// nothing else is touched (Rule 42): the process stops ITSELF.
func memoryServeAssetsContext() (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, signalrec.GracefulStopSignals()...)
	startParent := os.Getppid()
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(memoryServeAssetsOrphanPollInterval)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case sig := <-sigCh:
				fmt.Fprintf(os.Stderr, "%s: --%s: %v — stopping the import at the next batch boundary\n",
					memorySyncProg, memorySyncServeAssetsFlagKe, sig)
				cancel()
				return
			case <-tick.C:
				// A parent that disappears cannot signal us; the initiator's
				// ssh leg is what died, and its death is reparenting.
				if startParent != 1 && os.Getppid() != startParent {
					fmt.Fprintf(os.Stderr, "%s: --%s: the initiator is gone (parent %d → %d, reparented) — stopping the import\n",
						memorySyncProg, memorySyncServeAssetsFlagKe, startParent, os.Getppid())
					cancel()
					return
				}
			}
		}
	}()
	stop := func() {
		close(done)
		signal.Stop(sigCh)
		cancel()
	}
	return ctx, stop
}

// runMemoryAssetsServe is the peer-side handler (ssh'd by an initiator):
// stdin = the initiator's export; stdout = our reply export. Nothing else on
// stdout (stdin/stdout IS the protocol); a failure is reported on stderr and
// exits non-zero, so the initiator reads it as a failed leg rather than as an
// empty (and therefore "peer had nothing") reply.
func runMemoryAssetsServe(dbPath string) {
	body, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: --%s: read stdin: %v\n", memorySyncProg, memorySyncServeAssetsFlagKe, err)
		os.Exit(1)
	}
	// From here the connection is no longer the liveness signal (stdin is at
	// EOF by construction) — the ctx is (see memoryServeAssetsContext).
	ctx, stop := memoryServeAssetsContext()
	defer stop()
	out, err := tools.MemoryAssetsServeRemoteCtx(ctx, body, dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: --%s: %v\n", memorySyncProg, memorySyncServeAssetsFlagKe, err)
		os.Exit(1)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		fmt.Fprintf(os.Stderr, "%s: --%s: write reply: %v\n", memorySyncProg, memorySyncServeAssetsFlagKe, err)
		os.Exit(1)
	}
	if _, err := os.Stdout.Write([]byte("\n")); err != nil {
		fmt.Fprintf(os.Stderr, "%s: --%s: write reply: %v\n", memorySyncProg, memorySyncServeAssetsFlagKe, err)
		os.Exit(1)
	}
}

// runMemoryAssetsDryRun reports the local push size without the ssh leg. The
// whitelist check still runs inside tools.MemoryAssetsDryRun: a report-only
// mode is not a licence to size a transfer toward an undeclared host.
func runMemoryAssetsDryRun(peer, dbPath string) {
	patch, exportStats, report, err := tools.MemoryAssetsDryRun(peer, nil, dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", memorySyncProg, err)
		os.Exit(1)
	}
	// "of N" is the ELIGIBLE total: what this session would carry plus what the
	// cap left for the next one plus what the peer already holds. Omitting the
	// capped remainder made the line read "8 of 24925" for a store of 28861 —
	// a total that is not the store's and not the session's (Rule 15: a number
	// an operator budgets against must be the number it claims to be).
	full := len(patch.Rows) + skippedIdentical(exportStats) + remainingRows(exportStats)
	fmt.Printf("dry-run %s→%s: push would carry %d row(s) of %d eligible row(s) (local non-node rows; anti-reflow excludes node:* imports)\n",
		syncAssetsSelfName(), peer, len(patch.Rows), full)
	// The increment's two facts: how many identities the peer reported, and how
	// many rows that skipped. A degraded run prints its reason on stderr — the
	// numbers above are then the FULL store, which the line makes explicit.
	fmt.Printf("dry-run increment: peer_identities=%d skipped_already_known=%d\n",
		report.PeerIdentities, skippedIdentical(exportStats))
	if report.IncrementDegraded {
		fmt.Fprintf(os.Stderr, "%s\n", tools.AssetIdentitiesDegradedLine(peer, errors.New(report.IncrementReason)))
	}
	// A dry run answers "what would THIS session carry", so a cap that would
	// truncate it belongs in the answer — with the same continue-line the real
	// run prints. Without this the rehearsal would keep reporting the whole
	// eligible corpus (measured: it said 5 rows only because the cap was already
	// wired, and said nothing about the 24699 it was leaving behind).
	printMemorySyncCapped(report, "")
}

// remainingRows reads the cap's remainder, tolerating a nil stats (same reason
// as skippedIdentical).
func remainingRows(s *tools.SyncExportStats) int {
	if s == nil {
		return 0
	}
	return s.Remaining
}

// skippedIdentical reads the increment's counter, tolerating a nil stats
// (SyncExport always returns one, but a caller reading a nil must not panic).
func skippedIdentical(s *tools.SyncExportStats) int {
	if s == nil {
		return 0
	}
	return s.SkippedIdentical
}

// runMemoryAssetsIdentityProbe is the PEER side of the increment: it prints
// this node's identity digest on stdout (one entry per line) and imports
// nothing. It never reads stdin and never opens a leg of its own — an
// initiator ssh's it, exactly like --serve-assets.
//
// Nothing else goes to stdout (stdout IS the protocol); a refusal is on stderr
// with a non-zero exit, so the initiator reads a failure rather than an empty
// digest that would mean "the peer holds nothing".
func runMemoryAssetsIdentityProbe(dbPath string) {
	// The plain probe answers in the LEGACY key generation (question-only):
	// that is the digest an OLD initiator (pre-v2 binary) expects, and its
	// lookup hashes question[:200] alone. A current initiator asks
	// --dump-asset-identities-v2 instead.
	runMemoryAssetsIdentityProbeVersion(dbPath, tools.AssetIdentityLegacyKeyVersion)
}

// runMemoryAssetsIdentityProbeVersion is the probe for one key generation:
// v1 (legacy, question-only) or v2 (AssetIdentityKeyVersion, question+topic).
func runMemoryAssetsIdentityProbeVersion(dbPath string, keyVersion int) {
	flagKey := memorySyncProbeFlagKey
	if keyVersion == tools.AssetIdentityKeyVersion {
		flagKey = memorySyncProbeV2FlagKey
	}
	digest, count, err := tools.LocalAssetIdentityDigestVersion(dbPath, keyVersion)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: --%s: %v\n", memorySyncProg, flagKey, err)
		os.Exit(1)
	}
	if _, err := io.WriteString(os.Stdout, digest); err != nil {
		fmt.Fprintf(os.Stderr, "%s: --%s: write digest: %v\n", memorySyncProg, flagKey, err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "%s: --%s: %d identit(ies)\n", memorySyncProg, flagKey, count)
}

// syncAssetsSelfName returns this node's display name (GOPI_SYNC_NODE override
// or hostname) for the dry-run header.
func syncAssetsSelfName() string {
	if n := strings.TrimSpace(os.Getenv("GOPI_SYNC_NODE")); n != "" {
		return n
	}
	host, _ := os.Hostname() //stylegate:ignore host name is a display label; a failure leaves it empty and nothing downstream breaks
	return host
}

// printMemoryAssetSession renders one session's outcome. A one-way --push run
// has no local pull tally: it reports the rows NOT applied instead of a zero
// tally that would read as "nothing came back" (Rule 15).
func printMemoryAssetSession(s *tools.MemoryAssetSyncStats) {
	// The increment's own line, printed FIRST and unconditionally: whether the
	// session shipped the difference or the whole store is the fact an operator
	// reads this command for, and a degraded run must never look incremental.
	if s.IncrementDegraded {
		fmt.Fprintf(os.Stderr, "%s\n", tools.AssetIdentitiesDegradedLine(s.Peer, errors.New(s.IncrementReason)))
	}
	if s.PeerIdentities > 0 || s.SkippedIdentical > 0 {
		fmt.Printf("sync %s: increment peer_identities=%d exported=%d skipped_already_known=%d\n",
			s.Peer, s.PeerIdentities, s.ExportedRows, s.SkippedIdentical)
	}
	pull := s.PullStats
	if pull == nil {
		fmt.Printf("sync %s: mode=%s pushed=%d pull{skipped=%d} (%.1fs, bound=%.0fs)\n",
			s.Peer, s.Mode, s.PushedRows, s.PullSkippedRows, s.DurationSec, s.TimeoutSec)
		// A --push leg does not apply the reply locally, so the PEER's import
		// tally never reaches the pull branch below. Report it here or it is
		// lost: without it `pushed=16` read as progress while the peer stored
		// 0 rows (measured 2026-12-26 — imported=0 deduped=16, four runs
		// identical, and the CLI said nothing; Rule 15 forbids a silent zero).
		printPeerImportTally(s.Peer, s.PeerImport)
		return
	}
	// rows=committed/total and batches/failed name the BATCHED apply: the peer
	// ledger is write-locked per batch, so these are also the numbers that say
	// how far a failed run got. body_differing names the deduped rows whose
	// ANSWER was not stored (the exact-key fold kept the existing row).
	fmt.Printf("sync %s: mode=%s pushed=%d pull{imported=%d existing=%d deduped=%d body_differing=%d refused=%d skipped_by_lease=%d rows=%d/%d batches=%d failed=%d} (%.1fs, bound=%.0fs)\n",
		s.Peer, s.Mode, s.PushedRows, pull.Imported, pull.Existing, pull.Deduped, pull.BodyDiffering, pull.Refused,
		pull.SkippedByLease, pull.RowsCommitted, pull.TotalRows, pull.Batches, pull.BatchesFailed, s.DurationSec, s.TimeoutSec)
	// The PEER's own tally of the patch we sent: in a bidirectional session the
	// pull line carries OUR import, never the peer's, so without this the peer
	// could fold every row we sent and the report would still read as a clean
	// sync. Printed unconditionally (nil = the peer reported none — said so,
	// never folded into a zero).
	printPeerImportTally(s.Peer, s.PeerImport)
	if pull.SkippedByLease > 0 {
		// The corpus was NOT imported because another process holds this
		// (peer, database) import lease. Say it on the report line's own face —
		// a zero-row pull that stays silent is indistinguishable from a clean
		// sync, and that is exactly the confusion this lease exists to end.
		fmt.Printf("sync %s: skipped %d row(s) — this batch is already being imported by %s\n",
			s.Peer, pull.SkippedByLease, pull.LeaseOwner)
	}
	for _, e := range pull.Errors {
		fmt.Fprintf(os.Stderr, "  %s\n", e)
	}
}

// printPeerImportTally reports the PEER's own import tally on the initiator's
// console, UNCONDITIONALLY (Rule 15: no silent zero).
//
// THE DEFECT THIS CLOSES (measured 2026-12-26, sager→hp): the printer only said
// something when the peer skipped rows for a lease, so a peer that folded all
// 16 rows we sent by similarity dedup produced a bare `pushed=16` and nothing
// else — four identical runs, no row ever stored, and the operator had to ssh
// the peer's --serve-assets to learn `imported=0 deduped=16`. The tally is the
// one number that answers "did this push move any knowledge?", and an ABSENT
// tally (an older peer) is stated as unknown rather than folded into zero.
func printPeerImportTally(peer string, tally *tools.SyncImportTally) {
	if tally == nil {
		fmt.Printf("sync %s: peer import tally not reported (peer did not return one — row counts unknown)\n", peer)
		return
	}
	fmt.Printf("sync %s: peer import{imported=%d existing=%d deduped=%d refused=%d skipped_by_lease=%d}\n",
		peer, tally.Imported, tally.Existing, tally.Deduped, tally.Refused, tally.SkippedByLease)
	if tally.SkippedByLease > 0 {
		fmt.Printf("sync %s: peer skipped %d row(s) — this batch is already being imported by %s\n",
			peer, tally.SkippedByLease, tally.LeaseOwner)
	}
}
