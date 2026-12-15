package agentspawnaudit

// agentspawnaudit — the AUDIT TRAIL of every worker start an OPERATOR POLICY
// authorised (the `agent_spawn` settings block, internal/config/agentspawn_policy.go).
//
// WHY THIS PACKAGE EXISTS, and why it is not a nice-to-have. The guard's honest
// limit — stated in internal/config/agentguard.go and kept there on purpose — is
// that the PA marker is a CLAIM, not a credential: a process that sets the marker
// and edits a settings file it can write defeats the check exactly as it defeated
// the older environment-variable switch. The COMPENSATING instrument is therefore
// the pair "worker count + a record of who asked", and until this file existed
// only the first half was real. An authorisation with no trail silently converts
// "the operator allowed this" into "nobody knows how this worker got here", which
// is the shape the 2026-09-12 ruling (and its 04:12 incident) was about.
//
// IT IS ONE APPEND-ONLY FILE, IN THE EXISTING LOG DIRECTORY, WITH NO NEW
// LIFECYCLE (Rule 35's dependency gate): no cron line, no daemon, no lock, no
// second database, no table. It lives beside the removal-audit sink
// (internal/removalaudit) and is swept by the same scratch/log policy that
// already owns that directory — a log file is reclaimed by whoever reclaims logs,
// so this adds an ARTEFACT KIND, not a resident mechanism.
//
// THE RECORD IS JSON LINES, one per start, because the fields a reader needs are
// VALUES (the pid, the ceiling in force, the MEASURED cgroup) and a prose line
// cannot be summed or matched by value (Rule 13). A malformed line is an ERROR at
// read time, never a silent skip: a trail that swallows a line hides exactly the
// spawn it is accounting for.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nickhuang99/gopi/internal/config"
)

const (
	// FileName is the audit file's name inside the gopi log directory.
	FileName = "agent-spawn-audit.log"
	// LogDirName is the directory under the gopi data root (the same one the
	// daemon logs and the removal audit use).
	LogDirName = "logs"
	// SinkPathEnv overrides the destination for a test or a sandbox (Rule 22/34:
	// the standard private profile points it at its own tree). Named because the
	// writer and the reader must agree (Rule 2).
	SinkPathEnv = "GOPI_AGENT_SPAWN_AUDIT"
	// fileMode keeps the trail operator-readable; it names no secrets (a pid, a
	// path, a ceiling), and a 0600 audit an operator cannot cat is a trail only the
	// machine can read.
	fileMode = 0o644
	// lineVersion is the record's schema version, so a later reader can tell an
	// older row's missing field from a field that was never measured (Rule 15a).
	lineVersion = 1
)

// Outcome values: what the start DID. They are constants (Rules 1/13/14) because
// a reader's grep and a writer's claim must not drift apart.
const (
	// OutcomeStarted — a worker daemon was started under the authorisation.
	OutcomeStarted = "started"
	// OutcomeRefused — the authorisation was honoured but the start was refused by
	// a SUBSEQUENT requirement (the cgroup escape, the ceiling). The reason is in
	// Evidence, verbatim: an authorised start that did not happen is exactly the
	// event an operator needs to see, and it is the one a "log only successes"
	// design would drop.
	OutcomeRefused = "refused"
)

// Record is ONE authorised start attempt. Every field is a value, never prose.
type Record struct {
	Version int    `json:"version"`
	TS      string `json:"ts"`
	Outcome string `json:"outcome"`
	// PID is the started daemon (0 for a refusal that started nothing — an
	// invented pid would be a claim nobody measured).
	PID int `json:"pid,omitempty"`
	// Session is the PA session's claim (config.PaSessionEnv's value), i.e. WHO
	// asked. A claim, never a credential — this field is how a reader learns which
	// session the operator's policy was lent to.
	Session string `json:"session,omitempty"`
	// PolicySource is the settings document the authorisation was read from, so
	// "which file authorised this?" is answerable without guessing.
	PolicySource string `json:"policy_source,omitempty"`
	// MaxWorkers / RequireCgroupDetach are the policy values IN FORCE at this
	// start. They are recorded rather than re-derived because the document can be
	// edited afterwards, and a trail that describes today's policy answers nothing
	// about yesterday's start.
	MaxWorkers          int  `json:"max_workers"`
	RequireCgroupDetach bool `json:"require_cgroup_detach"`
	// Cgroup is the MEASURED /proc/<pid>/cgroup content, verbatim, and Detached is
	// the verdict internal/cgroupscope draws from it (Rule 24: the cgroup is the
	// only evidence of detachment). Both empty/absent for a refusal that started
	// nothing.
	Cgroup   string `json:"cgroup,omitempty"`
	Detached bool   `json:"detached"`
	// Evidence is the one line a refusal carries (the reason, verbatim). It is
	// prose on purpose: the vocabulary of refusals is not closed, and a reader
	// wants the words the start actually said.
	Evidence string `json:"evidence,omitempty"`
}

// sinkPath resolves the audit file in force: SinkPathEnv, else
// <gopi data root>/logs/<FileName>. One reader (Rule 2), so the writer and every
// reader in one process cannot disagree about which file is in force.
func sinkPath() (string, error) {
	if p := strings.TrimSpace(os.Getenv(SinkPathEnv)); p != "" {
		return p, nil
	}
	gd, err := config.GopiDir()
	if err != nil {
		return "", fmt.Errorf("resolve gopi dir for the spawn audit: %w", err)
	}
	return filepath.Join(gd, LogDirName, FileName), nil
}

