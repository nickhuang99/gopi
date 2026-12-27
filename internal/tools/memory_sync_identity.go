// Package tools — memory_sync_identity.go: the PEER IDENTITY DIGEST that makes
// the asset channel incremental.
//
// The problem this closes (measured 2026-11-15 on a live pair): `SyncExport`
// has a `SinceUnix` filter, but every production call site passed only
// `DBPath`, so each session exported the WHOLE local knowledge base and the
// peer then probed every row one question at a time. On a converged pair that
// is ~30k rows shipped to discover a 94-row difference.
//
// WHY THE INCREMENT IS AN IDENTITY SET AND NOT A TIME WATERMARK — measured,
// and the measurement is the whole reason this file looks the way it does:
// a peer's `distilled_at` is stamped by the RECEIVING node at import time
// (`memory.go`'s insert path writes `time.Now().Unix()`), and the peer also
// writes rows of its OWN. So the peer's full-table `max(distilled_at)` is
// raised by rows we never sent: on the measured pair it sat at 21:12:29 while
// our newest row the peer actually held was 21:09:51, and filtering with it
// would have dropped 72 of the 94 genuinely-missing rows — 23% recall, i.e. a
// filter that "saves 99.9%" precisely because it loses the work.
//
// The identity digest has no such failure mode. It is the SAME key the import
// probe already uses (`substr(question,1,?)` with `dedupQuestionRunes`), so
// "the peer already has this row" means exactly what it has always meant, and
// a row the peer does not hold can never be filtered out. Nothing here is
// persisted (Rule 35): the digest is fetched from the live peer on every run
// and discarded when the run ends.
package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// AssetIdentityDigestBytes is the width of one digest entry on the wire: the
// first 8 bytes of sha256(identity key). 8 bytes is not a security boundary —
// it is a collision budget: at 30k identities the birthday probability is
// ~2.4e-11, and a collision only means one row is treated as already-present
// by a peer that holds a different row with the same prefix, which the import
// probe then catches (the probe is the authority; the digest only sizes the
// patch).
const AssetIdentityDigestBytes = 8

// assetIdentityDigestEncoding is base64's raw URL alphabet: fixed width per
// entry, no character that needs shell quoting, so the peer can print one
// entry per line and the initiator can read the stream verbatim.
var assetIdentityDigestEncoding = base64.RawURLEncoding

// AssetIdentityKeyVersion is the generation of the identity KEY this binary
// computes (assetIdentityKeyV2). It is a MARKER, not a wire field: the wire
// stays width-8 base64 digests and `syncPatchVersion` stays 1, because the
// digest bytes and the patch envelope did not change shape at all — only what
// was hashed into them did. The generation rides out-of-band (which probe flag
// a peer answered, and the optional known_identities_version patch field) so a
// digest set is ALWAYS interpreted with the one key generation that produced
// it — never mixed (see AssetIdentitySet.KeyVersion).
//
// Generation history:
//
//	v1 (AssetIdentityLegacyKeyVersion) — sha256(question[:200]): the key the
//	  old binary (hp, v0.5.4-345-gba686367) computes. Question-only, so two
//	  rows sharing a 200-rune question prefix under DIFFERENT topics collapse.
//	v2 (AssetIdentityKeyVersion) — sha256(question[:200] + topic): the
//	  question content stays first (dominant) and the topic is appended with
//	  NO length prefix, so the digest of a row is still a pure function of the
//	  two columns the import probe uses — and it can never be confused with a
//	  v1 digest of the same row (the topic suffix changes the hash input).
const AssetIdentityKeyVersion = 2

// AssetIdentityLegacyKeyVersion is generation v1: the question-only key the
// old binary computes. A set parsed off an unversioned/legacy stream is
// looked up with THIS generation and nothing else.
const AssetIdentityLegacyKeyVersion = 1

