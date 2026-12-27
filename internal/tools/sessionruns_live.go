package tools

// sessionruns_live.go — THE LIVENESS EVIDENCE AND THE FIRST-INPUT SUMMARY A
// `gopi session list` ROW CARRIES.
//
// TWO FACTS THE LISTING COULD NOT ANSWER BEFORE:
//
//  1. WHO IS RUNNING RIGHT NOW. A run row's pid came from `session_start` —
//     a STAMP, not a verdict (internal/runlock's rule 1) — so an interrupted
//     run showed a stale pid and a live chat's run directory looked `stopped`.
//     The kernel flock on `<run-dir>/run.lock` IS the verdict (runlock's package
//     comment), so the listing asks it through runlock.LiveHolderOf (the same
//     reader `gopi session resume` and `gopi worker --status` use) and a held
//     lock names the holder pid.
//  2. WHAT THE SESSION IS ABOUT. A run row's head used to be the session
//     DIRECTORY name (a uuid), and a chat row whose title/first_msg was never
//     filled showed `(no text)` — so an operator found nothing they could
//     recognise before `gopi notify --session <id>`. The summary is read from the
//     session log's FIRST real input (the operator's own line, the voice-input
//     transcript, or a dispatched briefing's `[Task summary]`), NOT from the
//     framework's injected carriers.

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/nickhuang99/gopi/internal/runlock"
	"github.com/nickhuang99/gopi/internal/sessionevent"
	"github.com/nickhuang99/gopi/internal/sessionid"
	"github.com/nickhuang99/gopi/internal/sessionlayout"
)

const (
	// sessionSummaryMaxRunes bounds the one-line summary a listing row prints
	// (Rule 1: a named limit, not a literal at the formatting site).
	sessionSummaryMaxRunes = 60
	// sessionSummaryScanLines bounds how many JSONL lines the summary reader
	// inspects. Measured on the operator's profile: the first real operator row
	// of a long-resumed chat can sit past the opening rounds (line 463 on
	// fcea2089), while a live chat's log is tens of megabytes — so the scan is
	// bounded in LINES and in BYTES (sessionSummaryMaxScanBytes).
	sessionSummaryScanLines = 2000
	// sessionSummaryMaxScanBytes caps how far into the log the summary reader
	// reads (the first input sits in the opening megabyte on every measured
	// session).
	sessionSummaryMaxScanBytes = 4 << 20
	// sessionSummaryMaxLineBytes caps one scanned JSONL line.
	sessionSummaryMaxLineBytes = 4 << 20
	// sessionSummaryEllipsis marks a cut summary.
	sessionSummaryEllipsis = "…"
	// sessionSummaryUnreadableWord is the head when no summary could be read —
	// a word, never a blank (Rule 15).
	sessionSummaryUnreadableWord = "(no summary)"
	// sessionBriefingHeaderPrefix is the dispatched briefing's summary section
	// header (cmd/agent's taskBriefingHeaderSummary aliases this one value).
	sessionBriefingHeaderPrefix = sessionevent.HarnessTaskSummaryHeader
	// sessionBriefingMarker is the briefing input marker a dispatched run's
	// first user row carries.
	sessionBriefingMarker = sessionevent.HarnessBriefingOnStdinMarker
	// sessionEpicFrame is the frame a dispatched run's briefing may carry
	// around the briefing marker.
	sessionEpicFrame = sessionevent.HarnessEpicGoalFrameMarker
)

// sessionRowLive is the liveness fact for ONE session row: the kernel flock's
// state plus the pid the lock row names.
type sessionRowLive struct {
	// Held is true when the kernel holds a FLOCK on the row's run.lock.
	Held bool
	// State is runlock's measured word (held / free / unmeasured), or "" when
	// the row has no session directory to probe.
	State string
	// PID is the pid the kernel's lock row names (0 unless Held).
	PID int
}

// sessionDirLive probes the run directory `dir` for a held kernel lock. A dir
// that does not exist or holds no run.lock reports free (nothing can hold an
// inode that does not exist) — the state is named, never inferred.
func sessionDirLive(dir string) sessionRowLive {
	if strings.TrimSpace(dir) == "" {
		return sessionRowLive{}
	}
	h := runlock.LiveHolderOf(runlock.PathIn(dir))
	return sessionRowLive{Held: h.Held(), State: h.State, PID: h.Pid}
}

// sessionRowDirOfLog answers the session DIRECTORY a record path belongs to: the
// container of a bare `session.jsonl` record, or the parent of a flat record.
func sessionRowDirOfLog(logPath string) string {
	logPath = strings.TrimSpace(logPath)
	if logPath == "" {
		return ""
	}
	dir := filepath.Dir(logPath)
	if filepath.Base(logPath) == sessionlayout.RecordName {
		return dir
	}
	return dir
}