// recordMu serialises the append inside this process. The file is opened
// O_APPEND, so CONCURRENT PROCESSES are already safe (an append of one line is a
// single write for a line far below PIPE_BUF-equivalent sizes); the mutex only
// keeps two goroutines of ONE process from interleaving a Marshal and a Write.
var recordMu sync.Mutex

// Emit appends one record. Call it IMMEDIATELY AFTER the start's outcome is
// known (the pid is measured, or the refusal is decided).
//
// A write failure is RETURNED, never swallowed (Rule 15): the caller prints it,
// because an authorisation whose trail could not be written is a fact the
// operator has to hear — silence would leave them believing the trail exists.
func Emit(rec Record) (string, error) {
	rec.Version = lineVersion
	if rec.TS == "" {
		rec.TS = nowStamp()
	}
	path, err := sinkPath()
	if err != nil {
		return "", err
	}
	blob, err := json.Marshal(rec)
	if err != nil {
		return path, fmt.Errorf("marshal the spawn audit record for pid %d: %w", rec.PID, err)
	}
	blob = append(blob, '\n')

	recordMu.Lock()
	defer recordMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return path, fmt.Errorf("create the spawn audit directory %s: %w", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, fileMode)
	if err != nil {
		return path, fmt.Errorf("open the spawn audit %s: %w", path, err)
	}
	defer f.Close()
	if _, err := f.Write(blob); err != nil {
		return path, fmt.Errorf("append to the spawn audit %s: %w", path, err)
	}
	return path, nil
}

// EmitPolicy is Emit for the two fields every caller has in hand: the resolved
// policy and the PA session's claim. It keeps the call sites from re-spelling the
// policy's field names at each of them.
func EmitPolicy(rec Record, policy config.AgentSpawnPolicy, session string) (string, error) {
	rec.PolicySource = policy.Source
	rec.MaxWorkers = policy.PaMaxWorkers
	rec.RequireCgroupDetach = policy.RequireCgroupDetach
	rec.Session = session
	return Emit(rec)
}

// Records reads the trail back, oldest first.
//
// A MISSING FILE IS AN EMPTY TRAIL, NOT AN ERROR (the same contract
// removalaudit's readers keep): a host whose operator never authorised a PA spawn
// has no file, and "no record exists" is the truthful reading of that state. A
// MALFORMED LINE IS AN ERROR naming the line number — a reader that skipped it
// would answer "this spawn never happened" about a spawn the file records.
func Records(path string) ([]Record, error) {
	if strings.TrimSpace(path) == "" {
		resolved, err := sinkPath()
		if err != nil {
			return nil, err
		}
		path = resolved
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("open the spawn audit %s: %w", path, err)
	}
	defer f.Close()
	var out []Record
	sc := bufio.NewScanner(f)
	// The default 64 KiB line bound is generous for a record this small; a longer
	// line is a corrupt file, and Scanner's error is reported rather than a silent
	// truncation.
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		var rec Record
		if err := json.Unmarshal([]byte(text), &rec); err != nil {
			return nil, fmt.Errorf("%s:%d is not a spawn-audit record: %w", path, line, err)
		}
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read the spawn audit %s: %w", path, err)
	}
	return out, nil
}

// SinkPath answers the file the WRITER in this process addresses, so an operator
// (or `gopi worker --status`) can name it without re-spelling the resolution.
func SinkPath() (string, error) { return sinkPath() }

// SummaryWithAttribution is Summary plus the SESSION half: which PA sessions the
// authority was lent to, and whether the detached workers it produced actually
// detached. The operator's question at a suspicious worker count is "who started
// these?", and a bare outcome tally answers everything except that.
func SummaryWithAttribution(recs []Record) string {
	base := Summary(recs)
	if len(recs) == 0 {
		return base
	}
	detached, attached := 0, 0
	sessions := map[string]int{}
	for _, r := range recs {
		if r.Outcome != OutcomeStarted {
			continue
		}
		if r.Detached {
			detached++
		} else {
			attached++
		}
		if r.Session != "" {
			sessions[r.Session]++
		}
	}
	keys := make([]string, 0, len(sessions))
	for k := range sessions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, sessions[k]))
	}
	return fmt.Sprintf("%s; detached=%d still-in-session=%d; by session: %s",
		base, detached, attached, strings.Join(parts, " "))
}

// Summary renders the trail as counts per outcome plus the newest line, which is
// what a status surface prints: a bare total would not say whether the policy is
// being used to START things or to REFUSE them.
func Summary(recs []Record) string {
	if len(recs) == 0 {
		return "no authorised spawn recorded yet"
	}
	counts := map[string]int{}
	for _, r := range recs {
		counts[r.Outcome]++
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, counts[k]))
	}
	last := recs[len(recs)-1]
	return fmt.Sprintf("%d record(s) (%s); newest %s pid=%d detached=%v",
		len(recs), strings.Join(parts, " "), last.TS, last.PID, last.Detached)
}

// nowStamp is the record's timestamp in the repository's usual log shape: local
// time, RFC3339 with seconds. A named function (not an inline call) so a test can
// see the format the writer produces without parsing prose.
func nowStamp() string { return time.Now().Format(time.RFC3339) }