// AssetIdentityKey returns the identity of a knowledge row: question content
// dominant (`question[:dedupQuestionRunes]` FIRST) with the topic appended
// after it, NO length prefix (v2, AssetIdentityKeyVersion).
//
// WHY question-first and topic-appended (chosen over the len-prefixed
// `len(topic):topic+question` that 6126dc11 introduced): the import probe and
// the store's exact dedup key ARE (question[:200], topic); the digest must
// agree with them and must also be computable by the older generation for a
// peer that only speaks v1. Putting the question first keeps the v2 key a
// strict extension of the v1 text — appending the topic can never collide a
// v2 key with an unrelated v1 one, and a row with an empty topic hashes
// identically in both generations (which is the one case where the two
// identities genuinely ARE the same thing).
func AssetIdentityKey(topic, question string) string {
	return truncateRunes(question, dedupQuestionRunes) + topic
}

// assetIdentityLegacyKey is generation v1's key: the question-only prefix the
// old binary (hp) computes. Kept as its own named function so a v1 lookup can
// never be written by accident as a v2 computation (the mixing hazard this
// file's AssetIdentityKeyVersion exists to prevent).
func assetIdentityLegacyKey(question string) string {
	return truncateRunes(question, dedupQuestionRunes)
}

// AssetIdentityDigest folds one v2 identity key into its wire form.
func AssetIdentityDigest(topic, question string) string {
	return assetIdentityDigestOf(AssetIdentityKey(topic, question))
}

// assetIdentityLegacyDigest folds one v1 identity key into its wire form —
// byte-identical to what the old binary prints for that question.
func assetIdentityLegacyDigest(question string) string {
	return assetIdentityDigestOf(assetIdentityLegacyKey(question))
}

// assetIdentityDigestOf is the ONE hash-to-wire step both generations share:
// the first AssetIdentityDigestBytes of sha256(key), base64url. One function so
// the two generations can never drift in width or encoding (Rule 14).
func assetIdentityDigestOf(key string) string {
	sum := sha256.Sum256([]byte(key))
	return assetIdentityDigestEncoding.EncodeToString(sum[:AssetIdentityDigestBytes])
}

// AssetIdentityPair is one row identity as the digest renders it: the same two
// columns AssetIdentityDigest reads.
type AssetIdentityPair struct {
	Topic    string
	Question string
}

// AssetIdentitySet is the peer's known-identity set, as read off the wire.
type AssetIdentitySet struct {
	// Digests holds every entry the peer reported.
	Digests map[string]struct{}
	// Lines is how many entries the peer printed (a count that disagrees with
	// len(Digests) means the stream carried a duplicate, which is harmless but
	// worth stating rather than hiding).
	Lines int
	// KeyVersion is the identity-key generation that PRODUCED every digest in
	// this set: AssetIdentityLegacyKeyVersion (v1, question-only) or
	// AssetIdentityKeyVersion (v2, question+topic). Has() looks up with THIS
	// generation and nothing else — mixing the two computations inside one set
	// is what would make a legacy set useless (every v1 digest would look like
	// an unknown row) and a union set dangerous (a v1 match could mask a row a
	// v2 peer does not hold). A zero value means "unset" and is treated as v1
	// by the callers that receive it off an unversioned wire.
	KeyVersion int
}

// Count is the number of distinct identities the peer reported.
func (s *AssetIdentitySet) Count() int {
	if s == nil {
		return 0
	}
	return len(s.Digests)
}

// Has reports whether the peer already holds this row's identity, using the
// key generation that produced the set.
func (s *AssetIdentitySet) Has(topic, question string) bool {
	if s == nil || len(s.Digests) == 0 {
		return false
	}
	var d string
	if s.KeyVersion == AssetIdentityLegacyKeyVersion {
		d = assetIdentityLegacyDigest(question)
	} else {
		d = AssetIdentityDigest(topic, question)
	}
	_, ok := s.Digests[d]
	return ok
}

// ParseAssetIdentityDigest reads the peer's line-oriented v2 digest stream.
// A malformed line is an ERROR, never a silently-dropped entry: dropping one
// entry makes the peer look emptier than it is, which re-sends rows (harmless)
// — but dropping a line we failed to parse could also be a truncated stream,
// and a truncated digest read as complete would filter out rows the peer does
// not hold. Refusing is the only reading that cannot lose data.
func ParseAssetIdentityDigest(stream []byte) (*AssetIdentitySet, error) {
	return parseAssetIdentityDigestVersion(stream, AssetIdentityKeyVersion)
}