// SessionLogFirstInputSummary reads the session log at logPath and returns a
// short one-line summary of the session's first real input, or "" when none
// could be found. The scan is bounded (sessionSummaryScanLines / line cap).
func SessionLogFirstInputSummary(logPath string) string {
	logPath = strings.TrimSpace(logPath)
	if logPath == "" {
		return ""
	}
	f, err := os.Open(logPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), sessionSummaryMaxLineBytes)
	read := 0
	for n := 0; n < sessionSummaryScanLines && read < sessionSummaryMaxScanBytes && sc.Scan(); n++ {
		line := sc.Bytes()
		read += len(line) + 1
		if len(line) == 0 {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Source  string `json:"source"`
			Message struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		if ev.Type != "user" {
			continue
		}
		text := chatUserText(ev.Message.Content)
		if s := sessionSummaryFromUserRow(text); s != "" {
			return s
		}
	}
	return ""
}

// sessionSummaryFromUserRow decides whether one recorded user row yields a
// summary and renders it. A harness-injected carrier (a `[system]` tick, a
// self-record re-injection, a memory consult checkpoint) yields nothing; a
// dispatched BRIEFING yields its `[Task summary]` line (or its first body line);
// the operator's own input yields its first line, with the voice-input carrier
// stripped.
func sessionSummaryFromUserRow(text string) string {
	t := strings.TrimSpace(text)
	if t == "" {
		return ""
	}
	if rest, ok := cutVoiceInputCarrier(t); ok {
		t = strings.TrimSpace(rest)
	}
	if t == "" {
		return ""
	}
	if isBriefingSummaryCandidate(t) {
		return normalizeSessionSummary(sessionBriefingSummaryLine(t))
	}
	if sessionevent.IsHarnessInjected(t) {
		return ""
	}
	return normalizeSessionSummary(sessionSummaryFirstLine(t))
}

// cutVoiceInputCarrier strips the voice-input provenance paragraph when the
// message carries it.
func cutVoiceInputCarrier(text string) (string, bool) {
	prefix := sessionevent.VoiceInputPrefix + sessionevent.VoiceInputSeparator
	if rest, ok := strings.CutPrefix(text, prefix); ok {
		return rest, true
	}
	return text, false
}

// isBriefingSummaryCandidate reports whether a user row is a dispatched briefing
// (marked, or framed with the epic goal frame).
func isBriefingSummaryCandidate(text string) bool {
	return strings.HasPrefix(text, sessionBriefingMarker) ||
		strings.HasPrefix(text, sessionEpicFrame) ||
		strings.Contains(text, sessionBriefingMarker) ||
		strings.Contains(text, sessionBriefingHeaderPrefix)
}

// sessionBriefingSummaryLine extracts the useful line from a briefing: the
// `[Task summary]` section's line when present, else the first non-empty line
// after the briefing marker (skipping the `[EPIC GOAL]` frame line).
func sessionBriefingSummaryLine(text string) string {
	if i := strings.Index(text, sessionBriefingHeaderPrefix); i >= 0 {
		rest := strings.TrimPrefix(text[i+len(sessionBriefingHeaderPrefix):], "\n")
		if line := sessionSummaryFirstLine(rest); line != "" && !strings.HasPrefix(line, "[") {
			return line
		}
	}
	if i := strings.Index(text, sessionBriefingMarker); i >= 0 {
		rest := strings.TrimSpace(text[i+len(sessionBriefingMarker):])
		for _, line := range strings.Split(rest, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "[") {
				continue
			}
			return line
		}
	}
	return ""
}

// sessionSummaryFirstLine returns the first trimmed non-empty line of s.
func sessionSummaryFirstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// normalizeSessionSummary collapses whitespace and cuts to
// sessionSummaryMaxRunes runes with an ellipsis.
func normalizeSessionSummary(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) > sessionSummaryMaxRunes {
		return string(r[:sessionSummaryMaxRunes]) + sessionSummaryEllipsis
	}
	return s
}

// SessionRowSummary answers the display head for a row: the candidate title when
// it carries real text (not empty, not the chat no-text word / placeholder), else
// the first-input summary read from the log, else the fallback when it carries
// real text (never a bare session uuid, which names nothing).
func SessionRowSummary(candidate, logPath, fallback string) string {
	c := strings.TrimSpace(candidate)
	if c != "" && c != chatNoTextWord && c != ChatFirstMsgPlaceholder {
		return c
	}
	if s := SessionLogFirstInputSummary(logPath); s != "" {
		return s
	}
	if c != "" {
		return c
	}
	if fb := strings.TrimSpace(fallback); fb != "" && !looksLikeSessionID(fb) {
		return fb
	}
	return sessionSummaryUnreadableWord
}

// looksLikeSessionID reports whether s is a bare session/run uuid (empty of
// human meaning: a listing head never prints it as a title).
func looksLikeSessionID(s string) bool {
	return sessionid.IsCanonical(strings.TrimSpace(s))
}