// ParseAssetIdentityLegacyDigest reads a v1 (question-only) digest stream —
// what an old binary prints — and tags the set with the legacy key version so
// Has() looks up with v1 keys.
func ParseAssetIdentityLegacyDigest(stream []byte) (*AssetIdentitySet, error) {
	return parseAssetIdentityDigestVersion(stream, AssetIdentityLegacyKeyVersion)
}

func parseAssetIdentityDigestVersion(stream []byte, keyVersion int) (*AssetIdentitySet, error) {
	set := &AssetIdentitySet{Digests: make(map[string]struct{}), KeyVersion: keyVersion}
	for i, line := range strings.Split(string(stream), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) != assetDigestWireLen() {
			return nil, fmt.Errorf("identity digest: line %d is %d byte(s), want %d (%q)",
				i+1, len(line), assetDigestWireLen(), line)
		}
		if _, err := assetIdentityDigestEncoding.DecodeString(line); err != nil {
			return nil, fmt.Errorf("identity digest: line %d: %w", i+1, err)
		}
		set.Lines++
		set.Digests[line] = struct{}{}
	}
	return set, nil
}

// assetDigestWireLen is the fixed width of one encoded entry — computed from
// the encoding rather than typed as a literal (Rule 1/13).
func assetDigestWireLen() int {
	raw := make([]byte, AssetIdentityDigestBytes)
	return len(assetIdentityDigestEncoding.EncodeToString(raw))
}

// AssetIdentitySetFromWire builds the exclude-set from a patch's carried
// digest list (the initiator's known identities, as the peer reads them), in
// the CURRENT key generation (AssetIdentityKeyVersion). An EMPTY or absent
// list yields a nil set, which callers treat as "no filtering" — the
// pre-existing full-export behaviour.
func AssetIdentitySetFromWire(digests []string) *AssetIdentitySet {
	return AssetIdentitySetFromWireVersion(digests, AssetIdentityKeyVersion)
}

// AssetIdentitySetFromWireVersion is AssetIdentitySetFromWire for a digest list
// whose key generation is known (the patch's optional known_identities_version
// field — absent/0 means the LEGACY generation, because that is what an old
// binary's digests are).
func AssetIdentitySetFromWireVersion(digests []string, keyVersion int) *AssetIdentitySet {
	if len(digests) == 0 {
		return nil
	}
	set := &AssetIdentitySet{Digests: make(map[string]struct{}, len(digests)), KeyVersion: keyVersion}
	for _, d := range digests {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		set.Lines++
		set.Digests[d] = struct{}{}
	}
	if len(set.Digests) == 0 {
		return nil
	}
	return set
}

// assetIdentityKeyVersionFromWire resolves the optional
// known_identities_version patch field to a key generation. ABSENT (0) is the
// legacy generation: a binary that predates the field hashes question[:200]
// alone, so its digests can only be read with v1 keys. A value that is neither
// 0/v1 nor v2 is REFUSED by name rather than silently reinterpreted as the
// current generation (Rule 15: a generation we do not know is a set we cannot
// look up).
func assetIdentityKeyVersionFromWire(v int) (int, error) {
	switch v {
	case 0, AssetIdentityLegacyKeyVersion:
		return AssetIdentityLegacyKeyVersion, nil
	case AssetIdentityKeyVersion:
		return AssetIdentityKeyVersion, nil
	}
	return 0, fmt.Errorf("known_identities_version %d is not a key generation this binary knows (want %d or %d)",
		v, AssetIdentityLegacyKeyVersion, AssetIdentityKeyVersion)
}

// WireAssetIdentityDigest renders a digest set as the list a patch carries.
// Sorted so one run's payload is reproducible.
func WireAssetIdentityDigest(set *AssetIdentitySet) []string {
	if set == nil || len(set.Digests) == 0 {
		return nil
	}
	out := make([]string, 0, len(set.Digests))
	for d := range set.Digests {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// SortedAssetIdentityDigest renders a digest set as the peer's own line
// stream, in the v2 generation (AssetIdentityKeyVersion). Both sides share
// this so a locally-composed digest and an ssh'd one are byte-identical (that
// equality is what the offline test asserts).
func SortedAssetIdentityDigest(pairs []AssetIdentityPair) string {
	return sortedAssetIdentityDigestVersion(pairs, AssetIdentityKeyVersion)
}

// SortedAssetIdentityLegacyDigest renders the v1 (question-only) line stream —
// the digest an OLD binary prints for the same rows. Kept as its own function
// so a test can synthesise exactly what a legacy peer emits without ever
// mixing the two key computations.
func SortedAssetIdentityLegacyDigest(pairs []AssetIdentityPair) string {
	return sortedAssetIdentityDigestVersion(pairs, AssetIdentityLegacyKeyVersion)
}

func sortedAssetIdentityDigestVersion(pairs []AssetIdentityPair, keyVersion int) string {
	digests := make([]string, 0, len(pairs))
	for _, p := range pairs {
		if keyVersion == AssetIdentityLegacyKeyVersion {
			digests = append(digests, assetIdentityLegacyDigest(p.Question))
		} else {
			digests = append(digests, AssetIdentityDigest(p.Topic, p.Question))
		}
	}
	sort.Strings(digests)
	var b strings.Builder
	for _, d := range digests {
		b.WriteString(d)
		b.WriteString("\n")
	}
	return b.String()
}

// AssetPeerIdentityProbeFlag is the PEER-SIDE flag for the LEGACY (v1,
// question-only) digest: an initiator ssh's
// `gopi memory sync --dump-asset-identities`, which prints the digest an old
// binary would print, so an OLD initiator keeps matching it. It is a probe,
// not a mode — it never writes, never reads stdin, and never opens an ssh leg
// of its own.
const AssetPeerIdentityProbeFlag = "dump-asset-identities"

// AssetPeerIdentityProbeV2Flag is the PEER-SIDE flag for the CURRENT (v2,
// question+topic) digest. A NEW initiator asks for it first; a peer that
// predates it answers `unknown flag` and the initiator falls back to the
// legacy flag (and interprets that stream with the v1 key generation).
//
// The version rides the FLAG, not a header line inside the stream, and that
// is deliberate: a header line would be a 11-byte-format violation to every
// old parser (they refuse any line whose length is not the digest width and
// would DEGRADE to a full export), while a separate flag is simply an unknown
// flag to the old binary — the same "unknown flag" the legacy probe already
// degrades on.
const AssetPeerIdentityProbeV2Flag = "dump-asset-identities-v2"

// assetIdentityProbeRemoteArgv is the ONE ssh argv element that asks the peer
// for its digest (Rule 13: composed from constants, never re-typed).
func assetIdentityProbeRemoteArgv() string {
	return assetIdentityProbeRemoteArgvFor(AssetIdentityKeyVersion)
}

// assetIdentityProbeRemoteArgvFor composes the probe argv for one key
// generation: v2 asks the new flag, v1 the legacy one.
func assetIdentityProbeRemoteArgvFor(keyVersion int) string {
	flag := AssetPeerIdentityProbeV2Flag
	if keyVersion == AssetIdentityLegacyKeyVersion {
		flag = AssetPeerIdentityProbeFlag
	}
	return syncRemoteGopi + " " + CliVerbMemoryGroup + " " + MemorySyncVerb +
		" " + syncFlagPrefixRow + flag
}

// assetIdentityProbeTimeout bounds the probe leg. It is deliberately much
// shorter than the session bound (`MemorySyncTimeoutEnv`, default 900s): a
// probe that cannot answer in seconds is a probe that is not going to answer,
// and the degraded path (full export) costs one round trip, not a hung run.
const assetIdentityProbeTimeout = 120 * time.Second

// assetIdentityProbeHook is the test seam (the established
// syncSSHExchangeHook pattern): tests answer the probe in-process instead of
// ssh'ing, and setting it back to nil restores the real leg. keyVersion is the
// generation the initiator is ASKING for; a fixture that simulates an OLD
// binary answers v2 with the same unknown-flag error a real old binary prints,
// which is what exercises the legacy fallback through the production path.
var assetIdentityProbeHook func(peer string, keyVersion int) ([]byte, error)

// MemoryAssetsPeerIdentities fetches the peer's known-identity digest.
//
// It asks for the CURRENT key generation first (AssetPeerIdentityProbeV2Flag)
// and, if the peer rejects that flag as unknown (an OLD binary, e.g. hp on
// v0.5.4-345-gba686367), falls back to the legacy probe flag
// (AssetPeerIdentityProbeFlag) and parses THAT stream with the v1 key
// generation. The version therefore travels with the ANSWER, so every set is
// looked up with the one generation that produced it — never mixed.
//
// A failure of BOTH legs is NOT fatal to the session: the caller degrades to a
// full export and says so in one line (Rule 15 — degrade loudly). The error is
// returned so the caller can print WHY it degraded; it is never swallowed.
func MemoryAssetsPeerIdentities(peer string, cliPeers []string, dbPath string) (*AssetIdentitySet, error) {
	if err := syncAssetsPeerWhitelisted(peer, cliPeers); err != nil {
		return nil, err
	}
	peer, err := ValidateSSHPeerAlias(peer)
	if err != nil {
		return nil, fmt.Errorf("memsync identities: %w", err)
	}
	stream, v2Err := assetIdentityProbeFetch(peer, AssetIdentityKeyVersion)
	if v2Err == nil {
		return ParseAssetIdentityDigest(stream)
	}
	if !assetIdentityProbeUnknownFlag(v2Err) {
		return nil, v2Err
	}
	// The peer predates the v2 probe flag: ask the legacy one and interpret
	// what comes back with the v1 (question-only) key generation.
	legacy, legacyErr := assetIdentityProbeFetch(peer, AssetIdentityLegacyKeyVersion)
	if legacyErr != nil {
		return nil, legacyErr
	}
	return ParseAssetIdentityLegacyDigest(legacy)
}

// assetIdentityProbeFetch asks the peer (or the test hook) for its digest in
// one key generation.
func assetIdentityProbeFetch(peer string, keyVersion int) ([]byte, error) {
	if assetIdentityProbeHook != nil {
		return assetIdentityProbeHook(peer, keyVersion)
	}
	return assetIdentityProbeSSH(peer, keyVersion)
}

// assetIdentityProbeUnknownFlag reports whether a probe failure is "this peer's
// binary does not know the v2 probe flag" — the one case where falling back to
// the legacy probe is the right answer. Any other failure (ssh down, host key,
// timeout) is NOT a version skew and is returned as-is.
func assetIdentityProbeUnknownFlag(err error) bool {
	if err == nil {
		return false
	}
	txt := err.Error()
	return strings.Contains(txt, AssetPeerIdentityProbeV2Flag) &&
		(strings.Contains(txt, "unknown flag") || strings.Contains(txt, "flag provided but not defined"))
}

// assetIdentityProbeSSH is the real probe leg: one ssh, no stdin body, the
// peer's digest on stdout. keyVersion picks which probe flag asks for it.
func assetIdentityProbeSSH(peer string, keyVersion int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), assetIdentityProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout="+syncSSHConnectTimeout,
		peer,
		assetIdentityProbeRemoteArgvFor(keyVersion))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// The same cross-node version skew the serve leg names: a peer whose
		// gopi predates this flag answers with an unknown-flag error, and the
		// operator needs to be told to upgrade it, not to read a bare exit
		// status.
		if txt := strings.TrimSpace(stderr.String()); txt != "" {
			if syncAssetsStalePeerHint(txt) || strings.Contains(txt, AssetPeerIdentityProbeFlag) ||
				strings.Contains(txt, AssetPeerIdentityProbeV2Flag) {
				return nil, fmt.Errorf("identity probe on %q: %w (stderr: %s)\n%s",
					peer, err, txt, syncAssetsUpgradeHint(peer))
			}
			return nil, fmt.Errorf("identity probe on %q: %w (stderr: %s)", peer, err, txt)
		}
		return nil, fmt.Errorf("identity probe on %q: %w", peer, err)
	}
	return stdout.Bytes(), nil
}

// AssetIdentitiesDegradedLine is the ONE sentence the operator sees when the
// probe could not run and the session therefore streams the whole local store.
// It names the reason and what to do, and it is printed on every degrading run
// (never a silent asymmetry, Rule 15).
func AssetIdentitiesDegradedLine(peer string, cause error) string {
	return fmt.Sprintf("increment unavailable from %q (%v) — exporting the FULL local store this run; "+
		"upgrade %q's gopi to get the identity digest (`ssh %s \"cd <repo> && git pull && go build -o bin/gopi ./cmd/agent\"`)",
		peer, cause, peer, peer)
}

// LocalAssetIdentityDigest renders THIS node's known-identity digest — the
// answer to the peer's probe — in the CURRENT key generation
// (AssetIdentityKeyVersion). It reads the same rows the export would send
// (non-node local rows with a question and an answer), so the digest and the
// export agree on what "a row we hold" means.
//
// A DB that cannot be read is an ERROR, never an empty digest: an empty digest
// tells the initiator "the peer holds nothing", which re-sends everything
// (merely wasteful) — but it would also hide a broken peer, and Rule 15
// forbids a silent failure dressed as an answer.
func LocalAssetIdentityDigest(dbPath string) (string, int, error) {
	return LocalAssetIdentityDigestVersion(dbPath, AssetIdentityKeyVersion)
}

// LocalAssetIdentityDigestVersion is LocalAssetIdentityDigest in a named key
// generation: v2 (question+topic) for a current peer, v1 (question-only) for
// an OLD peer's probe or for the legacy wire list. ONE generation per call —
// the two are never mixed into one stream.
func LocalAssetIdentityDigestVersion(dbPath string, keyVersion int) (string, int, error) {
	switch keyVersion {
	case AssetIdentityLegacyKeyVersion, AssetIdentityKeyVersion:
	default:
		return "", 0, fmt.Errorf("identity digest: unknown key version %d (want %d or %d)",
			keyVersion, AssetIdentityLegacyKeyVersion, AssetIdentityKeyVersion)
	}
	if dbPath == "" {
		dbPath = memoryDBPath()
	}
	ctx := context.Background()
	db, err := openStoreDB(ctx, dbPath)
	if err != nil {
		return "", 0, fmt.Errorf("identity digest: %w", err)
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx,
		`SELECT COALESCE(topic,''), COALESCE(question,'') FROM distilled_qa
		 WHERE COALESCE(question,'') != '' AND COALESCE(answer,'') != ''`)
	if err != nil {
		return "", 0, fmt.Errorf("identity digest: %w", err)
	}
	defer rows.Close()
	var pairs []AssetIdentityPair
	for rows.Next() {
		var p AssetIdentityPair
		if err := rows.Scan(&p.Topic, &p.Question); err != nil {
			return "", 0, fmt.Errorf("identity digest: scan: %w", err)
		}
		pairs = append(pairs, p)
	}
	if err := rows.Err(); err != nil {
		return "", 0, fmt.Errorf("identity digest: %w", err)
	}
	// The ABSORBED identities ride in the same digest: a row the peer consumed
	// by a similarity fold is a row the peer already holds (its knowledge lives
	// under another question), and leaving it out is exactly the permanent
	// re-push this table exists to end. The count reports the rows the digest
	// covers, not the rows stored — the digest is the answer to "what do I
	// already hold", and an absorbed arrival is held.
	absorbed, err := absorbedAssetIdentities(ctx, db)
	if err != nil {
		return "", 0, fmt.Errorf("identity digest: %w", err)
	}
	pairs = append(pairs, absorbed...)
	return sortedAssetIdentityDigestVersion(pairs, keyVersion), len(pairs), nil
}

// ---------------------------------------------------------------------------
// ABSORBED IDENTITIES — the rows the peer CONSUMED by similarity fold.
// ---------------------------------------------------------------------------
//
// THE DEFECT THIS CLOSES (measured 2026-12-26, sager→hp): `gopi memory sync
// --peer hp` pushed the same 16 rows on every run, forever. The peer reported
// `import_stats = {imported:0, existing:1, deduped:16}` — every one of those 16
// rows was folded into a near-identical row that already existed on the peer
// by MemoryStore's trigram-similarity screen, so NOT ONE of them entered
// distilled_qa. The digest was built from distilled_qa alone, so the initiator
// never learned that the peer had already consumed those rows and re-sent them
// every session: an identity-filtered channel whose filter cannot see a row the
// receiver discarded cannot converge.
//
// WHY THE ANSWER IS A RECORD AND NOT A WIDER KEY. A "wider" identity (e.g.
// hashing the whole row) would not help — the peer holds a DIFFERENT row, so
// no key derived from the arrival can equal it. The only fact that makes the
// resend stop is "this arrival was absorbed", which only the receiving peer
// knows, so the peer records it and the digest reports it back.

// assetAbsorbedIdentityTable is the table the PEER writes when a similarity
// fold consumes an arriving row. It lives beside distilled_qa because its rows
// are part of the identity answer, not of the knowledge.
const assetAbsorbedIdentityTable = "distilled_qa_absorbed"

// assetAbsorbedIdentityDDL is the table's schema: the arrival's two identity
// columns plus the row that absorbed it (evidence a reader can follow).
const assetAbsorbedIdentityDDL = `CREATE TABLE IF NOT EXISTS ` + assetAbsorbedIdentityTable + ` (
			topic TEXT NOT NULL,
			qkey TEXT NOT NULL,
			absorbed_into INTEGER DEFAULT 0,
			absorbed_at REAL DEFAULT 0,
			PRIMARY KEY (topic, qkey)
		)`

// ensureAbsorbedIdentityTable creates the table on any ledger the import path
// writes into. Idempotent (CREATE IF NOT EXISTS), and deliberately NOT part of
// ensureSchema: the table belongs to the sync channel, not to the knowledge
// schema — an ordinary ledger that never syncs carries nothing for it.
func ensureAbsorbedIdentityTable(ctx context.Context, q QueryExecer) error {
	if _, err := q.ExecContext(ctx, assetAbsorbedIdentityDDL); err != nil {
		return fmt.Errorf("absorbed identities: create table: %w", err)
	}
	return nil
}

// recordAbsorbedAssetIdentity remembers that the peer CONSUMED this arriving
// row by folding it into an existing one. Called from the import batch on the
// caller's transaction, so the record commits atomically with the fold it
// describes: a rolled-back batch records nothing (Rule 15 — a record of a merge
// that did not happen would hide the row from the next session).
func recordAbsorbedAssetIdentity(ctx context.Context, q QueryExecer, r SyncRow, nodeTag string) error {
	if err := ensureAbsorbedIdentityTable(ctx, q); err != nil {
		return err
	}
	topic := strings.TrimSpace(r.Topic)
	question := strings.TrimSpace(r.Question)
	qkey := truncateRunes(question, dedupQuestionRunes)
	if _, err := q.ExecContext(ctx,
		`INSERT OR REPLACE INTO `+assetAbsorbedIdentityTable+`
		 (topic, qkey, absorbed_into, absorbed_at) VALUES (?,?,?,?)`,
		topic, qkey, 0, float64(time.Now().Unix())); err != nil {
		return fmt.Errorf("absorbed identities: record %s: %w", nodeTag, err)
	}
	return nil
}

// absorbedAssetIdentities reads the absorbed-identity pairs off a ledger. A DB
// with NO table yet (every ledger that never imported a folded row) is an empty
// list, not an error; a real SQL failure is an error (Rule 15).
func absorbedAssetIdentities(ctx context.Context, db *sql.DB) ([]AssetIdentityPair, error) {
	ok, err := tableExists(ctx, db, assetAbsorbedIdentityTable)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT topic, qkey FROM `+assetAbsorbedIdentityTable)
	if err != nil {
		return nil, fmt.Errorf("absorbed identities: read: %w", err)
	}
	defer rows.Close()
	var out []AssetIdentityPair
	for rows.Next() {
		var p AssetIdentityPair
		if err := rows.Scan(&p.Topic, &p.Question); err != nil {
			return nil, fmt.Errorf("absorbed identities: scan: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("absorbed identities: %w", err)
	}
	return out, nil
}
